// SPDX-License-Identifier: Elastic-2.0

package httpserver_test

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"net/url"
	"reflect"
	"strings"
	"sync"
	"testing"

	"github.com/google/uuid"

	"github.com/ostendorf-cloud/calbridge/internal/api/gen"
	"github.com/ostendorf-cloud/calbridge/internal/calendar"
	"github.com/ostendorf-cloud/calbridge/internal/config"
	"github.com/ostendorf-cloud/calbridge/internal/connector"
	"github.com/ostendorf-cloud/calbridge/internal/httpserver"
	"github.com/ostendorf-cloud/calbridge/internal/signin"
)

// The codes and tokens of the fake provider. The tokens are the sentinels of the leak checks.
//
//nolint:gosec // Fake tokens of a test.
const (
	msGoodCode    = "ms-good-code"
	msExchangeBad = "ms-bad-exchange"
	msNoRead      = "ms-no-read"
	msReadOnly    = "ms-read-only"
	msAccessToken = "SENTINEL-ms-access-token-4410"
	msRefresh     = "SENTINEL-ms-refresh-token-8821"
)

// fakeConnect stands in for the Microsoft calendar connector. The code picks the answer.
type fakeConnect struct {
	mu       sync.Mutex
	verifier string
	state    string
	// listFails makes the listing of the calendars fail.
	listFails bool
	// listed counts the listings of the calendars.
	listed int
}

func (f *fakeConnect) AuthCodeURL(state, verifier string) string {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.state, f.verifier = state, verifier
	return "https://login.example.net/authorize?" + url.Values{"state": {state}, "code_challenge": {verifier + "-challenge"}}.Encode()
}

func (f *fakeConnect) Exchange(_ context.Context, code, verifier string) (connector.Credential, connector.Account, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if code == msExchangeBad {
		return connector.Credential{}, connector.Account{}, errors.New("fake: " + msAccessToken + " refused")
	}
	if code == msNoRead {
		return connector.Credential{}, connector.Account{}, &connector.Error{Code: connector.CodeCalendarReadRequired}
	}
	scope := "Calendars.ReadWrite"
	if code == msReadOnly {
		scope, code = "Calendars.Read", msGoodCode
	}
	if code != msGoodCode || verifier != f.verifier {
		return connector.Credential{}, connector.Account{}, errors.New("fake: exchange refused")
	}
	return connector.Credential{AccessToken: config.Secret(msAccessToken), RefreshToken: config.Secret(msRefresh), Scopes: []string{scope}},
		connector.Account{ID: "ms-account-1", Email: "anna@work.example"}, nil
}

func (f *fakeConnect) Calendars(_ context.Context, cred connector.Credential) ([]connector.Calendar, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.listed++
	if f.listFails || cred.AccessToken.Reveal() != msAccessToken {
		return nil, errors.New("fake: " + msAccessToken + " not authorized")
	}
	return []connector.Calendar{
		{ID: "AAA", Name: "Calendar", Color: "#0078D4", Role: connector.RoleOwner},
		{ID: "BBB", Name: "Birthdays", Color: "#CC0000", Role: connector.RoleReader},
	}, nil
}

// startConnect opens the start route of Microsoft and returns the connect cookie and the state.
func (g *grantEnv) startConnect(t *testing.T, session *http.Cookie) (*http.Cookie, string) {
	t.Helper()
	rec := g.req(http.MethodGet, "/v1/connect/microsoft/start", nil, session)
	if rec.Code != http.StatusFound {
		t.Fatalf("start: %d %s", rec.Code, rec.Body.String())
	}
	loc, err := url.Parse(rec.Header().Get("Location"))
	if err != nil || loc.Host != "login.example.net" {
		t.Fatalf("Location = %q, %v", rec.Header().Get("Location"), err)
	}
	cookie := cookieNamed(rec, httpserver.ConnectCookie)
	if cookie == nil {
		t.Fatal("no connect cookie")
	}
	return cookie, loc.Query().Get("state")
}

