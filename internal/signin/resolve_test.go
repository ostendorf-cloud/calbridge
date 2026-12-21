// SPDX-License-Identifier: Elastic-2.0

package signin_test

import (
	"errors"
	"fmt"
	"strconv"
	"sync"
	"testing"
	"time"

	"github.com/ostendorf-cloud/calbridge/internal/invitation"
	"github.com/ostendorf-cloud/calbridge/internal/signin"
)

func claimsFor(subject, email string) signin.Claims {
	return signin.Claims{Subject: subject, Email: email, Name: "Anna Muster", Locale: "en"}
}

func TestResolveRegistersWithAnInvitation(t *testing.T) {
	t.Parallel()

	e := newEnv(t)
	token := e.invite(t, "anna@example.org")
	account, err := e.resolve(t, claimsFor("sub-1", "anna@example.org"), token)
	if err != nil {
		t.Fatalf("ResolveSignIn: %v", err)
	}
	for table, want := range map[string]int{"accounts": 1, "organizations": 1, "organization_members": 1, "identities": 1, "sessions": 1} {
		if got := e.count(t, table); got != want {
			t.Errorf("%s = %d, want %d", table, got, want)
		}
	}
	var used string
	if err := e.owner.QueryRow(t.Context(), "SELECT used_by_account_id::text FROM invitations").Scan(&used); err != nil || used != account {
		t.Errorf("invitation used by %q, %v, want %q", used, err, account)
	}
}

func TestResolveKnownIdentitySignsIn(t *testing.T) {
	t.Parallel()

	e := newEnv(t)
	first, err := e.resolve(t, claimsFor("sub-1", "anna@example.org"), e.invite(t, "anna@example.org"))
	if err != nil {
		t.Fatal(err)
	}
	e.clk.Advance(time.Hour)
	// No invitation, a changed address: the identity is the key.
	second, err := e.resolve(t, claimsFor("sub-1", "anna.new@example.org"), "")
	if err != nil {
		t.Fatalf("second sign-in: %v", err)
	}
	if second != first {
		t.Errorf("account = %s, want %s", second, first)
	}
	var email string
	var used time.Time
	if err := e.owner.QueryRow(t.Context(), "SELECT email, last_used_at FROM identities").Scan(&email, &used); err != nil {
		t.Fatal(err)
	}
	if email != "anna.new@example.org" || !used.Equal(e.clk.Now()) {
		t.Errorf("identity = %q, %v", email, used)
	}
	if got := e.count(t, "accounts"); got != 1 {
		t.Errorf("accounts = %d", got)
	}
}

func TestResolveDisabledAccountIsRefused(t *testing.T) {
	t.Parallel()

	e := newEnv(t)
	if _, err := e.resolve(t, claimsFor("sub-1", "anna@example.org"), e.invite(t, "anna@example.org")); err != nil {
		t.Fatal(err)
	}
	if _, err := e.owner.Exec(t.Context(), "UPDATE accounts SET state = 'disabled'"); err != nil {
		t.Fatal(err)
	}
	if _, err := e.resolve(t, claimsFor("sub-1", "anna@example.org"), ""); !errors.Is(err, signin.ErrNotAllowed) {
		t.Errorf("error = %v, want ErrNotAllowed", err)
	}
}

func TestResolveEmailInUse(t *testing.T) {
	t.Parallel()

	e := newEnv(t)
	if _, err := e.resolve(t, claimsFor("sub-1", "anna@example.org"), e.invite(t, "anna@example.org")); err != nil {
		t.Fatal(err)
	}
	// Another subject with the same verified address, even with a fresh invitation.
	for _, token := range []string{"", e.invite(t, "anna@example.org")} {
		err := e.resolveRolledBack(t, claimsFor("sub-2", "anna@example.org"), token)
		if !errors.Is(err, signin.ErrEmailInUse) {
			t.Errorf("error = %v, want ErrEmailInUse", err)
		}
	}
	if got := e.count(t, "identities"); got != 1 {
		t.Errorf("identities = %d, want 1", got)
	}
}

