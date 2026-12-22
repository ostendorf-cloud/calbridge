// SPDX-License-Identifier: Elastic-2.0

package httpserver

import (
	"context"
	"errors"
	"io"
	"net/http"
	"slices"

	"github.com/ostendorf-cloud/calbridge/internal/api/gen"
	"github.com/ostendorf-cloud/calbridge/internal/push"
)

const (
	// DefaultPushRateLimit is how many requests a client address may make to the webhook of the
	// push notifications in one minute.
	DefaultPushRateLimit = 600

	// MaxPushBodyBytes is the largest body the webhook reads. Google sends none.
	MaxPushBodyBytes = 4 << 10

	pushPath = push.Path
)

// The values of X-Goog-Resource-State that name a change.
const (
	stateExists    = "exists"
	stateNotExists = "not_exists"
)

// PushReceiver handles a notification that is a change. push.Receiver is one. It verifies the
// notification and starts the work when it is valid, and reports nothing back.
type PushReceiver interface {
	Receive(ctx context.Context, n push.Notification)
}

// Push implements the webhooks of the push notifications.
type Push struct {
	// Receiver is nil when push notifications are off. The route answers not found then, as a
	// path the server does not have.
	Receiver PushReceiver
	// Microsoft is the same for the webhook of Microsoft.
	Microsoft MicrosoftPushReceiver
}

// ReceiveGooglePush answers 204 with no body for every notification: the answer tells a caller
// nothing about the channel. The first message of a channel (sync) says it works and starts
// nothing. A change goes to the receiver, which verifies it.
func (p *Push) ReceiveGooglePush(ctx context.Context, request gen.ReceiveGooglePushRequestObject) (gen.ReceiveGooglePushResponseObject, error) {
	if p == nil || p.Receiver == nil {
		return nil, ErrNotFound
	}
	h := request.Params
	switch state := deref(h.XGoogResourceState); state {
	case stateExists, stateNotExists:
		p.Receiver.Receive(ctx, push.Notification{
			ChannelID: deref(h.XGoogChannelID), Token: deref(h.XGoogChannelToken),
			ResourceID: deref(h.XGoogResourceID), State: state,
		})
	}
	return gen.ReceiveGooglePush204Response{}, nil
}

// pushBodyMiddleware reads and discards the body of the webhook, at most MaxPushBodyBytes, and
// answers 413 for a larger one, whatever the channel. Google sends no body. It acts on the given
// paths only.
func pushBodyMiddleware(paths ...string) Middleware {
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if r.Method != http.MethodPost || !slices.Contains(paths, r.URL.Path) {
				next.ServeHTTP(w, r)
				return
			}
			if r.ContentLength > MaxPushBodyBytes {
				WriteProblem(w, r, ErrPayloadTooLarge)
				return
			}
			body := http.MaxBytesReader(w, r.Body, MaxPushBodyBytes)
			if _, err := io.Copy(io.Discard, body); err != nil {
				var tooLarge *http.MaxBytesError
				if errors.As(err, &tooLarge) {
					WriteProblem(w, r, ErrPayloadTooLarge)
					return
				}
				// The sender went away or sent a broken body: there is nobody to answer.
				WriteProblem(w, r, ErrValidation.WithCause(err))
				return
			}
			r.Body = http.NoBody
			next.ServeHTTP(w, r)
		})
	}
}
