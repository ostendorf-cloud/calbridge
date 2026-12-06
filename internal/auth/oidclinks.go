// Copyright 2026 Simon Ostendorf
// SPDX-License-Identifier: Elastic-2.0

package auth

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"slices"

	"github.com/google/uuid"

	"github.com/ostendorf-cloud/govue/account/page"

	"github.com/ostendorf-cloud/calbridge/internal/storage"
)

// errNoAccount refuses an account id that does not parse. It carries no
// part of the id.
var errNoAccount = errors.New("auth: the account id does not parse")

// OIDCLinks is govue's page.OIDCLinks and page.OIDCIdentities over
// calbridge's identities: what the account page needs to link a provider
// to the signed in account, list the linked ones and unlink one. The
// handle of a link is the identities row id, never the subject.
//
// Every method runs inside the account's own scope, except the one
// unscoped lookup that tells a link held by another account from one
// held by this one. No error here carries an issuer, a subject or an
// address.
type OIDCLinks struct {
	store     Store
	providers *Providers
}

var (
	_ page.OIDCLinks      = (*OIDCLinks)(nil)
	_ page.OIDCIdentities = (*OIDCLinks)(nil)
)

// NewOIDCLinks builds the adapter for the configured providers.
func NewOIDCLinks(store Store, providers *Providers) *OIDCLinks {
	return &OIDCLinks{store: store, providers: providers}
}

// Linked implements page.OIDCLinks.
func (l *OIDCLinks) Linked(ctx context.Context, id string) (bool, error) {
	list, err := l.list(ctx, id)
	if err != nil {
		return false, err
	}

	return len(list) > 0, nil
}

// Link implements page.OIDCLinks. A disabled account cannot link, and
// the refusal is ErrAccountDisabled. An identity another account holds
// reports false, and one this account holds already reports true.
func (l *OIDCLinks) Link(ctx context.Context, id, issuer, subject string) (bool, error) {
	userID, err := uuid.Parse(id)
	if err != nil {
		return false, errNoAccount
	}

	name, ok := l.providers.nameOf(issuer)
	if !ok {
		return false, ErrUnknownProvider
	}

	err = l.store.WithUser(ctx, userID, func(ctx context.Context) error {
		user, err := l.store.Users().FindByID(ctx, userID)
		if err != nil {
			return err
		}

		if user.Status != storage.UserStatusActive {
			return ErrAccountDisabled
		}

		_, err = l.store.Identities().Create(ctx, storage.Identity{
			UserID:   userID,
			Provider: name,
			Subject:  subject,
		})

		return err
	})

	switch {
	case err == nil:
		return true, nil
	case errors.Is(err, ErrAccountDisabled):
		return false, ErrAccountDisabled
	case !errors.Is(err, storage.ErrConflict):
		return false, fmt.Errorf("auth: link the %s identity: %w", name, err)
	}

	holder, err := l.store.Identities().FindByProviderSubject(ctx, name, subject)
	if err != nil {
		return false, fmt.Errorf("auth: look up the holder of the %s identity: %w", name, err)
	}

	return holder.UserID == userID, nil
}

// Identities implements page.OIDCIdentities. The order is the order of
// linking, then the handle. An identity of a provider this deployment no
// longer configures carries no issuer, which the page shows as a linked
// identity of no named provider.
func (l *OIDCLinks) Identities(ctx context.Context, accountID string) ([]page.OIDCIdentity, error) {
	list, err := l.list(ctx, accountID)
	if err != nil {
		return nil, err
	}

	slices.SortFunc(list, func(a, b storage.Identity) int {
		if c := a.CreatedAt.Compare(b.CreatedAt); c != 0 {
			return c
		}

		return cmp.Compare(a.ID.String(), b.ID.String())
	})

	out := make([]page.OIDCIdentity, len(list))
	for i, identity := range list {
		out[i] = page.OIDCIdentity{ID: identity.ID.String(), Issuer: l.providers.issuerFor(identity.Provider)}
	}

	return out, nil
}

// Unlink implements page.OIDCIdentities. The check for the last sign-in
// method and the removal are one transaction; see
// storage.IdentityRepository.UnlinkUnlessLast.
func (l *OIDCLinks) Unlink(ctx context.Context, accountID, id string) error {
	userID, err := uuid.Parse(accountID)
	if err != nil {
		return errNoAccount
	}

	identityID, err := uuid.Parse(id)
	if err != nil {
		return page.ErrNotFound
	}

	err = l.store.WithUser(ctx, userID, func(ctx context.Context) error {
		return l.store.Identities().UnlinkUnlessLast(ctx, identityID)
	})

	switch {
	case err == nil:
		return nil
	case errors.Is(err, storage.ErrNotFound):
		return page.ErrNotFound
	case errors.Is(err, storage.ErrLastSignInMethod):
		return page.ErrLastMethod
	default:
		return fmt.Errorf("auth: unlink an identity: %w", err)
	}
}

// list reads the identities of one account inside its scope.
func (l *OIDCLinks) list(ctx context.Context, accountID string) ([]storage.Identity, error) {
	userID, err := uuid.Parse(accountID)
	if err != nil {
		return nil, errNoAccount
	}

	var list []storage.Identity

	if err := l.store.WithUser(ctx, userID, func(ctx context.Context) error {
		found, err := l.store.Identities().List(ctx)
		list = found

		return err
	}); err != nil {
		return nil, fmt.Errorf("auth: list the identities of an account: %w", err)
	}

	return list, nil
}
