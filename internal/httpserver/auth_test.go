// SPDX-License-Identifier: Elastic-2.0

package httpserver_test

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"net/url"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/ostendorf-cloud/calbridge/internal/api/gen"
	"github.com/ostendorf-cloud/calbridge/internal/config"
	"github.com/ostendorf-cloud/calbridge/internal/db/dbtest"
	"github.com/ostendorf-cloud/calbridge/internal/httpserver"
	"github.com/ostendorf-cloud/calbridge/internal/invitation"
	"github.com/ostendorf-cloud/calbridge/internal/mail/mailtest"
	"github.com/ostendorf-cloud/calbridge/internal/share"
	"github.com/ostendorf-cloud/calbridge/internal/signin"
	"github.com/ostendorf-cloud/calbridge/internal/signin/apple"
	"github.com/ostendorf-cloud/calbridge/internal/signin/google"
	"github.com/ostendorf-cloud/calbridge/internal/signin/microsoft"
)

const (
	appURL   = "https://app.example.com"
	apiHost  = "api.example.com"
	goodCode = "good-code-1"
)

// fakeGoogle stands in for the Google client. It checks that the server hands back the
// verifier and the nonce it made at the start.
type fakeGoogle struct {
	mu       sync.Mutex
	claims   google.Claims
	verifier string
	nonce    string
	t        *testing.T
}

func (f *fakeGoogle) AuthCodeURL(state, nonce, verifier string) string {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.nonce, f.verifier = nonce, verifier
	return "https://accounts.example.net/auth?" + url.Values{"state": {state}, "nonce": {nonce}}.Encode()
}

func (f *fakeGoogle) Exchange(_ context.Context, code, verifier, nonce string) (google.Claims, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if code != goodCode || verifier != f.verifier || nonce != f.nonce {
		return google.Claims{}, errors.New("fake: exchange refused")
	}
	return f.claims, nil
}

// fakeApple stands in for the Apple client. It checks that the server hands back the nonce it
// made at the start.
type fakeApple struct {
	mu     sync.Mutex
	claims apple.Claims
	nonce  string
}

func (f *fakeApple) AuthCodeURL(state, nonce string) string {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.nonce = nonce
	return "https://appleid.example.net/authorize?" + url.Values{"state": {state}, "nonce": {nonce}}.Encode()
}

func (f *fakeApple) Exchange(_ context.Context, code, nonce string) (apple.Claims, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if code != goodCode || nonce != f.nonce {
		return apple.Claims{}, errors.New("fake: exchange refused")
	}
	return f.claims, nil
}

type authEnv struct {
	h         http.Handler
	pool      *pgxpool.Pool
	inv       *invitation.Service
	google    *fakeGoogle
	microsoft *fakeMicrosoft
	apple     *fakeApple
	logs      *bytes.Buffer
	now       *time.Time
	mail      *mailtest.Recorder
	// url is the address of the database as its owner.
	url string
}

// owner opens a pool as the owner of the tables, for changes the API role may not make.
func (e *authEnv) owner(t *testing.T) *pgxpool.Pool {
	t.Helper()
	pool, err := pgxpool.New(t.Context(), e.url)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(pool.Close)
	return pool
}

type authOption func(*httpserver.Options)

func newAuthEnv(t *testing.T, opts ...authOption) *authEnv {
	t.Helper()
	url := dbtest.NewMigrated(t)
	pool, err := pgxpool.New(t.Context(), dbtest.APIURL(url))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(pool.Close)
	inv := &invitation.Service{Pool: pool}
	fg := &fakeGoogle{t: t, claims: google.Claims{Subject: "sub-1", Email: "anna@example.org", Name: "Anna Muster", Locale: "en"}}
	fm := &fakeMicrosoft{claims: microsoft.Claims{Subject: "m-1", Email: "anna@work.example", Name: "Anna Muster"}}
	fa := &fakeApple{claims: apple.Claims{Subject: "apple-1", Email: "anna@example.org"}}
	logs := &bytes.Buffer{}
	now := time.Date(2026, 12, 20, 12, 0, 0, 0, time.UTC)
	recorder := &mailtest.Recorder{}
	o := httpserver.Options{
		Logger:         slog.New(slog.NewJSONHandler(&syncWriter{w: logs}, &slog.HandlerOptions{Level: slog.LevelDebug})),
		Database:       pool,
		AllowedOrigins: []string{appURL},
		AllowedHosts:   []string{apiHost},
		SignIn:         &signin.Service{Pool: pool, Invitations: inv},
		Shares: &share.Service{
			Pool: pool, Limits: config.ShareLimits{MaxOpenOffers: 2, MaxAccepted: 20, MaxOffersPerDay: 50, OfferTTL: 14 * 24 * time.Hour},
			Mail: recorder, AppURL: appURL,
		},
		Google:    fg,
		Microsoft: fm,
		Apple:     fa,
		AppURL:    appURL,
		Now:       func() time.Time { return now },
	}
	for _, opt := range opts {
		opt(&o)
	}
	h, err := httpserver.New(o)
	if err != nil {
		t.Fatal(err)
	}
	return &authEnv{h: h, pool: pool, inv: inv, google: fg, microsoft: fm, apple: fa, logs: logs, now: &now, mail: recorder, url: url}
}

