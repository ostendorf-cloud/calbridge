// SPDX-License-Identifier: Elastic-2.0

// Package push turns the push notifications of Google Calendar and Microsoft Graph into sync
// passes, on top of polling (decision 0002: polling is the floor, a notification only shortens
// the delay). Graph calls a channel a subscription and its token the clientState.
//
// Three parts work together:
//
//   - Keeper opens, renews and stops the push channels of the calendars that are
//     the source of an active connection. It holds the lock of the grant, like the poller.
//   - Channels verifies a notification: for Google the channel ID, the token, the resource ID and
//     the expiry, for Microsoft the subscription ID, the clientState and the expiry.
//   - Trigger passes the active connections of the notified calendar through the sync engine.
//
// Receiver joins Channels and Trigger for the webhook. A notification carries no event content,
// and neither does anything stored here: a channel row holds the channel ID, the resource ID of
// the provider, a hash of the token and the times. The token itself goes to the provider and is
// never stored or logged.
package push

import (
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"time"
)

// The paths of the webhooks that the providers call.
const (
	Path          = "/v1/push/google"
	MicrosoftPath = "/v1/push/microsoft"
)

// The names of the providers, as stored in a grant and a channel.
const (
	Google    = "google"
	Microsoft = "microsoft"
)

// The lifecycle events of Microsoft Graph that change a channel. Every other event, and a change,
// only starts a pass.
const (
	EventReauthorizationRequired = "reauthorizationRequired"
	EventSubscriptionRemoved     = "subscriptionRemoved"
)

// The states of a notification (X-Goog-Resource-State) that this package knows.
const (
	// StateSync is the first message of a new channel. It says the channel works and changes nothing.
	StateSync = "sync"
)

// Notification is what a provider says in one notification. Google sends it in the headers of a
// call, Microsoft as one entry of the body.
type Notification struct {
	// ChannelID is X-Goog-Channel-ID. Microsoft does not send it.
	ChannelID string
	// Token is X-Goog-Channel-Token or the clientState. It is a secret and is never logged.
	Token string
	// ResourceID is X-Goog-Resource-ID or the subscriptionId.
	ResourceID string
	// State is X-Goog-Resource-State (sync, exists or not_exists) or the lifecycleEvent of
	// Microsoft, which is empty for a change.
	State string
}

// maxRenewMargin is the longest time before its end that a channel is renewed.
const maxRenewMargin = 24 * time.Hour

// RenewAt returns when a channel that was granted at created and ends at expires is due for
// renewal or replacement: when less than min(lifetime/2, 24h) is left. The lifetime is what the
// provider granted, so a short channel is renewed in time without a setting.
func RenewAt(created, expires time.Time) time.Time {
	lifetime := max(expires.Sub(created), 0)
	return expires.Add(-min(lifetime/2, maxRenewMargin))
}

// NewToken returns a channel token: 32 random bytes, base64url without padding.
func NewToken() string {
	b := make([]byte, 32)
	// Since Go 1.24 rand.Read never returns an error: it ends the program on failure.
	_, _ = rand.Read(b)
	return base64.RawURLEncoding.EncodeToString(b)
}

// HashToken returns the SHA-256 of a token. Only the hash is stored.
func HashToken(token string) []byte {
	sum := sha256.Sum256([]byte(token))
	return sum[:]
}
