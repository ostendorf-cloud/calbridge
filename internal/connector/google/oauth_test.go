// SPDX-License-Identifier: Elastic-2.0

package google

import (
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
	if u.Path != "/auth" {
		t.Errorf("path = %q", u.Path)
	}
	want := map[string]string{
		"client_id":              "client",
		"response_type":          "code",
		"redirect_uri":           "http://localhost:8765/callback",
		"scope":                  "openid email https://www.googleapis.com/auth/calendar.readonly https://www.googleapis.com/auth/calendar.events.owned",
		"state":                  "state-1",
		"code_challenge":         "E9Melhoa2OwvFrEMTJguCHaoeK1t8URWbuGJSstw-cM",
		"code_challenge_method":  "S256",
		"access_type":            "offline",
		"prompt":                 "consent",
		"include_granted_scopes": "true",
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

// tokenServer answers the token endpoint with the given body and the userinfo endpoint.
func tokenServer(t *testing.T, answer string, status int, userinfo string, seen *url.Values) http.HandlerFunc {
	t.Helper()
	return func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/token":
			if err := r.ParseForm(); err != nil {
				t.Error(err)
			}
			if seen != nil {
				*seen = r.PostForm
			}
			w.WriteHeader(status)
			_, _ = w.Write([]byte(answer))
		case "/userinfo":
			if r.Header.Get("Authorization") != "Bearer new-access" {
				w.WriteHeader(http.StatusUnauthorized)
				return
			}
			_, _ = w.Write([]byte(userinfo))
		default:
			t.Errorf("unexpected path %q", r.URL.Path)
		}
	}
}

const (
	scopeAnswer = `openid https://www.googleapis.com/auth/userinfo.email https://www.googleapis.com/auth/calendar.readonly`
	goodToken   = `{"access_token":"new-access","refresh_token":"new-refresh","expires_in":3599,"scope":"` + scopeAnswer + `","token_type":"Bearer"}`
	goodInfo    = `{"sub":"1234567890","email":"anna@example.org","email_verified":true}`
)

