// Copyright 2026 Simon Ostendorf
// SPDX-License-Identifier: Elastic-2.0

package auth_test

import (
	"context"
	"errors"
	"slices"
	"strings"
	"testing"

	"github.com/ostendorf-cloud/govue/account/page"
	"github.com/ostendorf-cloud/govue/oidc"

	"github.com/ostendorf-cloud/calbridge/internal/auth"
	"github.com/ostendorf-cloud/calbridge/internal/storage"
	"github.com/ostendorf-cloud/calbridge/internal/storage/storagetest"
)

// calendarSubject is the provider account used in both roles in the
// linking rule's test below: once as the account somebody connected as a
// calendar, once as the subject of a sign-in. They are deliberately the
// same string, because the rule is about exactly that collision.
const calendarSubject = "google-account-108423"

// TestASignInIsNeverMatchedAgainstAnotherUsersCalendarConnection is the
// test behind this package's security boundary, and it asserts two
// things that have to hold together.
//
// A user already exists who connected a Google calendar for the provider
// account calendarSubject. Somebody then signs in with Google and the
// identity provider vouches for that same account. The sign-in must not
// land in the existing user's account: it gets one of its own.
//
// The second assertion is what keeps the first from passing by accident.
// The fake store counts every read of its connection repository, and the
// count has to still be zero afterwards: the sign-in path must not have
// consulted the connection at all, not even to decide against it.
//
// Without this rule, controlling a mailbox whose calendar somebody
// connected would be a way into that person's calbridge account.
func TestASignInIsNeverMatchedAgainstAnotherUsersCalendarConnection(t *testing.T) {
	t.Parallel()

	ctx := context.Background()
	store := storagetest.NewStore()

	// The person who connected a Google calendar, and the connection
	// itself, naming the very provider account the sign-in below is for.
	owner := createUser(ctx, t, store, "owner@example.com")

	if err := store.WithUser(ctx, owner.ID, func(ctx context.Context) error {
		_, err := store.Connections().Create(ctx, storage.Connection{
			UserID:      owner.ID,
			Provider:    storage.ConnectionProviderGoogle,
			DisplayName: calendarSubject,
			Credentials: []byte("refresh-token-for-the-connected-calendar"),
		})

		return err
	}); err != nil {
		t.Fatalf("seed the calendar connection: %v", err)
	}

	before := store.ConnectionReads

	identity, err := signIn(t, store, storage.IdentityProviderGoogle,
		signedInAs(t, calendarSubject, "stranger@example.com", true))
	if err != nil {
		t.Fatalf("SignIn() error = %v, want the sign-in to succeed as its own account", err)
	}

	if identity.UserID == owner.ID {
		t.Fatal("the sign-in resolved to the account that had connected this provider account as a calendar; " +
			"a provider identity must never be matched against a calendar connection")
	}

	if got := store.ConnectionReads - before; got != 0 {
		t.Fatalf("the sign-in read the connection repository %d time(s), want 0: "+
			"resolving a sign-in must not consult a calendar connection at all", got)
	}

	if identity.Email != "stranger@example.com" {
		t.Fatalf("Email = %q, want the new account to carry the sign-in's own address", identity.Email)
	}
}

// TestSignInCreatesTheAccountOnFirstUseAndReusesItAfterwards covers the
// ordinary path of both ways an account is created: a subject nobody has
// seen gets an account, and the same subject coming back gets that same
// account rather than a second one.
func TestSignInCreatesTheAccountOnFirstUseAndReusesItAfterwards(t *testing.T) {
	t.Parallel()

	for _, provider := range []storage.IdentityProvider{
		storage.IdentityProviderGoogle,
		storage.IdentityProviderMicrosoft,
	} {
		t.Run(string(provider), func(t *testing.T) {
			t.Parallel()

			store := storagetest.NewStore()
			verified := signedInAs(t, "subject-1", "person@example.com", true)

			first, err := signIn(t, store, provider, verified)
			if err != nil {
				t.Fatalf("first SignIn() error = %v", err)
			}

			second, err := signIn(t, store, provider, verified)
			if err != nil {
				t.Fatalf("second SignIn() error = %v", err)
			}

			if first.UserID != second.UserID {
				t.Fatalf("second sign-in resolved to %s, want the first sign-in's own account %s",
					second.UserID, first.UserID)
			}

			if got := store.CountUsers(); got != 1 {
				t.Fatalf("users = %d, want 1: the same subject must not create a second account", got)
			}

			// The account carries no password and no TOTP secret: a provider
			// sign-in sets neither, so nothing can log into it by password.
			user, ok := store.User(first.UserID)
			if !ok {
				t.Fatalf("no account %s in the store", first.UserID)
			}

			if user.PasswordHash != nil || user.TOTPSecret != nil {
				t.Fatal("an account created by provider sign-in carries a password hash or a totp secret, want neither")
			}
		})
	}
}

