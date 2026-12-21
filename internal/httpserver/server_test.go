// SPDX-License-Identifier: Elastic-2.0

package httpserver_test

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	openapi_types "github.com/oapi-codegen/runtime/types"

	"github.com/ostendorf-cloud/calbridge/internal/api/gen"
	"github.com/ostendorf-cloud/calbridge/internal/httpserver"
)

// fakeDB is a database that answers with a fixed error.
type fakeDB struct{ err error }

func (f fakeDB) Ping(context.Context) error { return f.err }

func newHandler(t *testing.T, db httpserver.Pinger, lc *httpserver.Lifecycle) http.Handler {
	t.Helper()
	h, err := httpserver.New(httpserver.Options{
		Logger:         slog.New(slog.DiscardHandler),
		Database:       db,
		AllowedOrigins: []string{"https://app.example.com"},
		AllowedHosts:   []string{"api.example.com"},
		Lifecycle:      lc,
	})
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	return h
}

func do(h http.Handler, method, path, host string, header http.Header) *httptest.ResponseRecorder {
	req := httptest.NewRequestWithContext(context.Background(), method, path, nil)
	req.Host = host
	for k, v := range header {
		req.Header[k] = v
	}
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	return rec
}

func readProblem(t *testing.T, rec *httptest.ResponseRecorder) gen.Problem {
	t.Helper()
	if got := rec.Header().Get("Content-Type"); got != httpserver.ProblemContentType {
		t.Fatalf("Content-Type = %q, want %q", got, httpserver.ProblemContentType)
	}
	body, _ := io.ReadAll(rec.Body)
	var p gen.Problem
	if err := json.Unmarshal(body, &p); err != nil {
		t.Fatalf("the body is not a problem: %v: %s", err, body)
	}
	return p
}

func TestLiveness(t *testing.T) {
	t.Parallel()

	// Liveness checks nothing: it answers while the database is down.
	h := newHandler(t, fakeDB{err: errors.New("down")}, nil)
	rec := do(h, http.MethodGet, "/healthz", "10.0.0.7:8080", nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200", rec.Code)
	}
	if got := strings.TrimSpace(rec.Body.String()); got != `{"status":"ok"}` {
		t.Errorf("body = %s", got)
	}
}

func TestReadiness(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name       string
		db         httpserver.Pinger
		shutdown   bool
		wantStatus int
	}{
		{"database works", fakeDB{}, false, http.StatusOK},
		{"no database to check", nil, false, http.StatusOK},
		{"database fails", fakeDB{err: errors.New("connection refused: password=hunter2")}, false, http.StatusServiceUnavailable},
		{"shutting down", fakeDB{}, true, http.StatusServiceUnavailable},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			lc := httpserver.NewLifecycle()
			if tt.shutdown {
				lc.Begin()
			}
			h := newHandler(t, tt.db, lc)
			rec := do(h, http.MethodGet, "/readyz", "10.0.0.7:8080", nil)
			if rec.Code != tt.wantStatus {
				t.Fatalf("status = %d, want %d", rec.Code, tt.wantStatus)
			}
			if tt.wantStatus == http.StatusOK {
				if got := strings.TrimSpace(rec.Body.String()); got != `{"status":"ready"}` {
					t.Errorf("body = %s", got)
				}
				return
			}
			p := readProblem(t, rec)
			if p.Code != gen.ErrorCodeInternal || p.Status != http.StatusServiceUnavailable {
				t.Errorf("problem = %+v", p)
			}
			// The cause stays in the log and never reaches the answer.
			if strings.Contains(rec.Body.String(), "hunter2") {
				t.Error("the body leaks the cause")
			}
		})
	}
}

func TestUnknownPathIsAProblem(t *testing.T) {
	t.Parallel()

	h := newHandler(t, fakeDB{}, nil)
	rec := do(h, http.MethodGet, "/v1/nothing", "api.example.com", nil)
	if rec.Code != http.StatusNotFound {
		t.Fatalf("status = %d, want 404", rec.Code)
	}
	if p := readProblem(t, rec); p.Code != gen.ErrorCodeNotFound {
		t.Errorf("code = %q, want not_found", p.Code)
	}
}

func TestWrongMethodAnswersAllow(t *testing.T) {
	t.Parallel()

	h := newHandler(t, fakeDB{}, nil)
	rec := do(h, http.MethodPost, "/healthz", "api.example.com", http.Header{"Origin": {"https://app.example.com"}})
	if rec.Code != http.StatusMethodNotAllowed {
		t.Fatalf("status = %d, want 405", rec.Code)
	}
	if got := rec.Header().Get("Allow"); !strings.Contains(got, "GET") {
		t.Errorf("Allow = %q", got)
	}
	readProblem(t, rec)
}

