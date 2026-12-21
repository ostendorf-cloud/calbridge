// SPDX-License-Identifier: Elastic-2.0

package signin_test

import (
	"bytes"
	"crypto/sha256"
	"encoding/base64"
	"errors"
	"testing"
	"time"

	"github.com/ostendorf-cloud/calbridge/internal/invitation"
	"github.com/ostendorf-cloud/calbridge/internal/signin"
)

func TestAttemptIsTakenOnce(t *testing.T) {
	t.Parallel()

	e := newEnv(t)
	token := e.invite(t, "anna@example.org")
	s, err := e.svc.Start(t.Context(), signin.ProviderGoogle, token)
	if err != nil {
		t.Fatal(err)
	}
	a, err := e.svc.Take(t.Context(), signin.ProviderGoogle, s.BrowserToken, s.State)
	if err != nil {
		t.Fatalf("Take: %v", err)
	}
	if a.Nonce != s.Nonce || a.Verifier != s.Verifier || a.InvitationToken != token {
		t.Errorf("attempt = %+v, want the values of Start", a)
	}
	if _, err := e.svc.Take(t.Context(), signin.ProviderGoogle, s.BrowserToken, s.State); !errors.Is(err, signin.ErrAttempt) {
		t.Errorf("second Take = %v, want ErrAttempt", err)
	}
}

func TestAttemptFailures(t *testing.T) {
	t.Parallel()

	other, _, err := invitation.NewToken(zeroReader{})
	if err != nil {
		t.Fatal(err)
	}
	tests := []struct {
		name string
		take func(s signin.Started, e *env) (browser, state, provider string)
	}{
		{"wrong state", func(s signin.Started, _ *env) (string, string, string) {
			return s.BrowserToken, other, signin.ProviderGoogle
		}},
		{"state is no token", func(s signin.Started, _ *env) (string, string, string) {
			return s.BrowserToken, "x", signin.ProviderGoogle
		}},
		{"wrong browser", func(s signin.Started, _ *env) (string, string, string) { return other, s.State, signin.ProviderGoogle }},
		{"no browser", func(s signin.Started, _ *env) (string, string, string) { return "", s.State, signin.ProviderGoogle }},
		{"other provider", func(s signin.Started, _ *env) (string, string, string) { return s.BrowserToken, s.State, "microsoft" }},
		{"expired", func(s signin.Started, e *env) (string, string, string) {
			e.clk.Advance(signin.AttemptLifetime)
			return s.BrowserToken, s.State, signin.ProviderGoogle
		}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			e := newEnv(t)
			s, err := e.svc.Start(t.Context(), signin.ProviderGoogle, "")
			if err != nil {
				t.Fatal(err)
			}
			browser, state, provider := tt.take(s, e)
			if _, err := e.svc.Take(t.Context(), provider, browser, state); !errors.Is(err, signin.ErrAttempt) {
				t.Errorf("Take = %v, want ErrAttempt", err)
			}
		})
	}
}

func TestAttemptStartChecksTheInvitationShape(t *testing.T) {
	t.Parallel()

	e := newEnv(t)
	if _, err := e.svc.Start(t.Context(), signin.ProviderGoogle, "not-a-token"); !errors.Is(err, invitation.ErrInvalid) {
		t.Errorf("Start = %v, want ErrInvalid", err)
	}
	if got := e.count(t, "signin_attempts"); got != 0 {
		t.Errorf("attempts = %d", got)
	}
}

func TestStartDeletesExpiredAttempts(t *testing.T) {
	t.Parallel()

	e := newEnv(t)
	if _, err := e.svc.Start(t.Context(), signin.ProviderGoogle, ""); err != nil {
		t.Fatal(err)
	}
	e.clk.Advance(signin.AttemptLifetime + time.Second)
	if _, err := e.svc.Start(t.Context(), signin.ProviderGoogle, ""); err != nil {
		t.Fatal(err)
	}
	if got := e.count(t, "signin_attempts"); got != 1 {
		t.Errorf("attempts = %d, want 1", got)
	}
}

