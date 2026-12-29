// SPDX-License-Identifier: Elastic-2.0

package httpserver

import (
	"context"
	"errors"
	"log/slog"
	"net/http"
	"net/url"

	"github.com/google/uuid"

	"github.com/ostendorf-cloud/calbridge/internal/api/gen"
	"github.com/ostendorf-cloud/calbridge/internal/calendar"
	"github.com/ostendorf-cloud/calbridge/internal/connector"
	"github.com/ostendorf-cloud/calbridge/internal/signin"
)

// The codes of a failed connect, the values of ConnectError in the contract.
const (
	errConnectFailed       = string(gen.ConnectErrorConnectFailed)
	errConnectProviderGone = string(gen.ConnectErrorProviderUnavailable)
)

// exchangeError returns the code of a failed exchange. The code of a missing read permission names
// the provider, because the app gives other instructions for each one (decision 0018).
func exchangeError(provider string, err error) string {
	if connector.CodeOf(err) != connector.CodeCalendarReadRequired {
		return errConnectFailed
	}
	switch gen.ConnectProvider(provider) {
	case gen.ConnectProviderGoogle:
		return string(gen.ConnectErrorGoogleCalendarReadRequired)
	case gen.ConnectProviderMicrosoft:
		return string(gen.ConnectErrorMicrosoftCalendarReadRequired)
	default:
		return errConnectFailed
	}
}

// The reasons of a failed connect, for the log only.
const (
	reasonAttempt   = "attempt"
	reasonProvider  = "provider"
	reasonSession   = "session"
	reasonExchange  = "exchange"
	reasonCalendars = "calendars"
	reasonStore     = "store"
)

// ConnectProvider is the part of a calendar connector the connect flow uses.
type ConnectProvider interface {
	AuthCodeURL(state, verifier string) string
	Exchange(ctx context.Context, code, verifier string) (connector.Credential, connector.Account, error)
	Calendars(ctx context.Context, cred connector.Credential) ([]connector.Calendar, error)
}

// ConnectStore is the part of calendar.Store the connect flow uses.
type ConnectStore interface {
	StartConnect(ctx context.Context, provider string, account uuid.UUID) (calendar.Started, error)
	TakeConnect(ctx context.Context, provider, browserToken, state string) (calendar.ConnectAttempt, error)
	CreateGrantWith(ctx context.Context, org, account uuid.UUID, provider string, acc connector.Account, cred connector.Credential, opts calendar.GrantOptions) (uuid.UUID, error)
	SyncCalendars(ctx context.Context, org, grant uuid.UUID, calendars []connector.Calendar) error
}

// Connect implements the routes that connect a Google or Microsoft calendar account to the
// personal organization of the session.
type Connect struct {
	Store         ConnectStore
	Organizations Organizations
	// Sessions finds the account of the session at the callback, which is a public route: it
	// always answers with a redirect, also for a request without a session.
	Sessions Authenticator
	// Providers are the configured connectors by the name stored in a grant. A provider that is
	// not in the map answers 404.
	Providers map[string]ConnectProvider
	// AppURL is the address of the web app, where every connect ends.
	AppURL string
}

func (c *Connect) provider(name string) ConnectProvider {
	if c == nil || c.Store == nil {
		return nil
	}
	return c.Providers[name]
}

// ListConnectProviders returns the providers a calendar account can be connected at.
func (c *Connect) ListConnectProviders(ctx context.Context, _ gen.ListConnectProvidersRequestObject) (gen.ListConnectProvidersResponseObject, error) {
	if _, ok := AccountFrom(ctx); !ok {
		return nil, ErrUnauthenticated
	}
	items := []gen.ConnectProvider{}
	if c != nil && c.Store != nil {
		for _, name := range []gen.ConnectProvider{gen.ConnectProviderGoogle, gen.ConnectProviderMicrosoft} {
			if c.Providers[string(name)] != nil {
				items = append(items, name)
			}
		}
	}
	return gen.ListConnectProviders200JSONResponse{Items: items}, nil
}

