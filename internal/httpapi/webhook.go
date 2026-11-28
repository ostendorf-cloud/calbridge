// Copyright 2026 Simon Ostendorf
// SPDX-License-Identifier: Elastic-2.0

package httpapi

import (
	"errors"
	"net/http"

	"github.com/ostendorf-cloud/calbridge/internal/provider/google"
)

// GoogleWebhookPath is where Google's push notifications arrive. The
// address a channel is opened with is the public base URL plus this path.
const GoogleWebhookPath = "/api/v1/hooks/google"

// PushNotifier verifies one Google push notification and wakes the
// reconcile loop. *google.Watcher implements it.
type PushNotifier interface {
	Notify(channelID, token, messageNumber, resourceState string) error
}

// googleWebhook answers one notification. It is mounted outside the CSRF
// protector and the session: Google sends no cookie and no token a
// browser would, only the headers the channel's own random token rides in.
//
//   - A notification carries no change data and the body is never read.
//     The only effect of an accepted one is to start a pass.
//   - A wrong token is 403 and an unknown channel 404. The answers differ
//     because Google stops resending to a 404 and a forger learns
//     nothing from either: a channel id is random and long.
//   - A replay is 204. Answering success keeps Google from resending a
//     message that was already acted on.
//   - Nothing from the request is written to the response or the log.
func googleWebhook(notifier PushNotifier) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		err := notifier.Notify(
			r.Header.Get(google.HeaderChannelID),
			r.Header.Get(google.HeaderChannelToken),
			r.Header.Get(google.HeaderMessageNumber),
			r.Header.Get(google.HeaderResourceState),
		)

		switch {
		case err == nil, errors.Is(err, google.ErrReplayedNotification):
			w.WriteHeader(http.StatusNoContent)
		case errors.Is(err, google.ErrBadChannelToken):
			w.WriteHeader(http.StatusForbidden)
		case errors.Is(err, google.ErrUnknownChannel):
			w.WriteHeader(http.StatusNotFound)
		default:
			w.WriteHeader(http.StatusInternalServerError)
		}
	})
}