// syncWriter makes a buffer safe for the log lines of concurrent requests.
type syncWriter struct {
	mu sync.Mutex
	w  *bytes.Buffer
}

func (s *syncWriter) Write(p []byte) (int, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.w.Write(p)
}

// req sends a request to the handler with the given cookies.
func (e *authEnv) req(method, target string, header http.Header, cookies ...*http.Cookie) *httptest.ResponseRecorder {
	r := httptest.NewRequestWithContext(context.Background(), method, target, nil)
	r.Host = apiHost
	r.RemoteAddr = "192.0.2.10:4444"
	for k, v := range header {
		r.Header[k] = v
	}
	for _, c := range cookies {
		r.AddCookie(c)
	}
	rec := httptest.NewRecorder()
	e.h.ServeHTTP(rec, r)
	return rec
}

func cookieNamed(rec *httptest.ResponseRecorder, name string) *http.Cookie {
	for _, c := range rec.Result().Cookies() {
		if c.Name == name {
			return c
		}
	}
	return nil
}

func (e *authEnv) invite(t *testing.T, email string) string {
	t.Helper()
	c, err := e.inv.Create(t.Context(), email, "", 0)
	if err != nil {
		t.Fatal(err)
	}
	return c.Token
}

// start begins a sign-in and returns the cookie of the browser and the state.
func (e *authEnv) start(t *testing.T, invitationToken string) (*http.Cookie, string) {
	t.Helper()
	target := "/v1/auth/google/start"
	if invitationToken != "" {
		target += "?invitation=" + invitationToken
	}
	rec := e.req(http.MethodGet, target, nil)
	if rec.Code != http.StatusFound {
		t.Fatalf("start: status = %d: %s", rec.Code, rec.Body)
	}
	loc, err := url.Parse(rec.Header().Get("Location"))
	if err != nil {
		t.Fatal(err)
	}
	return cookieNamed(rec, httpserver.AttemptCookie), loc.Query().Get("state")
}

func (e *authEnv) callback(code, state string, cookies ...*http.Cookie) *httptest.ResponseRecorder {
	q := url.Values{}
	if code != "" {
		q.Set("code", code)
	}
	if state != "" {
		q.Set("state", state)
	}
	return e.req(http.MethodGet, "/v1/auth/google/callback?"+q.Encode(), nil, cookies...)
}

// signIn runs the whole flow and returns the session cookie.
func (e *authEnv) signIn(t *testing.T, invitationToken string) *http.Cookie {
	t.Helper()
	browser, state := e.start(t, invitationToken)
	rec := e.callback(goodCode, state, browser)
	if got := rec.Header().Get("Location"); got != appURL+"/" {
		t.Fatalf("callback: Location = %q", got)
	}
	session := cookieNamed(rec, httpserver.SessionCookie)
	if session == nil {
		t.Fatal("callback set no session cookie")
	}
	return session
}

func wantError(t *testing.T, rec *httptest.ResponseRecorder, code gen.SigninError) {
	t.Helper()
	want := appURL + "/sign-in?error=" + string(code)
	if rec.Code != http.StatusFound || rec.Header().Get("Location") != want {
		t.Errorf("answer = %d %q, want 302 %q", rec.Code, rec.Header().Get("Location"), want)
	}
	if c := cookieNamed(rec, httpserver.SessionCookie); c != nil {
		t.Errorf("a failed sign-in set a session cookie")
	}
}

func TestStartSetsTheAttemptCookieAndRedirects(t *testing.T) {
	t.Parallel()

	e := newAuthEnv(t)
	rec := e.req(http.MethodGet, "/v1/auth/google/start", nil)
	if rec.Code != http.StatusFound {
		t.Fatalf("status = %d", rec.Code)
	}
	loc, err := url.Parse(rec.Header().Get("Location"))
	if err != nil || loc.Host != "accounts.example.net" || loc.Query().Get("state") == "" || loc.Query().Get("nonce") == "" {
		t.Errorf("Location = %q, %v", rec.Header().Get("Location"), err)
	}
	c := cookieNamed(rec, httpserver.AttemptCookie)
	if c == nil {
		t.Fatal("no attempt cookie")
	}
	wantFlags(t, c, 600)
	if strings.Contains(c.Value, loc.Query().Get("state")) {
		t.Error("the cookie holds the state")
	}
	if got := rec.Header().Get("Cache-Control"); got != "no-store" {
		t.Errorf("Cache-Control = %q", got)
	}
}

