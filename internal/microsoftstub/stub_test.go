// SPDX-License-Identifier: Elastic-2.0

package microsoftstub

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/ostendorf-cloud/calbridge/internal/config"
	"github.com/ostendorf-cloud/calbridge/internal/connector"
	"github.com/ostendorf-cloud/calbridge/internal/connector/microsoft"
)

const (
	redirect  = "http://localhost:8080/v1/connect/microsoft/callback"
	graphBase = "http://microsoft-stub:8091/v1.0"
)

// The example of RFC 7636 appendix B.
const (
	verifier  = "dBjftJeZ4CVP-mB92K27uhbUJU1p1r_wW1gFWFOEjXk"
	challenge = "E9Melhoa2OwvFrEMTJguCHaoeK1t8URWbuGJSstw-cM"
)

func newTestStub() (*Stub, http.Handler) {
	s := New(graphBase, "id", "secret", []string{redirect})
	return s, s.Handler()
}

func authParams() url.Values {
	return url.Values{
		"client_id": {"id"}, "redirect_uri": {redirect}, "response_type": {"code"}, "state": {"st"},
		"scope": {"offline_access User.Read Calendars.ReadWrite"}, "code_challenge": {challenge},
		"code_challenge_method": {"S256"},
	}
}

func ctx() context.Context { return context.Background() }

func get(h http.Handler, path, bearer string) *httptest.ResponseRecorder {
	req := httptest.NewRequestWithContext(ctx(), http.MethodGet, path, nil)
	if bearer != "" {
		req.Header.Set("Authorization", "Bearer "+bearer)
	}
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	return rec
}

func post(h http.Handler, path string, form url.Values) *httptest.ResponseRecorder {
	req := httptest.NewRequestWithContext(ctx(), http.MethodPost, path, strings.NewReader(form.Encode()))
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	return rec
}

// approve signs email in and returns the code of the redirect.
func approve(t *testing.T, h http.Handler, email string) string {
	t.Helper()
	form := authParams()
	form.Set("email", email)
	rec := post(h, "/common/oauth2/v2.0/authorize", form)
	if rec.Code != http.StatusSeeOther {
		t.Fatalf("approve: %d %s", rec.Code, rec.Body)
	}
	u, err := url.Parse(rec.Header().Get("Location"))
	if err != nil || u.Query().Get("state") != "st" || !strings.HasPrefix(u.String(), redirect+"?") {
		t.Fatalf("redirect = %q", rec.Header().Get("Location"))
	}
	return u.Query().Get("code")
}

func tokenForm(code string) url.Values {
	return url.Values{
		"grant_type": {"authorization_code"}, "code": {code}, "redirect_uri": {redirect},
		"code_verifier": {verifier}, "client_id": {"id"}, "client_secret": {"secret"},
		"scope": {"offline_access User.Read Calendars.ReadWrite"},
	}
}

type tokens struct {
	AccessToken  string `json:"access_token"`
	RefreshToken string `json:"refresh_token"`
	TokenType    string `json:"token_type"`
	ExpiresIn    int    `json:"expires_in"`
	Scope        string `json:"scope"`
}

func decodeTokens(t *testing.T, rec *httptest.ResponseRecorder) tokens {
	t.Helper()
	if rec.Code != http.StatusOK {
		t.Fatalf("token: %d %s", rec.Code, rec.Body)
	}
	var got tokens
	if err := json.Unmarshal(rec.Body.Bytes(), &got); err != nil {
		t.Fatal(err)
	}
	return got
}