func TestExchange(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name     string
		answer   string
		status   int
		userinfo string
		wantCode connector.Code
	}{
		{"works", goodToken, 200, goodInfo, ""},
		{"no refresh token", `{"access_token":"new-access","expires_in":3599,"scope":"` + scopeAnswer + `"}`, 200, goodInfo, connector.CodeInvalidResponse},
		{"no calendar scope", `{"access_token":"new-access","refresh_token":"r","expires_in":3599,"scope":"openid email"}`, 200, goodInfo, connector.CodeCalendarReadRequired},
		{"write scope only", `{"access_token":"new-access","refresh_token":"r","expires_in":3599,"scope":"openid email ` + WriteScope + `"}`, 200, goodInfo, connector.CodeCalendarReadRequired},
		{"no calendar scope and no refresh token", `{"access_token":"new-access","expires_in":3599,"scope":"openid email"}`, 200, goodInfo, connector.CodeInvalidResponse},
		{"no calendar scope and no expiry", `{"access_token":"new-access","refresh_token":"r","scope":"openid email"}`, 200, goodInfo, connector.CodeInvalidResponse},
		{"blank scope", `{"access_token":"new-access","refresh_token":"r","expires_in":3599,"scope":" "}`, 200, goodInfo, connector.CodeInvalidResponse},
		{"no scope at all", `{"access_token":"new-access","refresh_token":"r","expires_in":3599}`, 200, goodInfo, connector.CodeInvalidResponse},
		{"no access token", `{"refresh_token":"r","expires_in":3599,"scope":"` + scopeAnswer + `"}`, 200, goodInfo, connector.CodeInvalidResponse},
		{"no expiry", `{"access_token":"new-access","refresh_token":"r","scope":"` + scopeAnswer + `"}`, 200, goodInfo, connector.CodeInvalidResponse},
		{"not json", `<html>`, 200, goodInfo, connector.CodeInvalidResponse},
		{"bad code", `{"error":"invalid_grant","error_description":"Bad Request"}`, 400, goodInfo, connector.CodeReauthorize},
		{"bad client", `{"error":"invalid_client"}`, 401, goodInfo, connector.CodeForbidden},
		{"server error", `oops`, 500, goodInfo, connector.CodeUnavailable},
		{"no account ID", goodToken, 200, `{"email":"anna@example.org"}`, connector.CodeInvalidResponse},
		{"userinfo not json", goodToken, 200, `nope`, connector.CodeInvalidResponse},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			var form url.Values
			f := newFake(t, tokenServer(t, tt.answer, tt.status, tt.userinfo, &form))
			cred, account, err := f.p.Exchange(t.Context(), "the-code", "the-verifier")
			if tt.wantCode != "" {
				if got := code(t, err); got != tt.wantCode {
					t.Errorf("code = %q, want %q", got, tt.wantCode)
				}
				return
			}
			if err != nil {
				t.Fatalf("Exchange: %v", err)
			}
			if account.ID != "1234567890" || account.Email != "anna@example.org" {
				t.Errorf("account = %+v", account)
			}
			if cred.AccessToken.Reveal() != "new-access" || cred.RefreshToken.Reveal() != "new-refresh" {
				t.Errorf("tokens = %v", cred)
			}
			if want := testNow.Add(3599 * time.Second); !cred.Expiry.Equal(want) {
				t.Errorf("expiry = %v, want %v", cred.Expiry, want)
			}
			if len(cred.Scopes) != 3 || cred.Scopes[2] != CalendarScope {
				t.Errorf("scopes = %v", cred.Scopes)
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

	t.Run("keeps the refresh token and the scopes", func(t *testing.T) {
		t.Parallel()
		var form url.Values
		f := newFake(t, tokenServer(t, `{"access_token":"new-access","expires_in":3599}`, 200, "", &form))
		got, err := f.p.Refresh(t.Context(), cred())
		if err != nil {
			t.Fatalf("Refresh: %v", err)
		}
		if got.AccessToken.Reveal() != "new-access" || got.RefreshToken.Reveal() != "refresh" {
			t.Errorf("tokens = %v", got)
		}
		if len(got.Scopes) != 1 || got.Scopes[0] != CalendarScope {
			t.Errorf("scopes = %v", got.Scopes)
		}
		if form.Get("grant_type") != "refresh_token" || form.Get("refresh_token") != "refresh" || form.Get("client_secret") != "client-secret" {
			t.Errorf("form = %v", form)
		}
	})

	t.Run("takes a new refresh token", func(t *testing.T) {
		t.Parallel()
		f := newFake(t, tokenServer(t, `{"access_token":"new-access","refresh_token":"rotated","expires_in":3599,"scope":"a b"}`, 200, "", nil))
		got, err := f.p.Refresh(t.Context(), cred())
		if err != nil || got.RefreshToken.Reveal() != "rotated" || len(got.Scopes) != 2 {
			t.Errorf("Refresh = %v, %v", got, err)
		}
	})

	for _, tt := range []struct {
		name   string
		answer string
		status int
		want   connector.Code
	}{
		// An app in Testing status gets this after 7 days, and a revoked grant gets it at once.
		{"expired in testing status", `{"error":"invalid_grant","error_description":"Token has been expired or revoked."}`, 400, connector.CodeReauthorize},
		{"bad client", `{"error":"invalid_client"}`, 401, connector.CodeForbidden},
		{"unavailable", `busy`, 503, connector.CodeUnavailable},
		{"not a token", `{"hello":1}`, 200, connector.CodeInvalidResponse},
	} {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			f := newFake(t, tokenServer(t, tt.answer, tt.status, "", nil))
			_, err := f.p.Refresh(t.Context(), cred())
			if got := code(t, err); got != tt.want {
				t.Errorf("code = %q, want %q", got, tt.want)
			}
			if strings.Contains(err.Error(), "refresh") || strings.Contains(err.Error(), "expired") {
				t.Errorf("the error holds provider text: %v", err)
			}
		})
	}
}

func TestExchangeWriteScope(t *testing.T) {
	t.Parallel()

	both := scopeAnswer + " " + WriteScope
	tests := []struct {
		name      string
		scope     string
		wantWrite bool
	}{
		{"both calendar scopes", both, true},
		{"read scope only, the person unticked writing", scopeAnswer, false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			answer := `{"access_token":"new-access","refresh_token":"new-refresh","expires_in":3599,"scope":"` + tt.scope + `"}`
			f := newFake(t, tokenServer(t, answer, 200, goodInfo, nil))
			cred, _, err := f.p.Exchange(t.Context(), "the-code", "the-verifier")
			if err != nil {
				t.Fatalf("Exchange: %v", err)
			}
			if got := CanWrite(cred.Scopes); got != tt.wantWrite {
				t.Errorf("CanWrite(%v) = %v, want %v", cred.Scopes, got, tt.wantWrite)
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
		{"read only", []string{"openid", CalendarScope}, false},
		{"with the write scope", []string{"openid", CalendarScope, WriteScope}, true},
		{"the wider scope is not the write scope", []string{"https://www.googleapis.com/auth/calendar.events"}, false},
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
