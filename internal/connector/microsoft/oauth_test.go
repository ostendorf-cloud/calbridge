// SPDX-License-Identifier: Elastic-2.0

package microsoft

import (
	"context"
	"net/http"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/ostendorf-cloud/calbridge/internal/connector"
)

func TestAuthCodeURL(t *testing.T) {
	t.Parallel()

	f := newFake(t, nil)
	verifier := "dBjftJeZ4CVP-mB92K27uhbUJU1p1r_wW1gFWFOEjXk"
	u, err := url.Parse(f.p.AuthCodeURL("state-1", verifier))
	if err != nil {
		t.Fatal(err)
	}
	if u.Path != "/login/contoso/oauth2/v2.0/authorize" {
		t.Errorf("path = %q", u.Path)
	}
	want := map[string]string{
		"client_id":             "client",
		"response_type":         "code",
		"redirect_uri":          "http://localhost:8765/callback",
		"scope":                 "offline_access User.Read Calendars.ReadWrite",
		"state":                 "state-1",
		"code_challenge":        "E9Melhoa2OwvFrEMTJguCHaoeK1t8URWbuGJSstw-cM",
		"code_challenge_method": "S256",
		"prompt":                "select_account",
	}
	for k, v := range want {
		if got := u.Query().Get(k); got != v {
			t.Errorf("%s = %q, want %q", k, got, v)
		}
	}
	if strings.Contains(u.RawQuery, verifier) || strings.Contains(u.RawQuery, "client-secret") {
		t.Error("the URL holds the verifier or the secret")
	}
}

func tokenServer(t *testing.T, answer string, status int, mail, upn string, seen *url.Values) http.HandlerFunc {
	t.Helper()
	return func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/login/contoso/oauth2/v2.0/token":
			if err := r.ParseForm(); err != nil {
				t.Error(err)
			}
			if seen != nil {
				*seen = r.PostForm
			}
			w.WriteHeader(status)
			_, _ = w.Write([]byte(answer))
		case "/v1.0/me":
			if r.Header.Get("Authorization") != "Bearer new-access" {
				w.WriteHeader(http.StatusUnauthorized)
				return
			}
			if r.URL.Query().Get("$select") != "id,mail,userPrincipalName" {
				t.Errorf("$select = %q", r.URL.Query().Get("$select"))
			}
			_, _ = w.Write([]byte(`{"id":"acct-1","mail":"` + mail + `","userPrincipalName":"` + upn + `"}`))
		default:
			t.Errorf("unexpected path %q", r.URL.Path)
		}
	}
}

func TestExchange(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name      string
		mail, upn string
		wantEmail string
	}{
		{"mail", "anna@example.org", "anna@corp.example", "anna@example.org"},
		{"falls back to the user principal name", "", "anna@corp.example", "anna@corp.example"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			var form url.Values
			f := newFake(t, tokenServer(t,
				`{"access_token":"new-access","refresh_token":"new-refresh","expires_in":3600,"scope":"User.Read Calendars.Read offline_access"}`,
				http.StatusOK, tt.mail, tt.upn, &form))
			c, account, err := f.p.Exchange(context.Background(), "the-code", "the-verifier")
			if err != nil {
				t.Fatalf("Exchange: %v", err)
			}
			if account != (connector.Account{ID: "acct-1", Email: tt.wantEmail}) {
				t.Errorf("account = %+v", account)
			}
			if c.AccessToken.Reveal() != "new-access" || c.RefreshToken.Reveal() != "new-refresh" {
				t.Error("tokens differ")
			}
			if want := testNow.Add(time.Hour); !c.Expiry.Equal(want) {
				t.Errorf("Expiry = %v, want %v", c.Expiry, want)
			}
			if len(c.Scopes) != 3 {
				t.Errorf("Scopes = %v", c.Scopes)
			}
			for k, v := range map[string]string{
				"grant_type": "authorization_code", "code": "the-code", "code_verifier": "the-verifier",
				"client_id": "client", "client_secret": "client-secret", "redirect_uri": "http://localhost:8765/callback",
			} {
				if form.Get(k) != v {
					t.Errorf("form %s = %q, want %q", k, form.Get(k), v)
				}
			}
		})
	}
}

