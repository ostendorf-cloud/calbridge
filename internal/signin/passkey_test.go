// SPDX-License-Identifier: Elastic-2.0

package signin_test

import (
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/ostendorf-cloud/calbridge/internal/signin"
	"github.com/ostendorf-cloud/calbridge/internal/signin/passkeytest"
)

// passkeyEnv is an environment with passkeys on, for the host app.example.org.
func passkeyEnv(t *testing.T) *env {
	t.Helper()
	e := newEnv(t)
	w, err := signin.NewWebAuthn("https://app.example.org:8443", []string{"https://app.example.org"})
	if err != nil {
		t.Fatalf("NewWebAuthn: %v", err)
	}
	e.svc.WebAuthn = w
	return e
}

// addPasskey registers a new authenticator on the account.
func addPasskey(t *testing.T, e *env, account uuid.UUID) *passkeytest.Authenticator {
	t.Helper()
	a := passkeytest.New(t)
	if _, err := tryRegister(t, e, account, a); err != nil {
		t.Fatalf("register passkey: %v", err)
	}
	return a
}

func tryRegister(t *testing.T, e *env, account uuid.UUID, a *passkeytest.Authenticator) (signin.Identity, error) {
	t.Helper()
	options, token, err := e.svc.BeginRegistration(t.Context(), account)
	if err != nil {
		t.Fatalf("BeginRegistration: %v", err)
	}
	return e.svc.FinishRegistration(t.Context(), account, token, a.Register(options))
}

// login runs a sign-in with the authenticator, with the sign count and the user handle given.
func login(t *testing.T, e *env, a *passkeytest.Authenticator, count uint32, handle []byte) (uuid.UUID, string, error) {
	t.Helper()
	options, token, err := e.svc.BeginLogin(t.Context())
	if err != nil {
		t.Fatalf("BeginLogin: %v", err)
	}
	return e.svc.FinishLogin(t.Context(), token, a.Assert(options, count, handle))
}

func handleOf(id uuid.UUID) []byte { return id[:] }

func TestNewWebAuthnTakesTheHostWithoutThePort(t *testing.T) {
	t.Parallel()

	w, err := signin.NewWebAuthn("https://app.example.org:8443/", []string{"https://app.example.org:8443"})
	if err != nil {
		t.Fatal(err)
	}
	if w.Config.RPDisplayName != "Calbridge" {
		t.Errorf("RPDisplayName = %q", w.Config.RPDisplayName)
	}
	if w.Config.RPID != "app.example.org" {
		t.Errorf("RPID = %q, want app.example.org", w.Config.RPID)
	}
	for _, tc := range []struct {
		name   string
		app    string
		origin []string
	}{
		{"no host", "not a url", []string{"https://app.example.org"}},
		{"no origins", "https://app.example.org", nil},
		{"bad origin", "https://app.example.org", []string{"app.example.org"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if _, err := signin.NewWebAuthn(tc.app, tc.origin); err == nil {
				t.Error("want an error")
			}
		})
	}
}

func TestPasskeysAreOffWithoutARelyingParty(t *testing.T) {
	t.Parallel()

	e := newEnv(t)
	if _, _, err := e.svc.BeginLogin(t.Context()); !errors.Is(err, signin.ErrPasskeysOff) {
		t.Errorf("BeginLogin = %v, want ErrPasskeysOff", err)
	}
	if _, _, err := e.svc.BeginRegistration(t.Context(), uuid.New()); !errors.Is(err, signin.ErrPasskeysOff) {
		t.Errorf("BeginRegistration = %v, want ErrPasskeysOff", err)
	}
}

