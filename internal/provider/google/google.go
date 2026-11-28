// Copyright 2026 Simon Ostendorf
// SPDX-License-Identifier: Elastic-2.0

// Package google is the Google Calendar connector. It speaks the Calendar
// API v3 and the OAuth 2.0 endpoints over plain HTTPS with the standard
// library, and pulls in no Google client library.
//
// # Authentication
//
// A connection is an OAuth grant. oauth.go builds the consent URL,
// exchanges the code the browser comes back with for a Credential that
// holds the refresh token, refreshes the short lived access token on
// demand and revokes the grant. The refresh token is the only secret that
// lasts, and EncodeCredential is the only place it is serialised: the
// storage layer encrypts those bytes at rest.
//
// The connector asks for one scope, Scope. It covers listing, creating
// and deleting calendars and reading and writing events, which is the
// whole connector interface. While the consent screen of the Google
// Cloud project is in testing, Google expires the refresh token after
// seven days and the connector then answers ErrAuthentication, which
// wraps provider.ErrCredentialRejected, so the engine stops that
// connection's passes and the user connects again.
//
// # What it speaks
//
//   - calendarList.list for the calendars a credential reaches.
//   - calendars.insert and calendars.delete for a calendar calbridge
//     owns. The connector marks one it created in the calendar's
//     description, and refuses to delete one without the mark.
//   - events.list with sync tokens for changes: a full sync without a
//     token, an incremental one with it, 410 for a token Google no
//     longer honours.
//   - events.insert, events.update and events.delete for writes, always
//     with sendUpdates=none and never with an attendee list. Google
//     documents that some emails might still be sent with sendUpdates
//     none, so the connector does not rely on that parameter alone.
//   - events.watch and channels.stop for push notifications. See
//     watch.go.
//
// A request only ever goes to the one API host this package names. Google
// hands back tokens, never URLs, so no response can aim the access token
// somewhere else, and the HTTP client follows no redirect.
//
// # Identities
//
// provider.Calendar.ID is Google's own calendar id, an address for a
// person's calendars. An event id is Google's own event id put through
// provider.EventIDOf where it becomes an Event.ID, and provider.NativeIDOf
// is the one way back before it reaches a request. Google instance ids
// are events of their own, so a plain event and an overridden occurrence
// are both ordinary ids here.
//
// # Recurrence
//
// A repeating master carries its RRULE, EXRULE, RDATE and EXDATE lines
// as Google stores them, so NativeRecurrence is true. Google keeps a
// cancelled occurrence as an event of its own and records no EXDATE for it
// in the master, so Changes adds one, with no parameter, for every
// cancelled occurrence of a master it reports. It reads the series by its
// iCalUID for that. An overridden
// occurrence is reported as its own event with Recurrence.MasterID and
// OriginalStart. The connector does not write one on its own, so
// InstanceWrites is false: no instance id format was verified against
// the documentation, and the engine never asks for the write.
//
// # Text
//
// Google keeps a description as HTML. The connector escapes a plain text
// description on the way in and reduces markup to plain text on the way
// out, so what is written reads back unchanged, and a description edited
// in the Google client reads as text.
package google

import (
	"errors"
	"fmt"
	"net/http"
	"sync"
	"time"

	// The container image carries no zone database of its own, and a
	// zoned event resolves an IANA zone to read its wall time.
	_ "time/tzdata"

	"github.com/ostendorf-cloud/calbridge/internal/provider"
)

// ID is the provider id this connector registers under.
const ID = provider.ID("google")

// Scope is the one OAuth scope the connector asks for. It is the
// calendar scope Google's reference pages name for every method this
// package calls.
const Scope = "https://www.googleapis.com/auth/calendar"

// Endpoints. Every request goes to one of these hosts and nowhere else.
const (
	apiBase     = "https://www.googleapis.com/calendar/v3"
	authURL     = "https://accounts.google.com/o/oauth2/v2/auth"
	tokenURL    = "https://oauth2.googleapis.com/token"
	revokeURL   = "https://oauth2.googleapis.com/revoke"
	contentForm = "application/x-www-form-urlencoded"
	contentJSON = "application/json"
)

// defaultTimeout bounds one request.
const defaultTimeout = 60 * time.Second

// maxResponseBytes bounds the body the connector reads from one answer.
const maxResponseBytes = 16 << 20

