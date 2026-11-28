// Copyright 2026 Simon Ostendorf
// SPDX-License-Identifier: Elastic-2.0

// Package microsoft is the Microsoft 365 calendar connector. It speaks the
// Microsoft Graph v1.0 API and the Microsoft identity platform's OAuth 2.0
// endpoints over plain HTTPS with the standard library, and pulls in no
// Microsoft client library.
//
// # What exists
//
// This package implements provider.Connector. The OAuth flow, the
// credential, the access token cache and the request client are the
// connection. The calendar methods list and create calendars, Changes reads
// events through the calendarView delta endpoint, and the event methods
// write them. Watcher keeps the change notification subscriptions. See
// docs/adr/0003-microsoft-connector-reads-by-delta-window-and-renews-in-place.md
// and docs/deliberate-gaps.md.
//
// # Authentication
//
// A connection is an OAuth grant. oauth.go builds the consent URL with a
// PKCE challenge, exchanges the code the browser comes back with for a
// Credential that holds the refresh token, refreshes the short lived
// access token on demand and drops it again. The refresh token is the only
// secret that lasts, and EncodeCredential is the only place it is
// serialised: the storage layer encrypts those bytes at rest.
//
// The identity platform rotates the refresh token on every refresh, and
// the token it replaces dies on a fixed schedule of its own. The connector
// therefore hands each rotated credential to the hook WithRotation names,
// before it uses the new access token. The hook is where a caller stores
// the new bytes.
//
// The connector asks for Scope and offline_access. Delegated permissions
// only: no application permission that covers a whole tenant is ever
// requested. A grant the platform no longer honours answers
// ErrAuthentication, which wraps provider.ErrCredentialRejected, so the
// engine stops that connection's passes and the user connects again.
//
// # Throttling
//
// Graph answers 429, and sometimes 503 or 504, with a Retry-After header
// when a client sends too much. The connector does not sleep inside a
// call: it returns a *RateLimitError that carries the delay, which
// satisfies errors.Is(err, ErrRateLimited). The reconcile loop reads the
// calendar again on its own schedule.
//
// # Security
//
// A request only ever goes to the one API host this package names. Graph
// pages its lists with absolute links, so a link a response hands back is
// checked against that host before it is followed, and the HTTP client
// follows no redirect. No response can aim the access token somewhere
// else.
//
// # Unverified
//
// No response from a live Microsoft account was read to write this
// package. Every request and every response shape follows the documented
// Graph and identity platform reference pages. The recorded bodies under
// testdata are written to those shapes, so a difference between the
// documentation and a real tenant is not caught by the tests.
package microsoft

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"sync"
	"time"

	"github.com/ostendorf-cloud/calbridge/internal/provider"
)

// ID is the provider id this connector registers under.
const ID = provider.ID("microsoft")

// Scope is the one Graph permission the connector asks for. It is the
// delegated calendar permission the tenant approved.
const Scope = "Calendars.ReadWrite"

// offlineScope makes the platform issue a refresh token.
const offlineScope = "offline_access"

// Endpoints. Every request goes to one of these hosts and nowhere else.
const (
	apiBase       = "https://graph.microsoft.com/v1.0"
	apiHost       = "graph.microsoft.com"
	apiPathPrefix = "/v1.0"
	authorityBase = "https://login.microsoftonline.com"
	contentForm   = "application/x-www-form-urlencoded"
	contentJSON   = "application/json"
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
	ErrMalformedCredential = errors.New("malformed microsoft credential")
	// ErrNotConfigured reports an OAuth operation on a connector built
	// without a usable OAuth client.
	ErrNotConfigured = errors.New("microsoft oauth client not configured")
	// ErrAuthentication reports that Microsoft refused the credential: the
	// refresh token was revoked, expired, or needs the user to sign in
	// again.
	//
	// It wraps provider.ErrCredentialRejected, so the engine stops the
	// connection's passes without knowing this connector exists.
	ErrAuthentication = fmt.Errorf("microsoft refused the credential: %w", provider.ErrCredentialRejected)
	// ErrScopeNotGranted reports a consent that did not include the
	// calendar permission.
	ErrScopeNotGranted = errors.New("microsoft consent did not grant the calendar permission")
	// ErrNoRefreshToken reports a code exchange that returned no refresh
	// token, so the connection could not outlive the access token.
	ErrNoRefreshToken = errors.New("microsoft returned no refresh token")
	// ErrOAuthClient reports that Microsoft refused the application's own
	// client credentials. That is a configuration problem and not a
	// reason to ask the user to connect again.
	ErrOAuthClient = errors.New("microsoft refused the oauth client")
	// ErrRateLimited reports a request Microsoft throttled. The error that
	// carries it is a *RateLimitError with the delay Microsoft asked for.
	ErrRateLimited = errors.New("microsoft rate limit")
	// ErrForbidden reports a request the account may not make, such as a
	// write into a calendar it can only read.
	ErrForbidden = errors.New("microsoft forbade the request")
	// ErrNotFound reports a resource Microsoft does not hold or the
	// account does not reach.
	ErrNotFound = errors.New("microsoft resource not found")
	// ErrGone reports a resource Microsoft already deleted, or a delta
	// state it no longer honours.
	ErrGone = errors.New("microsoft resource gone")
	// ErrConflict reports a write Microsoft refused because the resource
	// exists already or changed underneath.
	ErrConflict = errors.New("microsoft write conflicted")
	// ErrServer reports an answer this connector cannot act on: a status
	// the API does not document for the request, or a body it cannot
	// parse.
	ErrServer = errors.New("microsoft api response")
	// ErrGrantRemains reports that Revoke dropped everything this process
	// held for the connection, and that the grant itself still stands at
	// Microsoft. The identity platform has no endpoint that revokes one
	// refresh token, so the user removes the application's access in their
	// own account settings.
	ErrGrantRemains = errors.New("microsoft grant remains until the user removes it")
)

