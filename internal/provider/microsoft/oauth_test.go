// Copyright 2026 Simon Ostendorf
// SPDX-License-Identifier: Elastic-2.0

package microsoft_test

import (
	"context"
	"crypto/sha256"
	"encoding/base64"
	"errors"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/ostendorf-cloud/calbridge/internal/provider"
	"github.com/ostendorf-cloud/calbridge/internal/provider/microsoft"
)

const (
	testVerifier = "dBjftJeZ4CVP-mB92K27uhbUJU1p1r_wW1gFWFOEjXk"
	calendarsURL = apiHost + "/me/calendars"
	emptyList    = `{"value":[]}`
)

// formOf parses the form a token request carried.
func formOf(t *testing.T, c call) url.Values {
	t.Helper()

	form, err := url.ParseQuery(c.body)
	if err != nil {
		t.Fatalf("parse token form: %v", err)
	}

	return form
}

func TestNewVerifier_IsLongEnoughAndFresh(t *testing.T) {
	t.Parallel()

	first, err := microsoft.NewVerifier()
	if err != nil {
		t.Fatalf("new verifier: %v", err)
	}
	second, err := microsoft.NewVerifier()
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

	if u.Host != "login.microsoftonline.com" || u.Path != "/organizations/oauth2/v2.0/authorize" {
		t.Errorf("address %s%s", u.Host, u.Path)
	}
	sum := sha256.Sum256([]byte(testVerifier))
	want := map[string]string{
		"client_id":             testClientID,
		"redirect_uri":          testRedirect,
		"response_type":         "code",
		"response_mode":         "query",
		"scope":                 "offline_access " + microsoft.Scope,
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
		t.Error("the consent url carries the code verifier")
	}
}

func TestConnector_AuthURL_UsesTheConfiguredTenant(t *testing.T) {
	t.Parallel()

	cfg := microsoft.OAuthConfig{
		ClientID: testClientID, ClientSecret: testClientSecret, RedirectURL: testRedirect, Tenant: "contoso.onmicrosoft.com",
	}

	raw, err := microsoft.New(microsoft.WithOAuth(cfg)).AuthURL("s", testVerifier)
	if err != nil {
		t.Fatalf("auth url: %v", err)
	}
	u, err := url.Parse(raw)
	if err != nil {
		t.Fatalf("parse: %v", err)
	}
	if u.Path != "/contoso.onmicrosoft.com/oauth2/v2.0/authorize" {
		t.Errorf("path %q", u.Path)
	}
}

func TestConnector_AuthURL_Refusals(t *testing.T) {
	t.Parallel()

	configured := microsoft.OAuthConfig{ClientID: testClientID, ClientSecret: testClientSecret, RedirectURL: testRedirect}
	withTenant := func(tenant string) microsoft.OAuthConfig {
		cfg := configured
		cfg.Tenant = tenant

		return cfg
	}
	cases := []struct {
		name     string
		cfg      microsoft.OAuthConfig
		state    string
		verifier string
	}{
		{name: "no client", cfg: microsoft.OAuthConfig{}, state: "s", verifier: testVerifier},
		{name: "no redirect", cfg: microsoft.OAuthConfig{ClientID: testClientID, ClientSecret: testClientSecret}, state: "s", verifier: testVerifier},
		{name: "no state", cfg: configured, state: "", verifier: testVerifier},
		{name: "no verifier", cfg: configured, state: "s", verifier: ""},
		{name: "tenant that climbs the path", cfg: withTenant("../evil"), state: "s", verifier: testVerifier},
		{name: "tenant with a slash", cfg: withTenant("a/b"), state: "s", verifier: testVerifier},
		{name: "tenant with a query", cfg: withTenant("a?b=c"), state: "s", verifier: testVerifier},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			_, err := microsoft.New(microsoft.WithOAuth(tc.cfg)).AuthURL(tc.state, tc.verifier)
			if !errors.Is(err, microsoft.ErrNotConfigured) {
				t.Fatalf("got %v, want ErrNotConfigured", err)
			}
		})
	}
}

