// Copyright 2026 Simon Ostendorf
// SPDX-License-Identifier: Elastic-2.0

package httpapi

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"time"

	"github.com/ostendorf-cloud/govue/account"
	"github.com/ostendorf-cloud/govue/account/page"
	"github.com/ostendorf-cloud/govue/api"
	"github.com/ostendorf-cloud/govue/oidc"
	"github.com/ostendorf-cloud/govue/session"

	"github.com/ostendorf-cloud/calbridge/internal/auth"
)

// The account page routes govue's account/page answers.
const (
	accountInfoPath       = apiPathPrefix + "v1/account/info"
	accountOIDCLinkPath   = apiPathPrefix + "v1/account/oidc/link"
	accountOIDCUnlinkPath = apiPathPrefix + "v1/account/oidc/unlink"
)

// accountLanding is where a finished link sends the browser, with
// link=done or link=failed. It is the SPA's account view.
const accountLanding = "/account"

// accountIssuer is the TOTP label govue's account.Service requires. The
// page never enrols TOTP, so no authenticator app ever shows it.
const accountIssuer = "calbridge"

// errAccountPageStore refuses every page.Store call. The page reaches its
// store only for a login change and a deletion, and both are off.
var errAccountPageStore = errors.New("httpapi: the account page has no login change or deletion")

// accountPageStore is the page.Store of an account page with OIDC as its
// only control.
type accountPageStore struct{}

var _ page.Store = accountPageStore{}

// LoginTaken refuses: the page changes no login.
func (accountPageStore) LoginTaken(context.Context, string) (bool, error) {
	return false, errAccountPageStore
}

// SetLogin refuses: the page changes no login.
func (accountPageStore) SetLogin(context.Context, string, string, string) error {
	return errAccountPageStore
}

// QueueDeletion refuses: the page deletes no account.
func (accountPageStore) QueueDeletion(context.Context, string, page.TokenHash, time.Time) (bool, time.Time, error) {
	return false, time.Time{}, errAccountPageStore
}

// ClearDeletion refuses: the page deletes no account.
func (accountPageStore) ClearDeletion(context.Context, page.TokenHash, time.Time) (string, error) {
	return "", errAccountPageStore
}

// ClaimDeletions refuses: the page deletes no account.
func (accountPageStore) ClaimDeletions(context.Context, time.Time, int, time.Duration) ([]string, error) {
	return nil, errAccountPageStore
}

// DeleteAccount refuses: the page deletes no account.
func (accountPageStore) DeleteAccount(context.Context, string, time.Time) error {
	return errAccountPageStore
}

// newAccountPage builds govue's account page with OIDC as its only
// control: the account info, the link start, the link finish and the
// unlink. The current account is the one in the session, by the same
// Subject and Email internal/auth's Identity.Session writes.
func newAccountPage(d Deps, sessions *session.Manager, logins *session.Codec) (*page.Handlers, error) {
	hasher, err := account.NewHasher(account.HasherConfig{})
	if err != nil {
		return nil, fmt.Errorf("httpapi: build the account page hasher: %w", err)
	}

	accounts, err := account.NewService(account.ServiceConfig{
		Store:       auth.NewAccountStore(d.Store),
		Hasher:      hasher,
		Issuer:      accountIssuer,
		EndSessions: sessions.EndAll,
		Logger:      d.Logger,
	})
	if err != nil {
		return nil, fmt.Errorf("httpapi: build the account service: %w", err)
	}

	links := auth.NewOIDCLinks(d.Store, d.AuthProviders)

	handlers, err := page.New(page.Config{
		Accounts: accounts,
		Store:    accountPageStore{},
		CurrentIdentity: func(r *http.Request) (account.Identity, bool, error) {
			s, ok, err := sessions.Read(r.Context(), r)
			if err != nil || !ok {
				return account.Identity{}, false, err
			}

			return account.Identity{ID: s.Subject, Login: s.Email}, true, nil
		},
		Logger: d.Logger,
		OIDC: &page.OIDCConfig{
			Providers:  d.AuthProviders.Set(),
			Logins:     logins,
			Links:      links,
			Identities: links,
			Landing:    accountLanding,
		},
	})
	if err != nil {
		return nil, fmt.Errorf("httpapi: build the account page: %w", err)
	}

	return handlers, nil
}

// providerCallback is the one callback route of the provider called name.
// It peeks at the signed login without consuming it and hands a login
// started to link an identity to the page's link finish, and everything
// else, a missing or forged login included, to the sign-in. Each side
// reads the login again and refuses one of the other kind.
func providerCallback(logins *session.Codec, signIn, link http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if loginIsLink(logins, r) {
			link.ServeHTTP(w, r)

			return
		}

		signIn.ServeHTTP(w, r)
	})
}

// loginIsLink reports whether the request carries a signed login with
// oidc.Login.Link set. It neither clears nor writes the cookie.
func loginIsLink(logins *session.Codec, r *http.Request) bool {
	cookie, err := r.Cookie(logins.LoginCookieName())
	if err != nil {
		return false
	}

	var login oidc.Login
	if err := logins.Decode(cookie.Value, &login); err != nil {
		return false
	}

	return login.Link
}

// holdHashSlot wraps the unlink route. The page checks the current
// password through govue's own hasher, so the request holds
// internal/auth's hash slot for its whole run and the two hashers never
// hold an Argon2id block at once. A request with no session is answered
// before it can take the slot.
func (a *app) holdHashSlot(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if _, err := a.sessionFromRequest(r); err != nil {
			api.WriteError(w, r, err)

			return
		}

		release, err := auth.HoldHashSlot(r.Context())
		if err != nil {
			api.WriteError(w, r, hashingBusyError())

			return
		}
		defer release()

		next.ServeHTTP(w, r)
	})
}