// RateLimitError is a request Microsoft throttled. RetryAfter is the delay
// its Retry-After header asked for, zero where it named none.
type RateLimitError struct {
	RetryAfter time.Duration
}

// Error describes the throttle without the request, which can name the
// user's calendar.
func (e *RateLimitError) Error() string {
	return fmt.Sprintf("%s, retry after %s", ErrRateLimited, e.RetryAfter)
}

// Is makes errors.Is(err, ErrRateLimited) true for the typed error.
func (e *RateLimitError) Is(target error) bool { return target == ErrRateLimited }

// Doer is the HTTP surface the connector needs, defined here because this
// package is the consumer. A test supplies its own.
type Doer interface {
	Do(req *http.Request) (*http.Response, error)
}

// RotationHook receives the credential a token refresh produced, which
// carries the new refresh token. It runs before the connector uses the
// refreshed access token, and a failure fails the call that triggered the
// refresh, so a rotated token is never in use without having been handed
// over.
type RotationHook func(ctx context.Context, cred Credential) error

// Connector is the Microsoft 365 connector. One instance serves every
// Microsoft connection: the credential names the account. It caches one
// short lived access token per connection and nothing else, and is safe
// for concurrent use.
type Connector struct {
	client   Doer
	oauth    OAuthConfig
	now      func() time.Time
	rotation RotationHook

	mu sync.Mutex
	// tokens holds the access token of each connection, keyed by connection.
	tokens map[string]accessToken
	// generations counts the revocations of each connection. A refresh notes
	// the count before it asks the platform, and stores its answer only if
	// the count is still the same. A connection never revoked has no entry,
	// which reads as zero.
	generations map[string]uint64
}

// String renders the connector without the OAuth client secret or any token
// it caches. fmt does not call a method on an unexported field, so without
// this a %+v of the connector would print them.
func (c *Connector) String() string { return "microsoft connector" }

// GoString renders the connector for the %#v verb, without its secrets.
func (c *Connector) GoString() string { return c.String() }

// LogValue renders the connector for log/slog, without its secrets.
func (c *Connector) LogValue() slog.Value { return slog.StringValue(c.String()) }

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

// WithRotation sets the hook that receives each rotated credential.
func WithRotation(hook RotationHook) Option {
	return func(c *Connector) { c.rotation = hook }
}

// New returns a connector.
func New(opts ...Option) *Connector {
	c := &Connector{
		client:      defaultClient(nil),
		now:         time.Now,
		tokens:      make(map[string]accessToken),
		generations: make(map[string]uint64),
	}
	for _, opt := range opts {
		opt(c)
	}

	return c
}

// defaultClient returns the HTTP client the connector uses unless WithClient
// replaces it. A nil transport means http.DefaultTransport. Only a test
// passes another one, to run the production policy against a canned server.
func defaultClient(transport http.RoundTripper) *http.Client {
	return &http.Client{
		Timeout:   defaultTimeout,
		Transport: transport,
		// The API answers where it is asked. A redirect is never
		// followed, so the bearer token cannot be carried to a host
		// this package did not name.
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
	}
}

var _ provider.CredentialDecoder = (*Connector)(nil)

// ID returns the provider id.
func (c *Connector) ID() provider.ID { return ID }