func TestConnector_Exchange(t *testing.T) {
	t.Parallel()

	s := newFakeServer()
	c, _ := newConnector(t, s)
	s.on(http.MethodPost, tokenEndpoint, tokenGrant("openid profile "+grantedScope, testRefresh))
	s.on(http.MethodGet, calendarsURL, reply(http.StatusOK, emptyList))

	cred, err := c.Exchange(context.Background(), "conn-7", "code-1", testVerifier)
	if err != nil {
		t.Fatalf("exchange: %v", err)
	}
	if cred.Connection() != "conn-7" || cred.Provider() != microsoft.ID {
		t.Errorf("credential %v", cred)
	}

	form := formOf(t, s.last(t, http.MethodPost, tokenEndpoint))
	want := map[string]string{
		"grant_type":    "authorization_code",
		"code":          "code-1",
		"code_verifier": testVerifier,
		"client_id":     testClientID,
		"redirect_uri":  testRedirect,
	}
	for k, v := range want {
		if got := form.Get(k); got != v {
			t.Errorf("%s = %q, want %q", k, got, v)
		}
	}

	// The access token that came with the code serves the first call.
	if _, err := c.Calendars(context.Background(), cred); err != nil {
		t.Fatalf("calendars: %v", err)
	}
	if n := s.count(http.MethodPost, tokenEndpoint); n != 1 {
		t.Errorf("%d token requests, want 1", n)
	}
}

func TestConnector_Exchange_AcceptsEveryFormOfTheScope(t *testing.T) {
	t.Parallel()

	for _, scope := range []string{
		"https://graph.microsoft.com/Calendars.ReadWrite",
		"calendars.readwrite",
		"openid profile https://graph.microsoft.com/Calendars.ReadWrite email",
	} {
		t.Run(scope, func(t *testing.T) {
			t.Parallel()

			s := newFakeServer()
			c, _ := newConnector(t, s)
			s.on(http.MethodPost, tokenEndpoint, tokenGrant(scope, testRefresh))

			if _, err := c.Exchange(context.Background(), "conn-1", "code", testVerifier); err != nil {
				t.Fatalf("exchange: %v", err)
			}
		})
	}
}

func TestConnector_Exchange_Refusals(t *testing.T) {
	t.Parallel()

	cases := []struct {
		name     string
		code     string
		verifier string
		answer   func(call) answer
		want     error
	}{
		{name: "no code", verifier: testVerifier, answer: tokenGrant(grantedScope, testRefresh), want: microsoft.ErrAuthentication},
		{name: "no verifier", code: "c", answer: tokenGrant(grantedScope, testRefresh), want: microsoft.ErrNotConfigured},
		{name: "calendar permission missing", code: "c", verifier: testVerifier, answer: tokenGrant("User.Read", testRefresh), want: microsoft.ErrScopeNotGranted},
		{name: "no refresh token", code: "c", verifier: testVerifier, answer: tokenGrant(grantedScope, ""), want: microsoft.ErrNoRefreshToken},
		{name: "scope only as a prefix match", code: "c", verifier: testVerifier, answer: tokenGrant("Calendars.ReadWrite.Shared", testRefresh), want: microsoft.ErrScopeNotGranted},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			s := newFakeServer()
			c, _ := newConnector(t, s)
			s.on(http.MethodPost, tokenEndpoint, tc.answer)

			_, err := c.Exchange(context.Background(), "conn-1", tc.code, tc.verifier)
			if !errors.Is(err, tc.want) {
				t.Fatalf("got %v, want %v", err, tc.want)
			}
		})
	}
}

func TestConnector_TokenEndpointErrors(t *testing.T) {
	t.Parallel()

	cases := []struct {
		name   string
		status int
		body   string
		want   error
	}{
		{name: "grant revoked", status: 400, body: `{"error":"invalid_grant","error_description":"AADSTS70008"}`, want: microsoft.ErrAuthentication},
		{name: "sign in needed", status: 400, body: `{"error":"interaction_required"}`, want: microsoft.ErrAuthentication},
		{name: "consent withdrawn", status: 400, body: `{"error":"consent_required"}`, want: microsoft.ErrAuthentication},
		{name: "secret wrong", status: 401, body: `{"error":"invalid_client"}`, want: microsoft.ErrOAuthClient},
		{name: "client not allowed", status: 400, body: `{"error":"unauthorized_client"}`, want: microsoft.ErrOAuthClient},
		{name: "scope unknown", status: 400, body: `{"error":"invalid_scope"}`, want: microsoft.ErrScopeNotGranted},
		{name: "unknown error", status: 400, body: `{"error":"temporarily_unavailable"}`, want: microsoft.ErrServer},
		{name: "body is not json", status: 502, body: `<html>bad gateway</html>`, want: microsoft.ErrServer},
		{name: "success without a token", status: 200, body: `{"expires_in":3599}`, want: microsoft.ErrServer},
		{name: "success that is not json", status: 200, body: `nope`, want: microsoft.ErrServer},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			s := newFakeServer()
			c, cred := newConnector(t, s)
			s.on(http.MethodPost, tokenEndpoint, reply(tc.status, tc.body))

			_, err := c.Calendars(context.Background(), cred)
			if !errors.Is(err, tc.want) {
				t.Fatalf("got %v, want %v", err, tc.want)
			}
			if strings.Contains(err.Error(), testRefresh) || strings.Contains(err.Error(), testClientSecret) {
				t.Errorf("the error carries a secret: %v", err)
			}
		})
	}
}

