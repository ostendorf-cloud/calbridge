// SPDX-License-Identifier: Elastic-2.0

package httpserver_test

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/ostendorf-cloud/calbridge/internal/api/gen"
	"github.com/ostendorf-cloud/calbridge/internal/calendar"
	"github.com/ostendorf-cloud/calbridge/internal/config"
	"github.com/ostendorf-cloud/calbridge/internal/connection"
	"github.com/ostendorf-cloud/calbridge/internal/connector"
	"github.com/ostendorf-cloud/calbridge/internal/connector/microsoft"
	"github.com/ostendorf-cloud/calbridge/internal/db/dbtest"
	"github.com/ostendorf-cloud/calbridge/internal/httpserver"
	"github.com/ostendorf-cloud/calbridge/internal/secretbox"
)

// The passwords of the fake iCloud. The first one is the sentinel of the leak checks.
const (
	goodPassword  = "SENTINEL-api-password-5521"
	otherPassword = "SENTINEL-other-account-77"
	downPassword  = "SENTINEL-icloud-down-31"
)

// fakeICloud stands in for the connector. The password picks the answer.
type fakeICloud struct {
	mu    sync.Mutex
	calls int
}

func (f *fakeICloud) Connect(_ context.Context, appleID string, password config.Secret) (connector.Account, connector.Credential, []connector.Calendar, error) {
	f.mu.Lock()
	f.calls++
	f.mu.Unlock()
	cred := connector.Credential{Username: appleID, AccessToken: password, Scopes: []string{}}
	switch password.Reveal() {
	case goodPassword:
		return connector.Account{ID: "/1234/principal/", Email: appleID}, cred, []connector.Calendar{
			{ID: "/1234/calendars/home/", Name: "Home", Color: "#FF2968", Role: connector.RoleOwner},
			{ID: "/1234/calendars/family/", Name: "Family", Color: "#00FF00", Role: connector.RoleReader},
		}, nil
	case otherPassword:
		return connector.Account{ID: "/9999/principal/", Email: appleID}, cred, nil, nil
	case downPassword:
		return connector.Account{}, connector.Credential{}, nil, &connector.Error{Code: connector.CodeUnavailable}
	default:
		return connector.Account{}, connector.Credential{}, nil, &connector.Error{Code: connector.CodeReauthorize}
	}
}

type grantEnv struct {
	*authEnv
	icloud *fakeICloud
	ms     *fakeConnect
	store  *calendar.Store
}

func newGrantEnv(t *testing.T) *grantEnv {
	t.Helper()
	f := &fakeICloud{}
	g := &grantEnv{icloud: f, ms: &fakeConnect{}}
	keys, err := secretbox.New("a", map[string][]byte{"a": bytes.Repeat([]byte{7}, secretbox.KeySize)})
	if err != nil {
		t.Fatal(err)
	}
	g.authEnv = newAuthEnv(t, func(o *httpserver.Options) {
		g.store = &calendar.Store{Pool: o.SignIn.Pool, Keys: keys}
		// The real check of Microsoft, so the scopes of a grant decide whether it can be written.
		writers := connection.Connectors{"microsoft": &microsoft.Provider{}}
		o.Grants = &httpserver.Grants{Store: g.store, ICloud: f, Organizations: o.SignIn, Writable: writers.Writable}
		o.Connect = &httpserver.Connect{
			Store: g.store, Organizations: o.SignIn, Sessions: o.SignIn, AppURL: appURL,
			Providers: map[string]httpserver.ConnectProvider{"microsoft": g.ms},
		}
	})
	return g
}

// do sends a JSON request with the session and an allowed Origin.
func (g *grantEnv) do(method, target string, body any, session *http.Cookie) *httptest.ResponseRecorder {
	var buf bytes.Buffer
	if body != nil {
		if s, ok := body.(string); ok {
			buf.WriteString(s)
		} else if err := json.NewEncoder(&buf).Encode(body); err != nil {
			panic(err)
		}
	}
	r := httptest.NewRequestWithContext(context.Background(), method, target, &buf)
	r.Host = apiHost
	r.RemoteAddr = "192.0.2.10:4444"
	r.Header.Set("Origin", appURL)
	r.Header.Set("Content-Type", "application/json")
	dbtest.AddSession(r, session)
	rec := httptest.NewRecorder()
	g.h.ServeHTTP(rec, r)
	return rec
}