func TestStoresHashesOnly(t *testing.T) {
	t.Parallel()

	e := newEnv(t)
	s, err := e.svc.Start(t.Context(), signin.ProviderGoogle, "")
	if err != nil {
		t.Fatal(err)
	}
	account, session := signedIn(t, e)
	_ = account
	rawOf := func(text string) []byte {
		raw, err := base64.RawURLEncoding.DecodeString(text)
		if err != nil {
			t.Fatal(err)
		}
		return raw
	}
	check := func(query, text string) {
		t.Helper()
		var stored []byte
		if err := e.owner.QueryRow(t.Context(), query).Scan(&stored); err != nil {
			t.Fatal(err)
		}
		sum := sha256.Sum256(rawOf(text))
		if !bytes.Equal(stored, sum[:]) || bytes.Contains(stored, []byte(text)) {
			t.Errorf("%s does not hold the SHA-256 of the token", query)
		}
	}
	check("SELECT browser_hash FROM signin_attempts", s.BrowserToken)
	check("SELECT state_hash FROM signin_attempts", s.State)
	check("SELECT token_hash FROM sessions", session)
}

// signedIn registers a person and returns the account ID and the session token.
func signedIn(t *testing.T, e *env) (string, string) {
	t.Helper()
	id, token, err := e.svc.SignIn(t.Context(), signin.ProviderGoogle, claimsFor("sub-1", "anna@example.org"), e.invite(t, "anna@example.org"))
	if err != nil {
		t.Fatalf("SignIn: %v", err)
	}
	return id.String(), token
}

func TestAuthenticate(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name    string
		prepare func(t *testing.T, e *env, token string)
		wantErr bool
	}{
		{"found", func(*testing.T, *env, string) {}, false},
		{"revoked", func(t *testing.T, e *env, token string) {
			if err := e.svc.RevokeSession(t.Context(), token); err != nil {
				t.Fatal(err)
			}
		}, true},
		{"past the end", func(_ *testing.T, e *env, _ string) { e.clk.Advance(signin.SessionLifetime) }, true},
		{"idle too long", func(_ *testing.T, e *env, _ string) { e.clk.Advance(signin.SessionIdle + time.Second) }, true},
		{"disabled account", func(t *testing.T, e *env, _ string) {
			if _, err := e.owner.Exec(t.Context(), "UPDATE accounts SET state = 'disabled'"); err != nil {
				t.Fatal(err)
			}
		}, true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			e := newEnv(t)
			account, token := signedIn(t, e)
			tt.prepare(t, e, token)
			got, err := e.svc.Authenticate(t.Context(), token)
			if tt.wantErr {
				if !errors.Is(err, signin.ErrUnauthenticated) {
					t.Errorf("Authenticate = %v, want ErrUnauthenticated", err)
				}
				return
			}
			if err != nil || got.ID.String() != account || got.DisplayName != "Anna Muster" {
				t.Errorf("Authenticate = %+v, %v", got, err)
			}
		})
	}
}

func TestAuthenticateRejectsOtherTokens(t *testing.T) {
	t.Parallel()

	e := newEnv(t)
	signedIn(t, e)
	other, _, _ := invitation.NewToken(zeroReader{})
	for _, token := range []string{"", "x", other} {
		if _, err := e.svc.Authenticate(t.Context(), token); !errors.Is(err, signin.ErrUnauthenticated) {
			t.Errorf("Authenticate(%q) = %v", token, err)
		}
	}
}

func TestAuthenticateTouchesAtMostOncePerHour(t *testing.T) {
	t.Parallel()

	e := newEnv(t)
	_, token := signedIn(t, e)
	lastSeen := func() time.Time {
		var at time.Time
		if err := e.owner.QueryRow(t.Context(), "SELECT last_seen_at FROM sessions").Scan(&at); err != nil {
			t.Fatal(err)
		}
		return at
	}
	e.clk.Advance(30 * time.Minute)
	if _, err := e.svc.Authenticate(t.Context(), token); err != nil {
		t.Fatal(err)
	}
	if got := lastSeen(); !got.Equal(start) {
		t.Errorf("last_seen_at = %v after 30 minutes, want it unchanged", got)
	}
	e.clk.Advance(31 * time.Minute)
	if _, err := e.svc.Authenticate(t.Context(), token); err != nil {
		t.Fatal(err)
	}
	if got := lastSeen(); !got.Equal(e.clk.Now()) {
		t.Errorf("last_seen_at = %v, want %v", got, e.clk.Now())
	}
}