func TestRefresh(t *testing.T) {
	t.Parallel()

	t.Run("asks for the write scope for a writing credential", func(t *testing.T) {
		t.Parallel()
		var form url.Values
		f := newFake(t, tokenServer(t, `{"access_token":"a","expires_in":60}`, http.StatusOK, "", "", &form))
		old := cred()
		old.Scopes = []string{"offline_access", "User.Read", "Calendars.ReadWrite"}
		if _, err := f.p.Refresh(context.Background(), old); err != nil {
			t.Fatalf("Refresh: %v", err)
		}
		if got := form.Get("scope"); got != "offline_access User.Read Calendars.ReadWrite" {
			t.Errorf("scope = %q", got)
		}
	})
	t.Run("asks for the read scopes for a read-only credential", func(t *testing.T) {
		t.Parallel()
		var form url.Values
		f := newFake(t, tokenServer(t, `{"access_token":"a","expires_in":60}`, http.StatusOK, "", "", &form))
		old := cred()
		old.Scopes = []string{"Calendars.Read"}
		if _, err := f.p.Refresh(context.Background(), old); err != nil {
			t.Fatalf("Refresh: %v", err)
		}
		if got := form.Get("scope"); got != "offline_access User.Read Calendars.Read" {
			t.Errorf("scope = %q", got)
		}
	})

	t.Run("keeps the old refresh token", func(t *testing.T) {
		t.Parallel()
		var form url.Values
		f := newFake(t, tokenServer(t, `{"access_token":"new-access","expires_in":60}`, http.StatusOK, "", "", &form))
		old := cred()
		old.Scopes = []string{"Calendars.Read"}
		got, err := f.p.Refresh(context.Background(), old)
		if err != nil {
			t.Fatalf("Refresh: %v", err)
		}
		if got.RefreshToken.Reveal() != "refresh" || got.AccessToken.Reveal() != "new-access" {
			t.Errorf("tokens = %q, %q", got.AccessToken.Reveal(), got.RefreshToken.Reveal())
		}
		if len(got.Scopes) != 1 {
			t.Errorf("Scopes = %v", got.Scopes)
		}
		if form.Get("grant_type") != "refresh_token" || form.Get("refresh_token") != "refresh" {
			t.Errorf("form = %v", form)
		}
	})
	t.Run("takes a rotated refresh token", func(t *testing.T) {
		t.Parallel()
		f := newFake(t, tokenServer(t, `{"access_token":"a","refresh_token":"rotated","expires_in":60}`, http.StatusOK, "", "", nil))
		got, err := f.p.Refresh(context.Background(), cred())
		if err != nil || got.RefreshToken.Reveal() != "rotated" {
			t.Errorf("Refresh = %v, %v", got.RefreshToken.Reveal(), err)
		}
	})
	errs := []struct {
		name   string
		status int
		answer string
		want   connector.Code
	}{
		{"invalid_grant", 400, `{"error":"invalid_grant","error_description":"AADSTS70008 secret text"}`, connector.CodeReauthorize},
		{"interaction_required", 400, `{"error":"interaction_required"}`, connector.CodeReauthorize},
		{"invalid_client", 401, `{"error":"invalid_client"}`, connector.CodeForbidden},
		{"other", 400, `{"error":"invalid_request"}`, connector.CodeInvalidResponse},
		{"not json", 200, `<html>`, connector.CodeInvalidResponse},
	}
	for _, tt := range errs {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			f := newFake(t, tokenServer(t, tt.answer, tt.status, "", "", nil))
			_, err := f.p.Refresh(context.Background(), cred())
			if got := code(t, err); got != tt.want {
				t.Errorf("code = %q, want %q", got, tt.want)
			}
			if strings.Contains(err.Error(), "AADSTS") || strings.Contains(err.Error(), "secret") {
				t.Errorf("error holds provider text: %v", err)
			}
		})
	}
}

func TestExchangeReadOnlyAnswer(t *testing.T) {
	t.Parallel()

	f := newFake(t, tokenServer(t,
		`{"access_token":"new-access","refresh_token":"new-refresh","expires_in":3600,"scope":"User.Read Calendars.Read offline_access"}`,
		http.StatusOK, "anna@example.org", "", nil))
	c, _, err := f.p.Exchange(context.Background(), "the-code", "the-verifier")
	if err != nil {
		t.Fatalf("Exchange: %v", err)
	}
	if CanWrite(c.Scopes) {
		t.Errorf("CanWrite(%v) = true for a read-only answer", c.Scopes)
	}
}

