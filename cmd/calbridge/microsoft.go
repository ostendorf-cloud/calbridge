// Copyright 2026 Simon Ostendorf
// SPDX-License-Identifier: Elastic-2.0

package main

import (
	"context"
	"errors"
	"fmt"
	"sync"

	"github.com/google/uuid"

	"github.com/ostendorf-cloud/calbridge/internal/config"
	"github.com/ostendorf-cloud/calbridge/internal/mirror"
	"github.com/ostendorf-cloud/calbridge/internal/provider"
	"github.com/ostendorf-cloud/calbridge/internal/provider/microsoft"
	"github.com/ostendorf-cloud/calbridge/internal/storage"
)

// microsoftConnectorLabel names a connection when Microsoft reports no
// primary calendar name.
const microsoftConnectorLabel = "Microsoft 365"

// newMicrosoftConnector builds the one Microsoft connector the registry,
// the consent routes and the push watcher all share. A watcher keeps its
// subscriptions per connector, so a second instance would not see the
// first one's. It is nil when no client is configured, which is the
// ordinary shape of a deployment without Microsoft 365.
//
// rotation receives every refresh token the identity platform rotates. A
// refresh token is the whole credential, and the platform replaces it on
// use, so a connector built without a hook would lose the grant at the
// first refresh.
func newMicrosoftConnector(cfg config.Config, rotation microsoft.RotationHook) *microsoft.Connector {
	if !cfg.MicrosoftCalendar.Configured() {
		return nil
	}

	return microsoft.New(
		microsoft.WithOAuth(microsoft.OAuthConfig{
			ClientID:     cfg.MicrosoftCalendar.ClientID,
			ClientSecret: cfg.MicrosoftCalendar.ClientSecret,
			RedirectURL:  cfg.MicrosoftCalendar.RedirectURL,
			Tenant:       cfg.MicrosoftCalendar.Tenant,
		}),
		microsoft.WithRotation(rotation),
	)
}

// microsoftOAuth adapts the Microsoft connector to mirror.OAuth, so
// internal/mirror holds no provider package.
type microsoftOAuth struct {
	connector *microsoft.Connector
}

var _ mirror.OAuth = microsoftOAuth{}

func (microsoftOAuth) Provider() provider.ID { return microsoft.ID }

func (microsoftOAuth) Label() string { return microsoftConnectorLabel }

func (microsoftOAuth) NewVerifier() (string, error) { return microsoft.NewVerifier() }

func (m microsoftOAuth) AuthURL(state, verifier string) (string, error) {
	url, err := m.connector.AuthURL(state, verifier)
	if err != nil {
		return "", fmt.Errorf("microsoft consent address: %w", err)
	}

	return url, nil
}

// Exchange names the credential after a placeholder, because the
// connection row does not exist yet and Postgres assigns its id when it is
// created. The stored form carries the refresh token alone, so the
// placeholder is never persisted. The first refresh after the connection
// exists runs under its real id and hands the rotated token to the
// rotation hook.
func (m microsoftOAuth) Exchange(ctx context.Context, code, verifier string) (provider.Credential, error) {
	cred, err := m.connector.Exchange(ctx, uuid.NewString(), code, verifier)
	if err != nil {
		if errors.Is(err, microsoft.ErrScopeNotGranted) || errors.Is(err, microsoft.ErrNoRefreshToken) {
			return nil, fmt.Errorf("%w: %w", mirror.ErrConsentIncomplete, err)
		}

		return nil, fmt.Errorf("microsoft code exchange: %w", err)
	}

	return cred, nil
}

func (microsoftOAuth) Encode(cred provider.Credential) ([]byte, error) {
	mc, ok := cred.(microsoft.Credential)
	if !ok {
		return nil, fmt.Errorf("microsoft credential has type %T: %w", cred, provider.ErrCredentialMismatch)
	}

	return microsoft.EncodeCredential(mc)
}

func (m microsoftOAuth) Calendars(ctx context.Context, cred provider.Credential) ([]provider.Calendar, error) {
	return m.connector.Calendars(ctx, cred)
}

// Revoke drops what this process holds. The identity platform has no call
// that ends one refresh token's grant, so the connector answers
// microsoft.ErrGrantRemains and the mirror service counts that as done.
func (m microsoftOAuth) Revoke(ctx context.Context, cred provider.Credential) error {
	err := m.connector.Revoke(ctx, cred)
	if errors.Is(err, microsoft.ErrGrantRemains) {
		return fmt.Errorf("%w: %w", mirror.ErrGrantRemains, err)
	}

	return err
}

// credentialStore is the part of the Postgres store the rotation writes
// through.
type credentialStore interface {
	WithUser(ctx context.Context, userID uuid.UUID, fn func(ctx context.Context) error) error
	Connections() storage.ConnectionRepository
}

// ownerLookup maps a connection id to its owner. *mirror.Binder implements
// it for every connection it has resolved a credential for.
type ownerLookup interface {
	OwnerOf(connection string) (uuid.UUID, bool)
}

// errRotationUnbound reports a rotation that arrived before the binder was
// attached, or for a connection no request resolved.
var errRotationUnbound = errors.New("calbridge: no owner is known for the rotated credential")

// credentialRotator writes a rotated refresh token back to its connection
// row. The connector is built before the binder, and the binder needs the
// connector's registry, so the owner lookup is attached afterwards.
//
// The token goes through storage.ConnectionRepository.UpdateCredentials,
// which encrypts it the way every stored credential is encrypted. The
// write needs the owner's scope, and the binder is what knows the owner.
type credentialRotator struct {
	store credentialStore

	mu     sync.RWMutex
	owners ownerLookup
}

// bind attaches the owner lookup. It is called once, before the service
// runs.
func (r *credentialRotator) bind(owners ownerLookup) {
	r.mu.Lock()
	defer r.mu.Unlock()

	r.owners = owners
}

// rotate is the microsoft.RotationHook. A failure fails the refresh that
// produced the token, and the connector then keeps using the old one,
// which the platform still honours for a while. No error carries the token.
func (r *credentialRotator) rotate(ctx context.Context, rotated microsoft.Credential) error {
	r.mu.RLock()
	owners := r.owners
	r.mu.RUnlock()

	if owners == nil {
		return errRotationUnbound
	}

	owner, ok := owners.OwnerOf(rotated.Connection())
	if !ok {
		return errRotationUnbound
	}

	id, err := uuid.Parse(rotated.Connection())
	if err != nil {
		return errRotationUnbound
	}

	raw, err := microsoft.EncodeCredential(rotated)
	if err != nil {
		return err
	}

	if err := r.store.WithUser(ctx, owner, func(ctx context.Context) error {
		_, err := r.store.Connections().UpdateCredentials(ctx, id, raw)

		return err
	}); err != nil {
		return fmt.Errorf("calbridge: store the rotated microsoft credential: %w", err)
	}

	return nil
}