func wantFlags(t *testing.T, c *http.Cookie, maxAge int) {
	t.Helper()
	if c.Path != "/" || c.Domain != "" || !c.Secure || !c.HttpOnly || c.SameSite != http.SameSiteLaxMode || c.MaxAge != maxAge {
		t.Errorf("cookie %s = %+v, want Path=/, no Domain, Secure, HttpOnly, SameSite=Lax, Max-Age=%d", c.Name, c, maxAge)
	}
	if !strings.HasPrefix(c.Name, "__Host-") {
		t.Errorf("cookie %q has no __Host- prefix", c.Name)
	}
}

func TestSignInFlow(t *testing.T) {
	t.Parallel()

	e := newAuthEnv(t)
	token := e.invite(t, "anna@example.org")
	browser, state := e.start(t, token)

	rec := e.callback(goodCode, state, browser)
	if rec.Code != http.StatusFound || rec.Header().Get("Location") != appURL+"/" {
		t.Fatalf("callback = %d %q", rec.Code, rec.Header().Get("Location"))
	}
	session := cookieNamed(rec, httpserver.SessionCookie)
	if session == nil {
		t.Fatal("no session cookie")
	}
	wantFlags(t, session, int(signin.SessionLifetime.Seconds()))
	cleared := cookieNamed(rec, httpserver.AttemptCookie)
	if cleared == nil || cleared.MaxAge >= 0 {
		t.Errorf("the attempt cookie is not cleared: %+v", cleared)
	}

	me := e.req(http.MethodGet, "/v1/me", nil, session)
	if me.Code != http.StatusOK {
		t.Fatalf("/v1/me = %d: %s", me.Code, me.Body)
	}
	var got gen.Me
	if err := json.Unmarshal(me.Body.Bytes(), &got); err != nil {
		t.Fatal(err)
	}
	if got.DisplayName != "Anna Muster" || got.Locale != "en" || got.Id == uuid.Nil || got.PersonalOrganizationId == uuid.Nil {
		t.Errorf("me = %+v", got)
	}

	// A second sign-in of the registered person needs no invitation.
	if again := e.signIn(t, ""); again.Value == session.Value {
		t.Error("a second sign-in reused the session token")
	}

	// The log holds results and IDs, never a code, a token or an address.
	for _, secret := range []string{goodCode, state, session.Value, browser.Value, token, "anna@example.org"} {
		if strings.Contains(e.logs.String(), secret) {
			t.Errorf("the log shows %q", secret)
		}
	}
}

func TestCallbackFailures(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name string
		run  func(t *testing.T, e *authEnv) *httptest.ResponseRecorder
	}{
		{"no attempt cookie", func(t *testing.T, e *authEnv) *httptest.ResponseRecorder {
			_, state := e.start(t, "")
			return e.callback(goodCode, state)
		}},
		{"foreign state", func(t *testing.T, e *authEnv) *httptest.ResponseRecorder {
			browser, _ := e.start(t, "")
			_, other := e.start(t, "")
			return e.callback(goodCode, other, browser)
		}},
		{"no code", func(t *testing.T, e *authEnv) *httptest.ResponseRecorder {
			browser, state := e.start(t, "")
			return e.callback("", state, browser)
		}},
		{"google error", func(t *testing.T, e *authEnv) *httptest.ResponseRecorder {
			browser, state := e.start(t, "")
			return e.req(http.MethodGet, "/v1/auth/google/callback?error=access_denied&state="+state, nil, browser)
		}},
		{"refused code", func(t *testing.T, e *authEnv) *httptest.ResponseRecorder {
			browser, state := e.start(t, "")
			return e.callback("other-code", state, browser)
		}},
		{"replay", func(t *testing.T, e *authEnv) *httptest.ResponseRecorder {
			browser, state := e.start(t, e.invite(t, "anna@example.org"))
			if rec := e.callback(goodCode, state, browser); rec.Code != http.StatusFound || cookieNamed(rec, httpserver.SessionCookie) == nil {
				t.Fatalf("first callback failed: %d", rec.Code)
			}
			return e.callback(goodCode, state, browser)
		}},
		{"nothing at all", func(_ *testing.T, e *authEnv) *httptest.ResponseRecorder {
			return e.req(http.MethodGet, "/v1/auth/google/callback", nil)
		}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			e := newAuthEnv(t)
			wantError(t, tt.run(t, e), gen.SigninErrorSigninFailed)
		})
	}
}

