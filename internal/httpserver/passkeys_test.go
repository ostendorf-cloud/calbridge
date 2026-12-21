// SPDX-License-Identifier: Elastic-2.0

package httpserver_test

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/google/uuid"

	"github.com/ostendorf-cloud/calbridge/internal/api/gen"
	"github.com/ostendorf-cloud/calbridge/internal/httpserver"
	"github.com/ostendorf-cloud/calbridge/internal/signin"
	"github.com/ostendorf-cloud/calbridge/internal/signin/passkeytest"
)

// withPasskeys turns the passkeys on for the host of appURL.
func withPasskeys(t *testing.T) authOption {
	return func(o *httpserver.Options) {
		w, err := signin.NewWebAuthn(appURL, []string{appURL})
		if err != nil {
			t.Fatal(err)
		}
		o.SignIn.WebAuthn = w
	}
}

// post sends a JSON POST with an allowed Origin.
func (e *authEnv) post(target string, body []byte, cookies ...*http.Cookie) *httptest.ResponseRecorder {
	r := httptest.NewRequestWithContext(context.Background(), http.MethodPost, target, strings.NewReader(string(body)))
	r.Host = apiHost
	r.RemoteAddr = "192.0.2.10:4444"
	r.Header.Set("Origin", appURL)
	if body != nil {
		r.Header.Set("Content-Type", "application/json")
	}
	for _, c := range cookies {
		r.AddCookie(c)
	}
	rec := httptest.NewRecorder()
	e.h.ServeHTTP(rec, r)
	return rec
}

func newAuthenticator(t *testing.T) *passkeytest.Authenticator {
	a := passkeytest.New(t)
	a.Origin = appURL
	return a
}

// addPasskey runs the registration of the authenticator with the session.
func (e *authEnv) addPasskey(t *testing.T, a *passkeytest.Authenticator, session *http.Cookie) {
	t.Helper()
	start := e.post("/v1/me/passkeys/registration", nil, session)
	if start.Code != http.StatusOK {
		t.Fatalf("registration start: %d %s", start.Code, start.Body)
	}
	finish := e.post("/v1/me/passkeys/registration/finish", a.Register(start.Body.Bytes()), session, cookieNamed(start, httpserver.PasskeyCookie))
	if finish.Code != http.StatusCreated {
		t.Fatalf("registration finish: %d %s", finish.Code, finish.Body)
	}
}

// loginStart begins a sign-in and returns the options and the cookie of the ceremony.
func (e *authEnv) loginStart(t *testing.T, cookies ...*http.Cookie) ([]byte, *http.Cookie) {
	t.Helper()
	rec := e.post("/v1/auth/passkey/start", nil, cookies...)
	if rec.Code != http.StatusOK {
		t.Fatalf("login start: %d %s", rec.Code, rec.Body)
	}
	return rec.Body.Bytes(), cookieNamed(rec, httpserver.PasskeyCookie)
}

func wantSigninFailed(t *testing.T, rec *httptest.ResponseRecorder) {
	t.Helper()
	if rec.Code != http.StatusUnauthorized {
		t.Fatalf("status = %d, want 401: %s", rec.Code, rec.Body)
	}
	var p gen.Problem
	if err := json.Unmarshal(rec.Body.Bytes(), &p); err != nil || p.Code != gen.ErrorCodeSigninFailed {
		t.Errorf("problem = %+v, %v, want signin_failed", p, err)
	}
	if c := cookieNamed(rec, httpserver.SessionCookie); c != nil {
		t.Error("a failed sign-in set a session cookie")
	}
	if c := cookieNamed(rec, httpserver.PasskeyCookie); c == nil || c.MaxAge >= 0 {
		t.Errorf("the cookie of the ceremony is not cleared: %+v", c)
	}
}

