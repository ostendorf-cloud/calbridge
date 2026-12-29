// SPDX-License-Identifier: Elastic-2.0

package httpserver

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"
)

func TestAccountLimits(t *testing.T) {
	t.Parallel()
	first := context.WithValue(t.Context(), clientKey{}, "192.0.2.1")
	second := context.WithValue(t.Context(), clientKey{}, "192.0.2.2")
	allow := AccountLimits(1)
	for key, budget := range map[string]int{"passkey": 1, "email_sign_in": 1, "oidc": 3} {
		for range budget {
			if !allow(first, key) {
				t.Fatalf("%s blocked too early", key)
			}
		}
		if allow(first, key) || !allow(second, key) {
			t.Errorf("%s counters not isolated", key)
		}
	}
	if !allow(first, "one@example.org") || allow(second, "one@example.org") {
		t.Error("password limit not shared")
	}
}

func TestAccountMailLimits(t *testing.T) {
	t.Parallel()
	now := time.Unix(0, 0)
	allow := accountLimits(DefaultAuthRateLimit, func() time.Time { return now })
	request := func(client, path string) context.Context {
		r := httptest.NewRequestWithContext(t.Context(), http.MethodPost, "/auth/v1/"+path, nil)
		r.RemoteAddr = client
		return accountRequestContext(r.Context(), r)
	}
	const address = "one@example.org"
	link := request("192.0.2.1:1234", "email-sign-ins")
	reset := request("192.0.2.2:1234", "password-resets")
	confirm := request("192.0.2.1:1234", "accounts/current/email-confirmation")
	invite := request("192.0.2.2:1234", "invitations/confirmations")
	if !allow(link, address) || !allow(reset, address) || !allow(confirm, address) {
		t.Fatal("first three mail requests should be allowed")
	}
	if allow(invite, address) || allow(link, address) {
		t.Fatal("mail requests should share one address limit across clients")
	}
	if !allow(invite, "two@example.org") {
		t.Fatal("another address should have its own mail limit")
	}
	password := request("192.0.2.2:1234", "sessions")
	for range DefaultAuthRateLimit {
		if !allow(password, address) {
			t.Fatal("mail requests reduced the password allowance")
		}
	}
	if allow(password, address) {
		t.Fatal("password limit exceeded")
	}
	now = now.Add(15*time.Minute - time.Second)
	if allow(reset, address) {
		t.Fatal("mail window ended early")
	}
	now = now.Add(time.Second)
	if !allow(invite, address) {
		t.Fatal("mail window did not reset")
	}
}