func TestCallbackMapsRefusalsToCodes(t *testing.T) {
	t.Parallel()

	other := uuid.NewString()
	_ = other
	tests := []struct {
		name  string
		setup func(t *testing.T, e *authEnv) string // returns the invitation token
		want  gen.SigninError
	}{
		{"not registered", func(*testing.T, *authEnv) string { return "" }, gen.SigninErrorNotRegistered},
		{"wrong address", func(t *testing.T, e *authEnv) string { return e.invite(t, "other@example.org") }, gen.SigninErrorInvitationEmailMismatch},
		{"unknown token", func(_ *testing.T, _ *authEnv) string {
			tok, _, _ := invitation.NewToken(zeros{})
			return tok
		}, gen.SigninErrorInvitationInvalid},
		{"email in use", func(t *testing.T, e *authEnv) string {
			e.signIn(t, e.invite(t, "anna@example.org"))
			e.google.claims.Subject = "sub-2"
			return ""
		}, gen.SigninErrorEmailInUse},
		{"disabled account", func(t *testing.T, e *authEnv) string {
			e.signIn(t, e.invite(t, "anna@example.org"))
			if _, err := e.pool.Exec(t.Context(), "UPDATE accounts SET state = 'disabled'"); err != nil {
				t.Fatal(err)
			}
			return ""
		}, gen.SigninErrorSigninFailed},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			e := newAuthEnv(t)
			token := tt.setup(t, e)
			browser, state := e.start(t, token)
			wantError(t, e.callback(goodCode, state, browser), tt.want)
		})
	}
}

type zeros struct{}

func (zeros) Read(p []byte) (int, error) { clear(p); return len(p), nil }

func TestStartWithAMalformedInvitation(t *testing.T) {
	t.Parallel()

	e := newAuthEnv(t)
	rec := e.req(http.MethodGet, "/v1/auth/google/start?invitation=nope", nil)
	wantError(t, rec, gen.SigninErrorInvitationInvalid)
	if c := cookieNamed(rec, httpserver.AttemptCookie); c != nil && c.MaxAge >= 0 {
		t.Error("an attempt cookie was set")
	}
}

func TestSignInRotatesTheSession(t *testing.T) {
	t.Parallel()

	e := newAuthEnv(t)
	old := e.signIn(t, e.invite(t, "anna@example.org"))
	browser, state := e.start(t, "")
	rec := e.callback(goodCode, state, browser, old)
	fresh := cookieNamed(rec, httpserver.SessionCookie)
	if fresh == nil || fresh.Value == old.Value {
		t.Fatalf("session cookie = %+v", fresh)
	}
	if got := e.req(http.MethodGet, "/v1/me", nil, old).Code; got != http.StatusUnauthorized {
		t.Errorf("the old session answers %d, want 401", got)
	}
	if got := e.req(http.MethodGet, "/v1/me", nil, fresh).Code; got != http.StatusOK {
		t.Errorf("the new session answers %d, want 200", got)
	}
}

func TestMeNeedsASession(t *testing.T) {
	t.Parallel()

	e := newAuthEnv(t)
	for name, cookie := range map[string]*http.Cookie{
		"none":    nil,
		"garbage": {Name: httpserver.SessionCookie, Value: "garbage"}, //nolint:gosec // A request cookie of a test, not one the server sets.
	} {
		var cookies []*http.Cookie
		if cookie != nil {
			cookies = append(cookies, cookie)
		}
		rec := e.req(http.MethodGet, "/v1/me", nil, cookies...)
		if rec.Code != http.StatusUnauthorized {
			t.Errorf("%s: status = %d, want 401", name, rec.Code)
			continue
		}
		if p := readProblem(t, rec); p.Code != gen.ErrorCodeUnauthenticated {
			t.Errorf("%s: code = %q", name, p.Code)
		}
	}
}

func TestLogout(t *testing.T) {
	t.Parallel()

	e := newAuthEnv(t)
	session := e.signIn(t, e.invite(t, "anna@example.org"))

	if got := e.req(http.MethodPost, "/v1/auth/logout", nil, session).Code; got != http.StatusForbidden {
		t.Errorf("without an Origin: status = %d, want 403", got)
	}
	if got := e.req(http.MethodPost, "/v1/auth/logout", http.Header{"Origin": {"https://evil.example.net"}}, session).Code; got != http.StatusForbidden {
		t.Errorf("foreign Origin: status = %d, want 403", got)
	}
	if got := e.req(http.MethodGet, "/v1/me", nil, session).Code; got != http.StatusOK {
		t.Fatalf("a refused logout ended the session: %d", got)
	}

	rec := e.req(http.MethodPost, "/v1/auth/logout", http.Header{"Origin": {appURL}}, session)
	if rec.Code != http.StatusNoContent {
		t.Fatalf("logout = %d", rec.Code)
	}
	if c := cookieNamed(rec, httpserver.SessionCookie); c == nil || c.MaxAge >= 0 || !c.Secure || !c.HttpOnly {
		t.Errorf("the cookie is not cleared: %+v", c)
	}
	if got := e.req(http.MethodGet, "/v1/me", nil, session).Code; got != http.StatusUnauthorized {
		t.Errorf("after logout /v1/me = %d, want 401", got)
	}
	if got := e.req(http.MethodPost, "/v1/auth/logout", http.Header{"Origin": {appURL}}).Code; got != http.StatusUnauthorized {
		t.Errorf("logout without a session = %d, want 401", got)
	}
}