func TestRegistrationAddsIdentityCredentialAndAudit(t *testing.T) {
	t.Parallel()

	e := passkeyEnv(t)
	account := e.register(t, signin.ProviderGoogle, "g-1", "anna@example.org")
	options, token, err := e.svc.BeginRegistration(t.Context(), account)
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{`"residentKey":"required"`, `"userVerification":"required"`, `"attestation":"none"`, `"id":"app.example.org"`} {
		if !strings.Contains(string(options), want) {
			t.Errorf("options lack %s: %s", want, options)
		}
	}
	a := passkeytest.New(t)
	added, err := e.svc.FinishRegistration(t.Context(), account, token, a.Register(options))
	if err != nil {
		t.Fatalf("FinishRegistration: %v", err)
	}
	if added.Provider != signin.ProviderPasskey || added.Email != "" {
		t.Errorf("identity = %+v", added)
	}
	var subject, email string
	var signCount int64
	if err := e.owner.QueryRow(t.Context(),
		`SELECT i.subject, i.email, c.sign_count FROM identities i JOIN passkey_credentials c ON c.identity_id = i.id
		 WHERE i.account_id = $1 AND i.provider = 'passkey'`, account).Scan(&subject, &email, &signCount); err != nil {
		t.Fatalf("read passkey: %v", err)
	}
	if subject != a.ID() || email != "" || signCount != 0 {
		t.Errorf("row = %q, %q, %d", subject, email, signCount)
	}
	if got := e.audit(t); len(got) != 2 || got[1] != "identity.added" {
		t.Errorf("audit = %v, want the registration and identity.added", got)
	}
	if got := e.count(t, "passkey_ceremonies"); got != 0 {
		t.Errorf("ceremonies = %d, want 0", got)
	}
}

func TestSecondPasskeyIsExcludedFromTheFirstDevice(t *testing.T) {
	t.Parallel()

	e := passkeyEnv(t)
	account := e.register(t, signin.ProviderGoogle, "g-1", "anna@example.org")
	first := addPasskey(t, e, account)
	options, token, err := e.svc.BeginRegistration(t.Context(), account)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(options), `"excludeCredentials"`) || !strings.Contains(string(options), first.ID()) {
		t.Errorf("options do not exclude the first passkey: %s", options)
	}
	second := passkeytest.New(t)
	if _, err := e.svc.FinishRegistration(t.Context(), account, token, second.Register(options)); err != nil {
		t.Fatalf("second passkey: %v", err)
	}
	if got := e.identityCount(t, account); got != 3 {
		t.Errorf("identities = %d, want 3", got)
	}
}

func TestRegistrationRefusals(t *testing.T) {
	t.Parallel()

	for _, tc := range []struct {
		name string
		// run changes the ceremony or the answer and returns the error of the finish.
		run func(t *testing.T, e *env, account uuid.UUID) error
	}{
		{"challenge used twice", func(t *testing.T, e *env, account uuid.UUID) error {
			options, token, _ := e.svc.BeginRegistration(t.Context(), account)
			body := passkeytest.New(t).Register(options)
			if _, err := e.svc.FinishRegistration(t.Context(), account, token, body); err != nil {
				t.Fatal(err)
			}
			_, err := e.svc.FinishRegistration(t.Context(), account, token, body)
			return err
		}},
		{"challenge expired", func(t *testing.T, e *env, account uuid.UUID) error {
			options, token, _ := e.svc.BeginRegistration(t.Context(), account)
			e.clk.Advance(signin.CeremonyLifetime + time.Second)
			_, err := e.svc.FinishRegistration(t.Context(), account, token, passkeytest.New(t).Register(options))
			return err
		}},
		{"another browser", func(t *testing.T, e *env, account uuid.UUID) error {
			options, _, _ := e.svc.BeginRegistration(t.Context(), account)
			_, other, _ := e.svc.BeginRegistration(t.Context(), account)
			_, err := e.svc.FinishRegistration(t.Context(), account, other, passkeytest.New(t).Register(options))
			return err
		}},
		{"no token", func(t *testing.T, e *env, account uuid.UUID) error {
			options, _, _ := e.svc.BeginRegistration(t.Context(), account)
			_, err := e.svc.FinishRegistration(t.Context(), account, "", passkeytest.New(t).Register(options))
			return err
		}},
		{"session of another account", func(t *testing.T, e *env, account uuid.UUID) error {
			bob := e.register(t, signin.ProviderMicrosoft, "m-1", "bob@example.org")
			options, token, _ := e.svc.BeginRegistration(t.Context(), account)
			_, err := e.svc.FinishRegistration(t.Context(), bob, token, passkeytest.New(t).Register(options))
			return err
		}},
		{"a login ceremony", func(t *testing.T, e *env, account uuid.UUID) error {
			options, token, _ := e.svc.BeginLogin(t.Context())
			_, err := e.svc.FinishRegistration(t.Context(), account, token, passkeytest.New(t).Register(options))
			return err
		}},
		{"wrong origin", func(t *testing.T, e *env, account uuid.UUID) error {
			options, token, _ := e.svc.BeginRegistration(t.Context(), account)
			a := passkeytest.New(t)
			a.Origin = "https://evil.example.com"
			_, err := e.svc.FinishRegistration(t.Context(), account, token, a.Register(options))
			return err
		}},
		{"wrong relying party ID", func(t *testing.T, e *env, account uuid.UUID) error {
			options, token, _ := e.svc.BeginRegistration(t.Context(), account)
			a := passkeytest.New(t)
			a.RPID = "evil.example.com"
			_, err := e.svc.FinishRegistration(t.Context(), account, token, a.Register(options))
			return err
		}},
		{"no user verification", func(t *testing.T, e *env, account uuid.UUID) error {
			options, token, _ := e.svc.BeginRegistration(t.Context(), account)
			a := passkeytest.New(t)
			a.SkipUserVerification = true
			_, err := e.svc.FinishRegistration(t.Context(), account, token, a.Register(options))
			return err
		}},
		{"not a credential", func(t *testing.T, e *env, account uuid.UUID) error {
			_, token, _ := e.svc.BeginRegistration(t.Context(), account)
			_, err := e.svc.FinishRegistration(t.Context(), account, token, []byte(`{"id":"x"}`))
			return err
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			e := passkeyEnv(t)
			account := e.register(t, signin.ProviderGoogle, "g-1", "anna@example.org")
			if err := tc.run(t, e, account); !errors.Is(err, signin.ErrAttempt) {
				t.Errorf("error = %v, want ErrAttempt", err)
			}
			want := 1
			if tc.name == "challenge used twice" {
				want = 2
			}
			if got := e.identityCount(t, account); got != want {
				t.Errorf("identities = %d, want %d", got, want)
			}
		})
	}
}

