// Copyright 2026 Simon Ostendorf
// SPDX-License-Identifier: Elastic-2.0

package auth_test

import (
	"context"
	"errors"
	"testing"

	"github.com/google/uuid"

	"github.com/ostendorf-cloud/govue/account"
	"github.com/ostendorf-cloud/govue/account/page"

	"github.com/ostendorf-cloud/calbridge/internal/auth"
	"github.com/ostendorf-cloud/calbridge/internal/storage"
	"github.com/ostendorf-cloud/calbridge/internal/storage/storagetest"
)

// signedUp is an account created through a provider sign-in, so it has
// one identity and no password.
func signedUp(t *testing.T, store *storagetest.Store, provider storage.IdentityProvider, subject string) uuid.UUID {
	t.Helper()

	identity, err := signIn(t, store, provider, signedInAs(t, subject, subject+"@example.com", true))
	if err != nil {
		t.Fatalf("sign up through %s: %v", provider, err)
	}

	return identity.UserID
}

// TestOIDCAccountsHidesAnAccountThatCannotSignIn: the registrar treats
// page.ErrNotFound as "nobody yet", so an unknown issuer and a disabled
// account both answer it, and neither becomes a registration because
// SignIn refuses those before the registrar runs.
func TestOIDCAccountsHidesAnAccountThatCannotSignIn(t *testing.T) {
	t.Parallel()

	ctx := context.Background()
	store := storagetest.NewStore()
	providers := testProviders(t)
	accounts := auth.NewOIDCAccounts(store, providers)

	userID := signedUp(t, store, storage.IdentityProviderGoogle, "adapter-subject")

	found, err := accounts.AccountOf(ctx, testIssuer(storage.IdentityProviderGoogle), "adapter-subject")
	if err != nil || found.ID != userID.String() {
		t.Fatalf("AccountOf() = %+v, %v, want the account %s", found, err, userID)
	}

	if _, err := accounts.AccountOf(ctx, "https://unknown.example.test", "adapter-subject"); !errors.Is(err, page.ErrNotFound) {
		t.Fatalf("AccountOf() for an unknown issuer error = %v, want page.ErrNotFound", err)
	}

	disableAccount(t, store, userID)

	if _, err := accounts.AccountOf(ctx, testIssuer(storage.IdentityProviderGoogle), "adapter-subject"); !errors.Is(err, page.ErrNotFound) {
		t.Fatalf("AccountOf() for a disabled account error = %v, want page.ErrNotFound", err)
	}
}

// TestOIDCAccountsRegisterMapsTheCollisions: an address in use is
// account.ErrConflict and an identity in use is page.ErrIdentityLinked,
// the two sentinels the registrar resolves a race with.
func TestOIDCAccountsRegisterMapsTheCollisions(t *testing.T) {
	t.Parallel()

	ctx := context.Background()
	store := storagetest.NewStore()
	accounts := auth.NewOIDCAccounts(store, testProviders(t))
	issuer := testIssuer(storage.IdentityProviderGoogle)

	createUser(ctx, t, store, "taken@example.com")

	if _, err := accounts.Register(ctx, account.Record{Login: "taken@example.com"}, issuer, "new-subject"); !errors.Is(err, account.ErrConflict) {
		t.Fatalf("Register() with a taken address error = %v, want account.ErrConflict", err)
	}

	created, err := accounts.Register(ctx, account.Record{Login: "free@example.com"}, issuer, "new-subject")
	if err != nil {
		t.Fatalf("Register() error = %v", err)
	}

	if created.Login != "free@example.com" {
		t.Fatalf("Register() login = %q, want the record's own", created.Login)
	}

	if _, err := accounts.Register(ctx, account.Record{Login: "other@example.com"}, issuer, "new-subject"); !errors.Is(err, page.ErrIdentityLinked) {
		t.Fatalf("Register() with a linked identity error = %v, want page.ErrIdentityLinked", err)
	}

	if got := store.CountUsers(); got != 2 {
		t.Fatalf("users = %d, want 2: a refused registration writes nothing", got)
	}
}

