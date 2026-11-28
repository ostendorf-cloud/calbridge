// Copyright 2026 Simon Ostendorf
// SPDX-License-Identifier: Elastic-2.0

package google_test

import (
	"context"
	"crypto/sha256"
	"encoding/base64"
	"errors"
	"net/http"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/ostendorf-cloud/calbridge/internal/provider"
	"github.com/ostendorf-cloud/calbridge/internal/provider/google"
)

// testVerifier is a PKCE code verifier, the one RFC 7636 appendix B uses.
const testVerifier = "dBjftJeZ4CVP-mB92K27uhbUJU1p1r_wW1gFWFOEjXk"

func TestNewVerifier_IsLongEnoughAndFresh(t *testing.T) {
	t.Parallel()

	first, err := google.NewVerifier()
	if err != nil {
		t.Fatalf("new verifier: %v", err)
	}
	second, err := google.NewVerifier()
	if err != nil {
		t.Fatalf("new verifier: %v", err)
	}

	// RFC 7636 allows 43 to 128 characters of the unreserved set.
	if n := len(first); n < 43 || n > 128 {
		t.Errorf("verifier is %d characters", n)
	}
	if strings.ContainsAny(first, "+/=") {
		t.Errorf("verifier %q is not base64url without padding", first)
	}
	if first == second {
		t.Error("two verifiers are equal")
	}
}

func TestConnector_AuthURL(t *testing.T) {
	t.Parallel()

	c, _ := newConnector(t, newFakeServer())

	raw, err := c.AuthURL("state-1", testVerifier)
	if err != nil {
		t.Fatalf("auth url: %v", err)
	}
	u, err := url.Parse(raw)
	if err != nil {
		t.Fatalf("parse: %v", err)
	}

	if u.Host != "accounts.google.com" {
		t.Errorf("host %q", u.Host)
	}
	sum := sha256.Sum256([]byte(testVerifier))
	want := map[string]string{
		"client_id":             testClientID,
		"redirect_uri":          testRedirect,
		"response_type":         "code",
		"scope":                 google.Scope,
		"access_type":           "offline",
		"prompt":                "consent",
		"state":                 "state-1",
		"code_challenge":        base64.RawURLEncoding.EncodeToString(sum[:]),
		"code_challenge_method": "S256",
	}
	for k, v := range want {
		if got := u.Query().Get(k); got != v {
			t.Errorf("%s = %q, want %q", k, got, v)
		}
	}
	if strings.Contains(raw, testClientSecret) {
		t.Error("the consent url carries the client secret")
	}
	if strings.Contains(raw, testVerifier) {
		t.Error("the consent url carries the code verifier, not only its challenge")
	}
}

func TestConnector_AuthURL_Refusals(t *testing.T) {
	t.Parallel()

	configured := google.OAuthConfig{ClientID: testClientID, ClientSecret: testClientSecret, RedirectURL: testRedirect}
	cases := []struct {
		name     string
		cfg      google.OAuthConfig
		state    string
		verifier string
	}{
		{name: "no client", cfg: google.OAuthConfig{}, state: "s", verifier: testVerifier},
		{
			name:     "no redirect",
			cfg:      google.OAuthConfig{ClientID: testClientID, ClientSecret: testClientSecret},
			state:    "s",
			verifier: testVerifier,
		},
		{name: "no state", cfg: configured, state: "", verifier: testVerifier},
		{name: "no verifier", cfg: configured, state: "s", verifier: ""},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			_, err := google.New(google.WithOAuth(tc.cfg)).AuthURL(tc.state, tc.verifier)
			if !errors.Is(err, google.ErrNotConfigured) {
				t.Fatalf("got %v, want ErrNotConfigured", err)
			}
		})
	}
}

