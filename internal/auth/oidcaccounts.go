// Copyright 2026 Simon Ostendorf
// SPDX-License-Identifier: Elastic-2.0

package auth

import (
	"context"
	"errors"
	"fmt"

	"github.com/ostendorf-cloud/govue/account"
	"github.com/ostendorf-cloud/govue/account/page"

	"github.com/ostendorf-cloud/calbridge/internal/storage"
)

// oidcAccounts is govue's page.OIDCAccounts over calbridge's users and
// identities. An identity is stored by provider name, so the issuer
// govue hands over is mapped to the configured name first. No error here
// carries an issuer, a subject or an address.
type oidcAccounts struct {
	store     Store
	providers *Providers
}

var _ page.OIDCAccounts = (*oidcAccounts)(nil)

// AccountOf implements page.OIDCAccounts. An identity of an unconfigured
// issuer, an unknown identity and an identity of a disabled account all
// answer page.ErrNotFound, so a disabled account never signs in.
func (a *oidcAccounts) AccountOf(ctx context.Context, issuer, subject string) (account.Identity, error) {
	name, ok := a.providers.nameOf(issuer)
	if !ok {
		return account.Identity{}, page.ErrNotFound
	}

	identity, err := a.store.Identities().FindByProviderSubject(ctx, name, subject)

	switch {
	case errors.Is(err, storage.ErrNotFound):
		return account.Identity{}, page.ErrNotFound
	case err != nil:
		return account.Identity{}, fmt.Errorf("auth: look up the %s identity: %w", name, err)
	}

	user, err := loadUser(ctx, a.store, identity.UserID)

	switch {
	case errors.Is(err, storage.ErrNotFound):
		return account.Identity{}, page.ErrNotFound
	case err != nil:
		return account.Identity{}, fmt.Errorf("auth: load the account behind the %s identity: %w", name, err)
	case user.Status != storage.UserStatusActive:
		return account.Identity{}, page.ErrNotFound
	}

	return account.Identity{ID: user.ID.String(), Login: user.Email}, nil
}

// Register implements page.OIDCAccounts. The users row and its identity
// are written in one transaction. The record's password hash and TOTP
// secret are dropped: an account created here has neither.
func (a *oidcAccounts) Register(
	ctx context.Context,
	rec account.Record,
	issuer, subject string,
) (account.Record, error) {
	name, ok := a.providers.nameOf(issuer)
	if !ok {
		return account.Record{}, ErrUnknownProvider
	}

	user, _, err := a.store.Users().RegisterWithIdentity(ctx, storage.User{
		Email:  rec.Login,
		Status: storage.UserStatusActive,
	}, name, subject)

	switch {
	case errors.Is(err, storage.ErrConflict):
		return account.Record{}, account.ErrConflict
	case errors.Is(err, storage.ErrIdentityLinked):
		return account.Record{}, page.ErrIdentityLinked
	case err != nil:
		return account.Record{}, fmt.Errorf("auth: register the %s identity: %w", name, err)
	}

	return account.Record{ID: user.ID.String(), Login: user.Email}, nil
}