func TestConnector_ARefusedGrantStopsTheConnection(t *testing.T) {
	t.Parallel()

	s := newFakeServer()
	c, cred := newConnector(t, s)
	s.on(http.MethodPost, tokenEndpoint, reply(400, `{"error":"invalid_grant"}`))

	_, err := c.Calendars(context.Background(), cred)
	if !errors.Is(err, provider.ErrCredentialRejected) {
		t.Fatalf("got %v, want ErrCredentialRejected", err)
	}
}

func TestConnector_TokenEndpointThrottle(t *testing.T) {
	t.Parallel()

	s := newFakeServer()
	c, cred := newConnector(t, s)
	s.on(http.MethodPost, tokenEndpoint, replyWith(http.StatusTooManyRequests, http.Header{"Retry-After": {"7"}}, `{"error":"temporarily_unavailable"}`))

	_, err := c.Calendars(context.Background(), cred)

	var limited *microsoft.RateLimitError
	if !errors.As(err, &limited) || limited.RetryAfter != 7*time.Second {
		t.Fatalf("got %v, want a rate limit of 7s", err)
	}
	if !errors.Is(err, microsoft.ErrRateLimited) {
		t.Errorf("%v is not ErrRateLimited", err)
	}
}

func TestConnector_RefreshesWhenTheAccessTokenIsAboutToExpire(t *testing.T) {
	t.Parallel()

	s := newFakeServer()
	clk := newClock()
	c, cred := newConnector(t, s, microsoft.WithClock(clk.Now))
	s.on(http.MethodGet, calendarsURL, reply(http.StatusOK, emptyList))

	list := func() {
		t.Helper()

		if _, err := c.Calendars(context.Background(), cred); err != nil {
			t.Fatalf("calendars: %v", err)
		}
	}

	list()
	list()
	if n := s.count(http.MethodPost, tokenEndpoint); n != 1 {
		t.Fatalf("%d token requests after two calls, want 1", n)
	}

	// The token lives 3599 seconds. Inside the one minute margin it is
	// replaced.
	clk.advance(3599*time.Second - 30*time.Second)
	list()
	if n := s.count(http.MethodPost, tokenEndpoint); n != 2 {
		t.Fatalf("%d token requests inside the margin, want 2", n)
	}

	form := formOf(t, s.last(t, http.MethodPost, tokenEndpoint))
	if form.Get("grant_type") != "refresh_token" || form.Get("refresh_token") != testRefresh {
		t.Errorf("refresh form %v", form["grant_type"])
	}
	if got := s.last(t, http.MethodGet, calendarsURL).header.Get("Authorization"); got != "Bearer "+testAccessToken {
		t.Errorf("authorization header %q", got)
	}
}