func TestPasskeyRegistrationNeedsASession(t *testing.T) {
	t.Parallel()

	e := newAuthEnv(t, withPasskeys(t))
	for _, target := range []string{"/v1/me/passkeys/registration", "/v1/me/passkeys/registration/finish"} {
		var body []byte
		if strings.HasSuffix(target, "finish") {
			body = []byte(`{}`)
		}
		if rec := e.post(target, body); rec.Code != http.StatusUnauthorized {
			t.Errorf("POST %s without a session = %d, want 401", target, rec.Code)
		}
	}
}

func TestPasskeyRoutesNeedAnAllowedOrigin(t *testing.T) {
	t.Parallel()

	e := newAuthEnv(t, withPasskeys(t))
	for _, target := range []string{"/v1/auth/passkey/start", "/v1/auth/passkey/finish", "/v1/me/passkeys/registration"} {
		rec := e.req(http.MethodPost, target, http.Header{"Origin": {"https://evil.example.com"}})
		if rec.Code != http.StatusForbidden {
			t.Errorf("POST %s from a foreign origin = %d, want 403", target, rec.Code)
		}
	}
}

func TestPasskeyRegistrationAndSignIn(t *testing.T) {
	t.Parallel()

	e := newAuthEnv(t, withPasskeys(t))
	session := e.signIn(t, e.invite(t, "anna@example.org"))
	a := newAuthenticator(t)

	start := e.post("/v1/me/passkeys/registration", nil, session)
	if start.Code != http.StatusOK {
		t.Fatalf("registration start: %d %s", start.Code, start.Body)
	}
	cookie := cookieNamed(start, httpserver.PasskeyCookie)
	if cookie == nil || !cookie.Secure || !cookie.HttpOnly || cookie.Path != "/" || cookie.MaxAge != 300 {
		t.Errorf("ceremony cookie = %+v", cookie)
	}
	var options struct {
		PublicKey map[string]any `json:"publicKey"`
	}
	if err := json.Unmarshal(start.Body.Bytes(), &options); err != nil || options.PublicKey["challenge"] == nil {
		t.Errorf("options = %s, %v", start.Body, err)
	}
	if got := start.Header().Get("Cache-Control"); got != "no-store" {
		t.Errorf("Cache-Control = %q, want no-store", got)
	}

	finish := e.post("/v1/me/passkeys/registration/finish", a.Register(start.Body.Bytes()), session, cookie)
	if finish.Code != http.StatusCreated {
		t.Fatalf("registration finish: %d %s", finish.Code, finish.Body)
	}
	if c := cookieNamed(finish, httpserver.PasskeyCookie); c == nil || c.MaxAge >= 0 {
		t.Errorf("ceremony cookie after the finish = %+v, want cleared", c)
	}
	var added gen.Identity
	if err := json.Unmarshal(finish.Body.Bytes(), &added); err != nil || added.Provider != "passkey" || added.Email != "" {
		t.Fatalf("identity = %+v, %v", added, err)
	}
	listed := e.identities(t, "", session)
	if len(listed.Items) != 2 || listed.Items[1].Id != added.Id {
		t.Errorf("identities = %+v", listed.Items)
	}

	// The sign-in: the old session ends and a new one begins.
	opts, ceremony := e.loginStart(t, session)
	if ceremony == nil || ceremony.MaxAge != 300 {
		t.Errorf("sign-in cookie = %+v", ceremony)
	}
	var me gen.Me
	rec := e.req(http.MethodGet, "/v1/me", nil, session)
	if err := json.Unmarshal(rec.Body.Bytes(), &me); err != nil {
		t.Fatal(err)
	}
	done := e.post("/v1/auth/passkey/finish", a.Assert(opts, 1, handleOf(me.Id)), session, ceremony)
	if done.Code != http.StatusNoContent {
		t.Fatalf("sign-in finish: %d %s", done.Code, done.Body)
	}
	fresh := cookieNamed(done, httpserver.SessionCookie)
	if fresh == nil || fresh.Value == "" || fresh.Value == session.Value || !fresh.Secure || !fresh.HttpOnly {
		t.Fatalf("session cookie = %+v", fresh)
	}
	if c := cookieNamed(done, httpserver.PasskeyCookie); c == nil || c.MaxAge >= 0 {
		t.Errorf("ceremony cookie after the sign-in = %+v, want cleared", c)
	}
	if got := e.req(http.MethodGet, "/v1/me", nil, session).Code; got != http.StatusUnauthorized {
		t.Errorf("the old session = %d, want 401", got)
	}
	if got := e.req(http.MethodGet, "/v1/me", nil, fresh).Code; got != http.StatusOK {
		t.Errorf("the new session = %d, want 200", got)
	}
}