// TestSignInWithTheSameSubjectAtTwoProvidersCreatesTwoAccounts holds the
// pairing down: an identity is a (provider, subject) pair, so the same
// opaque string at two providers is two different people as far as this
// package is concerned.
func TestSignInWithTheSameSubjectAtTwoProvidersCreatesTwoAccounts(t *testing.T) {
	t.Parallel()

	store := storagetest.NewStore()

	google, err := signIn(t, store, storage.IdentityProviderGoogle,
		signedInAs(t, "shared-subject", "one@example.com", true))
	if err != nil {
		t.Fatalf("google SignIn() error = %v", err)
	}

	microsoft, err := signIn(t, store, storage.IdentityProviderMicrosoft,
		signedInAs(t, "shared-subject", "two@example.com", true))
	if err != nil {
		t.Fatalf("microsoft SignIn() error = %v", err)
	}

	if google.UserID == microsoft.UserID {
		t.Fatal("the same subject at two providers resolved to one account, want two")
	}
}

// TestSignInAcceptsAProviderTheDeploymentNamedItself: the provider name
// is the deployment's choice, and a provider without a constant here
// takes the verified email path like Google.
func TestSignInAcceptsAProviderTheDeploymentNamedItself(t *testing.T) {
	t.Parallel()

	store := storagetest.NewStore()

	identity, err := signIn(t, store, identityProviderKeycloak,
		signedInAs(t, "keycloak-subject", "person@example.com", true))
	if err != nil {
		t.Fatalf("SignIn() error = %v", err)
	}

	if identity.Email != "person@example.com" {
		t.Fatalf("Email = %q, want the verified claim", identity.Email)
	}

	found, err := store.Identities().FindByProviderSubject(context.Background(), identityProviderKeycloak, "keycloak-subject")
	if err != nil {
		t.Fatalf("the identity is not stored under the provider's name: %v", err)
	}

	if found.UserID != identity.UserID {
		t.Fatal("the identity points at another account")
	}
}

// TestSignInRefusesAnIssuerNoProviderCarries: a verified identity names
// its provider by issuer, and one this deployment did not configure has
// no provider to be stored under.
func TestSignInRefusesAnIssuerNoProviderCarries(t *testing.T) {
	t.Parallel()

	store := storagetest.NewStore()
	verified := signedInAs(t, "subject", "person@example.com", true)
	verified.Issuer = "https://unknown.example.test"

	_, err := auth.SignIn(callbackRequest(t), store, testProviders(t), verified)
	if !errors.Is(err, auth.ErrUnknownProvider) {
		t.Fatalf("SignIn() error = %v, want ErrUnknownProvider", err)
	}

	if got := store.CountUsers(); got != 0 {
		t.Fatalf("users = %d, want 0", got)
	}
}

// TestSignInRefusesAnEmailThatBelongsToAnotherAccount: an email claim is
// not proof of owning a calbridge account, so a first-time sign-in never
// adopts an existing one on the strength of it.
func TestSignInRefusesAnEmailThatBelongsToAnotherAccount(t *testing.T) {
	t.Parallel()

	ctx := context.Background()
	store := storagetest.NewStore()

	existing := createUser(ctx, t, store, "taken@example.com")

	_, err := signIn(t, store, storage.IdentityProviderGoogle,
		signedInAs(t, "a-subject-nobody-has-seen", "Taken@example.com", true))

	if !errors.Is(err, auth.ErrEmailBelongsToAnotherAccount) {
		t.Fatalf("SignIn() error = %v, want ErrEmailBelongsToAnotherAccount", err)
	}

	if got := store.CountIdentities(); got != 0 {
		t.Fatalf("identities = %d, want 0: a refused sign-in must bind nothing to the existing account", got)
	}

	if _, ok := store.User(existing.ID); !ok {
		t.Fatal("the existing account is gone after a refused sign-in")
	}
}