func TestConnector_ReadsTheRotatedRefreshTokenAfterTheHookTookIt(t *testing.T) {
	t.Parallel()

	s := newFakeServer()
	clk := newClock()
	var handed []microsoft.Credential
	hook := func(_ context.Context, cred microsoft.Credential) error {
		// The new access token must not be in use yet.
		if n := s.count(http.MethodGet, calendarsURL); n != 0 {
			t.Errorf("the hook ran after %d api requests", n)
		}
		handed = append(handed, cred)

		return nil
	}
	c, cred := newConnector(t, s, microsoft.WithClock(clk.Now), microsoft.WithRotation(hook))
	s.on(http.MethodPost, tokenEndpoint, sequence(tokenGrant(grantedScope, testRotated), tokenGrant(grantedScope, "")))
	s.on(http.MethodGet, calendarsURL, reply(http.StatusOK, emptyList))

	if _, err := c.Calendars(context.Background(), cred); err != nil {
		t.Fatalf("calendars: %v", err)
	}
	if len(handed) != 1 || handed[0].Connection() != "conn-1" {
		t.Fatalf("hook got %v", handed)
	}
	raw, err := microsoft.EncodeCredential(handed[0])
	if err != nil {
		t.Fatalf("encode: %v", err)
	}
	if !strings.Contains(string(raw), testRotated) {
		t.Errorf("hook credential holds %s, want the rotated token", raw)
	}

	// The same process holds the old credential in the caller and the new one in
	// storage. Both read the cached access token.
	rotated, err := microsoft.DecodeCredential("conn-1", raw)
	if err != nil {
		t.Fatalf("decode: %v", err)
	}
	if _, err := c.Calendars(context.Background(), rotated); err != nil {
		t.Fatalf("calendars as the rotated credential: %v", err)
	}
	if n := s.count(http.MethodPost, tokenEndpoint); n != 1 {
		t.Errorf("%d token requests, want 1", n)
	}

	// After expiry the next refresh sends the newest token, whichever
	// credential the caller holds.
	clk.advance(2 * time.Hour)
	if _, err := c.Calendars(context.Background(), cred); err != nil {
		t.Fatalf("calendars after expiry: %v", err)
	}
	if got := formOf(t, s.last(t, http.MethodPost, tokenEndpoint)).Get("refresh_token"); got != testRotated {
		t.Errorf("the refresh sent %q, want the rotated token", got)
	}
}

// rotatingGrant answers every token request with a refresh token the
// platform has not issued before.
func rotatingGrant() func(call) answer {
	var mu sync.Mutex
	n := 0

	return func(c call) answer {
		mu.Lock()
		n++
		refresh := testRotated + "-" + strconv.Itoa(n)
		mu.Unlock()

		return tokenGrant(grantedScope, refresh)(c)
	}
}

func TestConnector_RotationsLeaveOneCacheEntryPerConnection(t *testing.T) {
	t.Parallel()

	const rotations = 5

	cases := []struct {
		name string
		// reload is whether the caller hands the rotated credential to the next
		// call, as the engine does when it reads storage again.
		reload bool
	}{
		{name: "caller loads each rotated credential", reload: true},
		{name: "caller keeps the first credential", reload: false},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			s := newFakeServer()
			clk := newClock()
			var latest microsoft.Credential
			hook := func(_ context.Context, cred microsoft.Credential) error {
				latest = cred

				return nil
			}
			c, cred := newConnector(t, s, microsoft.WithClock(clk.Now), microsoft.WithRotation(hook))
			s.on(http.MethodPost, tokenEndpoint, rotatingGrant())
			s.on(http.MethodGet, calendarsURL, reply(http.StatusOK, emptyList))

			for i := 1; i <= rotations; i++ {
				caller := cred
				if tc.reload && i > 1 {
					caller = latest
				}
				if _, err := c.Calendars(context.Background(), caller); err != nil {
					t.Fatalf("calendars in round %d: %v", i, err)
				}
				if n := c.CachedTokens(); n != 1 {
					t.Fatalf("%d cache entries after %d rotations, want 1", n, i)
				}
				clk.advance(2 * time.Hour)
			}
			if n := s.count(http.MethodPost, tokenEndpoint); n != rotations {
				t.Errorf("%d token requests, want %d", n, rotations)
			}
		})
	}
}

func TestConnector_AReconnectedConnectionIsNotServedTheReplacedGrant(t *testing.T) {
	t.Parallel()

	s := newFakeServer()
	c, cred := newConnector(t, s)
	s.on(http.MethodGet, calendarsURL, reply(http.StatusOK, emptyList))

	if _, err := c.Calendars(context.Background(), cred); err != nil {
		t.Fatalf("calendars: %v", err)
	}

	// The same connection was connected again, possibly by another replica,
	// so its credential carries a refresh token this process never saw.
	again, err := microsoft.NewCredential("conn-1", testRotated)
	if err != nil {
		t.Fatalf("new credential: %v", err)
	}
	if _, err := c.Calendars(context.Background(), again); err != nil {
		t.Fatalf("calendars after reconnecting: %v", err)
	}
	if n := s.count(http.MethodPost, tokenEndpoint); n != 2 {
		t.Fatalf("%d token requests, want 2: the new grant needs its own token", n)
	}
	if got := formOf(t, s.last(t, http.MethodPost, tokenEndpoint)).Get("refresh_token"); got != testRotated {
		t.Errorf("the refresh sent %q, want the new grant's token", got)
	}
	if n := c.CachedTokens(); n != 1 {
		t.Errorf("%d cache entries, want 1", n)
	}
}