func handleOf(id uuid.UUID) []byte { return id[:] }

func TestPasskeyRegistrationFailures(t *testing.T) {
	t.Parallel()

	e := newAuthEnv(t, withPasskeys(t))
	session := e.signIn(t, e.invite(t, "anna@example.org"))
	a := newAuthenticator(t)
	start := e.post("/v1/me/passkeys/registration", nil, session)
	options := start.Body.Bytes()
	cookie := cookieNamed(start, httpserver.PasskeyCookie)

	check := func(name string, rec *httptest.ResponseRecorder, status int, code gen.ErrorCode) {
		t.Helper()
		var p gen.Problem
		if err := json.Unmarshal(rec.Body.Bytes(), &p); rec.Code != status || err != nil || p.Code != code {
			t.Errorf("%s: %d %s, want %d %s", name, rec.Code, rec.Body, status, code)
		}
		if c := cookieNamed(rec, httpserver.PasskeyCookie); c == nil || c.MaxAge >= 0 {
			t.Errorf("%s: the cookie of the ceremony is not cleared", name)
		}
	}
	check("no cookie", e.post("/v1/me/passkeys/registration/finish", a.Register(options), session), http.StatusBadRequest, gen.ErrorCodePasskeyInvalid)
	// The ceremony is gone after one use, even a failed one.
	bad := newAuthenticator(t)
	bad.Origin = "https://evil.example.com"
	check("wrong origin", e.post("/v1/me/passkeys/registration/finish", bad.Register(options), session, cookie), http.StatusBadRequest, gen.ErrorCodePasskeyInvalid)
	check("used", e.post("/v1/me/passkeys/registration/finish", a.Register(options), session, cookie), http.StatusBadRequest, gen.ErrorCodePasskeyInvalid)
	if got := e.identities(t, "", session); len(got.Items) != 1 {
		t.Errorf("identities = %d, want 1", len(got.Items))
	}

	// The credential of another account is a conflict.
	bobSession := e.signInMicrosoft(t, e.invite(t, "anna@work.example"))
	e.addPasskey(t, a, session)
	start2 := e.post("/v1/me/passkeys/registration", nil, bobSession)
	clone := newAuthenticator(t)
	clone.CredentialID = a.CredentialID
	check("credential of another account", e.post("/v1/me/passkeys/registration/finish", clone.Register(start2.Body.Bytes()), bobSession, cookieNamed(start2, httpserver.PasskeyCookie)), http.StatusConflict, gen.ErrorCodeIdentityInUse)
}