func TestRegistrationOfACredentialOfAnotherAccountIsRefused(t *testing.T) {
	t.Parallel()

	e := passkeyEnv(t)
	anna := e.register(t, signin.ProviderGoogle, "g-1", "anna@example.org")
	bob := e.register(t, signin.ProviderMicrosoft, "m-1", "bob@example.org")
	first := addPasskey(t, e, anna)
	clone := passkeytest.New(t)
	clone.CredentialID = first.CredentialID
	if _, err := tryRegister(t, e, bob, clone); !errors.Is(err, signin.ErrIdentityInUse) {
		t.Fatalf("error = %v, want ErrIdentityInUse", err)
	}
	if e.identityCount(t, bob) != 1 || e.identityCount(t, anna) != 2 {
		t.Error("an account changed")
	}
	if got := e.count(t, "passkey_credentials"); got != 1 {
		t.Errorf("credentials = %d, want 1", got)
	}
}

func TestLoginOpensASessionAndRecordsTheUse(t *testing.T) {
	t.Parallel()

	e := passkeyEnv(t)
	account := e.register(t, signin.ProviderGoogle, "g-1", "anna@example.org")
	a := addPasskey(t, e, account)
	options, token, err := e.svc.BeginLogin(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(options), "allowCredentials") {
		t.Errorf("the options name credentials: %s", options)
	}
	if !strings.Contains(string(options), `"userVerification":"required"`) {
		t.Errorf("the options do not require user verification: %s", options)
	}
	e.clk.Advance(time.Minute)
	got, session, err := e.svc.FinishLogin(t.Context(), token, a.Assert(options, 7, handleOf(account)))
	if err != nil || got != account {
		t.Fatalf("FinishLogin = %v, %v", got, err)
	}
	authed, err := e.svc.Authenticate(t.Context(), session)
	if err != nil || authed.ID != account {
		t.Errorf("Authenticate = %+v, %v", authed, err)
	}
	var count int64
	var used time.Time
	if err := e.owner.QueryRow(t.Context(),
		`SELECT c.sign_count, i.last_used_at FROM passkey_credentials c JOIN identities i ON i.id = c.identity_id`).Scan(&count, &used); err != nil {
		t.Fatal(err)
	}
	if count != 7 || !used.Equal(e.clk.Now()) {
		t.Errorf("sign count = %d, last use = %v, want 7 and %v", count, used, e.clk.Now())
	}
}