func TestConnector_AFailingRotationHookCachesNothing(t *testing.T) {
	t.Parallel()

	s := newFakeServer()
	errStore := errors.New("store unavailable")
	c, cred := newConnector(t, s, microsoft.WithRotation(func(context.Context, microsoft.Credential) error { return errStore }))
	s.on(http.MethodPost, tokenEndpoint, tokenGrant(grantedScope, testRotated))
	s.on(http.MethodGet, calendarsURL, reply(http.StatusOK, emptyList))

	_, err := c.Calendars(context.Background(), cred)
	if !errors.Is(err, errStore) {
		t.Fatalf("got %v, want the hook's error", err)
	}
	if n := s.count(http.MethodGet, calendarsURL); n != 0 {
		t.Errorf("%d api requests after a failed hook, want 0", n)
	}
	if strings.Contains(err.Error(), testRotated) {
		t.Errorf("the error carries the rotated token: %v", err)
	}

	// Nothing was cached, so the next call refreshes again with the token
	// that is still stored.
	_, _ = c.Calendars(context.Background(), cred)
	if n := s.count(http.MethodPost, tokenEndpoint); n != 2 {
		t.Errorf("%d token requests, want 2", n)
	}
	if got := formOf(t, s.last(t, http.MethodPost, tokenEndpoint)).Get("refresh_token"); got != testRefresh {
		t.Errorf("the retry sent %q, want the stored token", got)
	}
}

func TestConnector_NoHookIsCalledWhenTheTokenDidNotRotate(t *testing.T) {
	t.Parallel()

	s := newFakeServer()
	called := false
	c, cred := newConnector(t, s, microsoft.WithRotation(func(context.Context, microsoft.Credential) error {
		called = true

		return nil
	}))
	s.on(http.MethodPost, tokenEndpoint, tokenGrant(grantedScope, testRefresh))
	s.on(http.MethodGet, calendarsURL, reply(http.StatusOK, emptyList))

	if _, err := c.Calendars(context.Background(), cred); err != nil {
		t.Fatalf("calendars: %v", err)
	}
	if called {
		t.Error("the hook ran for a refresh token that did not change")
	}
}

func TestConnector_CallsNeedingAnAccessTokenFailWithoutOAuthClient(t *testing.T) {
	t.Parallel()

	s := newFakeServer()
	cred, err := microsoft.NewCredential("conn-1", testRefresh)
	if err != nil {
		t.Fatalf("new credential: %v", err)
	}

	_, err = microsoft.New(microsoft.WithClient(s)).Calendars(context.Background(), cred)
	if !errors.Is(err, microsoft.ErrNotConfigured) {
		t.Fatalf("got %v, want ErrNotConfigured", err)
	}
	if n := len(s.recorded()); n != 0 {
		t.Errorf("%d requests left the process", n)
	}
}

func TestConnector_Revoke(t *testing.T) {
	t.Parallel()

	s := newFakeServer()
	c, cred := newConnector(t, s)
	s.on(http.MethodGet, calendarsURL, reply(http.StatusOK, emptyList))

	if _, err := c.Calendars(context.Background(), cred); err != nil {
		t.Fatalf("calendars: %v", err)
	}

	err := c.Revoke(context.Background(), cred)
	if !errors.Is(err, microsoft.ErrGrantRemains) {
		t.Fatalf("got %v, want ErrGrantRemains", err)
	}
	// There is no revocation endpoint, so no request is made for it.
	if n := len(s.recorded()); n != 2 {
		t.Errorf("%d requests, want the 2 from the calendar read", n)
	}

	// The cached access token is gone, so the next call refreshes.
	if _, err := c.Calendars(context.Background(), cred); err != nil {
		t.Fatalf("calendars: %v", err)
	}
	if n := s.count(http.MethodPost, tokenEndpoint); n != 2 {
		t.Errorf("%d token requests, want 2", n)
	}
}

