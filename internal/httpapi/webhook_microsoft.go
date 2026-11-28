// Copyright 2026 Simon Ostendorf
// SPDX-License-Identifier: Elastic-2.0

package httpapi

import (
	"encoding/json"
	"errors"
	"net/http"
	"time"

	"github.com/ostendorf-cloud/calbridge/internal/provider/microsoft"
)

// MicrosoftWebhookPath is where Microsoft Graph's change notifications
// arrive. The address a subscription is created with is the public base URL
// plus this path.
const MicrosoftWebhookPath = "/api/v1/hooks/microsoft"

const (
	// maxGraphWebhookBodyBytes bounds a notification body. Graph batches
	// notifications, and the bound sits well above what a batch of the
	// small change notifications this route handles takes.
	maxGraphWebhookBodyBytes = 256 << 10

	// maxGraphNotifications bounds how many notifications of one body are
	// looked at. The rest are dropped, which costs a delay and nothing
	// else, since the reconcile loop reads the calendar anyway.
	maxGraphNotifications = 100

	// maxValidationTokenBytes bounds the token echoed back in the
	// handshake. Graph's own are far shorter.
	maxValidationTokenBytes = 2048
)

// MicrosoftNotifier verifies one Graph change notification and wakes the
// reconcile loop. *microsoft.Watcher implements it.
type MicrosoftNotifier interface {
	Notify(subscriptionID, clientState string) error
}

// graphNotifications is the body of a change notification. Only the two
// fields the verification needs are read.
type graphNotifications struct {
	Value []struct {
		SubscriptionID string `json:"subscriptionId"`
		ClientState    string `json:"clientState"`
	} `json:"value"`
}

// microsoftWebhook answers Graph. It is mounted outside the CSRF protector
// and the session: Graph sends no cookie and no token a browser would, only
// the clientState each subscription was created with.
//
//   - A request with a validationToken query parameter is the handshake that
//     runs while a subscription is created. The token is echoed as plain
//     text with 200. It carries no secret, and nothing else is echoed.
//   - Any other request is a batch of notifications. The route answers 202
//     for a batch it read, and the work is a wake up of the reconcile loop,
//     so nothing slow runs before the answer.
//   - A batch in which every notification names a known subscription with a
//     wrong clientState is 403. An unknown subscription is accepted, the
//     same answer a known one gets, so the response says nothing about which
//     subscription ids exist.
//   - A body that declares more than maxGraphWebhookBodyBytes is 413, and a
//     body that is not a notification batch is 400.
//   - Over the budget is 429 with a Retry-After. The route's bucket is taken
//     before the body is read, and each subscription has a bucket of its own
//     for the notifications it names. A notification over its subscription's
//     budget is dropped. A batch in which every notification is dropped is
//     429.
//   - Nothing from the request is logged. The clientState least of all.
func microsoftWebhook(notifier MicrosoftNotifier, limiter *webhookLimiter) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.ContentLength > maxGraphWebhookBodyBytes {
			w.WriteHeader(http.StatusRequestEntityTooLarge)

			return
		}
		if ok, wait := limiter.global.Take(""); !ok {
			tooMany(w, wait)

			return
		}

		if token := r.URL.Query().Get("validationToken"); token != "" {
			echoValidationToken(w, token)

			return
		}

		r.Body = http.MaxBytesReader(w, r.Body, maxGraphWebhookBodyBytes)
		var batch graphNotifications
		if err := json.NewDecoder(r.Body).Decode(&batch); err != nil {
			var tooLarge *http.MaxBytesError
			if errors.As(err, &tooLarge) {
				w.WriteHeader(http.StatusRequestEntityTooLarge)
			} else {
				w.WriteHeader(http.StatusBadRequest)
			}

			return
		}

		w.WriteHeader(deliver(notifier, limiter, batch))
	})
}

// echoValidationToken answers the handshake.
func echoValidationToken(w http.ResponseWriter, token string) {
	if len(token) > maxValidationTokenBytes {
		w.WriteHeader(http.StatusBadRequest)

		return
	}
	w.Header().Set("Content-Type", "text/plain; charset=utf-8")
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.WriteHeader(http.StatusOK)
	_, _ = w.Write([]byte(token)) // The client has gone if this fails, and nothing is left to do.
}

// deliver hands each notification of a batch to the notifier and returns
// the status the batch is answered with.
func deliver(notifier MicrosoftNotifier, limiter *webhookLimiter, batch graphNotifications) int {
	var dropped, refused, failed int

	items := batch.Value
	if len(items) > maxGraphNotifications {
		items = items[:maxGraphNotifications]
	}
	for _, n := range items {
		key := n.SubscriptionID
		if len(key) > maxWebhookChannelIDBytes {
			key = ""
		}
		if ok, _ := limiter.channel.Take(key); !ok {
			dropped++

			continue
		}

		switch err := notifier.Notify(n.SubscriptionID, n.ClientState); {
		case err == nil, errors.Is(err, microsoft.ErrUnknownSubscription):
		case errors.Is(err, microsoft.ErrBadClientState):
			refused++
		default:
			failed++
		}
	}

	switch {
	case failed > 0:
		return http.StatusInternalServerError
	case len(items) > 0 && dropped == len(items):
		return http.StatusTooManyRequests
	case refused > 0 && refused == len(items)-dropped:
		return http.StatusForbidden
	default:
		return http.StatusAccepted
	}
}

// tooMany answers a request over the route's budget.
func tooMany(w http.ResponseWriter, wait time.Duration) {
	w.Header().Set("Retry-After", retryAfter(wait))
	w.WriteHeader(http.StatusTooManyRequests)
}
