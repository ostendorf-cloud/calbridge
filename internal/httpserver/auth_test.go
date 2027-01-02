// SPDX-License-Identifier: Elastic-2.0

package httpserver_test

import (
	"bytes"
	"context"
	"log/slog"
	"net/http"
	"net/http/httptest"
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
	"github.com/ostendorf-cloud/calbridge/internal/mail/mailtest"
	"github.com/ostendorf-cloud/calbridge/internal/share"
	"github.com/ostendorf-cloud/calbridge/internal/signin"
)

const (
	appURL  = "https://app.example.com"
	apiHost = "api.example.com"
)

type authEnv struct {
	h       http.Handler
	pool    *pgxpool.Pool
	service *signin.Service
	logs    *bytes.Buffer
	now     *time.Time
	mail    *mailtest.Recorder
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
	policy, err := pgxpool.New(t.Context(), dbtest.APIURL(url))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(policy.Close)
	svc, err := signin.New(t.Context(), pool, policy, config.Config{AppURL: appURL, AllowedOrigins: []string{appURL}}, httpserver.AccountLimits(100), nil)
	if err != nil {
		t.Fatal(err)
	}
	logs := &bytes.Buffer{}
	now := time.Date(2026, 12, 20, 12, 0, 0, 0, time.UTC)
	recorder := &mailtest.Recorder{}
	o := httpserver.Options{
		Logger:         slog.New(slog.NewJSONHandler(&syncWriter{w: logs}, &slog.HandlerOptions{Level: slog.LevelDebug})),
		Database:       pool,
		AllowedOrigins: []string{appURL},
		AllowedHosts:   []string{apiHost},
		SignIn:         svc,
		Shares: &share.Service{
			Pool: pool, Limits: config.ShareLimits{MaxOpenOffers: 2, MaxAccepted: 20, MaxOffersPerDay: 50, OfferTTL: 14 * 24 * time.Hour},
			Mail: recorder, AppURL: appURL,
		},
		AppURL: appURL,
		Now:    func() time.Time { return now },
	}
	for _, opt := range opts {
		opt(&o)
	}
	h, err := httpserver.New(o)
	if err != nil {
		t.Fatal(err)
	}
	return &authEnv{h: h, pool: pool, service: svc, logs: logs, now: &now, mail: recorder, url: url}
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

func (e *authEnv) personSession(t *testing.T, email, name string) *http.Cookie {
	t.Helper()
	id, _ := e.personalOwner(t, name)
	cookie := dbtest.Session(t, e.pool, id, email)
	if _, err := e.owner(t).Exec(t.Context(), "INSERT INTO accounts_go.account_profiles(id,account_id,display_name,created_at,updated_at) VALUES(uuidv7(),$1,$2,now(),now())", id, name); err != nil {
		t.Fatal(err)
	}
	return cookie
}

func (e *authEnv) personalOwner(t *testing.T, name string) (uuid.UUID, uuid.UUID) {
	t.Helper()
	id, org := uuid.New(), uuid.New()
	owner := e.owner(t)
	for _, q := range []struct {
		sql  string
		args []any
	}{
		{"INSERT INTO public.accounts(id,display_name,state,created_at,updated_at) VALUES($1,$2,'active',now(),now())", []any{id, name}},
		{"INSERT INTO public.organizations(id,name,kind,owner_account_id,created_at,updated_at) VALUES($1,$2,'personal',$3,now(),now())", []any{org, name, id}},
		{"INSERT INTO public.organization_members(organization_id,account_id,role,created_at) VALUES($1,$2,'owner',now())", []any{org, id}},
	} {
		if _, err := owner.Exec(t.Context(), q.sql, q.args...); err != nil {
			t.Fatal(err)
		}
	}
	return id, org
}

func (e *authEnv) legacyOwner(t *testing.T) (uuid.UUID, uuid.UUID) {
	t.Helper()
	id, org := e.personalOwner(t, "Owner")
	if _, err := e.owner(t).Exec(t.Context(), `INSERT INTO public.invitations (id,token_hash,email,expires_at,used_at,used_by_account_id,created_at,updated_at)
 VALUES(uuidv7(),sha256(uuid_send(uuidv7())),'original@example.org',now()+interval '1 day',now(),$1,now(),now()),
 (uuidv7(),sha256(uuid_send(uuidv7())),'pending@example.org',now()+interval '1 day',NULL,NULL,now(),now())`, id); err != nil {
		t.Fatal(err)
	}
	return id, org
}

func TestSharedSession(t *testing.T) {
	e := newAuthEnv(t)
	session := e.personSession(t, "owner@example.org", "Owner")
	if got := e.req("GET", "/v1/me", nil, session); got.Code != 200 {
		t.Fatal(got.Code)
	}
	if got := e.req("PATCH", "/v1/me", http.Header{"Origin": {appURL}}, session); got.Code != 403 {
		t.Fatalf("missing proof = %d", got.Code)
	}
	if got := e.req("GET", "/auth/v1/sessions/current", nil, session); got.Code != 200 {
		t.Fatalf("current = %d", got.Code)
	}
	if _, err := e.pool.Exec(t.Context(), "UPDATE public.accounts SET state='disabled'"); err != nil {
		t.Fatal(err)
	}
	for _, path := range []string{"/v1/me", "/auth/v1/sessions/current", "/v1/me/export"} {
		if got := e.req("GET", path, nil, session); got.Code != 401 && got.Code != 403 {
			t.Errorf("%s disabled = %d", path, got.Code)
		}
	}
}

func TestSharedSessionNeedsPersonalMembership(t *testing.T) {
	e := newAuthEnv(t)
	session := e.personSession(t, "member@example.org", "Member")
	owner := e.owner(t)
	for _, path := range []string{"/v1/me", "/auth/v1/sessions/current"} {
		if got := e.req("GET", path, nil, session); got.Code != 200 {
			t.Fatalf("%s owner = %d", path, got.Code)
		}
	}
	if _, err := owner.Exec(t.Context(), "DELETE FROM public.organization_members"); err != nil {
		t.Fatal(err)
	}
	for _, path := range []string{"/v1/me", "/auth/v1/sessions/current"} {
		if got := e.req("GET", path, nil, session); got.Code != 401 && got.Code != 403 {
			t.Errorf("%s without membership = %d", path, got.Code)
		}
	}
}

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
		// The webhook of Google: the channel token is its secret. See push_test.go.
		"POST /v1/push/google":    true,
		"POST /v1/push/microsoft": true,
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