func TestConnector_Revoke_DropsTheAccessTokenWhicheverCredentialIsPassed(t *testing.T) {
	t.Parallel()

	cases := []struct {
		name      string
		revokeNew bool
		callNew   bool
	}{
		{name: "revoke old then call old", revokeNew: false, callNew: false},
		{name: "revoke old then call rotated", revokeNew: false, callNew: true},
		{name: "revoke rotated then call old", revokeNew: true, callNew: false},
		{name: "revoke rotated then call rotated", revokeNew: true, callNew: true},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			s := newFakeServer()
			var rotated microsoft.Credential
			hook := func(_ context.Context, cred microsoft.Credential) error {
				rotated = cred

				return nil
			}
			c, old := newConnector(t, s, microsoft.WithRotation(hook))
			s.on(http.MethodPost, tokenEndpoint, sequence(tokenGrant(grantedScope, testRotated), tokenGrant(grantedScope, "")))
			s.on(http.MethodGet, calendarsURL, reply(http.StatusOK, emptyList))

			// One refresh rotated the token. The caller reads the cached access
			// token with the credential from storage and with the old one.
			if _, err := c.Calendars(context.Background(), old); err != nil {
				t.Fatalf("calendars: %v", err)
			}
			if _, err := c.Calendars(context.Background(), rotated); err != nil {
				t.Fatalf("calendars as the rotated credential: %v", err)
			}
			if n := s.count(http.MethodPost, tokenEndpoint); n != 1 {
				t.Fatalf("%d token requests before the revoke, want 1", n)
			}

			revoked, called := old, old
			if tc.revokeNew {
				revoked = rotated
			}
			if tc.callNew {
				called = rotated
			}
			if err := c.Revoke(context.Background(), revoked); !errors.Is(err, microsoft.ErrGrantRemains) {
				t.Fatalf("got %v, want ErrGrantRemains", err)
			}
			if n := c.CachedTokens(); n != 0 {
				t.Errorf("%d cache entries after the revoke, want 0", n)
			}

			if _, err := c.Calendars(context.Background(), called); err != nil {
				t.Fatalf("calendars after the revoke: %v", err)
			}
			if n := s.count(http.MethodPost, tokenEndpoint); n != 2 {
				t.Errorf("%d token requests, want 2: the live access token must not survive the revoke", n)
			}
		})
	}
}

func TestConnector_Revoke_DuringARefreshIsNotUndoneWhenItReturns(t *testing.T) {
	t.Parallel()

	s := newFakeServer()
	c, cred := newConnector(t, s)
	s.on(http.MethodGet, calendarsURL, reply(http.StatusOK, emptyList))
	// The first refresh is still in flight when the connection is revoked.
	s.on(http.MethodPost, tokenEndpoint, sequence(
		func(req call) answer {
			if err := c.Revoke(context.Background(), cred); !errors.Is(err, microsoft.ErrGrantRemains) {
				t.Errorf("revoke: got %v, want ErrGrantRemains", err)
			}

			return tokenGrant(grantedScope, "")(req)
		},
		tokenGrant(grantedScope, ""),
	))

	if _, err := c.Calendars(context.Background(), cred); err != nil {
		t.Fatalf("calendars: %v", err)
	}
	if n := c.CachedTokens(); n != 0 {
		t.Fatalf("%d cache entries after the refresh returned, want 0: the revoke was undone", n)
	}

	if _, err := c.Calendars(context.Background(), cred); err != nil {
		t.Fatalf("calendars after the revoke: %v", err)
	}
	if n := s.count(http.MethodPost, tokenEndpoint); n != 2 {
		t.Errorf("%d token requests, want 2: the token of the revoked refresh must not be served", n)
	}
	if n := c.CachedTokens(); n != 1 {
		t.Errorf("%d cache entries after a refresh begun after the revoke, want 1", n)
	}
}

func TestConnector_Revoke_Refusals(t *testing.T) {
	t.Parallel()

	c := microsoft.New()

	if err := c.Revoke(context.Background(), nil); !errors.Is(err, provider.ErrCredentialMissing) {
		t.Errorf("nil credential: got %v", err)
	}
	if err := c.Revoke(context.Background(), foreignCredential{}); !errors.Is(err, provider.ErrCredentialMismatch) {
		t.Errorf("foreign credential: got %v", err)
	}
}

type foreignCredential struct{}

func (foreignCredential) Provider() provider.ID { return "other" }
func (foreignCredential) Connection() string    { return "conn-x" }