func TestResolveRefusals(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name  string
		setup func(t *testing.T, e *env) string
		want  error
	}{
		{"no invitation", func(*testing.T, *env) string { return "" }, signin.ErrNotRegistered},
		{"unknown token", func(t *testing.T, _ *env) string {
			token, _, err := invitation.NewToken(zeroReader{})
			if err != nil {
				t.Fatal(err)
			}
			return token
		}, invitation.ErrInvalid},
		{"not a token", func(*testing.T, *env) string { return "x" }, invitation.ErrInvalid},
		// A used invitation names an address that an account owns, so the e-mail check answers
		// before the redemption does. ErrUsed is reachable only in a race, which another test covers.
		{"used", func(t *testing.T, e *env) string {
			token := e.invite(t, "anna@example.org")
			if _, err := e.resolve(t, claimsFor("other", "anna@example.org"), token); err != nil {
				t.Fatal(err)
			}
			return token
		}, signin.ErrEmailInUse},
		{"expired", func(t *testing.T, e *env) string {
			token := e.invite(t, "anna@example.org")
			e.clk.Advance(invitation.DefaultTTL + time.Second)
			return token
		}, invitation.ErrExpired},
		{"mismatched address", func(t *testing.T, e *env) string { return e.invite(t, "someone@example.org") }, invitation.ErrEmailMismatch},
		{"revoked", func(t *testing.T, e *env) string {
			token := e.invite(t, "anna@example.org")
			list, err := e.inv.List(t.Context())
			if err != nil {
				t.Fatal(err)
			}
			if err := e.inv.Revoke(t.Context(), list[0].ID); err != nil {
				t.Fatal(err)
			}
			return token
		}, invitation.ErrInvalid},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			e := newEnv(t)
			token := tt.setup(t, e)
			before := map[string]int{}
			tables := []string{"accounts", "organizations", "organization_members", "identities", "sessions"}
			for _, table := range tables {
				before[table] = e.count(t, table)
			}
			err := e.resolveRolledBack(t, claimsFor("sub-1", "anna@example.org"), token)
			if !errors.Is(err, tt.want) {
				t.Fatalf("error = %v, want %v", err, tt.want)
			}
			for _, table := range tables {
				if got := e.count(t, table); got != before[table] {
					t.Errorf("%s = %d, want %d", table, got, before[table])
				}
			}
		})
	}
}

// zeroReader gives a token no invitation has: all zero bytes.
type zeroReader struct{}

func (zeroReader) Read(p []byte) (int, error) { clear(p); return len(p), nil }

func TestResolveConcurrentRedemptionsMakeOneAccount(t *testing.T) {
	t.Parallel()

	e := newEnv(t)
	token := e.invite(t, "anna@example.org")
	const callers = 8
	var wg sync.WaitGroup
	errs := make([]error, callers)
	for i := range callers {
		wg.Add(1)
		go func() {
			defer wg.Done()
			_, errs[i] = e.resolve(t, claimsFor("sub-"+strconv.Itoa(i), "anna@example.org"), token)
		}()
	}
	wg.Wait()
	ok := 0
	for _, err := range errs {
		switch {
		case err == nil:
			ok++
		case errors.Is(err, invitation.ErrUsed), errors.Is(err, signin.ErrEmailInUse):
		default:
			t.Errorf("unexpected error: %v", err)
		}
	}
	if ok != 1 {
		t.Errorf("%d sign-ins succeeded, want 1", ok)
	}
	if got := e.count(t, "accounts"); got != 1 {
		t.Errorf("accounts = %d, want 1", got)
	}
}

var providers = []string{signin.ProviderGoogle, signin.ProviderMicrosoft, signin.ProviderApple}