// TestSignInRefusesAnEmailThePlaceholderPathDoesNotVouchFor: govue's
// registrar creates an account only for a verified address, so a
// provider outside the placeholder list that sends none gets no account.
// A claim in calbridge's own placeholder namespace is refused even when
// marked verified, so it cannot take the slot a Microsoft or Apple
// account is going to land in.
func TestSignInRefusesAnEmailThePlaceholderPathDoesNotVouchFor(t *testing.T) {
	t.Parallel()

	squatted := "microsoft-0011223344556677@" + strings.ToUpper(auth.PlaceholderEmailDomain)

	tests := map[string]struct {
		verified oidc.Identity
		want     error
	}{
		"an unverified address": {signedInAs(t, "subject", "person@example.com", false), page.ErrEmailUnverified},
		"no address":            {signedInWithoutAnEmailClaim(t, "subject"), page.ErrEmailMissing},
		"a placeholder address": {signedInAs(t, "subject", squatted, true), nil},
	}

	for name, test := range tests {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			store := storagetest.NewStore()

			_, err := signIn(t, store, storage.IdentityProviderGoogle, test.verified)
			if err == nil {
				t.Fatal("SignIn() error = nil, want a refusal")
			}

			if test.want != nil && !errors.Is(err, test.want) {
				t.Fatalf("SignIn() error = %v, want %v", err, test.want)
			}

			if got := store.CountUsers(); got != 0 {
				t.Fatalf("users = %d, want 0 after a refused sign-in", got)
			}
		})
	}
}

// TestSignInRefusesADisabledAccount: the account behind a known identity
// still has to be active, so disabling one actually stops its provider
// sign-in too, on both ways an account is created.
func TestSignInRefusesADisabledAccount(t *testing.T) {
	t.Parallel()

	for _, provider := range []storage.IdentityProvider{
		storage.IdentityProviderGoogle,
		storage.IdentityProviderApple,
	} {
		t.Run(string(provider), func(t *testing.T) {
			t.Parallel()

			store := storagetest.NewStore()
			verified := signedInAs(t, "subject-to-disable", "disabled@example.com", true)

			identity, err := signIn(t, store, provider, verified)
			if err != nil {
				t.Fatalf("SignIn() error = %v", err)
			}

			disableAccount(t, store, identity.UserID)

			_, err = signIn(t, store, provider, verified)
			if !errors.Is(err, auth.ErrAccountDisabled) {
				t.Fatalf("SignIn() error = %v, want ErrAccountDisabled", err)
			}
		})
	}
}

// TestAppleSignInGetsAReservedPlaceholderAddress: Apple is asked for the
// openid scope alone, so its ID token carries no email claim and the
// account needs an address users.email's own constraint accepts. It has
// to be under RFC 2606's reserved .invalid top level domain, so nothing
// can ever be delivered to it, and it has to be stable, so the same
// Apple account does not get a second address on its next sign-in.
func TestAppleSignInGetsAReservedPlaceholderAddress(t *testing.T) {
	t.Parallel()

	store := storagetest.NewStore()

	identity, err := signIn(t, store, storage.IdentityProviderApple,
		signedInWithoutAnEmailClaim(t, "apple-subject-000123"))
	if err != nil {
		t.Fatalf("SignIn() error = %v", err)
	}

	if !strings.HasSuffix(identity.Email, ".invalid") {
		t.Fatalf("Email = %q, want an address under the reserved .invalid top level domain", identity.Email)
	}

	if strings.Contains(identity.Email, "apple-subject-000123") {
		t.Fatalf("Email = %q, want the provider's subject not to appear in it", identity.Email)
	}

	again, err := signIn(t, store, storage.IdentityProviderApple,
		signedInWithoutAnEmailClaim(t, "apple-subject-000123"))
	if err != nil {
		t.Fatalf("second SignIn() error = %v", err)
	}

	if again.UserID != identity.UserID {
		t.Fatal("the second Apple sign-in created a second account, want the first one back")
	}
}

// TestAMicrosoftSignInAlwaysLandsOnAPlaceholderAddress: a tenant
// administrator controls what Entra ID's email claim says, so the claim
// is never the account's address, not even when a token marks it
// verified.
func TestAMicrosoftSignInAlwaysLandsOnAPlaceholderAddress(t *testing.T) {
	t.Parallel()

	for name, verified := range map[string]bool{"verified": true, "unverified": false} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			identity, err := signIn(t, storagetest.NewStore(), storage.IdentityProviderMicrosoft,
				signedInAs(t, "entra-subject", "person@contoso.com", verified))
			if err != nil {
				t.Fatalf("SignIn() error = %v", err)
			}

			if !strings.HasSuffix(identity.Email, "@"+auth.PlaceholderEmailDomain) {
				t.Fatalf("Email = %q, want a placeholder: a tenant administrator controls what the email "+
					"claim says", identity.Email)
			}
		})
	}
}