func TestAuthorizeChecks(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name   string
		change func(url.Values)
		want   int
	}{
		{"valid", func(url.Values) {}, http.StatusOK},
		{"wrong client", func(v url.Values) { v.Set("client_id", "other") }, http.StatusBadRequest},
		{"wrong redirect", func(v url.Values) { v.Set("redirect_uri", "http://evil.example/cb") }, http.StatusBadRequest},
		{"no state", func(v url.Values) { v.Del("state") }, http.StatusBadRequest},
		{"no challenge", func(v url.Values) { v.Del("code_challenge") }, http.StatusBadRequest},
		{"plain challenge", func(v url.Values) { v.Set("code_challenge_method", "plain") }, http.StatusBadRequest},
		{"wrong response type", func(v url.Values) { v.Set("response_type", "token") }, http.StatusBadRequest},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			_, h := newTestStub()
			p := authParams()
			tt.change(p)
			rec := get(h, "/organizations/oauth2/v2.0/authorize?"+p.Encode(), "")
			if rec.Code != tt.want {
				t.Fatalf("status = %d, want %d: %s", rec.Code, tt.want, rec.Body)
			}
			if tt.want == http.StatusOK && !strings.Contains(rec.Body.String(), "E-mail address") {
				t.Errorf("the form has no e-mail field: %s", rec.Body)
			}
			// The same checks guard the form post.
			p.Set("email", "anna@example.org")
			if rec := post(h, "/organizations/oauth2/v2.0/authorize", p); (rec.Code == http.StatusSeeOther) != (tt.want == http.StatusOK) {
				t.Errorf("post status = %d", rec.Code)
			}
		})
	}
}

func TestApproveNeedsAnAddress(t *testing.T) {
	t.Parallel()

	_, h := newTestStub()
	form := authParams()
	form.Set("email", "nobody")
	if rec := post(h, "/common/oauth2/v2.0/authorize", form); rec.Code != http.StatusBadRequest {
		t.Fatalf("status = %d", rec.Code)
	}
}

func TestTokenExchange(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name   string
		change func(url.Values)
		want   int
		errKey string
	}{
		{"valid", func(url.Values) {}, http.StatusOK, ""},
		{"wrong verifier", func(v url.Values) { v.Set("code_verifier", "x"+verifier) }, http.StatusBadRequest, "invalid_grant"},
		{"no verifier", func(v url.Values) { v.Del("code_verifier") }, http.StatusBadRequest, "invalid_grant"},
		{"wrong secret", func(v url.Values) { v.Set("client_secret", "nope") }, http.StatusBadRequest, "invalid_client"},
		{"wrong client", func(v url.Values) { v.Set("client_id", "other") }, http.StatusBadRequest, "invalid_client"},
		{"wrong redirect", func(v url.Values) { v.Set("redirect_uri", redirect+"x") }, http.StatusBadRequest, "invalid_grant"},
		{"unknown code", func(v url.Values) { v.Set("code", "nope") }, http.StatusBadRequest, "invalid_grant"},
		{"other grant", func(v url.Values) { v.Set("grant_type", "password") }, http.StatusBadRequest, "unsupported_grant_type"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			_, h := newTestStub()
			form := tokenForm(approve(t, h, "Anna@Example.org"))
			tt.change(form)
			rec := post(h, "/common/oauth2/v2.0/token", form)
			if rec.Code != tt.want {
				t.Fatalf("status = %d, want %d: %s", rec.Code, tt.want, rec.Body)
			}
			if tt.errKey != "" {
				var e map[string]string
				if err := json.Unmarshal(rec.Body.Bytes(), &e); err != nil || e["error"] != tt.errKey {
					t.Fatalf("error = %v (%v), want %q", e, err, tt.errKey)
				}
				return
			}
			got := decodeTokens(t, rec)
			if got.AccessToken == "" || got.RefreshToken == "" || got.TokenType != "Bearer" || got.ExpiresIn != 3600 ||
				!strings.Contains(got.Scope, "Calendars.ReadWrite") {
				t.Errorf("answer = %+v", got)
			}
		})
	}
}

func TestCodeWorksOnce(t *testing.T) {
	t.Parallel()

	_, h := newTestStub()
	form := tokenForm(approve(t, h, "anna@example.org"))
	if rec := post(h, "/common/oauth2/v2.0/token", form); rec.Code != http.StatusOK {
		t.Fatalf("first: %d %s", rec.Code, rec.Body)
	}
	if rec := post(h, "/common/oauth2/v2.0/token", form); rec.Code != http.StatusBadRequest {
		t.Fatalf("second: %d", rec.Code)
	}
}

func TestCodeExpires(t *testing.T) {
	t.Parallel()

	s, h := newTestStub()
	form := tokenForm(approve(t, h, "anna@example.org"))
	later := time.Now().Add(codeTTL + time.Second)
	s.now = func() time.Time { return later }
	if rec := post(h, "/common/oauth2/v2.0/token", form); rec.Code != http.StatusBadRequest {
		t.Fatalf("status = %d", rec.Code)
	}
}

