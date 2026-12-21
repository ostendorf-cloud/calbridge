// SPDX-License-Identifier: Elastic-2.0

package httpserver_test

import (
	"context"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"

	"github.com/ostendorf-cloud/calbridge/internal/api/gen"
	"github.com/ostendorf-cloud/calbridge/internal/httpserver"
	"github.com/ostendorf-cloud/calbridge/internal/signin/apple"
)

// appleCancel is the error code Apple sends when the person ends the sign-in.
const appleCancel = "user_cancelled_authorize" // spelling-ok: the error code of Apple

// These tests need no database: the POST of Apple only forwards.

type idleApple struct{}

func (idleApple) AuthCodeURL(string, string) string { return "https://apple.example.net/authorize" }

func (idleApple) Exchange(context.Context, string, string) (apple.Claims, error) {
	return apple.Claims{}, nil
}

func appleHandler(t *testing.T, client httpserver.AppleClient) http.Handler {
	t.Helper()
	h, err := httpserver.New(httpserver.Options{
		Logger:         slog.New(slog.DiscardHandler),
		AllowedOrigins: []string{appURL},
		AllowedHosts:   []string{apiHost},
		Apple:          client,
		AppURL:         appURL,
	})
	if err != nil {
		t.Fatal(err)
	}
	return h
}

func postForm(h http.Handler, path string, form url.Values, header http.Header) *httptest.ResponseRecorder {
	r := httptest.NewRequestWithContext(context.Background(), http.MethodPost, path, strings.NewReader(form.Encode()))
	r.Host = apiHost
	r.RemoteAddr = "192.0.2.10:4444"
	r.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	for k, v := range header {
		r.Header[k] = v
	}
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, r)
	return rec
}

func TestAppleReturnPostForwardsToTheGetRoute(t *testing.T) {
	t.Parallel()

	h := appleHandler(t, idleApple{})
	form := url.Values{"code": {"c.1"}, "state": {"s-1"}, "user": {`{"name":{"firstName":"Ada"}}`}}
	// Apple's POST carries no Origin of the web app: none at all, or the one of Apple.
	for name, header := range map[string]http.Header{
		"no Origin":    nil,
		"Apple Origin": {"Origin": {"https://appleid.apple.com"}},
		"null Origin":  {"Origin": {"null"}},
	} {
		rec := postForm(h, "/v1/auth/apple/callback", form, header)
		if rec.Code != http.StatusSeeOther {
			t.Fatalf("%s: status = %d, want 303: %s", name, rec.Code, rec.Body)
		}
		loc, err := url.Parse(rec.Header().Get("Location"))
		if err != nil {
			t.Fatal(err)
		}
		if loc.Path != "/v1/auth/apple/callback" || loc.Host != "" {
			t.Errorf("%s: Location = %q, want a path on this server", name, loc)
		}
		if got := loc.Query(); got.Get("code") != "c.1" || got.Get("state") != "s-1" || got.Has("error") || got.Has("user") {
			t.Errorf("%s: query = %v, want code and state only", name, got)
		}
		if got := rec.Header().Get("Cache-Control"); got != "no-store" {
			t.Errorf("%s: Cache-Control = %q", name, got)
		}
		if got := rec.Header().Values("Set-Cookie"); len(got) != 0 {
			t.Errorf("%s: the forward sets cookies: %v", name, got)
		}
	}
}

func TestAppleReturnPostForwardsAnError(t *testing.T) {
	t.Parallel()

	rec := postForm(appleHandler(t, idleApple{}), "/v1/auth/apple/callback",
		url.Values{"error": {appleCancel}, "state": {"s-1"}}, nil)
	if rec.Code != http.StatusSeeOther {
		t.Fatalf("status = %d", rec.Code)
	}
	loc, _ := url.Parse(rec.Header().Get("Location"))
	if loc.Query().Get("error") != appleCancel || loc.Query().Get("state") != "s-1" || loc.Query().Has("code") {
		t.Errorf("Location = %q", loc)
	}
	// An empty form forwards to the GET route, which fails the sign-in there.
	rec = postForm(appleHandler(t, idleApple{}), "/v1/auth/apple/callback", url.Values{}, nil)
	if rec.Code != http.StatusSeeOther || rec.Header().Get("Location") != "/v1/auth/apple/callback" {
		t.Errorf("empty form = %d %q", rec.Code, rec.Header().Get("Location"))
	}
}