// TestEveryOperationNeedsASession is the check of the web-security skill: every operation of
// the contract without `security: []` rejects a request without a session, and a writing one
// with a foreign Origin.
func TestEveryOperationNeedsASession(t *testing.T) {
	t.Parallel()

	spec, err := gen.GetSpec()
	if err != nil {
		t.Fatal(err)
	}
	e := newAuthEnv(t)
	public := map[string]bool{}
	protected := 0
	for path, item := range spec.Paths.Map() {
		for method, op := range item.Operations() {
			key := method + " " + path
			requirements := op.Security
			if requirements == nil {
				requirements = &spec.Security
			}
			if len(*requirements) == 0 {
				public[key] = true
				continue
			}
			protected++
			target := pathWithValues(path)
			if rec := e.req(method, target, http.Header{"Origin": {appURL}}); rec.Code != http.StatusUnauthorized {
				t.Errorf("%s without a session: status = %d, want 401", key, rec.Code)
			}
			switch method {
			case http.MethodPost, http.MethodPut, http.MethodPatch, http.MethodDelete:
				if rec := e.req(method, target, http.Header{"Origin": {"https://evil.example.net"}}); rec.Code != http.StatusForbidden {
					t.Errorf("%s with a foreign Origin: status = %d, want 403", key, rec.Code)
				}
			}
		}
	}
	if protected == 0 {
		t.Fatal("the contract has no protected operation")
	}
	// The exception list is short and fixed. Adding to it takes a change of this test.
	want := map[string]bool{
		"GET /healthz": true, "GET /readyz": true,
		"GET /v1/auth/providers":    true,
		"GET /v1/auth/google/start": true, "GET /v1/auth/google/callback": true,
		"GET /v1/auth/apple/start": true, "GET /v1/auth/apple/callback": true, "POST /v1/auth/apple/callback": true,
		"GET /v1/auth/oidc/start": true, "GET /v1/auth/oidc/callback": true,
		"GET /v1/auth/microsoft/start": true, "GET /v1/auth/microsoft/callback": true,
		// The webhook of Google: the channel token is its secret. See push_test.go.
		"POST /v1/push/google":    true,
		"POST /v1/push/microsoft": true,
		// The sign-in with a passkey. The ceremony cookie and the signature are its proof.
		"POST /v1/auth/passkey/start": true, "POST /v1/auth/passkey/finish": true,
		// The callback of a connect needs the session too, but answers a redirect without one.
		"GET /v1/connect/{provider}/callback": true,
	}
	if len(public) != len(want) {
		t.Errorf("public operations = %v, want %v", public, want)
	}
	for key := range want {
		if !public[key] {
			t.Errorf("%s is not public", key)
		}
	}
}

func pathWithValues(path string) string {
	for {
		start := strings.IndexByte(path, '{')
		if start < 0 {
			return path
		}
		end := strings.IndexByte(path, '}')
		path = path[:start] + uuid.NewString() + path[end+1:]
	}
}

func TestSignInProviders(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name string
		off  []string
		want string
	}{
		{"all on", nil, `{"items":["oidc","google","microsoft","apple"]}`},
		{"only Microsoft", []string{"oidc", "google", "apple"}, `{"items":["microsoft"]}`},
		{"none on", []string{"oidc", "google", "microsoft", "apple"}, `{"items":[]}`},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			e := newAuthEnv(t, func(o *httpserver.Options) {
				if !slices.Contains(tt.off, "oidc") {
					o.OIDC = &fakeOIDC{}
				}
				if slices.Contains(tt.off, "google") {
					o.Google = nil
				}
				if slices.Contains(tt.off, "microsoft") {
					o.Microsoft = nil
				}
				if slices.Contains(tt.off, "apple") {
					o.Apple = nil
				}
			})
			rec := e.req(http.MethodGet, "/v1/auth/providers", nil)
			if rec.Code != http.StatusOK || strings.TrimSpace(rec.Body.String()) != tt.want {
				t.Errorf("providers = %d %s, want %s", rec.Code, rec.Body.String(), tt.want)
			}
			for _, name := range []string{"oidc", "google", "microsoft", "apple"} {
				got := e.req(http.MethodGet, "/v1/auth/"+name+"/start", nil).Code
				if off := slices.Contains(tt.off, name); off != (got == http.StatusNotFound) {
					t.Errorf("%s: start = %d, off = %v", name, got, off)
				}
			}
		})
	}
}