func TestConnector_Exchange(t *testing.T) {
	t.Parallel()

	s := newFakeServer()
	c, _ := newConnector(t, s)
	s.on(http.MethodPost, tokenEndpoint, tokenGrant(google.Scope+" openid", "refresh-from-exchange"))

	cred, err := c.Exchange(context.Background(), "conn-7", "code-1", testVerifier)
	if err != nil {
		t.Fatalf("exchange: %v", err)
	}
	if cred.Connection() != "conn-7" {
		t.Errorf("connection %q", cred.Connection())
	}

	form := mustForm(t, s.last(t, http.MethodPost, tokenEndpoint).body)
	for k, v := range map[string]string{
		"grant_type":    "authorization_code",
		"code":          "code-1",
		"code_verifier": testVerifier,
		"client_id":     testClientID,
		"client_secret": testClientSecret,
		"redirect_uri":  testRedirect,
	} {
		if form.Get(k) != v {
			t.Errorf("%s = %q, want %q", k, form.Get(k), v)
		}
	}

	// The access token that came with the code serves the first request,
	// so the exchange is the only token request.
	s.on(http.MethodGet, apiHost+"/users/me/calendarList", reply(http.StatusOK, `{"items":[]}`))
	if _, err := c.Calendars(context.Background(), cred); err != nil {
		t.Fatalf("calendars: %v", err)
	}
	if got := s.count(http.MethodPost, tokenEndpoint); got != 1 {
		t.Errorf("%d token requests, want 1", got)
	}
}

func TestConnector_Exchange_Refusals(t *testing.T) {
	t.Parallel()

	cases := []struct {
		name   string
		answer func(call) answer
		want   error
	}{
		{
			name:   "the user unticked the calendar scope",
			answer: tokenGrant("openid email", "refresh-from-exchange"),
			want:   google.ErrScopeNotGranted,
		},
		{
			name:   "no refresh token came back",
			answer: tokenGrant(google.Scope, ""),
			want:   google.ErrNoRefreshToken,
		},
		{
			name:   "an expired code",
			answer: reply(http.StatusBadRequest, `{"error":"invalid_grant","error_description":"Bad Request"}`),
			want:   google.ErrAuthentication,
		},
		{
			name:   "the application's own client is refused",
			answer: reply(http.StatusUnauthorized, `{"error":"invalid_client"}`),
			want:   google.ErrOAuthClient,
		},
		{
			name:   "an answer the connector cannot read",
			answer: reply(http.StatusOK, `not json`),
			want:   google.ErrServer,
		},
		{
			name:   "an error it does not know",
			answer: reply(http.StatusInternalServerError, `{"error":"backend_error"}`),
			want:   google.ErrServer,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			s := newFakeServer()
			c, _ := newConnector(t, s)
			s.on(http.MethodPost, tokenEndpoint, tc.answer)

			_, err := c.Exchange(context.Background(), "conn-7", "code-1", testVerifier)
			if !errors.Is(err, tc.want) {
				t.Fatalf("got %v, want %v", err, tc.want)
			}
		})
	}
}

func TestConnector_Exchange_NeedsTheVerifier(t *testing.T) {
	t.Parallel()

	s := newFakeServer()
	c, _ := newConnector(t, s)
	s.on(http.MethodPost, tokenEndpoint, tokenGrant(google.Scope, "refresh-from-exchange"))

	_, err := c.Exchange(context.Background(), "conn-7", "code-1", "")
	if !errors.Is(err, google.ErrNotConfigured) {
		t.Fatalf("got %v, want ErrNotConfigured", err)
	}

	if got := s.count(http.MethodPost, tokenEndpoint); got != 0 {
		t.Errorf("%d token requests, want none without a verifier", got)
	}
}

func TestConnector_Exchange_ANeedForReauthenticationIsACredentialRefusal(t *testing.T) {
	t.Parallel()

	if !errors.Is(google.ErrAuthentication, provider.ErrCredentialRejected) {
		t.Fatal("ErrAuthentication is not a provider.ErrCredentialRejected")
	}
}