// TestOIDCLinksLinksOnceAndNeverTakesAnotherAccountsIdentity covers the
// three answers of Link: linked, already this account's, and another
// account's.
func TestOIDCLinksLinksOnceAndNeverTakesAnotherAccountsIdentity(t *testing.T) {
	t.Parallel()

	ctx := context.Background()
	store := storagetest.NewStore()
	providers := testProviders(t)
	links := auth.NewOIDCLinks(store, providers)
	issuer := testIssuer(identityProviderKeycloak)

	owner := createUser(ctx, t, store, "owner@example.com")
	other := createUser(ctx, t, store, "other@example.com")

	if linked, err := links.Linked(ctx, owner.ID.String()); err != nil || linked {
		t.Fatalf("Linked() = %v, %v, want false before any link", linked, err)
	}

	for range 2 {
		ok, err := links.Link(ctx, owner.ID.String(), issuer, "keycloak-subject")
		if err != nil || !ok {
			t.Fatalf("Link() = %v, %v, want true for this account's own link", ok, err)
		}
	}

	ok, err := links.Link(ctx, other.ID.String(), issuer, "keycloak-subject")
	if err != nil || ok {
		t.Fatalf("Link() for another account = %v, %v, want false", ok, err)
	}

	if got := store.CountIdentities(); got != 1 {
		t.Fatalf("identities = %d, want 1", got)
	}

	identities, err := links.Identities(ctx, owner.ID.String())
	if err != nil || len(identities) != 1 || identities[0].Issuer != issuer {
		t.Fatalf("Identities() = %+v, %v, want the one keycloak link", identities, err)
	}

	if _, err := links.Link(ctx, owner.ID.String(), "https://unknown.example.test", "x"); !errors.Is(err, auth.ErrUnknownProvider) {
		t.Fatalf("Link() for an unknown issuer error = %v, want ErrUnknownProvider", err)
	}
}

// TestOIDCLinksRefusesADisabledAccount: a disabled account cannot sign
// in, so it cannot gain a way to sign in either.
func TestOIDCLinksRefusesADisabledAccount(t *testing.T) {
	t.Parallel()

	ctx := context.Background()
	store := storagetest.NewStore()
	links := auth.NewOIDCLinks(store, testProviders(t))

	user := createUser(ctx, t, store, "disabled@example.com")
	disableAccount(t, store, user.ID)

	_, err := links.Link(ctx, user.ID.String(), testIssuer(storage.IdentityProviderGoogle), "subject")
	if !errors.Is(err, auth.ErrAccountDisabled) {
		t.Fatalf("Link() error = %v, want ErrAccountDisabled", err)
	}

	if got := store.CountIdentities(); got != 0 {
		t.Fatalf("identities = %d, want 0", got)
	}
}

// TestOIDCLinksKeepsTheLastSignInMethod: an account without a password
// cannot remove its only identity, and an identity of another account
// is not found rather than removed.
func TestOIDCLinksKeepsTheLastSignInMethod(t *testing.T) {
	t.Parallel()

	ctx := context.Background()
	store := storagetest.NewStore()
	providers := testProviders(t)
	links := auth.NewOIDCLinks(store, providers)

	userID := signedUp(t, store, storage.IdentityProviderApple, "apple-only")
	otherID := signedUp(t, store, storage.IdentityProviderApple, "someone-else")

	identities, err := links.Identities(ctx, userID.String())
	if err != nil || len(identities) != 1 {
		t.Fatalf("Identities() = %+v, %v, want one", identities, err)
	}

	first := identities[0].ID

	if err := links.Unlink(ctx, userID.String(), first); !errors.Is(err, page.ErrLastMethod) {
		t.Fatalf("Unlink() of the last method error = %v, want page.ErrLastMethod", err)
	}

	if err := links.Unlink(ctx, otherID.String(), first); !errors.Is(err, page.ErrNotFound) {
		t.Fatalf("Unlink() of another account's identity error = %v, want page.ErrNotFound", err)
	}

	if err := links.Unlink(ctx, userID.String(), "not-a-uuid"); !errors.Is(err, page.ErrNotFound) {
		t.Fatalf("Unlink() of a malformed id error = %v, want page.ErrNotFound", err)
	}

	if ok, err := links.Link(ctx, userID.String(), testIssuer(identityProviderKeycloak), "second"); err != nil || !ok {
		t.Fatalf("Link() = %v, %v", ok, err)
	}

	if err := links.Unlink(ctx, userID.String(), first); err != nil {
		t.Fatalf("Unlink() with a second method left error = %v", err)
	}

	if got := store.CountIdentities(); got != 2 {
		t.Fatalf("identities = %d, want 2: one each for the two accounts", got)
	}
}