func (g *grantEnv) finishConnect(provider, query string, cookies ...*http.Cookie) *httptest.ResponseRecorder {
	return g.req(http.MethodGet, "/v1/connect/"+provider+"/callback?"+query, nil, cookies...)
}

// connectMicrosoft runs a whole connect and expects the success redirect.
func (g *grantEnv) connectMicrosoft(t *testing.T, session *http.Cookie) {
	t.Helper()
	cookie, state := g.startConnect(t, session)
	rec := g.finishConnect("microsoft", url.Values{"code": {msGoodCode}, "state": {state}}.Encode(), cookie, session)
	if got := rec.Header().Get("Location"); got != appURL+"/calendars?connected=microsoft" {
		t.Fatalf("Location = %q (%d)", got, rec.Code)
	}
}

func TestConnectProviders(t *testing.T) {
	g := newGrantEnv(t)
	session := g.personSession(t, "anna@example.org", "Anna Muster")

	if rec := g.req(http.MethodGet, "/v1/connect/providers", nil); rec.Code != http.StatusUnauthorized {
		t.Errorf("without a session: %d", rec.Code)
	}
	rec := g.req(http.MethodGet, "/v1/connect/providers", nil, session)
	if rec.Code != http.StatusOK || strings.TrimSpace(rec.Body.String()) != `{"items":["microsoft"]}` {
		t.Errorf("providers = %d %s", rec.Code, rec.Body.String())
	}
}

func TestStartConnect(t *testing.T) {
	g := newGrantEnv(t)
	session := g.personSession(t, "anna@example.org", "Anna Muster")

	if rec := g.req(http.MethodGet, "/v1/connect/microsoft/start", nil); rec.Code != http.StatusUnauthorized {
		t.Errorf("without a session: %d", rec.Code)
	}
	for _, provider := range []string{"google", "apple"} {
		if rec := g.req(http.MethodGet, "/v1/connect/"+provider+"/start", nil, session); rec.Code != http.StatusNotFound && rec.Code != http.StatusBadRequest {
			t.Errorf("%s: status = %d, want 404 or 400", provider, rec.Code)
		}
	}
	if rec := g.req(http.MethodGet, "/v1/connect/google/start", nil, session); rec.Code != http.StatusNotFound {
		t.Errorf("a provider that is off: status = %d, want 404", rec.Code)
	}

	rec := g.req(http.MethodGet, "/v1/connect/microsoft/start", nil, session)
	if rec.Code != http.StatusFound {
		t.Fatalf("status = %d", rec.Code)
	}
	c := cookieNamed(rec, httpserver.ConnectCookie)
	if c == nil || !c.Secure || !c.HttpOnly || c.MaxAge != 600 || c.SameSite != http.SameSiteLaxMode || c.Path != "/" || c.Domain != "" {
		t.Errorf("cookie = %+v", c)
	}
	if cc := rec.Header().Get("Cache-Control"); cc != "no-store" {
		t.Errorf("Cache-Control = %q", cc)
	}
	loc, _ := url.Parse(rec.Header().Get("Location"))
	if loc.Query().Get("state") == "" || strings.Contains(rec.Header().Get("Location"), c.Value) {
		t.Errorf("Location = %q", loc)
	}
}