func TestConnector_RefreshesTheAccessTokenOnlyWhenItIsAboutToExpire(t *testing.T) {
	t.Parallel()

	now := time.Date(2026, 11, 28, 12, 0, 0, 0, time.UTC)
	s := newFakeServer()
	c, cred := newConnector(t, s, google.WithClock(func() time.Time { return now }))
	s.on(http.MethodGet, apiHost+"/users/me/calendarList", reply(http.StatusOK, `{"items":[]}`))

	list := func() {
		t.Helper()

		if _, err := c.Calendars(context.Background(), cred); err != nil {
			t.Fatalf("calendars: %v", err)
		}
	}

	list()
	list()
	if got := s.count(http.MethodPost, tokenEndpoint); got != 1 {
		t.Fatalf("%d token requests for two calls, want 1", got)
	}

	form := mustForm(t, s.last(t, http.MethodPost, tokenEndpoint).body)
	if form.Get("grant_type") != "refresh_token" || form.Get("refresh_token") != testRefresh {
		t.Errorf("refresh request %v", form)
	}

	// The token lives 3599 seconds and is replaced a minute early.
	now = now.Add(3550 * time.Second)
	list()
	if got := s.count(http.MethodPost, tokenEndpoint); got != 2 {
		t.Errorf("%d token requests after the token neared its end, want 2", got)
	}
}

func TestConnector_RetriesOnceWhenGoogleRefusesTheAccessToken(t *testing.T) {
	t.Parallel()

	s := newFakeServer()
	c, cred := newConnector(t, s)
	s.on(http.MethodGet, apiHost+"/users/me/calendarList", sequence(
		reply(http.StatusUnauthorized, `{"error":{"code":401,"errors":[{"reason":"authError"}]}}`),
		reply(http.StatusOK, `{"items":[]}`),
	))

	if _, err := c.Calendars(context.Background(), cred); err != nil {
		t.Fatalf("calendars: %v", err)
	}
	if got := s.count(http.MethodPost, tokenEndpoint); got != 2 {
		t.Errorf("%d token requests, want a fresh token after the 401", got)
	}
}

func TestConnector_ASecond401IsTheAccountRefusing(t *testing.T) {
	t.Parallel()

	s := newFakeServer()
	c, cred := newConnector(t, s)
	s.on(http.MethodGet, apiHost+"/users/me/calendarList", reply(http.StatusUnauthorized, `{"error":{"code":401}}`))

	_, err := c.Calendars(context.Background(), cred)
	if !errors.Is(err, google.ErrAuthentication) || !errors.Is(err, provider.ErrCredentialRejected) {
		t.Fatalf("got %v, want a credential refusal", err)
	}
	if got := s.count(http.MethodGet, apiHost+"/users/me/calendarList"); got != 2 {
		t.Errorf("%d requests, want 2", got)
	}
}

func TestConnector_ARevokedRefreshTokenIsACredentialRefusal(t *testing.T) {
	t.Parallel()

	s := newFakeServer()
	c, cred := newConnector(t, s)
	s.on(http.MethodPost, tokenEndpoint, reply(http.StatusBadRequest, `{"error":"invalid_grant","error_description":"Token has been expired or revoked."}`))

	_, err := c.Calendars(context.Background(), cred)
	if !errors.Is(err, provider.ErrCredentialRejected) {
		t.Fatalf("got %v, want ErrCredentialRejected", err)
	}
	if strings.Contains(err.Error(), testRefresh) {
		t.Fatal("the error carries the refresh token")
	}
}