func TestHostIsChecked(t *testing.T) {
	t.Parallel()

	h := newHandler(t, fakeDB{}, nil)
	if rec := do(h, http.MethodGet, "/v1/nothing", "evil.example.net", nil); rec.Code != http.StatusMisdirectedRequest {
		t.Errorf("foreign host: status = %d, want 421", rec.Code)
	}
	// The probes answer on any host: the platform calls them by address.
	if rec := do(h, http.MethodGet, "/healthz", "10.1.2.3:8080", nil); rec.Code != http.StatusOK {
		t.Errorf("probe on an address: status = %d, want 200", rec.Code)
	}
}

func TestWritingRequestNeedsOrigin(t *testing.T) {
	t.Parallel()

	h := newHandler(t, fakeDB{}, nil)
	rec := do(h, http.MethodPost, "/v1/nothing", "api.example.com", nil)
	if rec.Code != http.StatusForbidden {
		t.Fatalf("status = %d, want 403", rec.Code)
	}
	if p := readProblem(t, rec); p.Code != gen.ErrorCodeOriginNotAllowed {
		t.Errorf("code = %q, want origin_not_allowed", p.Code)
	}
}

func TestHeaders(t *testing.T) {
	t.Parallel()

	h := newHandler(t, fakeDB{}, nil)
	rec := do(h, http.MethodGet, "/healthz", "api.example.com", http.Header{
		"X-Request-Id": {"abc-123"},
		"Origin":       {"https://app.example.com"},
	})
	if got := rec.Header().Get("X-Request-ID"); got != "abc-123" {
		t.Errorf("X-Request-ID = %q, want the one of the caller", got)
	}
	rec = do(h, http.MethodGet, "/healthz", "api.example.com", http.Header{"X-Request-Id": {"bad id with spaces"}})
	if got := rec.Header().Get("X-Request-ID"); got == "" || got == "bad id with spaces" {
		t.Errorf("X-Request-ID = %q, want a new one", got)
	}
	for name, want := range map[string]string{
		"X-Content-Type-Options":    "nosniff",
		"Content-Security-Policy":   "default-src 'none'; frame-ancestors 'none'",
		"Referrer-Policy":           "same-origin",
		"Strict-Transport-Security": "max-age=63072000; includeSubDomains",
	} {
		if got := rec.Header().Get(name); got != want {
			t.Errorf("%s = %q, want %q", name, got, want)
		}
	}
}

func TestCORSOnlyForAllowedOrigins(t *testing.T) {
	t.Parallel()

	h := newHandler(t, fakeDB{}, nil)
	allowed := do(h, http.MethodGet, "/healthz", "api.example.com", http.Header{"Origin": {"https://app.example.com"}})
	if got := allowed.Header().Get("Access-Control-Allow-Origin"); got != "https://app.example.com" {
		t.Errorf("allowed origin: Access-Control-Allow-Origin = %q", got)
	}
	other := do(h, http.MethodGet, "/healthz", "api.example.com", http.Header{"Origin": {"https://evil.example.net"}})
	if got := other.Header().Get("Access-Control-Allow-Origin"); got != "" {
		t.Errorf("other origin: Access-Control-Allow-Origin = %q, want none", got)
	}
}

func TestMetricsCountRequests(t *testing.T) {
	t.Parallel()

	m := httpserver.NewMetrics()
	h, err := httpserver.New(httpserver.Options{Logger: slog.New(slog.DiscardHandler), Metrics: m, AllowedHosts: []string{"api.example.com"}})
	if err != nil {
		t.Fatal(err)
	}
	do(h, http.MethodGet, "/healthz", "api.example.com", nil)
	do(h, http.MethodGet, "/some/raw/path/123", "api.example.com", nil)

	rec := httptest.NewRecorder()
	m.Handler().ServeHTTP(rec, httptest.NewRequestWithContext(context.Background(), http.MethodGet, "/metrics", nil))
	body := rec.Body.String()
	if !strings.Contains(body, `calbridge_http_requests_total{method="GET",route="GET /healthz",status="200"} 1`) {
		t.Errorf("no counter for the probe in:\n%s", body)
	}
	// The label is the route, never the raw path, so it stays bounded.
	if strings.Contains(body, "/some/raw/path") || !strings.Contains(body, `route="unmatched"`) {
		t.Errorf("an unknown path must count as unmatched:\n%s", body)
	}
}

func TestRecoversFromPanic(t *testing.T) {
	t.Parallel()

	h, err := httpserver.New(httpserver.Options{
		Logger:       slog.New(slog.DiscardHandler),
		AllowedHosts: []string{"api.example.com"},
		API:          &panicAPI{},
	})
	if err != nil {
		t.Fatal(err)
	}
	rec := do(h, http.MethodGet, "/healthz", "api.example.com", nil)
	if rec.Code != http.StatusInternalServerError {
		t.Fatalf("status = %d, want 500", rec.Code)
	}
	if p := readProblem(t, rec); p.Code != gen.ErrorCodeInternal {
		t.Errorf("code = %q", p.Code)
	}
}