// Every failure of the sign-in is the same answer: the contract does not say whether the passkey
// is known.
func TestPasskeySignInFailuresAreAllTheSame(t *testing.T) {
	t.Parallel()

	e := newAuthEnv(t, withPasskeys(t))
	session := e.signIn(t, e.invite(t, "anna@example.org"))
	a := newAuthenticator(t)
	e.addPasskey(t, a, session)
	var me gen.Me
	_ = json.Unmarshal(e.req(http.MethodGet, "/v1/me", nil, session).Body.Bytes(), &me)

	var bodies []string
	run := func(name string, rec *httptest.ResponseRecorder) {
		t.Helper()
		wantSigninFailed(t, rec)
		var p gen.Problem
		_ = json.Unmarshal(rec.Body.Bytes(), &p)
		bodies = append(bodies, p.Title+"|"+string(p.Code))
		t.Logf("%s: ok", name)
	}

	opts, ceremony := e.loginStart(t)
	run("unknown credential", e.post("/v1/auth/passkey/finish", newAuthenticator(t).Assert(opts, 1, handleOf(me.Id)), ceremony))

	opts, ceremony = e.loginStart(t)
	bad := newAuthenticator(t)
	bad.CredentialID, bad.Key = a.CredentialID, a.Key
	bad.BadSignature = true
	run("bad signature", e.post("/v1/auth/passkey/finish", bad.Assert(opts, 1, handleOf(me.Id)), ceremony))

	opts, ceremony = e.loginStart(t)
	run("foreign user handle", e.post("/v1/auth/passkey/finish", a.Assert(opts, 1, handleOf(uuid.New())), ceremony))

	opts, _ = e.loginStart(t)
	run("no cookie", e.post("/v1/auth/passkey/finish", a.Assert(opts, 1, handleOf(me.Id))))

	_, ceremony = e.loginStart(t)
	run("not a credential", e.post("/v1/auth/passkey/finish", []byte(`{"id":"x"}`), ceremony))

	opts, ceremony = e.loginStart(t)
	if rec := e.post("/v1/auth/passkey/finish", a.Assert(opts, 5, handleOf(me.Id)), ceremony); rec.Code != http.StatusNoContent {
		t.Fatalf("a good sign-in = %d %s", rec.Code, rec.Body)
	}
	opts, ceremony = e.loginStart(t)
	run("counter regression", e.post("/v1/auth/passkey/finish", a.Assert(opts, 5, handleOf(me.Id)), ceremony))

	for _, b := range bodies[1:] {
		if b != bodies[0] {
			t.Errorf("answers differ: %q and %q", b, bodies[0])
		}
	}
	// The log has no credential ID.
	if strings.Contains(e.logs.String(), a.ID()) {
		t.Error("the log holds the credential ID")
	}
}

func TestPasskeySignInOfADisabledAccountFails(t *testing.T) {
	t.Parallel()

	e := newAuthEnv(t, withPasskeys(t))
	session := e.signIn(t, e.invite(t, "anna@example.org"))
	a := newAuthenticator(t)
	e.addPasskey(t, a, session)
	var me gen.Me
	_ = json.Unmarshal(e.req(http.MethodGet, "/v1/me", nil, session).Body.Bytes(), &me)
	if _, err := e.owner(t).Exec(t.Context(), "UPDATE accounts SET state = 'disabled'"); err != nil {
		t.Fatal(err)
	}
	opts, ceremony := e.loginStart(t)
	wantSigninFailed(t, e.post("/v1/auth/passkey/finish", a.Assert(opts, 1, handleOf(me.Id)), ceremony))
}

func TestPasskeysOffAnswerNotFound(t *testing.T) {
	t.Parallel()

	e := newAuthEnv(t)
	session := e.signIn(t, e.invite(t, "anna@example.org"))
	for _, target := range []string{"/v1/auth/passkey/start", "/v1/me/passkeys/registration"} {
		if rec := e.post(target, nil, session); rec.Code != http.StatusNotFound {
			t.Errorf("POST %s = %d, want 404", target, rec.Code)
		}
	}
	if rec := e.post("/v1/auth/passkey/finish", []byte(`{}`)); rec.Code != http.StatusNotFound {
		t.Errorf("finish with passkeys off = %d, want 404", rec.Code)
	}
}

func TestPasskeyRoutesAreRateLimited(t *testing.T) {
	t.Parallel()

	e := newAuthEnv(t, withPasskeys(t), func(o *httpserver.Options) { o.AuthRateLimit = 3 })
	var codes []int
	for range 5 {
		codes = append(codes, e.post("/v1/auth/passkey/start", nil).Code)
	}
	want := []int{200, 200, 200, 429, 429}
	for i := range want {
		if codes[i] != want[i] {
			t.Fatalf("codes = %v, want %v", codes, want)
		}
	}
}