func TestRefresh(t *testing.T) {
	t.Parallel()

	_, h := newTestStub()
	first := decodeTokens(t, post(h, "/common/oauth2/v2.0/token", tokenForm(approve(t, h, "anna@example.org"))))

	refresh := func(token, secret string) *httptest.ResponseRecorder {
		return post(h, "/common/oauth2/v2.0/token", url.Values{
			"grant_type": {"refresh_token"}, "refresh_token": {token}, "client_id": {"id"},
			"client_secret": {secret}, "scope": {"offline_access User.Read Calendars.Read"},
		})
	}
	got := decodeTokens(t, refresh(first.RefreshToken, "secret"))
	if got.AccessToken == "" || got.AccessToken == first.AccessToken || got.RefreshToken == "" ||
		got.Scope != "offline_access User.Read Calendars.Read" {
		t.Errorf("answer = %+v", got)
	}
	// The new access token belongs to the same person.
	var m map[string]string
	rec := get(h, "/v1.0/me", got.AccessToken)
	if err := json.Unmarshal(rec.Body.Bytes(), &m); err != nil || m["mail"] != "anna@example.org" {
		t.Errorf("me = %s", rec.Body)
	}
	for name, rec := range map[string]*httptest.ResponseRecorder{
		"unknown token": refresh("nope", "secret"),
		"wrong secret":  refresh(first.RefreshToken, "nope"),
	} {
		if rec.Code != http.StatusBadRequest {
			t.Errorf("%s: status = %d", name, rec.Code)
		}
	}
}

func TestGraph(t *testing.T) {
	t.Parallel()

	_, h := newTestStub()
	anna := decodeTokens(t, post(h, "/common/oauth2/v2.0/token", tokenForm(approve(t, h, "anna@example.org")))).AccessToken

	var m struct{ ID, Mail, UserPrincipalName string }
	if rec := get(h, "/v1.0/me", anna); rec.Code != http.StatusOK {
		t.Fatalf("me: %d", rec.Code)
	} else if err := json.Unmarshal(rec.Body.Bytes(), &m); err != nil || m.ID == "" || m.Mail != "anna@example.org" || m.UserPrincipalName != m.Mail {
		t.Fatalf("me = %s (%v)", rec.Body, err)
	}

	var cals struct {
		Value []struct {
			ID, Name string
			CanEdit  bool
			Owner    struct{ Address string }
		}
	}
	rec := get(h, "/v1.0/me/calendars", anna)
	if err := json.Unmarshal(rec.Body.Bytes(), &cals); err != nil || len(cals.Value) != 2 {
		t.Fatalf("calendars = %s (%v)", rec.Body, err)
	}
	if c := cals.Value[0]; c.Name != "Calendar" || !c.CanEdit || c.Owner.Address != "anna@example.org" {
		t.Errorf("first calendar = %+v", c)
	}
	if c := cals.Value[1]; c.Name != "Holidays" || c.CanEdit {
		t.Errorf("second calendar = %+v", c)
	}

	for name, bearer := range map[string]string{"no token": "", "unknown token": "nope"} {
		for _, path := range []string{"/v1.0/me", "/v1.0/me/calendars", "/v1.0/me/calendars/calendar/calendarView/delta"} {
			if rec := get(h, path, bearer); rec.Code != http.StatusUnauthorized {
				t.Errorf("%s %s: status = %d", name, path, rec.Code)
			}
		}
	}
}