func TestExchangeScopes(t *testing.T) {
	t.Parallel()

	const tokens = `"access_token":"new-access","refresh_token":"new-refresh","expires_in":3600`
	tests := []struct {
		name      string
		answer    string
		wantCode  connector.Code
		wantWrite bool
		// wantRefresh is the scope the next renewal asks for.
		wantRefresh string
	}{
		{"full", `{` + tokens + `,"scope":"User.Read Calendars.ReadWrite"}`, "", true, Scopes},
		{"full with the Graph prefix in another case", `{` + tokens + `,"scope":"HTTPS://Graph.Microsoft.com/calendars.READWRITE"}`, "", true, Scopes},
		{"read only", `{` + tokens + `,"scope":"User.Read Calendars.Read"}`, "", false, ReadScopes},
		{"read only with the Graph prefix in another case", `{` + tokens + `,"scope":"https://graph.microsoft.com/calendars.read"}`, "", false, ReadScopes},
		{"no scope data", `{` + tokens + `}`, "", false, ReadScopes},
		{"no calendar scope", `{` + tokens + `,"scope":"openid User.Read"}`, connector.CodeCalendarReadRequired, false, ""},
		{"a longer scope name", `{` + tokens + `,"scope":"User.Read Calendars.Read.Shared Calendars.ReadBasic"}`, connector.CodeCalendarReadRequired, false, ""},
		{"the scope of another resource", `{` + tokens + `,"scope":"https://example.org/Calendars.Read"}`, connector.CodeCalendarReadRequired, false, ""},
		{"no calendar scope and no refresh token", `{"access_token":"new-access","expires_in":3600,"scope":"User.Read"}`, connector.CodeForbidden, false, ""},
		{"no calendar scope and no access token", `{"refresh_token":"r","expires_in":3600,"scope":"User.Read"}`, connector.CodeInvalidResponse, false, ""},
		{"not json", `<html>`, connector.CodeInvalidResponse, false, ""},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			var form url.Values
			answer := tokenServer(t, tt.answer, http.StatusOK, "anna@example.org", "", &form)
			f := newFake(t, func(w http.ResponseWriter, r *http.Request) {
				if tt.wantCode != "" && r.URL.Path == "/v1.0/me" {
					t.Error("the account is read after a refused exchange")
				}
				answer(w, r)
			})
			c, _, err := f.p.Exchange(t.Context(), "the-code", "the-verifier")
			if tt.wantCode != "" {
				if got := code(t, err); got != tt.wantCode {
					t.Errorf("code = %q, want %q", got, tt.wantCode)
				}
				return
			}
			if err != nil {
				t.Fatalf("Exchange: %v", err)
			}
			if got := CanWrite(c.Scopes); got != tt.wantWrite {
				t.Errorf("CanWrite(%v) = %v, want %v", c.Scopes, got, tt.wantWrite)
			}
			if _, err := f.p.Refresh(t.Context(), c); err != nil {
				t.Fatalf("Refresh: %v", err)
			}
			if got := form.Get("scope"); got != tt.wantRefresh {
				t.Errorf("the renewal asks for %q, want %q", got, tt.wantRefresh)
			}
		})
	}
}

func TestCanWrite(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name   string
		scopes []string
		want   bool
	}{
		{"nil", nil, false},
		{"short name", []string{"User.Read", "Calendars.ReadWrite"}, true},
		{"URI form", []string{"https://graph.microsoft.com/Calendars.ReadWrite"}, true},
		{"other case", []string{"calendars.readwrite"}, true},
		{"read only", []string{"offline_access", "User.Read", "Calendars.Read"}, false},
		{"other resource", []string{"https://example.org/Calendars.ReadWrite"}, false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			if got := CanWrite(tt.scopes); got != tt.want {
				t.Errorf("CanWrite(%v) = %v, want %v", tt.scopes, got, tt.want)
			}
			if got := (&Provider{}).CanWrite(tt.scopes); got != tt.want {
				t.Errorf("Provider.CanWrite(%v) = %v, want %v", tt.scopes, got, tt.want)
			}
		})
	}
}