// Errors this connector adds to the ones internal/provider defines. A
// caller compares them with errors.Is.
var (
	// ErrMalformedCredential reports stored credential bytes this
	// connector cannot read back.
	ErrMalformedCredential = errors.New("malformed google credential")
	// ErrNotConfigured reports an OAuth operation on a connector built
	// without an OAuth client.
	ErrNotConfigured = errors.New("google oauth client not configured")
	// ErrAuthentication reports that Google refused the credential: the
	// refresh token was revoked, expired, or never carried the scope.
	//
	// It wraps provider.ErrCredentialRejected, so the engine stops the
	// connection's passes without knowing this connector exists.
	ErrAuthentication = fmt.Errorf("google refused the credential: %w", provider.ErrCredentialRejected)
	// ErrScopeNotGranted reports a consent that did not include the
	// calendar scope. Google lets a user untick a scope on the consent
	// screen, so the token that comes back may reach nothing at all.
	ErrScopeNotGranted = errors.New("google consent did not grant the calendar scope")
	// ErrNoRefreshToken reports a code exchange that returned no refresh
	// token, so the connection could not outlive the access token.
	ErrNoRefreshToken = errors.New("google returned no refresh token")
	// ErrOAuthClient reports that Google refused the application's own
	// client credentials. That is a configuration problem and not a
	// reason to ask the user to connect again.
	ErrOAuthClient = errors.New("google refused the oauth client")
	// ErrRateLimited reports a request Google refused for quota. The next
	// reconcile pass tries again.
	ErrRateLimited = errors.New("google rate limit")
	// ErrForbidden reports a request the account may not make, such as a
	// write into a calendar it can only read.
	ErrForbidden = errors.New("google forbade the request")
	// ErrNotFound reports a resource Google does not hold or the account
	// does not reach.
	ErrNotFound = errors.New("google resource not found")
	// ErrGone reports a resource Google already deleted.
	ErrGone = errors.New("google resource gone")
	// ErrConflict reports a write Google refused because the resource
	// exists already or changed underneath.
	ErrConflict = errors.New("google write conflicted")
	// ErrServer reports an answer this connector cannot act on: a status
	// the API does not document for the request, or a body it cannot
	// parse.
	ErrServer = errors.New("google api response")
)

// Doer is the HTTP surface the connector needs, defined here because this
// package is the consumer. A test supplies its own.
type Doer interface {
	Do(req *http.Request) (*http.Response, error)
}

// Connector is the Google Calendar connector. One instance serves every
// Google connection: the credential names the account. It caches one
// short lived access token per connection and nothing else, and is safe
// for concurrent use.
type Connector struct {
	client Doer
	oauth  OAuthConfig
	now    func() time.Time

	mu     sync.Mutex
	tokens map[tokenKey]accessToken
}

// Option adjusts a Connector at construction.
type Option func(*Connector)

// WithClient replaces the HTTP client.
func WithClient(d Doer) Option {
	return func(c *Connector) {
		if d != nil {
			c.client = d
		}
	}
}

// WithOAuth sets the OAuth client the connector exchanges codes and
// refreshes tokens with. Without it every call that needs an access token
// fails with ErrNotConfigured.
func WithOAuth(cfg OAuthConfig) Option {
	return func(c *Connector) { c.oauth = cfg }
}

// WithClock replaces the clock the access token cache reads.
func WithClock(now func() time.Time) Option {
	return func(c *Connector) {
		if now != nil {
			c.now = now
		}
	}
}

// New returns a connector.
func New(opts ...Option) *Connector {
	c := &Connector{
		client: &http.Client{
			Timeout: defaultTimeout,
			// The API answers where it is asked. A redirect is never
			// followed, so the bearer token cannot be carried to a host
			// this package did not name.
			CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
		},
		now:    time.Now,
		tokens: make(map[tokenKey]accessToken),
	}
	for _, opt := range opts {
		opt(c)
	}

	return c
}

// The connector implements the three interfaces a registered connector is
// read through.
var (
	_ provider.Connector         = (*Connector)(nil)
	_ provider.CredentialDecoder = (*Connector)(nil)
	_ provider.ContentNormaliser = (*Connector)(nil)
)

// ID returns the provider id.
func (c *Connector) ID() provider.ID { return ID }

// Capabilities declares what Google Calendar does through this connector.
//
//   - PushNotifications: events.watch delivers to a webhook, see watch.go.
//   - NativeRecurrence: a master carries its RRULE, EXRULE, RDATE and
//     EXDATE lines.
//   - CalendarCreation: calendars.insert and calendars.delete.
//   - Attendees false: a read keeps the guest list, a write drops it.
//     Google may still mail a guest and place the event in their own
//     calendar when sendUpdates is none, and that is not measured on a
//     real account. The caldav profile declares false for the same
//     reason.
//   - FloatingTimes false: every Google time is an instant or a date.
//   - InstanceWrites false: the connector does not look up or address one
//     overridden occurrence, so it refuses one with ErrUnsupported.
//   - NormalisesContent: a description is HTML at Google.
func (c *Connector) Capabilities() provider.Capabilities {
	return provider.Capabilities{
		PushNotifications: true,
		NativeRecurrence:  true,
		CalendarCreation:  true,
		Attendees:         false,
		FloatingTimes:     false,
		InstanceWrites:    false,
		NormalisesContent: true,
	}
}