func decodeGrant(t *testing.T, rec *httptest.ResponseRecorder) gen.Grant {
	t.Helper()
	var g gen.Grant
	if err := json.Unmarshal(rec.Body.Bytes(), &g); err != nil {
		t.Fatalf("not a grant: %v: %s", err, rec.Body.String())
	}
	return g
}

func (g *grantEnv) list(t *testing.T, session *http.Cookie) []gen.Grant {
	t.Helper()
	rec := g.do(http.MethodGet, "/v1/grants", nil, session)
	if rec.Code != http.StatusOK {
		t.Fatalf("list: %d %s", rec.Code, rec.Body.String())
	}
	var out gen.GrantList
	if err := json.Unmarshal(rec.Body.Bytes(), &out); err != nil {
		t.Fatal(err)
	}
	return out.Items
}

// setStatus puts a grant into a state, as the poller does.
func (g *grantEnv) setStatus(t *testing.T, session *http.Cookie, id uuid.UUID, status, reason string) {
	t.Helper()
	acct, err := g.signinAccount(t, session)
	if err != nil {
		t.Fatal(err)
	}
	conn, err := g.pool.Acquire(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Release()
	if _, err := conn.Exec(t.Context(), `SELECT set_config('app.organization_id', $1, false)`, acct.org.String()); err != nil {
		t.Fatal(err)
	}
	defer func() {
		_, _ = conn.Exec(context.WithoutCancel(t.Context()), `SELECT set_config('app.organization_id', '', false)`)
	}()
	var r *string
	if reason != "" {
		r = &reason
	}
	if _, err := conn.Exec(t.Context(), `UPDATE calendar_grants SET status = $2, status_reason = $3 WHERE id = $1`, id, status, r); err != nil {
		t.Fatal(err)
	}
}

type acct struct{ org, id uuid.UUID }

func (g *grantEnv) signinAccount(t *testing.T, session *http.Cookie) (acct, error) {
	t.Helper()
	rec := g.req(http.MethodGet, "/v1/me", nil, session)
	var me gen.Me
	if err := json.Unmarshal(rec.Body.Bytes(), &me); err != nil {
		return acct{}, err
	}
	return acct{org: me.PersonalOrganizationId, id: me.Id}, nil
}

func (g *grantEnv) secondSession(t *testing.T) *http.Cookie {
	t.Helper()
	return g.personSession(t, "ben@example.org", "Ben Muster")
}

func (g *grantEnv) connect(t *testing.T, session *http.Cookie) gen.Grant {
	t.Helper()
	rec := g.do(http.MethodPost, "/v1/grants/icloud", map[string]any{"apple_id": "Anna@iCloud.example", "app_password": goodPassword}, session)
	if rec.Code != http.StatusCreated {
		t.Fatalf("connect: %d %s", rec.Code, rec.Body.String())
	}
	return decodeGrant(t, rec)
}

func TestCreateICloudGrant(t *testing.T) {
	g := newGrantEnv(t)
	session := g.personSession(t, "anna@example.org", "Anna Muster")

	rec := g.do(http.MethodPost, "/v1/grants/icloud", map[string]any{"apple_id": " Anna@iCloud.example ", "app_password": goodPassword}, session)
	if rec.Code != http.StatusCreated {
		t.Fatalf("status = %d: %s", rec.Code, rec.Body.String())
	}
	if strings.Contains(rec.Body.String(), goodPassword) || strings.Contains(rec.Body.String(), "app_password") {
		t.Errorf("the answer holds the password: %s", rec.Body.String())
	}
	grant := decodeGrant(t, rec)
	if grant.Provider != gen.GrantProviderIcloud || grant.Email != "anna@icloud.example" || grant.Status != gen.GrantStatusOk ||
		grant.StatusReason != nil || grant.PollIntervalSeconds == nil || *grant.PollIntervalSeconds != 900 {
		t.Errorf("grant = %+v", grant)
	}
	if len(grant.Calendars) != 2 || grant.Calendars[0].Name != "Home" || grant.Calendars[0].AccessRole != gen.Owner ||
		!grant.Calendars[0].Tracked || grant.Calendars[1].Tracked || grant.Calendars[1].AccessRole != gen.Reader {
		t.Errorf("calendars = %+v", grant.Calendars)
	}

	// The list shows the same grant.
	items := g.list(t, session)
	if len(items) != 1 || items[0].Id != grant.Id || len(items[0].Calendars) != 2 {
		t.Errorf("list = %+v", items)
	}

	// The password is stored sealed, and only the poller opens it.
	var seen connector.Credential
	if _, ok, err := g.store.Claim(t.Context(), calendar.ClaimOptions{Providers: []string{"icloud"}}, func(_ context.Context, w *calendar.Work) error {
		var err error
		seen, err = w.Credential()
		return err
	}); err != nil || !ok {
		t.Fatalf("Claim = %v, %v", ok, err)
	}
	if seen.AccessToken.Reveal() != goodPassword || seen.Username != "anna@icloud.example" {
		t.Errorf("stored credential = %+v", seen)
	}
	if strings.Contains(g.logs.String(), goodPassword) {
		t.Error("the password is in the log")
	}
}

func TestCreateICloudGrantInterval(t *testing.T) {
	g := newGrantEnv(t)
	session := g.personSession(t, "anna@example.org", "Anna Muster")
	rec := g.do(http.MethodPost, "/v1/grants/icloud", map[string]any{"apple_id": "anna@icloud.example", "app_password": goodPassword, "poll_interval_seconds": 3600}, session)
	if rec.Code != http.StatusCreated {
		t.Fatalf("status = %d: %s", rec.Code, rec.Body.String())
	}
	if got := decodeGrant(t, rec); got.PollIntervalSeconds == nil || *got.PollIntervalSeconds != 3600 {
		t.Errorf("interval = %v", got.PollIntervalSeconds)
	}
}

func TestCreateICloudGrantErrors(t *testing.T) {
	g := newGrantEnv(t)
	session := g.personSession(t, "anna@example.org", "Anna Muster")

	tests := []struct {
		name   string
		body   any
		status int
		code   gen.ErrorCode
		field  string
	}{
		{"password iCloud refuses", map[string]any{"apple_id": "anna@icloud.example", "app_password": "wrong"}, 422, gen.ErrorCodeIcloudCredentialRejected, ""},
		{"iCloud down", map[string]any{"apple_id": "anna@icloud.example", "app_password": downPassword}, 502, gen.ErrorCodeProviderUnavailable, ""},
		{"no password", map[string]any{"apple_id": "anna@icloud.example"}, 400, gen.ErrorCodeValidationFailed, "app_password"},
		{"empty password", map[string]any{"apple_id": "anna@icloud.example", "app_password": ""}, 400, gen.ErrorCodeValidationFailed, "app_password"},
		{"password too long", map[string]any{"apple_id": "anna@icloud.example", "app_password": strings.Repeat("x", 129)}, 400, gen.ErrorCodeValidationFailed, "app_password"},
		{"no Apple ID", map[string]any{"app_password": goodPassword}, 400, gen.ErrorCodeValidationFailed, "apple_id"},
		{"Apple ID that is no address", map[string]any{"apple_id": "anna", "app_password": goodPassword}, 400, gen.ErrorCodeValidationFailed, "apple_id"},
		{"interval too short", map[string]any{"apple_id": "anna@icloud.example", "app_password": goodPassword, "poll_interval_seconds": 299}, 400, gen.ErrorCodeValidationFailed, "poll_interval_seconds"},
		{"interval too long", map[string]any{"apple_id": "anna@icloud.example", "app_password": goodPassword, "poll_interval_seconds": 86401}, 400, gen.ErrorCodeValidationFailed, "poll_interval_seconds"},
		{"a field the contract does not name", map[string]any{"apple_id": "anna@icloud.example", "app_password": goodPassword, "extra": 1}, 400, gen.ErrorCodeValidationFailed, ""},
		{"not JSON", "{", 400, gen.ErrorCodeValidationFailed, ""},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			// Every case starts a new rate limit window: the cases are not about the limit.
			*g.now = g.now.Add(time.Minute)
			rec := g.do(http.MethodPost, "/v1/grants/icloud", tc.body, session)
			if rec.Code != tc.status {
				t.Fatalf("status = %d, want %d: %s", rec.Code, tc.status, rec.Body.String())
			}
			p := readProblem(t, rec)
			if p.Code != tc.code {
				t.Errorf("code = %q, want %q", p.Code, tc.code)
			}
			if tc.field != "" {
				found := false
				if p.Errors != nil {
					for _, f := range *p.Errors {
						found = found || f.Field == tc.field
					}
				}
				if !found {
					t.Errorf("errors = %+v, want the field %s", p.Errors, tc.field)
				}
			}
			for _, secret := range []string{goodPassword, otherPassword, downPassword, "wrong"} {
				if strings.Contains(rec.Body.String(), secret) {
					t.Errorf("the problem holds a password: %s", rec.Body.String())
				}
			}
		})
	}
	if items := g.list(t, session); len(items) != 0 {
		t.Errorf("a failed connect stored %d grants", len(items))
	}
	if strings.Contains(g.logs.String(), goodPassword) || strings.Contains(g.logs.String(), downPassword) {
		t.Error("a password is in the log")
	}
}