func TestRateLimitOnTheSignInRoutes(t *testing.T) {
	t.Parallel()

	e := newAuthEnv(t)
	for i := range httpserver.DefaultAuthRateLimit {
		if got := e.req(http.MethodGet, "/v1/auth/google/start", nil).Code; got != http.StatusFound {
			t.Fatalf("request %d: status = %d", i+1, got)
		}
	}
	rec := e.req(http.MethodGet, "/v1/auth/google/start", nil)
	if rec.Code != http.StatusTooManyRequests {
		t.Fatalf("status = %d, want 429", rec.Code)
	}
	if p := readProblem(t, rec); p.Code != gen.ErrorCodeRateLimited {
		t.Errorf("code = %q", p.Code)
	}
	for _, path := range []string{"start", "callback"} {
		if got := e.req(http.MethodGet, "/v1/auth/oidc/"+path, nil).Code; got != http.StatusTooManyRequests {
			t.Errorf("%s: %d", path, got)
		}
	}
	// The callback shares the limit of the address, and another address has its own.
	if got := e.callback(goodCode, "x").Code; got != http.StatusTooManyRequests {
		t.Errorf("callback status = %d, want 429", got)
	}
	r := httptest.NewRequestWithContext(t.Context(), http.MethodGet, "/v1/auth/google/start", nil)
	r.Host, r.RemoteAddr = apiHost, "192.0.2.77:1"
	other := httptest.NewRecorder()
	e.h.ServeHTTP(other, r)
	if other.Code != http.StatusFound {
		t.Errorf("another address: status = %d, want 302", other.Code)
	}
	// A new window starts after a minute.
	*e.now = e.now.Add(time.Minute)
	if got := e.req(http.MethodGet, "/v1/auth/google/start", nil).Code; got != http.StatusFound {
		t.Errorf("after the window: status = %d, want 302", got)
	}
}

func TestGoogleOff(t *testing.T) {
	t.Parallel()

	e := newAuthEnv(t, func(o *httpserver.Options) { o.Google = nil })
	for _, target := range []string{"/v1/auth/google/start", "/v1/auth/google/callback?code=x&state=y"} {
		rec := e.req(http.MethodGet, target, nil)
		if rec.Code != http.StatusNotFound {
			t.Errorf("%s: status = %d, want 404", target, rec.Code)
			continue
		}
		if p := readProblem(t, rec); p.Code != gen.ErrorCodeNotFound {
			t.Errorf("%s: code = %q", target, p.Code)
		}
	}
}

func TestSignInRoutesRefuseUnboundedInput(t *testing.T) {
	t.Parallel()

	e := newAuthEnv(t)
	long := strings.Repeat("a", 3000)
	for _, target := range []string{
		"/v1/auth/google/start?invitation=" + long,
		"/v1/auth/google/callback?code=" + long,
		"/v1/auth/google/callback?state=" + long,
		"/v1/auth/google/callback?error=" + long,
	} {
		if got := e.req(http.MethodGet, target, nil).Code; got != http.StatusBadRequest {
			t.Errorf("%.40s...: status = %d, want 400", target, got)
		}
	}
}

// startApple begins a sign-in with Apple and returns the cookie of the browser and the state.
func (e *authEnv) startApple(t *testing.T, invitationToken string) (*http.Cookie, string) {
	t.Helper()
	target := "/v1/auth/apple/start"
	if invitationToken != "" {
		target += "?invitation=" + invitationToken
	}
	rec := e.req(http.MethodGet, target, nil)
	if rec.Code != http.StatusFound {
		t.Fatalf("start: status = %d: %s", rec.Code, rec.Body)
	}
	loc, err := url.Parse(rec.Header().Get("Location"))
	if err != nil || loc.Host != "appleid.example.net" {
		t.Fatalf("Location = %q, %v", rec.Header().Get("Location"), err)
	}
	return cookieNamed(rec, httpserver.AttemptCookie), loc.Query().Get("state")
}

// returnFromApple does what the browser does after Apple: a cross-site POST, which carries no
// cookie, and then the GET it is sent to, which carries the cookies of the browser.
func (e *authEnv) returnFromApple(t *testing.T, form url.Values, cookies ...*http.Cookie) *httptest.ResponseRecorder {
	t.Helper()
	post := postForm(e.h, "/v1/auth/apple/callback", form, http.Header{"Origin": {"https://appleid.apple.com"}})
	if post.Code != http.StatusSeeOther {
		t.Fatalf("POST: status = %d: %s", post.Code, post.Body)
	}
	if got := post.Header().Values("Set-Cookie"); len(got) != 0 {
		t.Fatalf("the POST set cookies: %v", got)
	}
	return e.req(http.MethodGet, post.Header().Get("Location"), nil, cookies...)
}