func TestFinishConnect(t *testing.T) {
	g := newGrantEnv(t)
	session := g.personSession(t, "anna@example.org", "Anna Muster")

	cookie, state := g.startConnect(t, session)
	rec := g.finishConnect("microsoft", url.Values{"code": {msGoodCode}, "state": {state}}.Encode(), cookie, session)
	if rec.Code != http.StatusFound || rec.Header().Get("Location") != appURL+"/calendars?connected=microsoft" {
		t.Fatalf("callback = %d %q", rec.Code, rec.Header().Get("Location"))
	}
	if c := cookieNamed(rec, httpserver.ConnectCookie); c == nil || c.MaxAge >= 0 {
		t.Errorf("the connect cookie is not cleared: %+v", c)
	}

	items := g.list(t, session)
	if len(items) != 1 {
		t.Fatalf("grants = %+v", items)
	}
	grant := items[0]
	if grant.Provider != gen.GrantProviderMicrosoft || grant.Email != "anna@work.example" || grant.Status != gen.GrantStatusOk ||
		len(grant.Calendars) != 2 || !grant.Calendars[0].Tracked || grant.Calendars[1].Tracked {
		t.Errorf("grant = %+v", grant)
	}

	// The same attempt cannot be used again.
	again := g.finishConnect("microsoft", url.Values{"code": {msGoodCode}, "state": {state}}.Encode(), cookie, session)
	if got := again.Header().Get("Location"); got != appURL+"/calendars?connect_error=connect_failed" {
		t.Errorf("second callback = %q", got)
	}

	// Connecting the same account again keeps the grant and its choice of calendars.
	if rec := g.do(http.MethodPatch, "/v1/grants/"+grant.Id.String()+"/calendars/"+grant.Calendars[1].Id.String(), map[string]any{"tracked": true}, session); rec.Code != http.StatusOK {
		t.Fatalf("track: %d %s", rec.Code, rec.Body.String())
	}
	g.connectMicrosoft(t, session)
	items = g.list(t, session)
	if len(items) != 1 || items[0].Id != grant.Id || !items[0].Calendars[1].Tracked {
		t.Errorf("after the second connect: %+v", items)
	}

	for _, secret := range []string{msAccessToken, msRefresh} {
		if strings.Contains(g.logs.String(), secret) {
			t.Errorf("the log holds %q", secret)
		}
	}
}