func TestDeltaLinkIsUnderTheGraphBase(t *testing.T) {
	t.Parallel()

	_, h := newTestStub()
	token := decodeTokens(t, post(h, "/common/oauth2/v2.0/token", tokenForm(approve(t, h, "anna@example.org")))).AccessToken
	for _, path := range []string{
		"/v1.0/me/calendars/calendar/calendarView/delta?startDateTime=2026-01-01T00:00:00Z&endDateTime=2027-01-01T00:00:00Z",
		"/v1.0/me/calendars/holidays/calendarView/delta?$deltatoken=abc",
	} {
		rec := get(h, path, token)
		var page struct {
			Value     []any  `json:"value"`
			DeltaLink string `json:"@odata.deltaLink"`
		}
		if err := json.Unmarshal(rec.Body.Bytes(), &page); err != nil || rec.Code != http.StatusOK {
			t.Fatalf("%s: %d %s", path, rec.Code, rec.Body)
		}
		if len(page.Value) != 0 || !strings.HasPrefix(page.DeltaLink, graphBase+"/me/calendars/") ||
			!strings.Contains(page.DeltaLink, "/calendarView/delta?%24deltatoken=") {
			t.Errorf("%s: page = %+v", path, page)
		}
	}
}

func TestHealthz(t *testing.T) {
	t.Parallel()

	_, h := newTestStub()
	if rec := get(h, "/healthz", ""); rec.Code != http.StatusOK {
		t.Fatalf("status = %d", rec.Code)
	}
}

// TestRealProvider runs the Microsoft 365 connector against the stub, so the stub keeps
// matching what the connector reads.
func TestRealProvider(t *testing.T) {
	t.Parallel()

	srv := httptest.NewUnstartedServer(nil)
	srv.Start()
	t.Cleanup(srv.Close)
	s := New(srv.URL+"/v1.0", "id", "secret", []string{redirect})
	srv.Config.Handler = s.Handler()

	p := microsoft.New(config.Microsoft{
		ClientID: "id", ClientSecret: "secret", Tenant: "common",
		AuthURL: srv.URL + "/common/oauth2/v2.0/authorize", LoginURL: srv.URL, GraphURL: srv.URL + "/v1.0",
	}, redirect)

	authURL := p.AuthCodeURL("st", verifier)
	if !strings.HasPrefix(authURL, srv.URL+"/common/oauth2/v2.0/authorize?") {
		t.Fatalf("AuthCodeURL = %q", authURL)
	}
	u, err := url.Parse(authURL)
	if err != nil {
		t.Fatal(err)
	}
	form := u.Query()
	form.Set("email", "Anna@Example.org")
	req, err := http.NewRequestWithContext(ctx(), http.MethodPost, srv.URL+u.Path, strings.NewReader(form.Encode()))
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	client := &http.Client{CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	resp, err := client.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	_ = resp.Body.Close()
	loc, err := url.Parse(resp.Header.Get("Location"))
	if resp.StatusCode != http.StatusSeeOther || err != nil || loc.Query().Get("state") != "st" {
		t.Fatalf("approve: %d %q", resp.StatusCode, resp.Header.Get("Location"))
	}

	cred, account, err := p.Exchange(ctx(), loc.Query().Get("code"), verifier)
	if err != nil {
		t.Fatalf("Exchange: %v", err)
	}
	if account.Email != "anna@example.org" || account.ID == "" || !microsoft.CanWrite(cred.Scopes) {
		t.Errorf("account = %+v, scopes = %v", account, cred.Scopes)
	}

	cals, err := p.Calendars(ctx(), cred)
	if err != nil || len(cals) != 2 || cals[0].Name != "Calendar" || cals[1].Name != "Holidays" {
		t.Fatalf("Calendars = %+v, %v", cals, err)
	}
	if cals[0].Role != connector.RoleOwner || cals[1].Role != connector.RoleReader {
		t.Errorf("roles = %v and %v", cals[0].Role, cals[1].Role)
	}

	now := time.Now()
	first, err := p.Changes(ctx(), cred, cals[0].ID, nil, now)
	if err != nil || !first.Full || first.Next.Token == "" {
		t.Fatalf("first Changes = %+v, %v", first, err)
	}
	next := first.Next
	second, err := p.Changes(ctx(), cred, cals[0].ID, &next, now)
	if err != nil || second.Full || second.Next.Token == "" {
		t.Fatalf("second Changes = %+v, %v", second, err)
	}

	renewed, err := p.Refresh(ctx(), cred)
	if err != nil || renewed.AccessToken == cred.AccessToken {
		t.Fatalf("Refresh = %+v, %v", renewed, err)
	}
	if _, err := p.Calendars(ctx(), renewed); err != nil {
		t.Errorf("Calendars with the renewed token: %v", err)
	}
}