func TestAppleStartSetsTheAttemptCookieAndRedirects(t *testing.T) {
	t.Parallel()

	e := newAuthEnv(t)
	rec := e.req(http.MethodGet, "/v1/auth/apple/start", nil)
	if rec.Code != http.StatusFound {
		t.Fatalf("status = %d", rec.Code)
	}
	loc, err := url.Parse(rec.Header().Get("Location"))
	if err != nil || loc.Host != "appleid.example.net" || loc.Query().Get("state") == "" || loc.Query().Get("nonce") == "" {
		t.Errorf("Location = %q, %v", rec.Header().Get("Location"), err)
	}
	c := cookieNamed(rec, httpserver.AttemptCookie)
	if c == nil {
		t.Fatal("no attempt cookie")
	}
	wantFlags(t, c, 600)
	if got := rec.Header().Get("Cache-Control"); got != "no-store" {
		t.Errorf("Cache-Control = %q", got)
	}
}

func TestAppleSignInFlow(t *testing.T) {
	t.Parallel()

	e := newAuthEnv(t)
	token := e.invite(t, "anna@example.org")
	browser, state := e.startApple(t, token)

	rec := e.returnFromApple(t, url.Values{"code": {goodCode}, "state": {state}}, browser)
	if rec.Code != http.StatusFound || rec.Header().Get("Location") != appURL+"/" {
		t.Fatalf("finish = %d %q", rec.Code, rec.Header().Get("Location"))
	}
	session := cookieNamed(rec, httpserver.SessionCookie)
	if session == nil {
		t.Fatal("no session cookie")
	}
	// Both cookies stay SameSite=Lax: the POST of Apple is forwarded, not served.
	wantFlags(t, session, int(signin.SessionLifetime.Seconds()))
	if me := e.req(http.MethodGet, "/v1/me", nil, session); me.Code != http.StatusOK {
		t.Fatalf("/v1/me = %d: %s", me.Code, me.Body)
	}

	// A second sign-in needs no invitation. The e-mail address may have changed.
	e.apple.claims = apple.Claims{Subject: "apple-1", Email: "abc@privaterelay.appleid.com", Relay: true}
	browser, state = e.startApple(t, "")
	again := e.returnFromApple(t, url.Values{"code": {goodCode}, "state": {state}}, browser)
	if again.Header().Get("Location") != appURL+"/" {
		t.Fatalf("second sign-in: Location = %q", again.Header().Get("Location"))
	}

	for _, secret := range []string{goodCode, state, session.Value, browser.Value, token, "anna@example.org", "privaterelay"} {
		if strings.Contains(e.logs.String(), secret) {
			t.Errorf("the log shows %q", secret)
		}
	}
	if !strings.Contains(e.logs.String(), `"provider":"apple"`) {
		t.Error("the log lines carry no provider")
	}
}

func TestAppleCallbackFailures(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name string
		run  func(t *testing.T, e *authEnv) *httptest.ResponseRecorder
	}{
		{"no attempt cookie", func(t *testing.T, e *authEnv) *httptest.ResponseRecorder {
			_, state := e.startApple(t, "")
			return e.returnFromApple(t, url.Values{"code": {goodCode}, "state": {state}})
		}},
		{"foreign attempt cookie", func(t *testing.T, e *authEnv) *httptest.ResponseRecorder {
			_, state := e.startApple(t, "")
			other, _ := e.startApple(t, "")
			return e.returnFromApple(t, url.Values{"code": {goodCode}, "state": {state}}, other)
		}},
		{"foreign state", func(t *testing.T, e *authEnv) *httptest.ResponseRecorder {
			browser, _ := e.startApple(t, "")
			_, other := e.startApple(t, "")
			return e.returnFromApple(t, url.Values{"code": {goodCode}, "state": {other}}, browser)
		}},
		{"the person cancels", func(t *testing.T, e *authEnv) *httptest.ResponseRecorder {
			browser, state := e.startApple(t, "")
			return e.returnFromApple(t, url.Values{"error": {appleCancel}, "state": {state}}, browser)
		}},
		{"refused exchange", func(t *testing.T, e *authEnv) *httptest.ResponseRecorder {
			browser, state := e.startApple(t, "")
			return e.returnFromApple(t, url.Values{"code": {"other-code"}, "state": {state}}, browser)
		}},
		{"a sign-in of Google is no sign-in of Apple", func(t *testing.T, e *authEnv) *httptest.ResponseRecorder {
			browser, state := e.start(t, "")
			return e.returnFromApple(t, url.Values{"code": {goodCode}, "state": {state}}, browser)
		}},
		{"nothing at all", func(t *testing.T, e *authEnv) *httptest.ResponseRecorder {
			return e.returnFromApple(t, url.Values{})
		}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			e := newAuthEnv(t)
			wantError(t, tt.run(t, e), gen.SigninErrorSigninFailed)
		})
	}
}

