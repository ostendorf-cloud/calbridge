// SPDX-License-Identifier: Elastic-2.0

// Package connector holds the neutral types and interfaces every calendar provider
// implements. A provider has no database access: credentials and cursors are
// values that the caller stores encrypted.
package connector

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"errors"
	"time"

	"github.com/ostendorf-cloud/calbridge/internal/config"
)

// WindowBack and WindowAhead are the rolling window of decision 0002.
const (
	WindowBack  = 30 * 24 * time.Hour
	WindowAhead = 365 * 24 * time.Hour
)

// Credential is what a provider needs to act for an account.
type Credential struct {
	// Username is the account name for a provider that signs in with a name and a secret
	// (iCloud: the Apple ID, with the app-specific password in AccessToken). It is empty for
	// a provider with OAuth.
	Username     string
	AccessToken  config.Secret
	RefreshToken config.Secret
	Expiry       time.Time
	Scopes       []string
}

// Account identifies the provider account of a grant.
type Account struct {
	ID    string
	Email string
}

// Role is what the account may do with a calendar.
type Role string

// The roles of a calendar.
const (
	RoleOwner  Role = "owner"
	RoleWriter Role = "writer"
	RoleReader Role = "reader"
)

// Calendar is one calendar of an account.
type Calendar struct {
	Hidden bool
	ID     string
	Name   string
	Color  string
	Role   Role
}

// Window is the time range a pass covers.
type Window struct {
	Start, End time.Time
}

// WindowAt returns the window around now: 30 days back and 365 days ahead, both
// truncated to the UTC day.
func WindowAt(now time.Time) Window {
	day := func(t time.Time) time.Time {
		y, m, d := t.UTC().Date()
		return time.Date(y, m, d, 0, 0, 0, 0, time.UTC)
	}
	utc := now.UTC()
	return Window{Start: day(utc.Add(-WindowBack)), End: day(utc.Add(WindowAhead))}
}

// Cursor is opaque to the caller. Token is the provider's delta link.
type Cursor struct {
	Window Window
	Token  string
}

// Busy is how an event shows in a calendar.
type Busy string

// The values of Busy.
const (
	BusyFree      Busy = "free"
	BusyTentative Busy = "tentative"
	BusyBusy      Busy = "busy"
	BusyOOF       Busy = "oof"
)

// Event is one occurrence. The content lives in memory only.
type Event struct {
	// ID is the instance key of one occurrence.
	ID       string
	SeriesID string
	// Start and End are UTC. For an all-day event they are midnight UTC.
	Start, End time.Time
	AllDay     bool
	// TimeZone is an IANA name and may be empty.
	TimeZone    string
	Busy        Busy
	Private     bool
	Title       string
	Location    string
	Description string
	Canceled    bool
	// Marker is the copy ID of decision 0002, empty when the event is not a copy.
	Marker string
}

// Changes is the result of one pass.
type Changes struct {
	Events  []Event
	Removed []string
	// Full means the result replaces everything the caller knows about the calendar.
	Full bool
	Next Cursor
}

// Authorizer runs the connection of an account.
type Authorizer interface {
	AuthCodeURL(state, verifier string) string
	Exchange(ctx context.Context, code, verifier string) (Credential, Account, error)
	Refresh(ctx context.Context, cred Credential) (Credential, error)
}

// Reader reads calendars. The caller refreshes the credential before it expires.
//
// A Reader does not refresh. CodeReauthorize from a Reader means the provider
// rejected the access token: the caller refreshes once and repeats the call. When the
// call fails again, or when Refresh itself returns CodeReauthorize, the grant is gone
// and the person has to connect again. The default calendar of the account comes
// first in Calendars. A provider without a default puts its main calendar first.
type Reader interface {
	// Calendars returns the complete list or an error. It never returns a partial list.
	Calendars(ctx context.Context, cred Credential) ([]Calendar, error)
	Changes(ctx context.Context, cred Credential, calendarID string, cursor *Cursor, now time.Time) (Changes, error)
}

// Copy is the content of one copy as the sync engine maps it. It holds the fields a copy can
// have and nothing else: never attendees, reminders or attachments. The content lives in
// memory only.
type Copy struct {
	// Start and End are UTC. For an all-day event they are midnight UTC and End is exclusive.
	Start, End time.Time
	AllDay     bool
	// TimeZone is an IANA name for a timed event and may be empty, which means UTC.
	TimeZone string
	// Busy is BusyBusy or BusyFree.
	Busy        Busy
	Title       string
	Description string
	Location    string
}