func TestFinishConnectFailures(t *testing.T) {
	const failed = "/calendars?connect_error=connect_failed"
	tests := []struct {
		name string
		// run returns the location of the callback.
		run  func(t *testing.T, g *grantEnv, session *http.Cookie) *httptest.ResponseRecorder
		want string
	}{
		{"the provider reports an error", func(t *testing.T, g *grantEnv, s *http.Cookie) *httptest.ResponseRecorder {
			c, st := g.startConnect(t, s)
			return g.finishConnect("microsoft", url.Values{"error": {"access_denied"}, "error_description": {"SENTINEL text of the provider"}, "state": {st}}.Encode(), c, s)
		}, failed},
		{"no code", func(t *testing.T, g *grantEnv, s *http.Cookie) *httptest.ResponseRecorder {
			c, st := g.startConnect(t, s)
			return g.finishConnect("microsoft", url.Values{"state": {st}}.Encode(), c, s)
		}, failed},
		{"no connect cookie", func(t *testing.T, g *grantEnv, s *http.Cookie) *httptest.ResponseRecorder {
			_, st := g.startConnect(t, s)
			return g.finishConnect("microsoft", url.Values{"code": {msGoodCode}, "state": {st}}.Encode(), s)
		}, failed},
		{"a wrong state", func(t *testing.T, g *grantEnv, s *http.Cookie) *httptest.ResponseRecorder {
			c, _ := g.startConnect(t, s)
			return g.finishConnect("microsoft", url.Values{"code": {msGoodCode}, "state": {"wrong"}}.Encode(), c, s)
		}, failed},
		{"no session", func(t *testing.T, g *grantEnv, s *http.Cookie) *httptest.ResponseRecorder {
			c, st := g.startConnect(t, s)
			return g.finishConnect("microsoft", url.Values{"code": {msGoodCode}, "state": {st}}.Encode(), c)
		}, failed},
		{"the session of another account", func(t *testing.T, g *grantEnv, s *http.Cookie) *httptest.ResponseRecorder {
			c, st := g.startConnect(t, s)
			return g.finishConnect("microsoft", url.Values{"code": {msGoodCode}, "state": {st}}.Encode(), c, g.secondSession(t))
		}, failed},
		{"the exchange fails", func(t *testing.T, g *grantEnv, s *http.Cookie) *httptest.ResponseRecorder {
			c, st := g.startConnect(t, s)
			return g.finishConnect("microsoft", url.Values{"code": {msExchangeBad}, "state": {st}}.Encode(), c, s)
		}, failed},
		{"the person did not allow reading", func(t *testing.T, g *grantEnv, s *http.Cookie) *httptest.ResponseRecorder {
			c, st := g.startConnect(t, s)
			return g.finishConnect("microsoft", url.Values{"code": {msNoRead}, "state": {st}}.Encode(), c, s)
		}, "/calendars?connect_error=microsoft_calendar_read_required"},
		{"the calendars cannot be listed", func(t *testing.T, g *grantEnv, s *http.Cookie) *httptest.ResponseRecorder {
			g.ms.listFails = true
			c, st := g.startConnect(t, s)
			return g.finishConnect("microsoft", url.Values{"code": {msGoodCode}, "state": {st}}.Encode(), c, s)
		}, "/calendars?connect_error=provider_unavailable"},
		{"an attempt of sign-in", func(t *testing.T, g *grantEnv, s *http.Cookie) *httptest.ResponseRecorder {
			c, st := g.startConnect(t, s)
			// The cookie of the attempt is not the cookie of the connect.
			bad := &http.Cookie{Name: httpserver.AttemptCookie, Value: c.Value, Path: "/", Secure: true, HttpOnly: true, SameSite: http.SameSiteLaxMode}
			return g.finishConnect("microsoft", url.Values{"code": {msGoodCode}, "state": {st}}.Encode(), bad, s)
		}, failed},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			g := newGrantEnv(t)
			session := g.personSession(t, "anna@example.org", "Anna Muster")
			rec := tc.run(t, g, session)
			if rec.Code != http.StatusFound || rec.Header().Get("Location") != appURL+tc.want {
				t.Errorf("callback = %d %q, want %q", rec.Code, rec.Header().Get("Location"), appURL+tc.want)
			}
			if strings.Contains(rec.Header().Get("Location"), "SENTINEL") || strings.Contains(rec.Body.String(), "SENTINEL") {
				t.Errorf("a text of the provider reaches the app: %q", rec.Header().Get("Location"))
			}
			if items := g.list(t, session); len(items) != 0 {
				t.Errorf("a failed connect stored %+v", items)
			}
			if strings.Contains(g.logs.String(), msAccessToken) {
				t.Error("the log holds a token")
			}
		})
	}
}

// A connect without the read permission leaves the grant of the same account as it was, and a
// connect that allows reading only is stored with calendars that cannot be written.
func TestFinishConnectReadPermission(t *testing.T) {
	g := newGrantEnv(t)
	session := g.personSession(t, "anna@example.org", "Anna Muster")
	finish := func(code string) string {
		t.Helper()
		cookie, state := g.startConnect(t, session)
		return g.finishConnect("microsoft", url.Values{"code": {code}, "state": {state}}.Encode(), cookie, session).Header().Get("Location")
	}

	g.connectMicrosoft(t, session)
	before := g.list(t, session)
	if len(before) != 1 || !before[0].Calendars[0].Writable {
		t.Fatalf("grants = %+v", before)
	}
	if got := finish(msNoRead); got != appURL+"/calendars?connect_error=microsoft_calendar_read_required" {
		t.Errorf("Location = %q", got)
	}
	if after := g.list(t, session); !reflect.DeepEqual(after, before) {
		t.Errorf("the grant changed: %+v, want %+v", after, before)
	}

	if got := finish(msReadOnly); got != appURL+"/calendars?connected=microsoft" {
		t.Errorf("Location = %q", got)
	}
	items := g.list(t, session)
	if len(items) != 1 || items[0].Status != gen.GrantStatusOk || items[0].Calendars[0].AccessRole != gen.Owner || items[0].Calendars[0].Writable {
		t.Errorf("after a read-only connect: %+v", items)
	}
}