func TestReplaceICloudCredential(t *testing.T) {
	g := newGrantEnv(t)
	session := g.personSession(t, "anna@example.org", "Anna Muster")
	grant := g.connect(t, session)
	target := "/v1/grants/icloud/" + grant.Id.String() + "/credential"
	body := func(pw string) map[string]any {
		return map[string]any{"apple_id": "anna@icloud.example", "app_password": pw}
	}

	// iCloud rejected the password at the poller.
	g.setStatus(t, session, grant.Id, "needs_attention", "reauthorize")
	if items := g.list(t, session); items[0].Status != gen.GrantStatusNeedsAttention || items[0].StatusReason == nil || *items[0].StatusReason != "reauthorize" {
		t.Fatalf("list = %+v", items)
	}

	stays := func(name string) {
		t.Helper()
		for _, it := range g.list(t, session) {
			if it.Id == grant.Id && it.Status != gen.GrantStatusNeedsAttention {
				t.Errorf("%s: the grant is %s, want needs_attention", name, it.Status)
			}
		}
	}

	t.Run("a wrong password", func(t *testing.T) {
		rec := g.do(http.MethodPut, target, body("wrong"), session)
		if rec.Code != 422 || readProblem(t, rec).Code != gen.ErrorCodeIcloudCredentialRejected {
			t.Fatalf("answer = %d %s", rec.Code, rec.Body.String())
		}
		stays("wrong password")
	})
	t.Run("iCloud down", func(t *testing.T) {
		rec := g.do(http.MethodPut, target, body(downPassword), session)
		if rec.Code != 502 || readProblem(t, rec).Code != gen.ErrorCodeProviderUnavailable {
			t.Fatalf("answer = %d %s", rec.Code, rec.Body.String())
		}
		stays("iCloud down")
	})
	t.Run("another iCloud account", func(t *testing.T) {
		rec := g.do(http.MethodPut, target, body(otherPassword), session)
		if rec.Code != 409 || readProblem(t, rec).Code != gen.ErrorCodeIcloudAccountMismatch {
			t.Fatalf("answer = %d %s", rec.Code, rec.Body.String())
		}
		stays("another account")
	})
	t.Run("no password", func(t *testing.T) {
		rec := g.do(http.MethodPut, target, map[string]any{"apple_id": "anna@icloud.example"}, session)
		if rec.Code != 400 {
			t.Fatalf("answer = %d %s", rec.Code, rec.Body.String())
		}
	})
	t.Run("a grant that is no iCloud grant", func(t *testing.T) {
		a, err := g.signinAccount(t, session)
		if err != nil {
			t.Fatal(err)
		}
		other, err := g.store.CreateGrant(t.Context(), a.org, a.id, "google", connector.Account{ID: "sub-g", Email: "a@example.org"}, connector.Credential{})
		if err != nil {
			t.Fatal(err)
		}
		rec := g.do(http.MethodPut, "/v1/grants/icloud/"+other.String()+"/credential", body(goodPassword), session)
		if rec.Code != 404 {
			t.Fatalf("answer = %d %s", rec.Code, rec.Body.String())
		}
	})
	t.Run("an unknown grant", func(t *testing.T) {
		rec := g.do(http.MethodPut, "/v1/grants/icloud/"+uuid.NewString()+"/credential", body(goodPassword), session)
		if rec.Code != 404 || readProblem(t, rec).Code != gen.ErrorCodeNotFound {
			t.Fatalf("answer = %d %s", rec.Code, rec.Body.String())
		}
	})
	t.Run("a grant of another organization", func(t *testing.T) {
		ben := g.secondSession(t)
		rec := g.do(http.MethodPut, target, body(goodPassword), ben)
		if rec.Code != 404 {
			t.Fatalf("answer = %d %s", rec.Code, rec.Body.String())
		}
		stays("another organization")
	})

	t.Run("the right password", func(t *testing.T) {
		rec := g.do(http.MethodPut, target, body(goodPassword), session)
		if rec.Code != http.StatusOK {
			t.Fatalf("answer = %d %s", rec.Code, rec.Body.String())
		}
		got := decodeGrant(t, rec)
		if got.Id != grant.Id || got.Status != gen.GrantStatusOk || got.StatusReason != nil || len(got.Calendars) != 2 {
			t.Errorf("grant = %+v", got)
		}
		for _, it := range g.list(t, session) {
			if it.Id == grant.Id && it.Status != gen.GrantStatusOk {
				t.Errorf("list: the grant is %s", it.Status)
			}
		}
	})
	if strings.Contains(g.logs.String(), goodPassword) || strings.Contains(g.logs.String(), otherPassword) {
		t.Error("a password is in the log")
	}
}

