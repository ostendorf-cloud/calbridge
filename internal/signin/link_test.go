// SPDX-License-Identifier: Elastic-2.0

package signin_test

import (
	"errors"
	"testing"

	"github.com/ostendorf-cloud/calbridge/internal/signin"
)

func TestLinkAddsAnIdentityAndAudits(t *testing.T) {
	t.Parallel()

	e := newEnv(t)
	account := e.register(t, signin.ProviderGoogle, "g-1", "anna@example.org")
	if err := e.svc.Link(t.Context(), signin.ProviderMicrosoft, claimsFor("m-1", "anna@work.example"), account); err != nil {
		t.Fatalf("Link: %v", err)
	}
	if got := e.identityCount(t, account); got != 2 {
		t.Errorf("identities = %d, want 2", got)
	}
	if got := e.audit(t); len(got) != 2 || got[1] != "identity.added" {
		t.Errorf("audit = %v, want two identity.added", got)
	}
	// The new identity signs in to the same account.
	again, _, err := e.svc.SignIn(t.Context(), signin.ProviderMicrosoft, claimsFor("m-1", "anna@work.example"), "")
	if err != nil || again != account {
		t.Errorf("sign-in with the linked identity = %v, %v", again, err)
	}
}

func TestLinkOfAnIdentityOnTheSameAccountChangesNothing(t *testing.T) {
	t.Parallel()

	e := newEnv(t)
	account := e.register(t, signin.ProviderGoogle, "g-1", "anna@example.org")
	if err := e.svc.Link(t.Context(), signin.ProviderGoogle, claimsFor("g-1", "anna@example.org"), account); err != nil {
		t.Fatalf("Link: %v", err)
	}
	if got := e.identityCount(t, account); got != 1 {
		t.Errorf("identities = %d, want 1", got)
	}
	if got := e.count(t, "audit_events"); got != 1 {
		t.Errorf("audit entries = %d, want 1", got)
	}
}

func TestLinkOfAnIdentityOfAnotherAccountIsRefused(t *testing.T) {
	t.Parallel()

	e := newEnv(t)
	anna := e.register(t, signin.ProviderGoogle, "g-1", "anna@example.org")
	bob := e.register(t, signin.ProviderMicrosoft, "m-1", "bob@example.org")
	err := e.svc.Link(t.Context(), signin.ProviderMicrosoft, claimsFor("m-1", "bob@example.org"), anna)
	if !errors.Is(err, signin.ErrIdentityInUse) {
		t.Fatalf("error = %v, want ErrIdentityInUse", err)
	}
	if e.identityCount(t, anna) != 1 || e.identityCount(t, bob) != 1 {
		t.Error("an account changed")
	}
	if got := e.count(t, "audit_events"); got != 2 {
		t.Errorf("audit entries = %d, want 2 (the two registrations)", got)
	}
}

// The link path never compares addresses: an address another account holds does not matter.
func TestLinkIgnoresTheEmailOfOtherAccounts(t *testing.T) {
	t.Parallel()

	e := newEnv(t)
	anna := e.register(t, signin.ProviderGoogle, "g-1", "anna@example.org")
	e.register(t, signin.ProviderGoogle, "g-2", "bob@example.org")
	if err := e.svc.Link(t.Context(), signin.ProviderMicrosoft, claimsFor("m-1", "bob@example.org"), anna); err != nil {
		t.Fatalf("Link: %v", err)
	}
	if got := e.identityCount(t, anna); got != 2 {
		t.Errorf("identities = %d, want 2", got)
	}
}

func TestStartLinkAndTakeRoundTrip(t *testing.T) {
	t.Parallel()

	e := newEnv(t)
	account := e.register(t, signin.ProviderGoogle, "g-1", "anna@example.org")
	started, err := e.svc.StartLink(t.Context(), signin.ProviderMicrosoft, account)
	if err != nil {
		t.Fatal(err)
	}
	attempt, err := e.svc.Take(t.Context(), signin.ProviderMicrosoft, started.BrowserToken, started.State)
	if err != nil {
		t.Fatalf("Take: %v", err)
	}
	if attempt.LinkAccountID != account {
		t.Errorf("LinkAccountID = %v, want %v", attempt.LinkAccountID, account)
	}
	// A plain sign-in carries no account.
	plain, err := e.svc.Start(t.Context(), signin.ProviderMicrosoft, "")
	if err != nil {
		t.Fatal(err)
	}
	attempt, err = e.svc.Take(t.Context(), signin.ProviderMicrosoft, plain.BrowserToken, plain.State)
	if err != nil || attempt.LinkAccountID.String() != "00000000-0000-0000-0000-000000000000" {
		t.Errorf("plain attempt = %+v, %v", attempt, err)
	}
	// Another provider's callback does not take it.
	again, _ := e.svc.StartLink(t.Context(), signin.ProviderMicrosoft, account)
	if _, err := e.svc.Take(t.Context(), signin.ProviderGoogle, again.BrowserToken, again.State); !errors.Is(err, signin.ErrAttempt) {
		t.Errorf("wrong provider: %v, want ErrAttempt", err)
	}
}

func TestConcurrentOIDCLink(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	a := e.register(t, signin.ProviderGoogle, "a", "a@example.org")
	b := e.register(t, signin.ProviderGoogle, "b", "b@example.org")
	claims := signin.Claims{Issuer: "https://example.org", Subject: "one", Email: "work@example.org"}
	results := make(chan error, 2)
	ctx := t.Context()
	go func() { results <- e.svc.Link(ctx, signin.ProviderOIDC, claims, a) }()
	go func() { results <- e.svc.Link(ctx, signin.ProviderOIDC, claims, b) }()
	first, second := <-results, <-results
	if first == nil {
		first, second = second, first
	}
	if !errors.Is(first, signin.ErrIdentityInUse) || second != nil {
		t.Fatalf("links: %v, %v", first, second)
	}
	owner, _, err := e.svc.SignIn(ctx, signin.ProviderOIDC, claims, "")
	if err != nil || (owner != a && owner != b) {
		t.Fatal("missing owner")
	}
	page, err := e.svc.ListIdentities(ctx, owner, 10, nil)
	if err != nil || len(page.Items) != 2 || len(e.audit(t)) != 3 {
		t.Fatal("missing link or audit")
	}
	for _, id := range page.Items {
		if id.Provider == signin.ProviderOIDC {
			if err := e.svc.RemoveIdentity(ctx, owner, id.ID); err != nil {
				t.Fatal(err)
			}
		}
	}
	page, err = e.svc.ListIdentities(ctx, owner, 10, nil)
	if err != nil || len(page.Items) != 1 || !errors.Is(e.svc.RemoveIdentity(ctx, owner, page.Items[0].ID), signin.ErrLastIdentity) {
		t.Fatal("last method guard")
	}
}