// memoryConnect stands in for the store, the session and the organization of a connect, so the
// callback runs without a database.
type memoryConnect struct {
	account uuid.UUID
	stored  int
}

func (m *memoryConnect) StartConnect(context.Context, string, uuid.UUID) (calendar.Started, error) {
	return calendar.Started{}, errors.New("fake: not used")
}

func (m *memoryConnect) TakeConnect(context.Context, string, string, string) (calendar.ConnectAttempt, error) {
	return calendar.ConnectAttempt{AccountID: m.account}, nil
}

func (m *memoryConnect) CreateGrantWith(context.Context, uuid.UUID, uuid.UUID, string, connector.Account, connector.Credential, calendar.GrantOptions) (uuid.UUID, error) {
	m.stored++
	return uuid.New(), nil
}

func (m *memoryConnect) SyncCalendars(context.Context, uuid.UUID, uuid.UUID, []connector.Calendar) error {
	return nil
}

func (m *memoryConnect) Authenticate(context.Context, string) (signin.Account, error) {
	return signin.Account{ID: m.account}, nil
}

func (m *memoryConnect) PersonalOrganizationID(context.Context, uuid.UUID) (uuid.UUID, error) {
	return uuid.New(), nil
}

// exchangeAnswer is a provider whose exchange ends with an error, or works when there is none.
type exchangeAnswer struct {
	fakeConnect
	err error
}

func (e *exchangeAnswer) Exchange(context.Context, string, string) (connector.Credential, connector.Account, error) {
	return connector.Credential{AccessToken: config.Secret(msAccessToken)}, connector.Account{ID: "1"}, e.err
}

func TestFinishConnectExchangeCodes(t *testing.T) {
	t.Parallel()
	noRead := &connector.Error{Code: connector.CodeCalendarReadRequired}
	tests := []struct {
		name, provider string
		err            error
		want           string
	}{
		{"google without reading", "google", noRead, "connect_error=google_calendar_read_required"},
		{"microsoft without reading", "microsoft", noRead, "connect_error=microsoft_calendar_read_required"},
		{"a wrapped code", "google", fmt.Errorf("fake: %w", noRead), "connect_error=google_calendar_read_required"},
		{"google sent something else", "google", &connector.Error{Code: connector.CodeInvalidResponse}, "connect_error=connect_failed"},
		{"microsoft refused", "microsoft", &connector.Error{Code: connector.CodeForbidden}, "connect_error=connect_failed"},
		{"an error without a code", "google", errors.New("fake: " + msAccessToken), "connect_error=connect_failed"},
		{"google works", "google", nil, "connected=google"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			m := &memoryConnect{account: uuid.New()}
			p := &exchangeAnswer{err: tt.err}
			var logs bytes.Buffer
			h, err := httpserver.New(httpserver.Options{
				Logger:         slog.New(slog.NewTextHandler(&logs, nil)),
				AllowedOrigins: []string{appURL},
				AllowedHosts:   []string{apiHost},
				AppURL:         appURL,
				Connect: &httpserver.Connect{
					Store: m, Organizations: m, Sessions: m, AppURL: appURL,
					Providers: map[string]httpserver.ConnectProvider{tt.provider: p},
				},
			})
			if err != nil {
				t.Fatal(err)
			}
			r := httptest.NewRequestWithContext(t.Context(), http.MethodGet, "/v1/connect/"+tt.provider+"/callback?code=c&state=s", nil)
			r.Host = apiHost
			for _, name := range []string{httpserver.ConnectCookie, httpserver.SessionCookie} {
				r.AddCookie(&http.Cookie{Name: name, Value: "x", Path: "/", Secure: true, HttpOnly: true, SameSite: http.SameSiteLaxMode})
			}
			rec := httptest.NewRecorder()
			h.ServeHTTP(rec, r)

			if got := rec.Header().Get("Location"); rec.Code != http.StatusFound || got != appURL+"/calendars?"+tt.want {
				t.Errorf("callback = %d %q, want %q", rec.Code, got, tt.want)
			}
			if c := cookieNamed(rec, httpserver.ConnectCookie); c == nil || c.MaxAge >= 0 {
				t.Errorf("the connect cookie is not cleared: %+v", c)
			}
			calls := 0
			if tt.err == nil {
				calls = 1
			}
			if p.listed != calls || m.stored != calls {
				t.Errorf("listed %d times and stored %d times, want %d", p.listed, m.stored, calls)
			}
			if strings.Contains(logs.String(), msAccessToken) {
				t.Error("the log holds a token")
			}
		})
	}
}