// StartConnect begins the connect of a calendar account and sends the browser to the provider.
func (c *Connect) StartConnect(ctx context.Context, req gen.StartConnectRequestObject) (gen.StartConnectResponseObject, error) {
	account, ok := AccountFrom(ctx)
	if !ok {
		return nil, ErrUnauthenticated
	}
	name := string(req.Provider)
	p := c.provider(name)
	if p == nil {
		return nil, ErrNotFound
	}
	started, err := c.Store.StartConnect(ctx, name, account.ID)
	if err != nil {
		return nil, ErrInternal.WithCause(err)
	}
	return redirect{
		location: p.AuthCodeURL(started.State, started.Verifier),
		cookies:  []*http.Cookie{connectCookie(started.BrowserToken)},
	}, nil
}

func (r redirect) VisitStartConnectResponse(w http.ResponseWriter) error {
	r.write(w)
	return nil
}

func (r redirect) VisitFinishConnectResponse(w http.ResponseWriter) error {
	r.write(w)
	return nil
}

// failed sends the person back to the calendars with the code of the failure. Only a code
// reaches the app, never a text of the provider.
func (c *Connect) failed(code string) redirect {
	return redirect{
		location: c.AppURL + "/calendars?connect_error=" + url.QueryEscape(code),
		cookies:  []*http.Cookie{clearedCookie(ConnectCookie)},
	}
}

// FinishConnect ends a connect. It never answers anything but a redirect to the app, except for
// a provider the server does not have.
func (c *Connect) FinishConnect(ctx context.Context, req gen.FinishConnectRequestObject) (gen.FinishConnectResponseObject, error) {
	name := string(req.Provider)
	p := c.provider(name)
	if p == nil {
		return nil, ErrNotFound
	}
	creds := credentialsFrom(ctx)
	log := loggerFrom(ctx)
	fail := func(code, reason string) (gen.FinishConnectResponseObject, error) {
		log.InfoContext(ctx, "connect failed", slog.String("result", code), slog.String("reason", reason), slog.String("provider", name))
		return c.failed(code), nil
	}

	// The attempt is taken first, so it is used up whatever the rest does.
	attempt, err := c.Store.TakeConnect(ctx, name, creds.connect, deref(req.Params.State))
	if err != nil {
		if !errors.Is(err, calendar.ErrAttempt) {
			return nil, ErrInternal.WithCause(err)
		}
		return fail(errConnectFailed, reasonAttempt)
	}
	if req.Params.Error != nil || deref(req.Params.Code) == "" {
		return fail(errConnectFailed, reasonProvider)
	}
	// The session must still be the one that started the connect.
	if c.Sessions == nil || creds.session == "" {
		return fail(errConnectFailed, reasonSession)
	}
	account, err := c.Sessions.Authenticate(ctx, creds.session)
	switch {
	case errors.Is(err, signin.ErrUnauthenticated), err == nil && account.ID != attempt.AccountID:
		return fail(errConnectFailed, reasonSession)
	case err != nil:
		return nil, ErrInternal.WithCause(err)
	}
	org, err := c.Organizations.PersonalOrganizationID(ctx, account.ID)
	if err != nil {
		return nil, ErrInternal.WithCause(err)
	}

	ctx, cancel := context.WithTimeout(ctx, connectTimeout)
	defer cancel()
	cred, acc, err := p.Exchange(ctx, *req.Params.Code, attempt.Verifier)
	if err != nil {
		return fail(exchangeError(name, err), reasonExchange)
	}
	found, err := p.Calendars(ctx, cred)
	if err != nil {
		return fail(errConnectProviderGone, reasonCalendars)
	}
	// Whatever went wrong below, the person gets a code and the text goes to the log, without
	// the credential.
	id, err := c.Store.CreateGrantWith(ctx, org, account.ID, name, acc, cred, calendar.GrantOptions{})
	if err == nil {
		err = c.Store.SyncCalendars(ctx, org, id, found)
	}
	if err != nil {
		log.ErrorContext(ctx, "connect not stored", slog.String("result", errConnectFailed), slog.String("reason", reasonStore), slog.String("provider", name), slog.Any("error", err))
		return c.failed(errConnectFailed), nil
	}
	log.InfoContext(ctx, "calendar account connected", slog.String("result", "ok"),
		slog.String("provider", name), slog.String("account_id", account.ID.String()), slog.String("grant_id", id.String()))
	return redirect{
		location: c.AppURL + "/calendars?connected=" + url.QueryEscape(name),
		cookies:  []*http.Cookie{clearedCookie(ConnectCookie)},
	}, nil
}
