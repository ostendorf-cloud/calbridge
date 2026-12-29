// SPDX-License-Identifier: Elastic-2.0

package httpserver_test

import (
	"bytes"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/ostendorf-cloud/calbridge/internal/api/gen"
	"github.com/ostendorf-cloud/calbridge/internal/db/dbtest"
	"github.com/ostendorf-cloud/calbridge/internal/signin/passkeytest"
)

func (e *authEnv) sharedWrite(t *testing.T, method, path string, body []byte, session, binding *http.Cookie, status int) *httptest.ResponseRecorder {
	t.Helper()
	r := httptest.NewRequestWithContext(t.Context(), method, "/auth/v1/"+path, bytes.NewReader(body))
	r.Host = apiHost
	r.Header.Set("Origin", appURL)
	r.Header.Set("Content-Type", "application/json")
	if session != nil {
		dbtest.AddSession(r, session)
	}
	if binding != nil {
		r.AddCookie(binding)
	}
	w := httptest.NewRecorder()
	e.h.ServeHTTP(w, r)
	if w.Code != status {
		t.Fatalf("%s = %d, want %d", path, w.Code, status)
	}
	return w
}

func TestSharedPasskey(t *testing.T) {
	e := newAuthEnv(t)
	s := e.personSession(t, "owner@example.org", "Owner")
	me := decode[gen.Me](t, e.req("GET", "/v1/me", nil, s))
	a := passkeytest.New(t)
	a.Origin = appURL
	const reg = "accounts/current/passkeys/registration/"
	const login = "sessions/passkeys/"
	const binding = "__Host-calbridge_keys"
	start := e.sharedWrite(t, "POST", reg+"begin", nil, s, nil, 200)
	if !bytes.Contains(start.Body.Bytes(), []byte(`"userVerification":"required"`)) || !bytes.Contains(start.Body.Bytes(), []byte(`"residentKey":"required"`)) {
		t.Fatal("missing registration requirements")
	}
	body := a.Register(start.Body.Bytes())
	e.sharedWrite(t, "POST", reg+"finish", body, s, cookieNamed(start, binding), 201)
	assert := func(counter uint32, status int) *httptest.ResponseRecorder {
		t.Helper()
		begin := e.sharedWrite(t, "POST", login+"begin", nil, nil, nil, 200)
		return e.sharedWrite(t, "POST", login+"finish", a.Assert(begin.Body.Bytes(), counter, me.Id[:]), nil, cookieNamed(begin, binding), status)
	}
	granted := assert(1, 200)
	current := cookieNamed(granted, "__Host-calbridge_session")
	if current == nil || !current.Secure || !current.HttpOnly || current.Domain != "" {
		t.Fatal("unsafe session cookie")
	}
	if got := decode[gen.Me](t, e.req("GET", "/v1/me", nil, current)); got.Id != me.Id || got.PersonalOrganizationId != me.PersonalOrganizationId {
		t.Fatal("changed owner")
	}
	assert(1, 401)
	a.SkipUserVerification = true
	assert(2, 401)
	a.SkipUserVerification = false
	a.BadSignature = true
	assert(2, 401)
	a.BadSignature = false
	assert(2, 200)
	var n int
	if err := e.owner(t).QueryRow(t.Context(), "SELECT count(*) FROM public.audit_events WHERE action='identity.passkey_counter_rejected' AND actor_account_id=$1", me.Id).Scan(&n); err != nil || n != 1 {
		t.Fatalf("counter refusals %d: %v", n, err)
	}
}

func TestSharedLogoutAndExpiry(t *testing.T) {
	e := newAuthEnv(t)
	s := e.personSession(t, "owner@example.org", "Owner")
	e.sharedWrite(t, "DELETE", "sessions/current", nil, s, nil, 204)
	if got := e.req("GET", "/v1/me", nil, s); got.Code != 401 {
		t.Fatal(got.Code)
	}
	s = e.personSession(t, "other@example.org", "Other")
	if _, err := e.owner(t).Exec(t.Context(), "UPDATE accounts_go.sessions SET created_at=now()-interval '31 days',expires_at=now()-interval '1 day'"); err != nil {
		t.Fatal(err)
	}
	if got := e.req("GET", "/v1/me", nil, s); got.Code != 401 {
		t.Fatal(got.Code)
	}
}