func TestFinishConnectProviderOff(t *testing.T) {
	g := newGrantEnv(t)
	if rec := g.finishConnect("google", "code=x&state=y"); rec.Code != http.StatusNotFound {
		t.Errorf("status = %d, want 404", rec.Code)
	}
}

func TestUpdateGrantCalendar(t *testing.T) {
	g := newGrantEnv(t)
	session := g.personSession(t, "anna@example.org", "Anna Muster")
	grant := g.connect(t, session)
	other := g.secondSession(t)
	path := func(grant, cal uuid.UUID) string {
		return "/v1/grants/" + grant.String() + "/calendars/" + cal.String()
	}

	rec := g.do(http.MethodPatch, path(grant.Id, grant.Calendars[1].Id), map[string]any{"tracked": true}, session)
	if rec.Code != http.StatusOK {
		t.Fatalf("track: %d %s", rec.Code, rec.Body.String())
	}
	if got := decodeGrant(t, rec); !got.Calendars[0].Tracked || !got.Calendars[1].Tracked {
		t.Errorf("calendars = %+v", got.Calendars)
	}
	rec = g.do(http.MethodPatch, path(grant.Id, grant.Calendars[0].Id), map[string]any{"tracked": false}, session)
	if got := decodeGrant(t, rec); rec.Code != http.StatusOK || got.Calendars[0].Tracked {
		t.Errorf("untrack: %d %+v", rec.Code, got.Calendars)
	}

	for name, tc := range map[string]struct {
		target  string
		body    any
		session *http.Cookie
		status  int
	}{
		"unknown calendar":     {path(grant.Id, uuid.New()), map[string]any{"tracked": true}, session, 404},
		"unknown grant":        {path(uuid.New(), grant.Calendars[0].Id), map[string]any{"tracked": true}, session, 404},
		"another organization": {path(grant.Id, grant.Calendars[0].Id), map[string]any{"tracked": true}, other, 404},
		"no value":             {path(grant.Id, grant.Calendars[0].Id), map[string]any{}, session, 400},
		"not a boolean":        {path(grant.Id, grant.Calendars[0].Id), map[string]any{"tracked": "yes"}, session, 400},
		"an unnamed field":     {path(grant.Id, grant.Calendars[0].Id), map[string]any{"tracked": true, "name": "x"}, session, 400},
	} {
		if rec := g.do(http.MethodPatch, tc.target, tc.body, tc.session); rec.Code != tc.status {
			t.Errorf("%s: status = %d, want %d: %s", name, rec.Code, tc.status, rec.Body.String())
		}
	}

	// A connection that uses the calendar keeps it tracked.
	g.useCalendars(t, session, grant.Calendars[1].Id, grant.Calendars[0].Id)
	rec = g.do(http.MethodPatch, path(grant.Id, grant.Calendars[1].Id), map[string]any{"tracked": false}, session)
	if rec.Code != http.StatusConflict || readProblem(t, rec).Code != gen.ErrorCodeCalendarInUse {
		t.Errorf("in use: %d %s", rec.Code, rec.Body.String())
	}
}

