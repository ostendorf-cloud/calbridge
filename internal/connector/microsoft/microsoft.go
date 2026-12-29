// SPDX-License-Identifier: Elastic-2.0

// Package microsoft is the Microsoft 365 provider of the connector interface. It
// talks to Microsoft Graph with delegated permissions: the authorization code flow
// with PKCE, token renewal, the calendar list and calendarView/delta. It writes copies
// (Writer) with WriteScope and sends no invitation for a write.
package microsoft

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

// Default addresses of the Microsoft services.
const (
	DefaultLoginURL = "https://login.microsoftonline.com"
	DefaultGraphURL = "https://graph.microsoft.com/v1.0"
)

// ReadScopes are the delegated permissions of a grant that cannot write. Such a grant keeps
// renewing its token with them.
const ReadScopes = "offline_access User.Read " + readScope

// readScope reads calendars and events and changes nothing.
const readScope = "Calendars.Read"

// Scopes are the delegated permissions the connect flow asks for. Calendars.ReadWrite includes
// reading, so Calendars.Read is not asked for as well.
const Scopes = "offline_access User.Read " + WriteScope

// CanWrite reports whether the granted scopes hold WriteScope, with or without the prefix of
// Graph and in any case. A grant without it reads and syncs but is never written to.
func CanWrite(scopes []string) bool { return hasScope(scopes, WriteScope) }

// canRead reports whether the granted scopes read calendars. WriteScope includes reading.
func canRead(scopes []string) bool {
	return hasScope(scopes, readScope) || hasScope(scopes, WriteScope)
}

// hasScope reports whether the granted scopes hold the whole name, with or without the prefix of
// Graph and in any case.
func hasScope(scopes []string, name string) bool {
	return slices.ContainsFunc(scopes, func(s string) bool {
		return strings.TrimPrefix(strings.ToLower(s), "https://graph.microsoft.com/") == strings.ToLower(name)
	})
}

// CanWrite reports whether the granted scopes hold WriteScope, like the package function. The
// sync engine finds it through an optional interface and makes a grant without it read-only.
func (p *Provider) CanWrite(scopes []string) bool { return CanWrite(scopes) }

// The sync engine makes a grant read-only through this method. Without it every grant would write.
var _ interface{ CanWrite([]string) bool } = (*Provider)(nil)

// CallbackPath is the path of the connect endpoint that finishes a connection.
const CallbackPath = "/v1/connect/microsoft/callback"

// Provider implements connector.Authorizer, connector.Reader and connector.Writer.
type Provider struct {
	ClientID     string
	ClientSecret config.Secret
	// Tenant is common, organizations, consumers or a tenant ID.
	Tenant string
	// RedirectURL is where Microsoft sends the person after the sign-in.
	RedirectURL string
	// LoginURL and GraphURL are the base addresses of the two services. Tests and stand-ins
	// point them at a fake server.
	LoginURL string
	GraphURL string
	// AuthURL is the full address of the authorize page. Empty means it is derived from
	// LoginURL. A stand-in sets it when the browser reaches it under another name than the server.
	AuthURL string
	// HTTP is the client for every call. It needs a timeout.
	HTTP *http.Client
	// Sleep waits for d or until ctx ends. It returns the error of ctx.
	Sleep func(ctx context.Context, d time.Duration) error
	// Jitter returns a number in [0, 1) for the backoff.
	Jitter func() float64
	// Now is the clock for Retry-After dates.
	Now func() time.Time
}

var (
	_ connector.Authorizer = (*Provider)(nil)
	_ connector.Reader     = (*Provider)(nil)
)

// New returns a Provider for the settings. redirectURL is where Microsoft sends the person back.
func New(cfg config.Microsoft, redirectURL string) *Provider {
	login, graph := DefaultLoginURL, DefaultGraphURL
	if cfg.LoginURL != "" {
		login = cfg.LoginURL
	}
	if cfg.GraphURL != "" {
		graph = cfg.GraphURL
	}
	return &Provider{
		ClientID:     cfg.ClientID,
		ClientSecret: cfg.ClientSecret,
		Tenant:       cfg.Tenant,
		RedirectURL:  redirectURL,
		LoginURL:     login,
		GraphURL:     graph,
		AuthURL:      cfg.AuthURL,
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

func (p *Provider) login(path string) string {
	return strings.TrimRight(p.LoginURL, "/") + "/" + p.Tenant + "/oauth2/v2.0/" + path
}

func (p *Provider) graph(path string) string {
	return strings.TrimRight(p.GraphURL, "/") + path
}