func TestAppleRelayAddressWithoutAnAccountIsNotRegistered(t *testing.T) {
	t.Parallel()

	e := newAuthEnv(t)
	// An account owns the relay address, through an invitation made for exactly that address.
	e.google.claims = google.Claims{Subject: "g-1", Email: "x@privaterelay.appleid.com"}
	e.signIn(t, e.invite(t, "x@privaterelay.appleid.com"))

	e.apple.claims = apple.Claims{Subject: "apple-2", Email: "x@privaterelay.appleid.com", Relay: true}
	browser, state := e.startApple(t, "")
	rec := e.returnFromApple(t, url.Values{"code": {goodCode}, "state": {state}}, browser)
	wantError(t, rec, gen.SigninErrorNotRegistered)

	// With an invitation for another address the relay address does not fit.
	browser, state = e.startApple(t, e.invite(t, "anna@example.org"))
	rec = e.returnFromApple(t, url.Values{"code": {goodCode}, "state": {state}}, browser)
	wantError(t, rec, gen.SigninErrorInvitationEmailMismatch)
}

func TestAppleRegistersWithTheInvitedAddress(t *testing.T) {
	t.Parallel()

	e := newAuthEnv(t)
	browser, state := e.startApple(t, e.invite(t, "anna@example.org"))
	rec := e.returnFromApple(t, url.Values{"code": {goodCode}, "state": {state}}, browser)
	if rec.Header().Get("Location") != appURL+"/" || cookieNamed(rec, httpserver.SessionCookie) == nil {
		t.Fatalf("finish = %d %q", rec.Code, rec.Header().Get("Location"))
	}
	// Apple sends no name with the scope email: the name is the part before the @.
	me := e.req(http.MethodGet, "/v1/me", nil, cookieNamed(rec, httpserver.SessionCookie))
	var got gen.Me
	if err := json.Unmarshal(me.Body.Bytes(), &got); err != nil || got.DisplayName != "anna" {
		t.Errorf("me = %+v, %v, want the display name anna", got, err)
	}
}

func TestAppleOffWithTheDatabase(t *testing.T) {
	t.Parallel()

	e := newAuthEnv(t, func(o *httpserver.Options) { o.Apple = nil })
	for _, target := range []string{"/v1/auth/apple/start", "/v1/auth/apple/callback?code=x&state=y"} {
		if rec := e.req(http.MethodGet, target, nil); rec.Code != http.StatusNotFound {
			t.Errorf("%s: status = %d, want 404", target, rec.Code)
		}
	}
	if rec := postForm(e.h, "/v1/auth/apple/callback", url.Values{"code": {"x"}}, nil); rec.Code != http.StatusNotFound {
		t.Errorf("POST: status = %d, want 404", rec.Code)
	}
}

func TestAppleRoutesShareTheRateLimit(t *testing.T) {
	t.Parallel()

	e := newAuthEnv(t)
	for i := range httpserver.DefaultAuthRateLimit {
		if got := e.req(http.MethodGet, "/v1/auth/apple/start", nil).Code; got != http.StatusFound {
			t.Fatalf("request %d: status = %d", i+1, got)
		}
	}
	for _, rec := range []*httptest.ResponseRecorder{
		e.req(http.MethodGet, "/v1/auth/apple/start", nil),
		postForm(e.h, "/v1/auth/apple/callback", url.Values{"code": {"x"}}, nil),
		e.req(http.MethodGet, "/v1/auth/apple/callback?code=x", nil),
	} {
		if rec.Code != http.StatusTooManyRequests {
			t.Errorf("status = %d, want 429", rec.Code)
		}
	}
}

func TestOIDCPublicRoutes(t *testing.T) {
	t.Parallel()
	opts := httpserver.Options{AllowedHosts: []string{apiHost}, Google: &fakeGoogle{}, OIDCButtonName: "Team"}
	for _, tc := range []struct {
		enabled bool
		want    string
	}{
		{false, `{"items":["google"]}`},
		{true, `{"items":["oidc","google"],"oidc_button_name":"Team"}`},
	} {
		if tc.enabled {
			opts.OIDC = &fakeOIDC{}
		}
		h, err := httpserver.New(opts)
		if err != nil {
			t.Fatal(err)
		}
		rec := do(h, http.MethodGet, "/v1/auth/providers", apiHost, nil)
		if rec.Code != http.StatusOK || strings.TrimSpace(rec.Body.String()) != tc.want {
			t.Errorf("providers: %d %s", rec.Code, rec.Body)
		}
		if !tc.enabled {
			for _, path := range []string{"/v1/auth/oidc/start", "/v1/auth/oidc/callback?code=x&state=y"} {
				rec := do(h, http.MethodGet, path, apiHost, nil)
				if rec.Code != http.StatusNotFound || readProblem(t, rec).Code != gen.ErrorCodeNotFound {
					t.Errorf("%s: %d %s", path, rec.Code, rec.Body)
				}
			}
		}
	}
}