func TestDeleteGrant(t *testing.T) {
	g := newGrantEnv(t)
	session := g.personSession(t, "anna@example.org", "Anna Muster")
	grant := g.connect(t, session)
	other := g.secondSession(t)
	target := "/v1/grants/" + grant.Id.String()

	if rec := g.do(http.MethodDelete, target, nil, other); rec.Code != http.StatusNotFound {
		t.Errorf("another organization: %d", rec.Code)
	}
	if rec := g.do(http.MethodDelete, "/v1/grants/"+uuid.NewString(), nil, session); rec.Code != http.StatusNotFound {
		t.Errorf("unknown: %d", rec.Code)
	}
	if rec := g.req(http.MethodDelete, target, http.Header{"Origin": {"https://evil.example.net"}}, session); rec.Code != http.StatusForbidden {
		t.Errorf("foreign Origin: %d", rec.Code)
	}
	if items := g.list(t, session); len(items) != 1 {
		t.Fatalf("a refused delete removed the grant: %+v", items)
	}

	rec := g.do(http.MethodDelete, target, nil, session)
	if rec.Code != http.StatusNoContent || rec.Body.Len() != 0 {
		t.Fatalf("delete: %d %s", rec.Code, rec.Body.String())
	}
	if items := g.list(t, session); len(items) != 0 {
		t.Errorf("after the delete: %+v", items)
	}
	if rec := g.do(http.MethodDelete, target, nil, session); rec.Code != http.StatusNotFound {
		t.Errorf("again: %d", rec.Code)
	}
}

func TestDeleteGrantInUse(t *testing.T) {
	g := newGrantEnv(t)
	session := g.personSession(t, "anna@example.org", "Anna Muster")
	grant := g.connect(t, session)
	g.useCalendars(t, session, grant.Calendars[0].Id, grant.Calendars[1].Id)

	rec := g.do(http.MethodDelete, "/v1/grants/"+grant.Id.String(), nil, session)
	if rec.Code != http.StatusConflict || readProblem(t, rec).Code != gen.ErrorCodeGrantInUse {
		t.Errorf("status = %d %s", rec.Code, rec.Body.String())
	}
	if items := g.list(t, session); len(items) != 1 {
		t.Errorf("the grant is gone: %+v", items)
	}
}

// useCalendars makes a connection between two calendars of the person, as the owner of the tables
// would.
func (g *grantEnv) useCalendars(t *testing.T, session *http.Cookie, source, target uuid.UUID) {
	t.Helper()
	a, err := g.signinAccount(t, session)
	if err != nil {
		t.Fatal(err)
	}
	conn, err := g.pool.Acquire(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Release()
	if _, err := conn.Exec(t.Context(), `SELECT set_config('app.organization_id', $1, false)`, a.org.String()); err != nil {
		t.Fatal(err)
	}
	defer func() {
		_, _ = conn.Exec(context.WithoutCancel(t.Context()), `SELECT set_config('app.organization_id', '', false)`)
	}()
	if _, err := conn.Exec(t.Context(), `INSERT INTO connections (id, organization_id, source_calendar_id, target_calendar_id, level, state, created_at, updated_at)
		VALUES ($1, $2, $3, $4, 'busy', 'active', now(), now())`, uuid.New(), a.org, source, target); err != nil {
		t.Fatalf("connection: %v", err)
	}
}

func TestRateLimitOnTheConnectRoutes(t *testing.T) {
	g := newGrantEnv(t)
	for i := range httpserver.DefaultAuthRateLimit {
		if got := g.finishConnect("microsoft", "error=access_denied").Code; got != http.StatusFound {
			t.Fatalf("request %d: status = %d", i+1, got)
		}
	}
	if got := g.finishConnect("microsoft", "error=access_denied").Code; got != http.StatusTooManyRequests {
		t.Errorf("status = %d, want 429", got)
	}
}