func TestLoginRefusals(t *testing.T) {
	t.Parallel()

	for _, tc := range []struct {
		name string
		want error
		run  func(t *testing.T, e *env, account uuid.UUID, a *passkeytest.Authenticator) error
	}{
		{"unknown credential", signin.ErrAttempt, func(t *testing.T, e *env, account uuid.UUID, _ *passkeytest.Authenticator) error {
			_, _, err := login(t, e, passkeytest.New(t), 1, handleOf(account))
			return err
		}},
		{"user handle of another account", signin.ErrAttempt, func(t *testing.T, e *env, _ uuid.UUID, a *passkeytest.Authenticator) error {
			_, _, err := login(t, e, a, 1, handleOf(uuid.New()))
			return err
		}},
		{"no user handle", signin.ErrAttempt, func(t *testing.T, e *env, _ uuid.UUID, a *passkeytest.Authenticator) error {
			_, _, err := login(t, e, a, 1, nil)
			return err
		}},
		{"bad signature", signin.ErrAttempt, func(t *testing.T, e *env, account uuid.UUID, a *passkeytest.Authenticator) error {
			a.BadSignature = true
			_, _, err := login(t, e, a, 1, handleOf(account))
			return err
		}},
		{"wrong origin", signin.ErrAttempt, func(t *testing.T, e *env, account uuid.UUID, a *passkeytest.Authenticator) error {
			a.Origin = "https://evil.example.com"
			_, _, err := login(t, e, a, 1, handleOf(account))
			return err
		}},
		{"wrong relying party ID", signin.ErrAttempt, func(t *testing.T, e *env, account uuid.UUID, a *passkeytest.Authenticator) error {
			a.RPID = "evil.example.com"
			_, _, err := login(t, e, a, 1, handleOf(account))
			return err
		}},
		{"no user verification", signin.ErrAttempt, func(t *testing.T, e *env, account uuid.UUID, a *passkeytest.Authenticator) error {
			a.SkipUserVerification = true
			_, _, err := login(t, e, a, 1, handleOf(account))
			return err
		}},
		{"expired challenge", signin.ErrAttempt, func(t *testing.T, e *env, account uuid.UUID, a *passkeytest.Authenticator) error {
			options, token, _ := e.svc.BeginLogin(t.Context())
			e.clk.Advance(signin.CeremonyLifetime + time.Second)
			_, _, err := e.svc.FinishLogin(t.Context(), token, a.Assert(options, 1, handleOf(account)))
			return err
		}},
		{"reused challenge", signin.ErrAttempt, func(t *testing.T, e *env, account uuid.UUID, a *passkeytest.Authenticator) error {
			options, token, _ := e.svc.BeginLogin(t.Context())
			body := a.Assert(options, 1, handleOf(account))
			if _, _, err := e.svc.FinishLogin(t.Context(), token, body); err != nil {
				t.Fatal(err)
			}
			_, _, err := e.svc.FinishLogin(t.Context(), token, body)
			return err
		}},
		{"another browser", signin.ErrAttempt, func(t *testing.T, e *env, account uuid.UUID, a *passkeytest.Authenticator) error {
			options, _, _ := e.svc.BeginLogin(t.Context())
			_, other, _ := e.svc.BeginLogin(t.Context())
			_, _, err := e.svc.FinishLogin(t.Context(), other, a.Assert(options, 1, handleOf(account)))
			return err
		}},
		{"a registration ceremony", signin.ErrAttempt, func(t *testing.T, e *env, account uuid.UUID, a *passkeytest.Authenticator) error {
			options, token, _ := e.svc.BeginRegistration(t.Context(), account)
			_, _, err := e.svc.FinishLogin(t.Context(), token, a.Assert(options, 1, handleOf(account)))
			return err
		}},
		{"disabled account", signin.ErrNotAllowed, func(t *testing.T, e *env, account uuid.UUID, a *passkeytest.Authenticator) error {
			if _, err := e.owner.Exec(t.Context(), "UPDATE accounts SET state = 'disabled'"); err != nil {
				t.Fatal(err)
			}
			_, _, err := login(t, e, a, 1, handleOf(account))
			return err
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			e := passkeyEnv(t)
			account := e.register(t, signin.ProviderGoogle, "g-1", "anna@example.org")
			a := addPasskey(t, e, account)
			accounts, identities, sessions, audit := e.count(t, "accounts"), e.count(t, "identities"), e.count(t, "sessions"), e.count(t, "audit_events")
			if err := tc.run(t, e, account, a); !errors.Is(err, tc.want) {
				t.Errorf("error = %v, want %v", err, tc.want)
			}
			// A login writes nothing but, at most, the session of an earlier step of the test.
			if got := e.count(t, "accounts"); got != accounts {
				t.Errorf("accounts = %d, want %d", got, accounts)
			}
			if got := e.count(t, "identities"); got != identities {
				t.Errorf("identities = %d, want %d", got, identities)
			}
			if got := e.count(t, "audit_events"); got != audit {
				t.Errorf("audit entries = %d, want %d", got, audit)
			}
			wantSessions := sessions
			if tc.name == "reused challenge" {
				wantSessions++
			}
			if got := e.count(t, "sessions"); got != wantSessions {
				t.Errorf("sessions = %d, want %d", got, wantSessions)
			}
		})
	}
}

