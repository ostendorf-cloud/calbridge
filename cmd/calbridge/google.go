// Copyright 2026 Simon Ostendorf
// SPDX-License-Identifier: Elastic-2.0

package main

import (
	"context"
	"errors"
	"fmt"

	"github.com/google/uuid"

	"github.com/ostendorf-cloud/calbridge/internal/config"
	"github.com/ostendorf-cloud/calbridge/internal/mirror"
	"github.com/ostendorf-cloud/calbridge/internal/provider"
	"github.com/ostendorf-cloud/calbridge/internal/provider/google"
)

// googleConnectorLabel names a connection when Google reports no primary
// calendar name.
const googleConnectorLabel = "Google Calendar"

// newGoogleConnector builds the one Google connector the registry, the
// consent routes and, later, the push watcher all share. A watcher keeps
// its channels per connector, so a second instance would not see the first
// one's. It is nil when no client is configured, which is the ordinary
// shape of a deployment without Google Calendar.
func newGoogleConnector(cfg config.Config) *google.Connector {
	if !cfg.GoogleCalendar.Configured() {
		return nil
	}

	return google.New(google.WithOAuth(google.OAuthConfig{
		ClientID:     cfg.GoogleCalendar.ClientID,
		ClientSecret: cfg.GoogleCalendar.ClientSecret,
		RedirectURL:  cfg.GoogleCalendar.RedirectURL,
	}))
}

// googleOAuth adapts the Google connector to mirror.OAuth, so internal/mirror
// holds no provider package.
type googleOAuth struct {
	connector *google.Connector
}

var _ mirror.OAuth = googleOAuth{}

func (googleOAuth) Provider() provider.ID { return google.ID }

func (googleOAuth) Label() string { return googleConnectorLabel }

func (googleOAuth) NewVerifier() (string, error) { return google.NewVerifier() }

func (g googleOAuth) AuthURL(state, verifier string) (string, error) {
	url, err := g.connector.AuthURL(state, verifier)
	if err != nil {
		return "", fmt.Errorf("google consent address: %w", err)
	}

	return url, nil
}

// Exchange names the credential after a placeholder, because the
// connection row does not exist yet and Postgres assigns its id when it is
// created. The stored form carries the refresh token alone, so the
// placeholder is never persisted. Only the access token cached for it
// stays in memory until it expires.
func (g googleOAuth) Exchange(ctx context.Context, code, verifier string) (provider.Credential, error) {
	cred, err := g.connector.Exchange(ctx, uuid.NewString(), code, verifier)
	if err != nil {
		if errors.Is(err, google.ErrScopeNotGranted) || errors.Is(err, google.ErrNoRefreshToken) {
			return nil, fmt.Errorf("%w: %w", mirror.ErrConsentIncomplete, err)
		}

		return nil, fmt.Errorf("google code exchange: %w", err)
	}

	return cred, nil
}

func (googleOAuth) Encode(cred provider.Credential) ([]byte, error) {
	gc, ok := cred.(google.Credential)
	if !ok {
		return nil, fmt.Errorf("google credential has type %T: %w", cred, provider.ErrCredentialMismatch)
	}

	return google.EncodeCredential(gc)
}

func (g googleOAuth) Calendars(ctx context.Context, cred provider.Credential) ([]provider.Calendar, error) {
	return g.connector.Calendars(ctx, cred)
}

func (g googleOAuth) Revoke(ctx context.Context, cred provider.Credential) error {
	return g.connector.Revoke(ctx, cred)
}