func TestConnector_NeverSendsTheTokenOffTheNamedHosts(t *testing.T) {
	t.Parallel()

	s := newFakeServer()
	c, cred := newConnector(t, s)
	s.on(http.MethodGet, apiHost+"/users/me/calendarList", reply(http.StatusOK, `{"items":[]}`))

	if _, err := c.Calendars(context.Background(), cred); err != nil {
		t.Fatalf("calendars: %v", err)
	}
	for _, rec := range s.recorded() {
		switch rec.host {
		case "oauth2.googleapis.com", "www.googleapis.com":
		default:
			t.Errorf("request to %q", rec.host)
		}
	}
	got := s.last(t, http.MethodGet, apiHost+"/users/me/calendarList").header.Get("Authorization")
	if got != "Bearer "+testAccessToken {
		t.Errorf("authorization header %q", got)
	}
}

func TestConnector_Revoke(t *testing.T) {
	t.Parallel()

	cases := []struct {
		name    string
		answer  func(call) answer
		wantErr error
	}{
		{name: "revoked", answer: reply(http.StatusOK, `{}`)},
		{name: "already revoked", answer: reply(http.StatusBadRequest, `{"error":"invalid_token"}`)},
		{name: "an answer it cannot act on", answer: reply(http.StatusServiceUnavailable, ``), wantErr: google.ErrServer},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			s := newFakeServer()
			c, cred := newConnector(t, s)
			s.on(http.MethodPost, revokeEnd, tc.answer)

			err := c.Revoke(context.Background(), cred)
			if !errors.Is(err, tc.wantErr) {
				t.Fatalf("got %v, want %v", err, tc.wantErr)
			}
			if tc.wantErr == nil && mustForm(t, s.last(t, http.MethodPost, revokeEnd).body).Get("token") != testRefresh {
				t.Error("the revoke request names another token")
			}
		})
	}
}

func TestConnector_RevokeDropsTheCachedAccessToken(t *testing.T) {
	t.Parallel()

	s := newFakeServer()
	c, cred := newConnector(t, s)
	s.on(http.MethodGet, apiHost+"/users/me/calendarList", reply(http.StatusOK, `{"items":[]}`))
	s.on(http.MethodPost, revokeEnd, reply(http.StatusOK, `{}`))

	if _, err := c.Calendars(context.Background(), cred); err != nil {
		t.Fatalf("calendars: %v", err)
	}
	if err := c.Revoke(context.Background(), cred); err != nil {
		t.Fatalf("revoke: %v", err)
	}
	s.on(http.MethodPost, tokenEndpoint, reply(http.StatusBadRequest, `{"error":"invalid_grant"}`))

	if _, err := c.Calendars(context.Background(), cred); !errors.Is(err, google.ErrAuthentication) {
		t.Fatalf("got %v, want the refusal a revoked grant answers with", err)
	}
}

func TestConnector_RefusesACredentialOfAnotherProvider(t *testing.T) {
	t.Parallel()

	c, _ := newConnector(t, newFakeServer())

	_, err := c.Calendars(context.Background(), foreignCredential{})
	if !errors.Is(err, provider.ErrCredentialMismatch) {
		t.Fatalf("got %v, want ErrCredentialMismatch", err)
	}
	_, err = c.Calendars(context.Background(), nil)
	if !errors.Is(err, provider.ErrCredentialMissing) {
		t.Fatalf("got %v, want ErrCredentialMissing", err)
	}
}

func TestConnector_WithoutAnOAuthClientItRefusesBeforeTheNetwork(t *testing.T) {
	t.Parallel()

	s := newFakeServer()
	cred := testCredential(t)

	_, err := google.New(google.WithClient(s)).Calendars(context.Background(), cred)
	if !errors.Is(err, google.ErrNotConfigured) {
		t.Fatalf("got %v, want ErrNotConfigured", err)
	}
	if len(s.recorded()) != 0 {
		t.Error("a request left the process")
	}
}

type foreignCredential struct{}

func (foreignCredential) Provider() provider.ID { return "other" }
func (foreignCredential) Connection() string    { return "conn-x" }

func mustForm(t *testing.T, body string) url.Values {
	t.Helper()

	v, err := url.ParseQuery(body)
	if err != nil {
		t.Fatalf("parse form: %v", err)
	}

	return v
}