func TestResolveForEveryProvider(t *testing.T) {
	t.Parallel()

	for _, provider := range providers {
		t.Run(provider, func(t *testing.T) {
			t.Parallel()
			e := newEnv(t)
			account := e.register(t, provider, "sub-1", "anna@example.org")
			if got := e.audit(t); len(got) != 1 || got[0] != "identity.added" {
				t.Errorf("audit = %v, want one identity.added", got)
			}
			var org, actor, subject string
			if err := e.owner.QueryRow(t.Context(),
				"SELECT a.organization_id::text, a.actor_account_id::text, a.subject_id::text FROM audit_events a").Scan(&org, &actor, &subject); err != nil {
				t.Fatal(err)
			}
			var wantOrg, wantIdentity string
			if err := e.owner.QueryRow(t.Context(), "SELECT id::text FROM organizations WHERE owner_account_id = $1 AND kind = 'personal'", account).Scan(&wantOrg); err != nil {
				t.Fatal(err)
			}
			if err := e.owner.QueryRow(t.Context(), "SELECT id::text FROM identities").Scan(&wantIdentity); err != nil {
				t.Fatal(err)
			}
			if org != wantOrg || actor != account.String() || subject != wantIdentity {
				t.Errorf("audit entry = %s %s %s, want %s %s %s", org, actor, subject, wantOrg, account, wantIdentity)
			}

			// A known identity signs in, refreshes its address and writes no audit entry.
			e.clk.Advance(time.Hour)
			again, _, err := e.svc.SignIn(t.Context(), provider, claimsFor("sub-1", "anna.new@example.org"), "")
			if err != nil || again != account {
				t.Fatalf("known sign-in = %v, %v", again, err)
			}
			var email string
			if err := e.owner.QueryRow(t.Context(), "SELECT email FROM identities").Scan(&email); err != nil || email != "anna.new@example.org" {
				t.Errorf("email = %q, %v", email, err)
			}
			if got := e.count(t, "audit_events"); got != 1 {
				t.Errorf("audit entries = %d, want 1", got)
			}

			// Disabled, and not registered.
			if _, err := e.owner.Exec(t.Context(), "UPDATE accounts SET state = 'disabled'"); err != nil {
				t.Fatal(err)
			}
			if _, _, err := e.svc.SignIn(t.Context(), provider, claimsFor("sub-1", "anna@example.org"), ""); !errors.Is(err, signin.ErrNotAllowed) {
				t.Errorf("disabled: %v, want ErrNotAllowed", err)
			}
			if _, _, err := e.svc.SignIn(t.Context(), provider, claimsFor("sub-2", "bob@example.org"), ""); !errors.Is(err, signin.ErrNotRegistered) {
				t.Errorf("no invitation: %v, want ErrNotRegistered", err)
			}
			if _, _, err := e.svc.SignIn(t.Context(), provider, claimsFor("sub-2", "bob@example.org"), "x"); !errors.Is(err, invitation.ErrInvalid) {
				t.Errorf("bad invitation: %v, want ErrInvalid", err)
			}
		})
	}
}

// TestResolveRefusesATakeover: an unknown identity of one provider with the address of an account
// of the other provider gets ErrEmailInUse, with or without an invitation, and nothing is
// written.
func TestResolveRefusesATakeover(t *testing.T) {
	t.Parallel()

	tests := []struct{ name, owner, attacker string }{
		{"microsoft on google", signin.ProviderGoogle, signin.ProviderMicrosoft},
		{"google on microsoft", signin.ProviderMicrosoft, signin.ProviderGoogle},
		{"apple on google", signin.ProviderGoogle, signin.ProviderApple},
		{"google on apple", signin.ProviderApple, signin.ProviderGoogle},
	}
	for _, tt := range tests {
		for _, withInvitation := range []bool{false, true} {
			t.Run(fmt.Sprintf("%s invitation=%v", tt.name, withInvitation), func(t *testing.T) {
				t.Parallel()
				e := newEnv(t)
				e.register(t, tt.owner, "owner-sub", "anna@example.org")
				token := ""
				if withInvitation {
					token = e.invite(t, "anna@example.org")
				}
				before := map[string]int{}
				tables := []string{"accounts", "identities", "sessions", "audit_events"}
				for _, table := range tables {
					before[table] = e.count(t, table)
				}
				_, _, err := e.svc.SignIn(t.Context(), tt.attacker, claimsFor("attacker-sub", "anna@example.org"), token)
				if !errors.Is(err, signin.ErrEmailInUse) {
					t.Fatalf("error = %v, want ErrEmailInUse", err)
				}
				for _, table := range tables {
					if got := e.count(t, table); got != before[table] {
						t.Errorf("%s = %d, want %d", table, got, before[table])
					}
				}
				if withInvitation {
					var unused int
					if err := e.owner.QueryRow(t.Context(), "SELECT count(*) FROM invitations WHERE used_by_account_id IS NULL").Scan(&unused); err != nil || unused != 1 {
						t.Errorf("unused invitations = %d, %v, want 1", unused, err)
					}
				}
			})
		}
	}
}