// Writer writes the copies of decision 0002 into a calendar. The caller refreshes the
// credential and repeats a call that answers CodeReauthorize, as for a Reader.
//
// copyID is the opaque marker. A provider stores it in a hidden property, and a Reader returns
// it as Event.Marker. A provider sends no invitation or notification for a write.
// CodeNotFound means the event or the calendar is gone, CodeForbidden that the credential may
// not write the calendar.
type Writer interface {
	// Create adds the copy and returns the ID of the new event.
	Create(ctx context.Context, cred Credential, calendarID, copyID string, c Copy) (string, error)
	// Update replaces the fields of the event. The marker stays.
	Update(ctx context.Context, cred Credential, calendarID, eventID, copyID string, c Copy) error
	// Delete removes the event.
	Delete(ctx context.Context, cred Credential, calendarID, eventID string) error
}

// Channel is a push channel the caller asks a provider to open for a calendar.
//
// Google calls it a channel, Microsoft Graph a subscription.
type Channel struct {
	// ID is chosen by the caller and names the channel in every notification.
	ID string
	// Token is the secret the provider sends back with every notification. The caller keeps its
	// hash only.
	Token string
	// Address is the public https address the provider calls.
	Address string
}

// WatchResult is what a provider granted for a Channel.
type WatchResult struct {
	// ResourceID is the opaque ID of the provider, needed to stop the channel.
	ResourceID string
	// Expires is when the channel ends.
	Expires time.Time
}

// Watcher opens and stops push channels. The caller refreshes the credential and repeats a call
// that answers CodeReauthorize, as for a Reader. A notification has no content: the caller reads
// the calendar when one comes.
type Watcher interface {
	// Watch opens a channel for the calendar. A provider that names channels itself returns its
	// name as the ResourceID.
	Watch(ctx context.Context, cred Credential, calendarID string, ch Channel) (WatchResult, error)
	// RenewChannel moves the end of a channel, which keeps its ID, token and address. A provider
	// that cannot returns ErrNoRenewal, and the caller opens a new channel and stops the old one.
	// A channel that is gone answers CodeNotFound.
	RenewChannel(ctx context.Context, cred Credential, channelID, resourceID string) (WatchResult, error)
	// StopChannel ends a channel. A channel that is gone counts as stopped.
	StopChannel(ctx context.Context, cred Credential, channelID, resourceID string) error
}

// ErrNoRenewal is the answer of a Watcher that cannot renew a channel. It carries no code: no
// call was made.
var ErrNoRenewal = errors.New("connector: a channel cannot be renewed")

// Revoker ends the access of a credential at the provider, so the token stops working and the
// provider no longer lists the app. A provider that cannot do this does not implement it. A
// credential that is already invalid counts as revoked. An error carries a code only.
type Revoker interface {
	Revoke(ctx context.Context, cred Credential) error
}

// NewVerifier returns a PKCE code verifier: 32 random bytes, base64url without padding.
func NewVerifier() string {
	b := make([]byte, 32)
	// Since Go 1.24 rand.Read never returns an error: it ends the program on failure.
	_, _ = rand.Read(b)
	return base64.RawURLEncoding.EncodeToString(b)
}

// Challenge returns the S256 challenge of a verifier.
func Challenge(verifier string) string {
	sum := sha256.Sum256([]byte(verifier))
	return base64.RawURLEncoding.EncodeToString(sum[:])
}

// Code is a closed set of error codes. It is safe to store and to show.
type Code string

// The error codes.
const (
	CodeReauthorize     Code = "reauthorize"
	CodeForbidden       Code = "forbidden"
	CodeNotFound        Code = "not_found"
	CodeThrottled       Code = "throttled"
	CodeUnavailable     Code = "unavailable"
	CodeInvalidResponse Code = "invalid_response"
	// CodeCalendarReadRequired comes from Exchange only: the person did not allow reading the
	// calendars. The connect ends with it, so no grant or calendar stores it (decision 0018).
	CodeCalendarReadRequired Code = "calendar_read_required"
)

// Error carries one code and never provider text.
type Error struct {
	Code Code
	// RetryAfter is set for CodeThrottled.
	RetryAfter time.Duration
}

// Error returns the code.
func (e *Error) Error() string { return "connector: " + string(e.Code) }

// CodeOf returns the code of an error from a provider, or "" for any other error.
func CodeOf(err error) Code {
	var e *Error
	if errors.As(err, &e) {
		return e.Code
	}
	return ""
}
