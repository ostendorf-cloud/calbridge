// Copyright 2026 Simon Ostendorf
// SPDX-License-Identifier: Elastic-2.0

package httpapi

import (
	"context"
	"crypto/rand"
	"crypto/subtle"
	"encoding/base64"
	"errors"
	"fmt"
	"net/http"
	"time"

	"github.com/google/uuid"

	"github.com/ostendorf-cloud/govue/api"

	"github.com/ostendorf-cloud/calbridge/internal/mirror"
	"github.com/ostendorf-cloud/calbridge/internal/provider"
	"github.com/ostendorf-cloud/calbridge/internal/storage"
)

// This file is the connection API: the routes that link a provider
// account to a user through a consent screen, and unlink it again.
//
//	POST   /api/v1/connections/google/start        answers {"url": ...}, the consent address
//	GET    /api/v1/connections/google/callback     finishes the consent and redirects to the SPA
//	POST   /api/v1/connections/microsoft/start     the same for a Microsoft 365 account
//	GET    /api/v1/connections/microsoft/callback  the same for a Microsoft 365 account
//	DELETE /api/v1/connections/{id}                stops the channels, revokes the grant, removes the rows
//
// The routes are mounted by name, one pair per provider, and a provider
// with no connector answers 404 at its start route. The anti-forgery state
// of a flow in flight lives in the signed login cookie, next to the user
// id and the provider it was started for, the way the sign-in providers
// keep theirs. The callback takes the user from the session and refuses a
// flow another user started and a flow another provider started.

// connectionTimeout bounds the provider calls one connection request
// makes: the token exchange and the calendar listing on the way in, the
// channel teardown and the revocation on the way out.
const connectionTimeout = 2 * time.Minute

// connectionStateBytes is the size of the random state, before encoding.
const connectionStateBytes = 32

// The query values the callback redirects the SPA with. Each is one fixed
// word, so no provider text reaches the address bar.
const (
	connectionConnected = "connected"
	connectionDenied    = "denied"
	connectionConsent   = "consent"
	connectionFailed    = "failed"
)

// Connections is what the connection routes need from the mirror service.
// It is defined here, at the consumer, like Mirror.
type Connections interface {
	NewVerifier(id provider.ID) (string, error)
	AuthURL(id provider.ID, state, verifier string) (string, error)
	Connect(ctx context.Context, id provider.ID, userID uuid.UUID, code, verifier string) (storage.Connection, error)
	Disconnect(ctx context.Context, userID, connectionID uuid.UUID) error
}

// GoogleConnectionStartPath starts a Google Calendar connection.
const GoogleConnectionStartPath = apiPathPrefix + "v1/connections/google/start"

// GoogleConnectionCallbackPath is where Google sends the browser back to
// after consent. internal/config derives the redirect URL from it.
const GoogleConnectionCallbackPath = apiPathPrefix + "v1/connections/google/callback"

// MicrosoftConnectionStartPath starts a Microsoft 365 calendar connection.
const MicrosoftConnectionStartPath = apiPathPrefix + "v1/connections/microsoft/start"

// MicrosoftConnectionCallbackPath is where the Microsoft identity platform
// sends the browser back to after consent. internal/config derives the
// redirect URL from it.
const MicrosoftConnectionCallbackPath = apiPathPrefix + "v1/connections/microsoft/callback"

// connectionLogin is the flow in flight, signed into the login cookie.
// Verifier is the PKCE code verifier. Only its challenge goes to the
// provider with the consent address, and the callback sends the verifier
// itself with the token exchange. Provider names the connector the flow
// started with, so a code the other provider issued is never handed to
// this one's exchange.
type connectionLogin struct {
	State    string `json:"state"`
	Verifier string `json:"verifier"`
	UserID   string `json:"user_id"`
	Provider string `json:"provider"`
}

type connectionStartResponse struct {
	URL string `json:"url"`
}

// handleStartConnection answers the address the browser goes to consent at
// for one provider.
func (a *app) handleStartConnection(id provider.ID) func(http.ResponseWriter, *http.Request) error {
	return func(w http.ResponseWriter, r *http.Request) error {
		userID, err := a.userID(r)
		if err != nil {
			return err
		}

		raw := make([]byte, connectionStateBytes)
		if _, err := rand.Read(raw); err != nil {
			return fmt.Errorf("httpapi: generate connection state: %w", err)
		}

		state := base64.RawURLEncoding.EncodeToString(raw)

		verifier, err := a.connections.NewVerifier(id)
		if err != nil {
			if errors.Is(err, mirror.ErrNoOAuth) {
				return api.NotFound("no such connection provider")
			}

			return providerFailure("create the code verifier", err)
		}

		flow := connectionLogin{State: state, Verifier: verifier, UserID: userID.String(), Provider: string(id)}
		if err := a.logins.SetLoginCookie(w, flow); err != nil {
			return fmt.Errorf("httpapi: sign connection state: %w", err)
		}

		url, err := a.connections.AuthURL(id, state, verifier)
		if err != nil {
			if errors.Is(err, mirror.ErrNoOAuth) {
				return api.NotFound("no such connection provider")
			}

			return providerFailure("build the consent address", err)
		}

		return api.Write(w, http.StatusOK, connectionStartResponse{URL: url})
	}
}

