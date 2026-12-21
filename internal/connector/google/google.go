// SPDX-License-Identifier: Elastic-2.0

// Package google is the Google Calendar provider of the connector interface. It reads
// calendars: the authorization code flow with PKCE, token renewal, the calendar list and the
// changes of a calendar over the rolling window with sync tokens. It writes copies (Writer)
// with WriteScope and sends no invitation for a write.
//
// Known limit: the scope calendar.events.owned lets calbridge write only in calendars the
// person owns. A target calendar with the role writer answers 403, and the copies of its
// connection need attention. A fallback to the wider calendar.events is not made.
package google

import (
	"context"
	"math/rand/v2"
	"net/http"
	"slices"
	"strings"
	"time"

	"github.com/ostendorf-cloud/calbridge/internal/config"
	"github.com/ostendorf-cloud/calbridge/internal/connector"
)

// Default addresses of the Google services.
const (
	DefaultAuthURL     = "https://accounts.google.com/o/oauth2/v2/auth"
	DefaultTokenURL    = "https://oauth2.googleapis.com/token" //nolint:gosec // An address, not a credential.
	DefaultRevokeURL   = "https://oauth2.googleapis.com/revoke"
	DefaultUserinfoURL = "https://openidconnect.googleapis.com/v1/userinfo"
	DefaultCalendarURL = "https://www.googleapis.com/calendar/v3"
)

// CalendarScope is the scope that reads calendars and events and changes nothing. The calendar
// list needs it, because WriteScope covers events only.
const CalendarScope = "https://www.googleapis.com/auth/calendar.readonly"

// Scopes are the permissions the connect flow asks for: the read scope and WriteScope.
// openid and email give the stable account ID (sub) and the address of the grant. A person can
// untick WriteScope at Google. The grant is then a reader, see CanWrite.
const Scopes = "openid email " + CalendarScope + " " + WriteScope

// CanWrite reports whether the granted scopes hold WriteScope. A grant without it reads and
// syncs but is never written to.
func CanWrite(scopes []string) bool {
	return slices.Contains(scopes, WriteScope)
}

// CanWrite reports whether the granted scopes hold WriteScope, like the package function. The
// sync engine finds it through an optional interface and makes a grant without it read-only.
func (p *Provider) CanWrite(scopes []string) bool { return CanWrite(scopes) }

// The sync engine makes a grant read-only through this method. Without it every grant would write.
var _ interface{ CanWrite([]string) bool } = (*Provider)(nil)

// CallbackPath is the path of the connect endpoint that finishes a connection.
const CallbackPath = "/v1/connect/google/callback"

// Provider implements connector.Authorizer, connector.Reader and connector.Writer.
type Provider struct {
	ClientID     string
	ClientSecret config.Secret
	// RedirectURL is where Google sends the person after the sign-in.
	RedirectURL string
	// AuthURL, TokenURL, RevokeURL, UserinfoURL and CalendarURL are the addresses of the services. Tests
	// point them at a fake server.
	AuthURL     string
	TokenURL    string
	RevokeURL   string
	UserinfoURL string
	CalendarURL string
	// HTTP is the client for every call. It needs a timeout.
	HTTP *http.Client
	// Sleep waits for d or until ctx ends. It returns the error of ctx.
	Sleep func(ctx context.Context, d time.Duration) error
	// Jitter returns a number in [0, 1) for the backoff.
	Jitter func() float64
	// Now is the clock for Retry-After dates and the expiry of a token.
	Now func() time.Time
}

var (
	_ connector.Authorizer = (*Provider)(nil)
	_ connector.Reader     = (*Provider)(nil)
	_ connector.Revoker    = (*Provider)(nil)
)

// New returns a Provider for the settings. redirectURL is where Google sends the person back.
func New(cfg config.GoogleCalendar, redirectURL string) *Provider {
	return &Provider{
		ClientID:     cfg.ClientID,
		ClientSecret: cfg.ClientSecret,
		RedirectURL:  redirectURL,
		AuthURL:      DefaultAuthURL,
		TokenURL:     DefaultTokenURL,
		RevokeURL:    DefaultRevokeURL,
		UserinfoURL:  DefaultUserinfoURL,
		CalendarURL:  DefaultCalendarURL,
		HTTP:         &http.Client{Timeout: 30 * time.Second},
		Sleep:        sleep,
		Jitter:       rand.Float64,
		Now:          time.Now,
	}
}

func sleep(ctx context.Context, d time.Duration) error {
	t := time.NewTimer(d)
	defer t.Stop()
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-t.C:
		return nil
	}
}

func (p *Provider) calendar(path string) string {
	return strings.TrimRight(p.CalendarURL, "/") + path
}
