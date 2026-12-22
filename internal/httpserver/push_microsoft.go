// SPDX-License-Identifier: Elastic-2.0

package httpserver

import (
	"context"
	"encoding/json"
	"io"
	"net/http"

	"github.com/ostendorf-cloud/calbridge/internal/api/gen"
	"github.com/ostendorf-cloud/calbridge/internal/problem"
	"github.com/ostendorf-cloud/calbridge/internal/push"
)

const (
	// maxValidationToken is the longest validation token the route echoes, in bytes.
	maxValidationToken = 1 << 10

	microsoftPushPath = push.MicrosoftPath
)

// MicrosoftPushReceiver handles the notifications of one call of Microsoft. push.Receiver is one.
// It verifies each one and starts the work for those that are valid, and reports nothing back.
type MicrosoftPushReceiver interface {
	ReceiveMicrosoft(ctx context.Context, ns []push.Notification)
}

// microsoftDocument holds the three fields of a notification that the route reads. The decoder
// skips every other field, resourceData included, without keeping it.
type microsoftDocument struct {
	Value []struct {
		SubscriptionID string `json:"subscriptionId"`
		ClientState    string `json:"clientState"`
		LifecycleEvent string `json:"lifecycleEvent"`
	} `json:"value"`
}

// ReceiveMicrosoftPush answers the validation of a subscription with its token, and every
// notification with 204 and no body: the answer tells a caller nothing about the subscriptions.
func (p *Push) ReceiveMicrosoftPush(ctx context.Context, request gen.ReceiveMicrosoftPushRequestObject) (gen.ReceiveMicrosoftPushResponseObject, error) {
	if p == nil || p.Microsoft == nil {
		return nil, ErrNotFound
	}
	if token := request.Params.ValidationToken; token != nil {
		if len(*token) > maxValidationToken {
			return nil, problem.Invalid(problem.Field("validationToken", gen.TooLong))
		}
		return gen.ReceiveMicrosoftPush200TextResponse(*token), nil
	}
	if request.Body == nil {
		return gen.ReceiveMicrosoftPush204Response{}, nil
	}
	// A body that is too large, cut off or not JSON gets the answer of every other body.
	var doc microsoftDocument
	body := http.MaxBytesReader(nil, io.NopCloser(request.Body), MaxBodyBytes)
	if err := json.NewDecoder(body).Decode(&doc); err != nil {
		return gen.ReceiveMicrosoftPush204Response{}, nil //nolint:nilerr // The answer is the same for every body.
	}
	ns := make([]push.Notification, 0, len(doc.Value))
	for _, n := range doc.Value {
		ns = append(ns, push.Notification{ResourceID: n.SubscriptionID, Token: n.ClientState, State: n.LifecycleEvent})
	}
	if len(ns) > 0 {
		p.Microsoft.ReceiveMicrosoft(ctx, ns)
	}
	return gen.ReceiveMicrosoftPush204Response{}, nil
}