func TestLoginWithAnUnknownCredentialWritesNothing(t *testing.T) {
	t.Parallel()

	e := passkeyEnv(t)
	e.register(t, signin.ProviderGoogle, "g-1", "anna@example.org")
	before := map[string]int{}
	tables := []string{"accounts", "identities", "passkey_credentials", "sessions", "audit_events", "invitations", "organizations"}
	for _, table := range tables {
		before[table] = e.count(t, table)
	}
	// Even a person who holds a valid invitation does not register with a passkey.
	e.invite(t, "new@example.org")
	before["invitations"]++
	if _, _, err := login(t, e, passkeytest.New(t), 1, handleOf(uuid.New())); !errors.Is(err, signin.ErrAttempt) {
		t.Fatalf("error = %v, want ErrAttempt", err)
	}
	for _, table := range tables {
		if got := e.count(t, table); got != before[table] {
			t.Errorf("%s = %d, want %d", table, got, before[table])
		}
	}
}

func TestLoginCounter(t *testing.T) {
	t.Parallel()

	t.Run("a counter that stays at 0 is accepted", func(t *testing.T) {
		t.Parallel()
		e := passkeyEnv(t)
		account := e.register(t, signin.ProviderGoogle, "g-1", "anna@example.org")
		a := addPasskey(t, e, account)
		for range 2 {
			if _, _, err := login(t, e, a, 0, handleOf(account)); err != nil {
				t.Fatalf("login with counter 0: %v", err)
			}
		}
	})

	for _, tc := range []struct {
		name  string
		count uint32
	}{{"the same counter", 5}, {"a lower counter", 3}, {"a counter of 0 after 5", 0}} {
		t.Run(tc.name+" is rejected and audited", func(t *testing.T) {
			t.Parallel()
			e := passkeyEnv(t)
			account := e.register(t, signin.ProviderGoogle, "g-1", "anna@example.org")
			a := addPasskey(t, e, account)
			if _, _, err := login(t, e, a, 5, handleOf(account)); err != nil {
				t.Fatalf("first login: %v", err)
			}
			sessions := e.count(t, "sessions")
			if _, _, err := login(t, e, a, tc.count, handleOf(account)); !errors.Is(err, signin.ErrCounterRegression) {
				t.Fatalf("error = %v, want ErrCounterRegression", err)
			}
			if got := e.count(t, "sessions"); got != sessions {
				t.Errorf("sessions = %d, want %d", got, sessions)
			}
			if got := e.count(t, "passkey_credentials"); got != 1 {
				t.Errorf("credentials = %d, want 1 (the credential is kept)", got)
			}
			audit := e.audit(t)
			if last := audit[len(audit)-1]; last != "identity.passkey_counter_rejected" {
				t.Errorf("audit = %v, want the counter entry last", audit)
			}
			var subjectType string
			if err := e.owner.QueryRow(t.Context(), `SELECT subject_type FROM audit_events WHERE action = 'identity.passkey_counter_rejected'`).Scan(&subjectType); err != nil || subjectType != "identity" {
				t.Errorf("subject type = %q, %v", subjectType, err)
			}
			var stored int64
			if err := e.owner.QueryRow(t.Context(), `SELECT sign_count FROM passkey_credentials`).Scan(&stored); err != nil || stored != 5 {
				t.Errorf("stored count = %d, %v, want 5", stored, err)
			}
		})
	}

	t.Run("a counter above the stored one is accepted", func(t *testing.T) {
		t.Parallel()
		e := passkeyEnv(t)
		account := e.register(t, signin.ProviderGoogle, "g-1", "anna@example.org")
		a := addPasskey(t, e, account)
		for _, n := range []uint32{1, 2, 10} {
			if _, _, err := login(t, e, a, n, handleOf(account)); err != nil {
				t.Fatalf("login with %d: %v", n, err)
			}
		}
	})
}

