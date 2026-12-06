// Copyright 2026 Simon Ostendorf
// SPDX-License-Identifier: Elastic-2.0

package auth_test

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"slices"
	"testing"

	"github.com/google/uuid"

	"github.com/ostendorf-cloud/govue/oidc"

	"github.com/ostendorf-cloud/calbridge/internal/auth"
	"github.com/ostendorf-cloud/calbridge/internal/storage"
	"github.com/ostendorf-cloud/calbridge/internal/storage/storagetest"
)

// errStoreUnavailable is what a test injects to prove a failure of the
// store reaches the caller as itself rather than as a login outcome.
var errStoreUnavailable = errors.New("the store is unavailable")

// A note on t.Parallel in this package: a test that performs a real
// Argon2id derivation does not call it.
//
// auth.MaxConcurrentPasswordHashes is process-wide, and a derivation is
// CPU bound rather than waiting on anything, so running such tests in
// parallel does not make them finish sooner. It only queues them behind
// each other on the same two slots, and with the race detector making
// each derivation several times slower, a long enough queue starts
// shedding with ErrHashingBusy and the suite fails for a reason that has
// nothing to do with what it is testing.
//
// The tests that exercise the cap itself replace the derivation with a
// stand-in (see auth.SetDeriveKey) and must not be parallel for a
// second reason: they write package state.

// identityProviderKeycloak is a provider name calbridge has no constant
// for, standing in for any provider a deployment names itself.
const identityProviderKeycloak storage.IdentityProvider = "keycloak"

// testIssuer is the issuer the test configuration gives provider.
func testIssuer(provider storage.IdentityProvider) string {
	return "https://" + string(provider) + ".example.test"
}

// providerConfig is one sign-in provider the way internal/config hands
// it over, scopes included.
func providerConfig(name storage.IdentityProvider) oidc.ProviderConfig {
	scopes := slices.Clone(oidc.DefaultScopes)
	if name == storage.IdentityProviderApple {
		scopes = []string{"openid"}
	}

	return oidc.ProviderConfig{
		Name: string(name),
		Config: oidc.Config{
			Issuer:       testIssuer(name),
			ClientID:     "a-client-id",
			ClientSecret: "a-client-secret",
			RedirectURL:  "https://calbridge.example.test/login/" + string(name) + "/callback",
			Scopes:       scopes,
			Now:          fixedNow,
		},
	}
}

// testProviders is the three well known providers and one a deployment
// named itself. oidc.New makes no network call, so building them is cheap.
func testProviders(t *testing.T) *auth.Providers {
	t.Helper()

	providers, err := auth.NewProviders([]oidc.ProviderConfig{
		providerConfig(storage.IdentityProviderGoogle),
		providerConfig(storage.IdentityProviderMicrosoft),
		providerConfig(storage.IdentityProviderApple),
		providerConfig(identityProviderKeycloak),
	})
	if err != nil {
		t.Fatalf("auth.NewProviders() error = %v", err)
	}

	return providers
}

// callbackRequest is the request a sign-in callback carries.
func callbackRequest(t *testing.T) *http.Request {
	t.Helper()

	return httptest.NewRequestWithContext(t.Context(), http.MethodGet, "/login/callback", nil)
}

// signIn runs auth.SignIn for an identity verified by provider, the way
// the callback does: the identity names its provider by issuer.
func signIn(
	t *testing.T,
	store auth.Store,
	provider storage.IdentityProvider,
	verified oidc.Identity,
	opts ...auth.Option,
) (auth.Identity, error) {
	t.Helper()

	verified.Issuer = testIssuer(provider)

	return auth.SignIn(callbackRequest(t), store, testProviders(t), verified, opts...)
}

// signedInAs builds the oidc.Identity govue hands over once it has
// verified an ID token. The issuer is set by signIn.
func signedInAs(t *testing.T, subject, email string, emailVerified bool) oidc.Identity {
	t.Helper()

	return oidc.Identity{
		Subject:       subject,
		Email:         email,
		EmailVerified: emailVerified,
		IDToken:       "an-id-token",
	}
}

// signedInWithoutAnEmailClaim is what a provider that was never asked
// for the email scope hands over: a subject and nothing else. Apple is
// the one calbridge configures that way.
func signedInWithoutAnEmailClaim(t *testing.T, subject string) oidc.Identity {
	t.Helper()

	return oidc.Identity{Subject: subject, IDToken: "an-id-token"}
}

// createUser puts an ordinary account in the store, for a test that
// needs somebody to already be there.
func createUser(ctx context.Context, t *testing.T, store *storagetest.Store, email string) storage.User {
	t.Helper()

	user, err := store.Users().Create(ctx, storage.User{
		Email:  email,
		Status: storage.UserStatusActive,
	})
	if err != nil {
		t.Fatalf("create the user %s: %v", email, err)
	}

	return user
}

// disableAccount marks an account disabled, a state no ordinary call
// produces and that both login paths have to refuse.
func disableAccount(t *testing.T, store *storagetest.Store, id uuid.UUID) {
	t.Helper()

	user, ok := store.User(id)
	if !ok {
		t.Fatalf("no account %s to disable", id)
	}

	user.Status = storage.UserStatusDisabled
	store.SetUser(user)
}

// racingStore answers the first hidden identity lookups with "not
// found", then the truth. It reproduces a sign-in that loses the race for
// an identity: its own lookups found nothing, its write collides, and the
// lookup after the collision finds the winner.
type racingStore struct {
	*storagetest.Store

	hidden int
}

func (s *racingStore) Identities() storage.IdentityRepository {
	return &racingIdentities{IdentityRepository: s.Store.Identities(), store: s}
}

type racingIdentities struct {
	storage.IdentityRepository

	store *racingStore
}

func (r *racingIdentities) FindByProviderSubject(
	ctx context.Context,
	provider storage.IdentityProvider,
	subject string,
) (storage.Identity, error) {
	if r.store.hidden > 0 {
		r.store.hidden--

		return storage.Identity{}, storage.ErrNotFound
	}

	return r.IdentityRepository.FindByProviderSubject(ctx, provider, subject)
}