func TestUpdateGrantInterval(t *testing.T) {
	g := newGrantEnv(t)
	session := g.personSession(t, "anna@example.org", "Anna Muster")
	grant := g.connect(t, session)
	target := "/v1/grants/" + grant.Id.String()

	for _, secs := range []int{300, 86400, 1800} {
		rec := g.do(http.MethodPatch, target, map[string]any{"poll_interval_seconds": secs}, session)
		if rec.Code != http.StatusOK {
			t.Fatalf("%d: status = %d: %s", secs, rec.Code, rec.Body.String())
		}
		if got := decodeGrant(t, rec); got.PollIntervalSeconds == nil || *got.PollIntervalSeconds != secs {
			t.Errorf("interval = %v, want %d", got.PollIntervalSeconds, secs)
		}
	}
	checkSaved := func(want int) {
		t.Helper()
		items := g.list(t, session)
		if len(items) != 1 || items[0].Id != grant.Id || items[0].PollIntervalSeconds == nil || *items[0].PollIntervalSeconds != want {
			t.Fatalf("expected the grant with interval %d", want)
		}
	}
	for _, secs := range []any{299, 0, -5, 86401, 330.5, "900", nil} {
		body := map[string]any{}
		if secs != nil {
			body["poll_interval_seconds"] = secs
		}
		rec := g.do(http.MethodPatch, target, body, session)
		if rec.Code != http.StatusBadRequest || readProblem(t, rec).Code != gen.ErrorCodeValidationFailed {
			t.Errorf("%v: answer = %d %s", body, rec.Code, rec.Body.String())
		}
		checkSaved(1800)
	}
	if rec := g.do(http.MethodPatch, "/v1/grants/"+uuid.NewString(), map[string]any{"poll_interval_seconds": 600}, session); rec.Code != http.StatusNotFound {
		t.Errorf("unknown grant: status = %d", rec.Code)
	}
	ben := g.secondSession(t)
	if rec := g.do(http.MethodPatch, target, map[string]any{"poll_interval_seconds": 600}, ben); rec.Code != http.StatusNotFound {
		t.Errorf("another organization: status = %d", rec.Code)
	}
	if items := g.list(t, ben); len(items) != 0 {
		t.Errorf("another organization lists %d grants", len(items))
	}
	reset := map[string]any{"poll_interval_seconds": nil}
	if rec := g.do(http.MethodPatch, target, reset, ben); rec.Code != http.StatusNotFound {
		t.Errorf("reset from another organization: status = %d", rec.Code)
	}
	checkSaved(1800)

	type intervalResponse struct {
		ID      uuid.UUID       `json:"id"`
		Seconds json.RawMessage `json:"poll_interval_seconds"`
	}
	var updated intervalResponse
	rec := g.do(http.MethodPatch, target, reset, session)
	if rec.Code != http.StatusOK || json.Unmarshal(rec.Body.Bytes(), &updated) != nil || updated.ID != grant.Id || string(updated.Seconds) != "null" {
		t.Fatalf("reset: %d %s", rec.Code, rec.Body.String())
	}
	var list struct {
		Items []intervalResponse `json:"items"`
	}
	rec = g.do(http.MethodGet, "/v1/grants", nil, session)
	if rec.Code != http.StatusOK || json.Unmarshal(rec.Body.Bytes(), &list) != nil || len(list.Items) != 1 ||
		list.Items[0].ID != grant.Id || string(list.Items[0].Seconds) != "null" {
		t.Fatalf("list after reset: %d %s", rec.Code, rec.Body.String())
	}
	if rec := g.do(http.MethodPatch, target, map[string]any{"poll_interval_seconds": 330}, session); rec.Code != http.StatusOK {
		t.Fatalf("update after reset: %d %s", rec.Code, rec.Body.String())
	}
	checkSaved(330)
}