// handleConnectionCallback finishes the consent of one provider. The
// browser navigated here, so every outcome is a redirect to the SPA with
// one fixed word, not a JSON body nobody would read.
func (a *app) handleConnectionCallback(id provider.ID) func(http.ResponseWriter, *http.Request) error {
	return func(w http.ResponseWriter, r *http.Request) error {
		return a.finishConnection(id, w, r)
	}
}

func (a *app) finishConnection(id provider.ID, w http.ResponseWriter, r *http.Request) error {
	// ReadLoginCookie clears the cookie whatever happens, so a flow is
	// good for one callback.
	var flow connectionLogin
	if err := a.logins.ReadLoginCookie(w, r, &flow); err != nil {
		return a.connectionOutcome(w, r, connectionFailed)
	}

	// A flow another provider started carries that provider's state and
	// verifier, and its code is not this connector's to exchange.
	if flow.Provider != string(id) {
		return a.connectionOutcome(w, r, connectionFailed)
	}

	query := r.URL.Query()

	if subtle.ConstantTimeCompare([]byte(query.Get("state")), []byte(flow.State)) != 1 || flow.State == "" {
		return a.connectionOutcome(w, r, connectionFailed)
	}

	// A flow without a verifier cannot prove the code is its own, so the
	// exchange is not attempted.
	if flow.Verifier == "" {
		return a.connectionOutcome(w, r, connectionFailed)
	}

	userID, err := a.userID(r)
	if err != nil || userID.String() != flow.UserID {
		return a.connectionOutcome(w, r, connectionFailed)
	}

	// The person declined, or the provider refused. Nothing was granted.
	if query.Get("error") != "" {
		return a.connectionOutcome(w, r, connectionDenied)
	}

	code := query.Get("code")
	if code == "" {
		return a.connectionOutcome(w, r, connectionFailed)
	}

	ctx, cancel := context.WithTimeout(r.Context(), connectionTimeout)
	defer cancel()

	if _, err := a.connections.Connect(ctx, id, userID, code, flow.Verifier); err != nil {
		a.logger.Warn("finish a provider connection", "reason", connectionReason(err))

		if errors.Is(err, mirror.ErrConsentIncomplete) {
			return a.connectionOutcome(w, r, connectionConsent)
		}

		return a.connectionOutcome(w, r, connectionFailed)
	}

	return a.connectionOutcome(w, r, connectionConnected)
}

// connectionOutcome redirects the browser to the SPA with the outcome.
func (a *app) connectionOutcome(w http.ResponseWriter, r *http.Request, outcome string) error {
	http.Redirect(w, r, "/?connection="+outcome, http.StatusSeeOther)

	return nil
}

// connectionReason is the fixed word a failed connection is logged with.
func connectionReason(err error) string {
	if errors.Is(err, mirror.ErrConsentIncomplete) {
		return "consent_incomplete"
	}

	return failureReason(err)
}

// handleDeleteConnection removes one connection of the caller. It answers
// 409 while an edge or a share still uses one of its calendars.
func (a *app) handleDeleteConnection(w http.ResponseWriter, r *http.Request) error {
	userID, err := a.userID(r)
	if err != nil {
		return err
	}

	connectionID, err := uuid.Parse(r.PathValue("id"))
	if err != nil {
		return errConnectionNotFound()
	}

	ctx, cancel := context.WithTimeout(r.Context(), connectionTimeout)
	defer cancel()

	if err := a.connections.Disconnect(ctx, userID, connectionID); err != nil {
		switch {
		case errors.Is(err, storage.ErrNotFound):
			return errConnectionNotFound()
		case errors.Is(err, mirror.ErrConnectionInUse):
			return api.Conflict("remove the edges and shares that use this account first").Exposed()
		default:
			return providerFailure("delete connection", err)
		}
	}

	api.NoContent(w)

	return nil
}

func errConnectionNotFound() error { return api.NotFound("no such connection") }