func TestRemovingAPasskeyDeletesItsCredential(t *testing.T) {
	t.Parallel()

	e := passkeyEnv(t)
	account := e.register(t, signin.ProviderGoogle, "g-1", "anna@example.org")
	a := addPasskey(t, e, account)
	var id uuid.UUID
	if err := e.owner.QueryRow(t.Context(), `SELECT identity_id FROM passkey_credentials`).Scan(&id); err != nil {
		t.Fatal(err)
	}
	if err := e.svc.RemoveIdentity(t.Context(), account, id); err != nil {
		t.Fatalf("RemoveIdentity: %v", err)
	}
	if got := e.count(t, "passkey_credentials"); got != 0 {
		t.Errorf("credentials = %d, want 0", got)
	}
	// The passkey no longer signs in.
	if _, _, err := login(t, e, a, 1, handleOf(account)); !errors.Is(err, signin.ErrAttempt) {
		t.Errorf("login after removal = %v, want ErrAttempt", err)
	}
}

func TestTheLastIdentityMayNotBeAPasskey(t *testing.T) {
	t.Parallel()

	e := passkeyEnv(t)
	account := e.register(t, signin.ProviderGoogle, "g-1", "anna@example.org")
	addPasskey(t, e, account)
	page, err := e.svc.ListIdentities(t.Context(), account, 10, nil)
	if err != nil || len(page.Items) != 2 {
		t.Fatalf("ListIdentities = %+v, %v", page, err)
	}
	if err := e.svc.RemoveIdentity(t.Context(), account, page.Items[0].ID); err != nil {
		t.Fatalf("remove the Google identity: %v", err)
	}
	if err := e.svc.RemoveIdentity(t.Context(), account, page.Items[1].ID); !errors.Is(err, signin.ErrLastIdentity) {
		t.Errorf("remove the last passkey = %v, want ErrLastIdentity", err)
	}
}

func TestExpiredCeremoniesAreDeletedOnTheNextStart(t *testing.T) {
	t.Parallel()

	e := passkeyEnv(t)
	if _, _, err := e.svc.BeginLogin(t.Context()); err != nil {
		t.Fatal(err)
	}
	e.clk.Advance(signin.CeremonyLifetime + time.Second)
	if _, _, err := e.svc.BeginLogin(t.Context()); err != nil {
		t.Fatal(err)
	}
	if got := e.count(t, "passkey_ceremonies"); got != 1 {
		t.Errorf("ceremonies = %d, want 1", got)
	}
}

// A failure of the database is an error of the server, not a refusal of the passkey.
func TestLoginDatabaseErrorIsNotARefusal(t *testing.T) {
	t.Parallel()

	e := passkeyEnv(t)
	account := e.register(t, signin.ProviderGoogle, "g-1", "anna@example.org")
	a := addPasskey(t, e, account)
	options, token, err := e.svc.BeginLogin(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	if _, err := e.owner.Exec(t.Context(), "DROP TABLE passkey_credentials"); err != nil {
		t.Fatal(err)
	}
	_, _, err = e.svc.FinishLogin(t.Context(), token, a.Assert(options, 1, handleOf(account)))
	if err == nil || errors.Is(err, signin.ErrAttempt) {
		t.Errorf("error = %v, want a database error", err)
	}
}
