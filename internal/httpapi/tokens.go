// Copyright 2026 Simon Ostendorf
// SPDX-License-Identifier: Elastic-2.0

package httpapi

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/google/uuid"

	"github.com/ostendorf-cloud/govue/api"

	"github.com/ostendorf-cloud/calbridge/internal/apitoken"
	"github.com/ostendorf-cloud/calbridge/internal/storage"
)

// This file is the API token API: the routes a person mints, lists and
// revokes the bearer tokens of cmd/calbridge-mcp with.
//
//	GET    /api/v1/tokens        the tokens of this user, never a secret
//	POST   /api/v1/tokens        mints a token and answers its secret once
//	DELETE /api/v1/tokens/{id}   revokes one token
//
// Every route needs a session and sits behind the CSRF protector, so a
// bearer token cannot mint or revoke a token: the MCP server mounts none
// of them. Every handler runs inside Store.WithUser like the graph
// handlers, and a token of somebody else is refused as a token that does
// not exist.

// maxTokenBody bounds a mint request: a name, a scope and a number.
const maxTokenBody = 1 << 10

// maxTokenNameRunes is the longest token name, the table's own limit.
const maxTokenNameRunes = 100

// maxTokenDays is the longest lifetime a token may have. A token that
// never expires is a credential nobody remembers to revoke.
const maxTokenDays = 365

// maxLiveTokens bounds the tokens one user holds at a time, so a script
// cannot fill the table. 10 is the cap govue's MCP access concept sets for
// every app, and the token page shows the same number.
const maxLiveTokens = 10

var errTokenNotFound = func() error { return api.NotFound("no such token") }

// tokenResponse is one token. It never carries a secret or a hash.
type tokenResponse struct {
	ID        string     `json:"id"`
	Name      string     `json:"name"`
	Scope     string     `json:"scope"`
	ExpiresAt time.Time  `json:"expires_at"`
	RevokedAt *time.Time `json:"revoked_at"`
	CreatedAt time.Time  `json:"created_at"`
}

// mintedTokenResponse is the one answer that carries the secret.
type mintedTokenResponse struct {
	tokenResponse

	Secret string `json:"secret"`
}

type tokensResponse struct {
	Tokens []tokenResponse `json:"tokens"`
}

type mintTokenRequest struct {
	Name          string `json:"name"`
	Scope         string `json:"scope"`
	ExpiresInDays int    `json:"expires_in_days"`
}

func tokenFor(token storage.APIToken) tokenResponse {
	return tokenResponse{
		ID:        token.ID.String(),
		Name:      token.Name,
		Scope:     string(token.Scope),
		ExpiresAt: token.ExpiresAt,
		RevokedAt: token.RevokedAt,
		CreatedAt: token.CreatedAt,
	}
}

func (a *app) handleListTokens(w http.ResponseWriter, r *http.Request) error {
	body := tokensResponse{Tokens: []tokenResponse{}}

	if err := a.inUserScope(r, func(ctx context.Context, _ uuid.UUID) error {
		tokens, err := a.store.APITokens().List(ctx)
		if err != nil {
			return fmt.Errorf("httpapi: list tokens: %w", err)
		}

		for _, token := range tokens {
			body.Tokens = append(body.Tokens, tokenFor(token))
		}

		return nil
	}); err != nil {
		return err
	}

	return api.Write(w, http.StatusOK, body)
}

func (a *app) handleMintToken(w http.ResponseWriter, r *http.Request) error {
	var minted mintedTokenResponse

	if err := a.inUserScope(r, func(ctx context.Context, userID uuid.UUID) error {
		var req mintTokenRequest
		if err := api.DecodeLimit(r, &req, maxTokenBody); err != nil {
			return err
		}

		name := strings.TrimSpace(req.Name)
		if name == "" || utf8.RuneCountInString(name) > maxTokenNameRunes {
			return api.Invalid("give the token a name of at most 100 characters")
		}

		scope := storage.APITokenScope(req.Scope)
		if scope != storage.APITokenScopeRead && scope != storage.APITokenScopeWrite {
			return api.Invalid("choose the scope read or write")
		}

		if req.ExpiresInDays < 1 || req.ExpiresInDays > maxTokenDays {
			return api.Invalid("choose a lifetime between 1 and 365 days")
		}

		now := a.now()

		existing, err := a.store.APITokens().List(ctx)
		if err != nil {
			return fmt.Errorf("httpapi: list tokens: %w", err)
		}

		live := 0

		for _, token := range existing {
			if token.Usable(now) {
				live++
			}
		}

		if live >= maxLiveTokens {
			return api.Conflict("revoke a token before creating another")
		}

		secret, hash, err := apitoken.Generate()
		if err != nil {
			return fmt.Errorf("httpapi: mint token: %w", err)
		}

		stored, err := a.store.APITokens().Create(ctx, storage.APIToken{
			UserID:    userID,
			Name:      name,
			Scope:     scope,
			ExpiresAt: now.Add(time.Duration(req.ExpiresInDays) * 24 * time.Hour).UTC(),
		}, hash)
		if err != nil {
			return fmt.Errorf("httpapi: store token: %w", err)
		}

		minted = mintedTokenResponse{tokenResponse: tokenFor(stored), Secret: secret}

		return nil
	}); err != nil {
		return err
	}

	// The answer holds the only copy of the secret outside the client, so
	// no cache may keep it.
	w.Header().Set("Cache-Control", "no-store")

	return api.Write(w, http.StatusCreated, minted)
}

func (a *app) handleRevokeToken(w http.ResponseWriter, r *http.Request) error {
	if err := a.inUserScope(r, func(ctx context.Context, _ uuid.UUID) error {
		id, err := uuid.Parse(r.PathValue("id"))
		if err != nil {
			return errTokenNotFound()
		}

		if _, err := a.store.APITokens().Revoke(ctx, id, a.now()); err != nil {
			if errors.Is(err, storage.ErrNotFound) {
				return errTokenNotFound()
			}

			return fmt.Errorf("httpapi: revoke token: %w", err)
		}

		return nil
	}); err != nil {
		return err
	}

	api.NoContent(w)

	return nil
}
