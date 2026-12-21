// SPDX-License-Identifier: Elastic-2.0

// Package push turns the push notifications of Google Calendar into sync passes, on top of
// polling (decision 0002: polling is the floor, a notification only shortens the delay).
//
// Three parts work together:
//
//   - Keeper opens, renews and stops the push channels (events.watch) of the calendars that are
//     the source of an active connection. It holds the lock of the grant, like the poller.
//   - Channels verifies a notification: the channel ID, the token, the resource ID and the expiry.
//   - Trigger passes the active connections of the notified calendar through the sync engine.
//
// Receiver joins Channels and Trigger for the webhook. A notification carries no event content,
// and neither does anything stored here: a channel row holds the channel ID, the resource ID of
// Google, a hash of the token and the times. The token itself goes to Google once and is never
// stored or logged.
package push

import (
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"time"
)

// Path is the path of the webhook that Google calls.
const Path = "/v1/push/google"

// The states of a notification (X-Goog-Resource-State) that this package knows.
const (
	// StateSync is the first message of a new channel. It says the channel works and changes nothing.
	StateSync = "sync"
)

// Notification is what Google sends in the headers of a call to the webhook. The body is empty.
type Notification struct {
	// ChannelID is X-Goog-Channel-ID.
	ChannelID string
	// Token is X-Goog-Channel-Token. It is a secret and is never logged.
	Token string
	// ResourceID is X-Goog-Resource-ID.
	ResourceID string
	// State is X-Goog-Resource-State: sync, exists or not_exists.
	State string
}

// maxRenewMargin is the longest time before its end that a channel is renewed.
const maxRenewMargin = 24 * time.Hour

// RenewAt returns when a channel that was granted at created and ends at expires is replaced: when
// less than min(lifetime/2, 24h) is left. The lifetime is what Google granted, so a short
// channel is renewed in time without a setting.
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