func TestAppleReturnPostDoesNotEchoMarkup(t *testing.T) {
	t.Parallel()

	rec := postForm(appleHandler(t, idleApple{}), "/v1/auth/apple/callback",
		url.Values{"state": {"a&b=c\r\nX-Evil: 1"}, "code": {"<script>"}}, nil)
	if rec.Code != http.StatusSeeOther {
		t.Fatalf("status = %d", rec.Code)
	}
	if rec.Header().Get("X-Evil") != "" {
		t.Error("a header was injected")
	}
	loc, err := url.Parse(rec.Header().Get("Location"))
	if err != nil {
		t.Fatal(err)
	}
	// The values come back as they went in: encoded once, and not as extra parameters.
	if loc.Query().Get("state") != "a&b=c\r\nX-Evil: 1" || loc.Query().Has("b") {
		t.Errorf("query = %v", loc.Query())
	}
	if strings.Contains(rec.Body.String(), "<script>") {
		t.Error("the body echoes a field")
	}
}

func TestOtherPostRoutesStillNeedAnAllowedOrigin(t *testing.T) {
	t.Parallel()

	h := appleHandler(t, idleApple{})
	for _, path := range []string{
		"/v1/auth/logout",
		"/v1/auth/apple/start",
		"/v1/auth/apple/callback/",
		"/v1/auth/apple/callback/x",
		"/v1/auth/google/callback",
		"/v1/nothing",
	} {
		for name, header := range map[string]http.Header{
			"no Origin":      nil,
			"Apple Origin":   {"Origin": {"https://appleid.apple.com"}},
			"foreign Origin": {"Origin": {"https://evil.example.net"}},
		} {
			rec := postForm(h, path, url.Values{}, header)
			if rec.Code != http.StatusForbidden {
				t.Errorf("POST %s with %s: status = %d, want 403", path, name, rec.Code)
			}
		}
	}
	// The exemption is for POST only: other methods on the path keep their own rules.
	for _, method := range []string{http.MethodPut, http.MethodPatch, http.MethodDelete} {
		r := httptest.NewRequestWithContext(t.Context(), method, "/v1/auth/apple/callback", nil)
		r.Host = apiHost
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, r)
		if rec.Code == http.StatusSeeOther {
			t.Errorf("%s forwarded", method)
		}
	}
}

func TestAppleReturnPostRefusesLongFields(t *testing.T) {
	t.Parallel()

	h := appleHandler(t, idleApple{})
	tests := map[string]url.Values{
		"code":  {"code": {strings.Repeat("a", 2049)}},
		"state": {"state": {strings.Repeat("a", 257)}},
		"error": {"error": {strings.Repeat("a", 257)}},
		"user":  {"user": {strings.Repeat("a", 4097)}},
	}
	for field, form := range tests {
		rec := postForm(h, "/v1/auth/apple/callback", form, nil)
		if rec.Code != http.StatusBadRequest {
			t.Errorf("%s: status = %d, want 400", field, rec.Code)
			continue
		}
		p := readProblem(t, rec)
		if p.Code != gen.ErrorCodeValidationFailed || p.Errors == nil || len(*p.Errors) != 1 || (*p.Errors)[0].Field != field {
			t.Errorf("%s: problem = %+v", field, p)
		}
	}
	// The limits themselves are allowed.
	ok := postForm(h, "/v1/auth/apple/callback", url.Values{
		"code": {strings.Repeat("a", 2048)}, "state": {strings.Repeat("a", 256)}, "user": {strings.Repeat("a", 4096)},
	}, nil)
	if ok.Code != http.StatusSeeOther {
		t.Errorf("fields at the limit: status = %d, want 303", ok.Code)
	}
}

func TestAppleOff(t *testing.T) {
	t.Parallel()

	h := appleHandler(t, nil)
	for _, rec := range []*httptest.ResponseRecorder{
		do(h, http.MethodGet, "/v1/auth/apple/start", apiHost, nil),
		do(h, http.MethodGet, "/v1/auth/apple/callback?code=x&state=y", apiHost, nil),
		postForm(h, "/v1/auth/apple/callback", url.Values{"code": {"x"}, "state": {"y"}}, nil),
	} {
		if rec.Code != http.StatusNotFound {
			t.Errorf("%s: status = %d, want 404", rec.Result().Request.URL, rec.Code)
			continue
		}
		if p := readProblem(t, rec); p.Code != gen.ErrorCodeNotFound {
			t.Errorf("code = %q", p.Code)
		}
	}
}