// TestASignInThatLosesTheRaceSignsInAsTheWinner: two first sign-ins of
// one subject both find nothing, and only one write can win. The loser
// signs in to the winner's account rather than failing or creating a
// second one, on both ways an account is created.
func TestASignInThatLosesTheRaceSignsInAsTheWinner(t *testing.T) {
	t.Parallel()

	tests := map[storage.IdentityProvider]struct {
		// hidden is how many lookups the losing sign-in makes before its
		// write: SignIn's own, plus the registrar's on the verified path.
		hidden int
	}{
		storage.IdentityProviderGoogle: {hidden: 2},
		storage.IdentityProviderApple:  {hidden: 1},
	}

	for provider, test := range tests {
		t.Run(string(provider), func(t *testing.T) {
			t.Parallel()

			inner := storagetest.NewStore()

			winner, err := signIn(t, inner, provider, signedInAs(t, "contested", "winner@example.com", true))
			if err != nil {
				t.Fatalf("winning SignIn() error = %v", err)
			}

			store := &racingStore{Store: inner, hidden: test.hidden}

			loser, err := signIn(t, store, provider, signedInAs(t, "contested", "loser@example.com", true))
			if err != nil {
				t.Fatalf("losing SignIn() error = %v, want the winner's account", err)
			}

			if loser.UserID != winner.UserID {
				t.Fatal("the losing sign-in resolved to another account, want the winner's")
			}

			if got := inner.CountUsers(); got != 1 {
				t.Fatalf("users = %d, want 1", got)
			}
		})
	}
}

// TestAFailedSignUpLeavesNoAccountBehind: the account and its identity
// are written together or not at all, so a sign-up that collides on the
// identity leaves no account holding an address nobody can reuse.
func TestAFailedSignUpLeavesNoAccountBehind(t *testing.T) {
	t.Parallel()

	ctx := context.Background()
	store := storagetest.NewStore()

	const subject = "google-contested-subject"

	if _, err := signIn(t, store, storage.IdentityProviderGoogle,
		signedInAs(t, subject, "owner@example.com", true)); err != nil {
		t.Fatalf("first SignIn() error = %v", err)
	}

	// Every lookup misses, so the write is the only thing that sees the
	// identity is taken.
	store.HideIdentities(true)

	_, err := signIn(t, store, storage.IdentityProviderGoogle, signedInAs(t, subject, "loser@example.com", true))
	if err == nil {
		t.Fatal("second SignIn() error = nil, want a refusal")
	}

	store.HideIdentities(false)

	if got := store.CountUsers(); got != 1 {
		t.Fatalf("users = %d, want 1: the refused sign-up must have written nothing", got)
	}

	local := auth.NewLocal(store, nil)
	if _, _, err := local.SignUp(ctx, "loser@example.com", "a-long-enough-test-passphrase"); err != nil {
		t.Fatalf("SignUp() with the refused sign-in's address error = %v, want it to be free", err)
	}
}

// TestSignInRefusesAVerifiedIdentityWithNoSubject guards the one input
// this package cannot do anything sensible with.
func TestSignInRefusesAVerifiedIdentityWithNoSubject(t *testing.T) {
	t.Parallel()

	store := storagetest.NewStore()

	_, err := signIn(t, store, storage.IdentityProviderGoogle, signedInAs(t, " ", "no-subject@example.com", true))
	if err == nil {
		t.Fatal("SignIn() error = nil, want a refusal for an identity carrying no subject")
	}

	if got := store.CountUsers(); got != 0 {
		t.Fatalf("users = %d, want 0", got)
	}
}

// TestSignInHidesTheCauseOfAStoreFailure: a failed lookup reaches the
// caller as an error that names neither the subject nor the address.
func TestSignInHidesTheCauseOfAStoreFailure(t *testing.T) {
	t.Parallel()

	store := storagetest.NewStore()
	store.FailUserCreate = errStoreUnavailable

	_, err := signIn(t, store, storage.IdentityProviderApple, signedInWithoutAnEmailClaim(t, "secret-subject"))
	if !errors.Is(err, errStoreUnavailable) {
		t.Fatalf("SignIn() error = %v, want the store's own failure", err)
	}

	if strings.Contains(err.Error(), "secret-subject") {
		t.Fatalf("SignIn() error = %q, want no subject in it", err)
	}
}

