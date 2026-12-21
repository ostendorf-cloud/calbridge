// SPDX-License-Identifier: Elastic-2.0

package signin_test

import (
	"errors"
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