func TestTheSameSubjectUnderTwoProvidersIsTwoIdentities(t *testing.T) {
	t.Parallel()

	e := newEnv(t)
	first := e.register(t, signin.ProviderGoogle, "same-sub", "anna@example.org")
	second := e.register(t, signin.ProviderMicrosoft, "same-sub", "bob@example.org")
	if first == second {
		t.Fatal("two providers with one subject share an account")
	}
	if got := e.count(t, "identities"); got != 2 {
		t.Errorf("identities = %d, want 2", got)
	}
	again, _, err := e.svc.SignIn(t.Context(), signin.ProviderMicrosoft, claimsFor("same-sub", "bob@example.org"), "")
	if err != nil || again != second {
		t.Errorf("microsoft sign-in = %v, %v, want %v", again, err, second)
	}
}

func TestResolveAppleRelayAddressIsNeverMatchedByEmail(t *testing.T) {
	t.Parallel()

	const relay = "x@privaterelay.appleid.com"
	e := newEnv(t)
	// An account owns the relay address, through an invitation made for exactly that address.
	if _, err := e.resolve(t, claimsFor("g-1", relay), e.invite(t, relay)); err != nil {
		t.Fatal(err)
	}

	// A new Apple subject with that relay address and no invitation: not registered, and not
	// "e-mail in use", which would tell who holds the address.
	apple := signin.Claims{Subject: "apple-1", Email: relay, Relay: true}
	err := e.resolveRolledBack(t, apple, "")
	if !errors.Is(err, signin.ErrNotRegistered) {
		t.Errorf("relay without invitation: error = %v, want ErrNotRegistered", err)
	}
	// The same address as a real address still is in use.
	plain := signin.Claims{Subject: "apple-2", Email: relay}
	if err := e.resolveRolledBack(t, plain, ""); !errors.Is(err, signin.ErrEmailInUse) {
		t.Errorf("non-relay with the same address: error = %v, want ErrEmailInUse", err)
	}
	// An invitation for another address does not fit the relay address.
	err = e.resolveRolledBack(t, apple, e.invite(t, "anna@example.org"))
	if !errors.Is(err, invitation.ErrEmailMismatch) {
		t.Errorf("relay with an invitation for another address: error = %v, want ErrEmailMismatch", err)
	}
}

func TestResolveAppleKnownSubjectSignsIn(t *testing.T) {
	t.Parallel()

	e := newEnv(t)
	claims := signin.Claims{Subject: "apple-1", Email: "anna@example.org"}
	first, err := e.resolveWith(t, signin.ProviderApple, claims, e.invite(t, "anna@example.org"))
	if err != nil {
		t.Fatalf("register with Apple: %v", err)
	}
	// Later Apple sends a relay address for the same subject: the subject is the key.
	claims.Email, claims.Relay = "abc@privaterelay.appleid.com", true
	second, err := e.resolveWith(t, signin.ProviderApple, claims, "")
	if err != nil {
		t.Fatalf("sign in with Apple: %v", err)
	}
	if second != first {
		t.Errorf("account = %s, want %s", second, first)
	}
	var provider string
	if err := e.owner.QueryRow(t.Context(), "SELECT provider FROM identities").Scan(&provider); err != nil || provider != "apple" {
		t.Errorf("identity provider = %q, %v, want apple", provider, err)
	}
}