// TestNewProvidersAsksForIdentityScopesOnly is the scope half of the
// consent split: sign-in asks for identity and never for a calendar.
func TestNewProvidersAsksForIdentityScopesOnly(t *testing.T) {
	t.Parallel()

	providers := testProviders(t)

	for _, name := range providers.Names() {
		id := storage.IdentityProvider(name)

		scopes := auth.ScopesFor(providers, id)

		if !slices.Contains(scopes, "openid") {
			t.Fatalf("%s scopes = %v, want openid among them", id, scopes)
		}

		for _, scope := range scopes {
			if strings.Contains(strings.ToLower(scope), "calendar") {
				t.Fatalf("%s scopes = %v, want no calendar scope", id, scopes)
			}
		}

		if id == storage.IdentityProviderApple && !slices.Equal(scopes, []string{"openid"}) {
			t.Fatalf("apple scopes = %v, want openid alone: anything more makes Apple answer the "+
				"callback with a POST, which govue's oidc callback refuses", scopes)
		}
	}
}

// TestNewProvidersRefusesAConfigurationBeyondIdentity: the scopes come
// from internal/config, and this package checks them rather than trusts
// them. Two providers on one issuer are refused too, because a verified
// identity names its provider by issuer alone.
func TestNewProvidersRefusesAConfigurationBeyondIdentity(t *testing.T) {
	t.Parallel()

	withScopes := func(name storage.IdentityProvider, scopes ...string) oidc.ProviderConfig {
		cfg := providerConfig(name)
		cfg.Config.Scopes = scopes

		return cfg
	}

	sameIssuer := providerConfig(identityProviderKeycloak)
	sameIssuer.Config.Issuer = testIssuer(storage.IdentityProviderGoogle) + "/"

	tests := map[string][]oidc.ProviderConfig{
		"a calendar scope":         {withScopes(storage.IdentityProviderGoogle, "openid", "https://www.googleapis.com/auth/calendar")},
		"no openid":                {withScopes(storage.IdentityProviderGoogle, "profile", "email")},
		"apple asking for email":   {withScopes(storage.IdentityProviderApple, "openid", "email")},
		"apple with the defaults":  {withScopes(storage.IdentityProviderApple)},
		"two providers one issuer": {providerConfig(storage.IdentityProviderGoogle), sameIssuer},
		"an invalid name":          {providerConfig("Not A Name")},
	}

	for name, configs := range tests {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			if _, err := auth.NewProviders(configs); err == nil {
				t.Fatal("NewProviders() error = nil, want a refusal")
			} else if strings.Contains(err.Error(), "a-client-secret") {
				t.Fatalf("NewProviders() error = %q, want no client secret in it", err)
			}
		})
	}
}

// TestNewProvidersWithNoConfigurationOffersNothing: a deployment with
// local accounts only is the ordinary case, not an error.
func TestNewProvidersWithNoConfigurationOffersNothing(t *testing.T) {
	t.Parallel()

	providers, err := auth.NewProviders(nil)
	if err != nil {
		t.Fatalf("NewProviders(nil) error = %v", err)
	}

	if providers.Len() != 0 || len(providers.Info()) != 0 || providers.Set() != nil {
		t.Fatal("NewProviders(nil) offers a provider, want none")
	}
}

// TestProviderInfoDescribesEachButton: the login screen renders its
// notes from these flags, and the label from the configuration or the
// well known name.
func TestProviderInfoDescribesEachButton(t *testing.T) {
	t.Parallel()

	labelled := providerConfig(identityProviderKeycloak)
	labelled.Label = "Company login"

	providers, err := auth.NewProviders([]oidc.ProviderConfig{
		providerConfig(storage.IdentityProviderGoogle),
		providerConfig(storage.IdentityProviderMicrosoft),
		providerConfig(storage.IdentityProviderApple),
		labelled,
		providerConfig("gitlab"),
	})
	if err != nil {
		t.Fatalf("NewProviders() error = %v", err)
	}

	want := []auth.ProviderInfo{
		{ID: storage.IdentityProviderGoogle, Name: "Google"},
		{ID: storage.IdentityProviderMicrosoft, Name: "Microsoft", PlaceholderEmail: true},
		{ID: storage.IdentityProviderApple, Name: "Apple", IdentityOnly: true, PlaceholderEmail: true},
		{ID: identityProviderKeycloak, Name: "Company login"},
		{ID: "gitlab", Name: "gitlab"},
	}

	if got := providers.Info(); !slices.Equal(got, want) {
		t.Fatalf("Info() = %+v, want %+v", got, want)
	}
}