type panicAPI struct{ httpserver.API }

func (*panicAPI) GetLiveness(context.Context, gen.GetLivenessRequestObject) (gen.GetLivenessResponseObject, error) {
	panic("boom")
}

func TestBodyIsLimited(t *testing.T) {
	t.Parallel()

	h := newHandler(t, fakeDB{}, nil)
	req := httptest.NewRequestWithContext(context.Background(), http.MethodGet, "/healthz", strings.NewReader("x"))
	req.Host = "api.example.com"
	req.ContentLength = httpserver.MaxBodyBytes + 1
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusRequestEntityTooLarge {
		t.Errorf("status = %d, want 413", rec.Code)
	}
}

func TestProblemFromHidesUnknownErrors(t *testing.T) {
	t.Parallel()

	p := httpserver.ProblemFrom(errors.New("pq: password for user calbridge failed"))
	if p.Code != gen.ErrorCodeInternal || p.Status != http.StatusInternalServerError {
		t.Errorf("problem = %+v", p)
	}
	if strings.Contains(p.Title, "password") || (p.Detail != nil && strings.Contains(*p.Detail, "password")) {
		t.Errorf("the problem leaks the error: %+v", p)
	}
}

func TestStatusTableCoversEveryCode(t *testing.T) {
	t.Parallel()

	for _, code := range []gen.ErrorCode{
		gen.ErrorCodeUnauthenticated, gen.ErrorCodeOriginNotAllowed, gen.ErrorCodeForbidden, gen.ErrorCodeNotFound, gen.ErrorCodeValidationFailed,
		gen.ErrorCodeConflict, gen.ErrorCodeInvalidState, gen.ErrorCodeLastIdentity, gen.ErrorCodePayloadTooLarge, gen.ErrorCodeRateLimited, gen.ErrorCodeInternal,
		gen.ErrorCodeIcloudCredentialRejected, gen.ErrorCodeIcloudAccountMismatch, gen.ErrorCodeProviderUnavailable,
		gen.ErrorCodeShareTokenInvalid, gen.ErrorCodeShareLimitReached, gen.ErrorCodeGrantInUse, gen.ErrorCodeCalendarInUse, gen.ErrorCodeNotImplemented,
		gen.ErrorCodeIdentityInUse, gen.ErrorCodeSigninFailed, gen.ErrorCodePasskeyInvalid,
	} {
		if httpserver.StatusByCode[code] == 0 {
			t.Errorf("no status for the code %q", code)
		}
	}
	if len(httpserver.StatusByCode) != 22 {
		t.Errorf("the table has %d codes, the contract has 22", len(httpserver.StatusByCode))
	}
}

// The routes of the connections are in the contract and answer 501 not_implemented. A route needs
// a session, so the routes are checked through the router without one (401, which shows they
// exist and are guarded) and the operations are called with a session through the handler.
func TestConnectionRoutesAreNotImplemented(t *testing.T) {
	t.Parallel()

	const id = "0197f2a0-0000-7000-8000-000000000001"
	var uid openapi_types.UUID
	if err := uid.UnmarshalText([]byte(id)); err != nil {
		t.Fatal(err)
	}
	connections := httpserver.Connections{}
	tests := []struct {
		name   string
		method string
		path   string
		call   func() error
	}{
		{"list", http.MethodGet, "/v1/connections", func() error {
			_, err := connections.ListConnections(context.Background(), gen.ListConnectionsRequestObject{})
			return err
		}},
		{"get", http.MethodGet, "/v1/connections/" + id, func() error {
			_, err := connections.GetConnection(context.Background(), gen.GetConnectionRequestObject{ConnectionId: uid})
			return err
		}},
		{"update", http.MethodPatch, "/v1/connections/" + id, func() error {
			_, err := connections.UpdateConnection(context.Background(), gen.UpdateConnectionRequestObject{ConnectionId: uid})
			return err
		}},
	}
	h := newHandler(t, fakeDB{}, nil)
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			header := http.Header{"Origin": {"https://app.example.com"}, "Content-Type": {"application/json"}}
			rec := do(h, tt.method, tt.path, "api.example.com", header)
			if rec.Code != http.StatusUnauthorized {
				t.Fatalf("status without a session = %d, want 401: %s", rec.Code, rec.Body.String())
			}

			rec = httptest.NewRecorder()
			httpserver.WriteProblem(rec, httptest.NewRequestWithContext(context.Background(), tt.method, tt.path, nil), tt.call())
			if rec.Code != http.StatusNotImplemented {
				t.Fatalf("status = %d, want 501: %s", rec.Code, rec.Body.String())
			}
			if p := readProblem(t, rec); p.Code != gen.ErrorCodeNotImplemented {
				t.Errorf("code = %q, want not_implemented", p.Code)
			}
		})
	}
}
