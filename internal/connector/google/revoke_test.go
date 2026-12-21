// SPDX-License-Identifier: Elastic-2.0

package google

import (
	"net/http"
	"testing"

	"github.com/ostendorf-cloud/calbridge/internal/connector"
)

func TestRevoke(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name   string
		cred   connector.Credential
		status int
		body   string
		token  string
		want   connector.Code
	}{
		{"revoked", cred(), 200, `{}`, "refresh", ""},
		{"already revoked", cred(), 400, `{"error":"invalid_token","error_description":"Token expired or revoked"}`, "refresh", ""},
		{"access token when there is no refresh token", connector.Credential{AccessToken: "access"}, 200, `{}`, "access", ""},
		{"other bad request", cred(), 400, `{"error":"invalid_request"}`, "refresh", connector.CodeInvalidResponse},
		{"throttled", cred(), 429, `{}`, "refresh", connector.CodeThrottled},
		{"server error", cred(), 500, `{}`, "refresh", connector.CodeUnavailable},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			var calls int
			f := newFake(t, func(w http.ResponseWriter, r *http.Request) {
				calls++
				if r.Method != http.MethodPost || r.URL.Path != "/revoke" {
					t.Errorf("request = %s %s", r.Method, r.URL.Path)
				}
				if ct := r.Header.Get("Content-Type"); ct != "application/x-www-form-urlencoded" {
					t.Errorf("content type = %q", ct)
				}
				if err := r.ParseForm(); err != nil {
					t.Error(err)
				}
				if got := r.PostForm.Get("token"); got != tt.token || len(r.PostForm) != 1 {
					t.Errorf("form = %v, want only token=%s", r.PostForm, tt.token)
				}
				w.WriteHeader(tt.status)
				_, _ = w.Write([]byte(tt.body))
			})
			err := f.p.Revoke(t.Context(), tt.cred)
			if got := connector.CodeOf(err); got != tt.want {
				t.Fatalf("code = %q (%v), want %q", got, err, tt.want)
			}
			if tt.want == "" && err != nil {
				t.Fatal(err)
			}
			if tt.status == 200 || tt.status == 400 {
				if calls != 1 {
					t.Errorf("calls = %d, want 1", calls)
				}
			}
		})
	}
}