func TestGrantRoutesAreOffWithoutAStore(t *testing.T) {
	e := newAuthEnv(t)
	session := e.personSession(t, "anna@example.org", "Anna Muster")
	g := &grantEnv{authEnv: e}
	if rec := g.do(http.MethodGet, "/v1/grants", nil, session); rec.Code != http.StatusNotFound {
		t.Errorf("status = %d, want 404", rec.Code)
	}
}

func TestRateLimitOnTheICloudCredentialChecks(t *testing.T) {
	t.Parallel()

	post := func(g *grantEnv, session *http.Cookie) *httptest.ResponseRecorder {
		return g.do(http.MethodPost, "/v1/grants/icloud", map[string]any{"apple_id": "anna@icloud.example", "app_password": goodPassword}, session)
	}
	put := func(g *grantEnv, session *http.Cookie) *httptest.ResponseRecorder {
		return g.do(http.MethodPut, "/v1/grants/icloud/"+uuid.NewString()+"/credential", map[string]any{"apple_id": "anna@icloud.example", "app_password": goodPassword}, session)
	}
	wantLimited := func(t *testing.T, rec *httptest.ResponseRecorder) {
		t.Helper()
		if rec.Code != http.StatusTooManyRequests {
			t.Fatalf("status = %d, want 429: %s", rec.Code, rec.Body.String())
		}
		if p := readProblem(t, rec); p.Code != gen.ErrorCodeRateLimited {
			t.Errorf("code = %q", p.Code)
		}
		if got := rec.Header().Get("Retry-After"); got != "60" {
			t.Errorf("Retry-After = %q", got)
		}
	}

	t.Run("POST", func(t *testing.T) {
		t.Parallel()
		g := newGrantEnv(t)
		session := g.personSession(t, "anna@example.org", "Anna Muster")
		for i := range httpserver.DefaultConnectRateLimit {
			if got := post(g, session).Code; got != http.StatusCreated {
				t.Fatalf("request %d: status = %d", i+1, got)
			}
		}
		calls := g.icloud.calls
		wantLimited(t, post(g, session))
		if g.icloud.calls != calls {
			t.Errorf("iCloud was called for a refused request")
		}
		// The PUT route shares the counter, whatever the grant ID.
		wantLimited(t, put(g, session))
		// The list is not limited.
		if got := g.do(http.MethodGet, "/v1/grants", nil, session).Code; got != http.StatusOK {
			t.Errorf("list: status = %d, want 200", got)
		}
		// A new window starts after a minute.
		*g.now = g.now.Add(time.Minute)
		if got := post(g, session).Code; got != http.StatusCreated {
			t.Errorf("after the window: status = %d, want 201", got)
		}
	})

	t.Run("PUT with two grant IDs", func(t *testing.T) {
		t.Parallel()
		g := newGrantEnv(t)
		session := g.personSession(t, "anna@example.org", "Anna Muster")
		for i := range httpserver.DefaultConnectRateLimit {
			if got := put(g, session).Code; got != http.StatusNotFound {
				t.Fatalf("request %d: status = %d, want 404", i+1, got)
			}
		}
		wantLimited(t, post(g, session))
	})

	t.Run("accounts and sessions", func(t *testing.T) {
		t.Parallel()
		g := newGrantEnv(t)
		session := g.personSession(t, "anna@example.org", "Anna Muster")
		second := g.secondSession(t)
		for range httpserver.DefaultConnectRateLimit {
			post(g, session)
		}
		wantLimited(t, post(g, session))
		if got := post(g, second).Code; got != http.StatusCreated {
			t.Errorf("second account: status = %d, want 201", got)
		}
		// Requests without a session are refused before they are counted.
		for range httpserver.DefaultConnectRateLimit + 1 {
			r := httptest.NewRequestWithContext(t.Context(), http.MethodPost, "/v1/grants/icloud", strings.NewReader("{}"))
			r.Host, r.RemoteAddr = apiHost, "192.0.2.10:4444"
			r.Header.Set("Origin", appURL)
			r.Header.Set("Content-Type", "application/json")
			rec := httptest.NewRecorder()
			g.h.ServeHTTP(rec, r)
			if rec.Code != http.StatusUnauthorized {
				t.Fatalf("no session: status = %d, want 401", rec.Code)
			}
		}
		*g.now = g.now.Add(time.Minute)
		if got := post(g, second).Code; got != http.StatusCreated {
			t.Errorf("second account after unauthenticated requests: status = %d, want 201", got)
		}
	})
}
