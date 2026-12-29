// SPDX-License-Identifier: Elastic-2.0

package main

import (
	"context"
	"crypto"
	"crypto/rsa"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"math/big"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/coreos/go-oidc/v3/oidc"
	"golang.org/x/oauth2"
)

const redirect = "https://localhost:3000/auth/v1/oidc/oidc/callback"

// The example of RFC 7636 appendix B.
const (
	verifier  = "dBjftJeZ4CVP-mB92K27uhbUJU1p1r_wW1gFWFOEjXk"
	challenge = "E9Melhoa2OwvFrEMTJguCHaoeK1t8URWbuGJSstw-cM"
)

func newTestStub() (*stub, http.Handler) {
	s := newStub("http://localhost:8090", "id", "secret", []string{redirect})
	return s, s.handler()
}

func authParams() url.Values {
	return url.Values{
		"client_id": {"id"}, "redirect_uri": {redirect}, "response_type": {"code"}, "state": {"st"},
		"nonce": {"no"}, "code_challenge": {challenge}, "code_challenge_method": {"S256"},
	}
}

func get(h http.Handler, path string) *httptest.ResponseRecorder {
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequestWithContext(t0(), http.MethodGet, path, nil))
	return rec
}

func post(h http.Handler, path string, form url.Values) *httptest.ResponseRecorder {
	req := httptest.NewRequestWithContext(t0(), http.MethodPost, path, strings.NewReader(form.Encode()))
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	return rec
}

func approve(t *testing.T, h http.Handler, email string) string {
	t.Helper()
	form := authParams()
	form.Set("email", email)
	rec := post(h, "/authorize", form)
	if rec.Code != http.StatusSeeOther {
		t.Fatalf("approve: %d %s", rec.Code, rec.Body)
	}
	u, err := url.Parse(rec.Header().Get("Location"))
	if err != nil || u.Query().Get("state") != "st" || !strings.HasPrefix(u.String(), redirect+"?") {
		t.Fatalf("location = %s", rec.Header().Get("Location"))
	}
	return u.Query().Get("code")
}

func tokenForm(code string) url.Values {
	return url.Values{
		"client_id": {"id"}, "client_secret": {"secret"}, "grant_type": {"authorization_code"},
		"code": {code}, "redirect_uri": {redirect}, "code_verifier": {verifier},
	}
}

func TestPKCE(t *testing.T) {
	t.Parallel()
	if !pkceMatches(challenge, verifier) {
		t.Error("the RFC 7636 example does not match")
	}
	for _, v := range []string{"", "x", verifier + "x"} {
		if pkceMatches(challenge, v) {
			t.Errorf("verifier %q matches", v)
		}
	}
}

func TestAuthorizeChecksTheRequest(t *testing.T) {
	t.Parallel()
	_, h := newTestStub()
	for name, mod := range map[string]func(url.Values){
		"client":   func(p url.Values) { p.Set("client_id", "other") },
		"redirect": func(p url.Values) { p.Set("redirect_uri", "https://evil.example.com/cb") },
		"type":     func(p url.Values) { p.Set("response_type", "token") },
		"method":   func(p url.Values) { p.Set("code_challenge_method", "plain") },
		"no pkce":  func(p url.Values) { p.Del("code_challenge") },
	} {
		p := authParams()
		mod(p)
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, httptest.NewRequestWithContext(t0(), http.MethodGet, "/authorize?"+p.Encode(), nil))
		if rec.Code != http.StatusBadRequest {
			t.Errorf("%s: GET %d", name, rec.Code)
		}
		p.Set("email", "a@example.org")
		if rec := post(h, "/authorize", p); rec.Code != http.StatusBadRequest {
			t.Errorf("%s: POST %d", name, rec.Code)
		}
	}
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequestWithContext(t0(), http.MethodGet, "/authorize?"+authParams().Encode(), nil))
	body := rec.Body.String()
	if rec.Code != 200 || !strings.Contains(body, `<label for="email">`) || !strings.Contains(body, `name="state" value="st"`) {
		t.Errorf("form: %d %s", rec.Code, body)
	}
	if form := authParams(); post(h, "/authorize", form).Code != http.StatusBadRequest {
		t.Error("an authorization without an e-mail address passes")
	}
}

func TestTokenGivesASignedIDToken(t *testing.T) {
	t.Parallel()
	s, h := newTestStub()
	code := approve(t, h, " Anna@Example.org ")
	rec := post(h, "/token", tokenForm(code))
	if rec.Code != 200 {
		t.Fatalf("token: %d %s", rec.Code, rec.Body)
	}
	var resp map[string]any
	_ = json.Unmarshal(rec.Body.Bytes(), &resp)
	parts := strings.Split(resp["id_token"].(string), ".")
	if len(parts) != 3 {
		t.Fatalf("id_token = %v", resp["id_token"])
	}
	raw, _ := base64.RawURLEncoding.DecodeString(parts[1])
	var c map[string]any
	_ = json.Unmarshal(raw, &c)
	if c["email"] != "anna@example.org" || c["email_verified"] != true || c["iss"] != "http://localhost:8090" ||
		c["aud"] != "id" || c["nonce"] != "no" || len(c["sub"].(string)) != 64 {
		t.Errorf("claims = %v", c)
	}
	// The signature checks against the key of /jwks.
	var jwks struct {
		Keys []struct{ N, E, Kid, Alg string } `json:"keys"`
	}
	_ = json.Unmarshal(get(h, "/jwks").Body.Bytes(), &jwks)
	if len(jwks.Keys) != 1 || jwks.Keys[0].Alg != "RS256" || jwks.Keys[0].Kid != keyID {
		t.Fatalf("jwks = %+v", jwks)
	}
	n, _ := base64.RawURLEncoding.DecodeString(jwks.Keys[0].N)
	e, _ := base64.RawURLEncoding.DecodeString(jwks.Keys[0].E)
	pub := &rsa.PublicKey{N: new(big.Int).SetBytes(n), E: int(new(big.Int).SetBytes(e).Int64())}
	sig, _ := base64.RawURLEncoding.DecodeString(parts[2])
	digest := sha256.Sum256([]byte(parts[0] + "." + parts[1]))
	if err := rsa.VerifyPKCS1v15(pub, crypto.SHA256, digest[:], sig); err != nil {
		t.Errorf("the signature does not verify: %v", err)
	}
	if bad := rsa.VerifyPKCS1v15(&s.key.PublicKey, crypto.SHA256, digest[:], sig[:len(sig)-1]); bad == nil {
		t.Error("a cut signature verifies")
	}
	// The same person always gets the same subject.
	c2 := approve(t, h, "anna@example.org")
	rec2 := post(h, "/token", tokenForm(c2))
	var resp2 map[string]any
	_ = json.Unmarshal(rec2.Body.Bytes(), &resp2)
	raw2, _ := base64.RawURLEncoding.DecodeString(strings.Split(resp2["id_token"].(string), ".")[1])
	var d map[string]any
	_ = json.Unmarshal(raw2, &d)
	if d["sub"] != c["sub"] {
		t.Error("the subject changed")
	}
}

func TestCodeWorksOnceAndOnlyForItsOwner(t *testing.T) {
	t.Parallel()
	s, h := newTestStub()

	code := approve(t, h, "a@example.org")
	if post(h, "/token", tokenForm(code)).Code != 200 {
		t.Fatal("the first use failed")
	}
	if rec := post(h, "/token", tokenForm(code)); rec.Code != 400 {
		t.Errorf("second use: %d", rec.Code)
	}

	for name, mod := range map[string]func(url.Values){
		"secret":   func(f url.Values) { f.Set("client_secret", "wrong") },
		"client":   func(f url.Values) { f.Set("client_id", "other") },
		"verifier": func(f url.Values) { f.Set("code_verifier", "wrong") },
		"redirect": func(f url.Values) { f.Set("redirect_uri", "http://localhost:8080/other") },
		"grant":    func(f url.Values) { f.Set("grant_type", "password") },
		"no code":  func(f url.Values) { f.Set("code", "") },
	} {
		f := tokenForm(approve(t, h, "b@example.org"))
		mod(f)
		if rec := post(h, "/token", f); rec.Code != 400 {
			t.Errorf("%s: %d", name, rec.Code)
		}
	}

	// A refused request burns the code.
	code = approve(t, h, "c@example.org")
	bad := tokenForm(code)
	bad.Set("code_verifier", "wrong")
	post(h, "/token", bad)
	if post(h, "/token", tokenForm(code)).Code != 400 {
		t.Error("a code survived a failed exchange")
	}

	// A code ends after its time.
	code = approve(t, h, "d@example.org")
	s.now = func() time.Time { return time.Now().Add(codeTTL + time.Second) }
	if post(h, "/token", tokenForm(code)).Code != 400 {
		t.Error("an old code works")
	}
}

func t0() context.Context { return context.Background() }

func TestOIDCDiscoveryAndSignIn(t *testing.T) {
	t.Parallel()
	const callback = "https://app.example.org/auth/v1/oidc/oidc/callback"
	stub := newStub("", "id", "secret", []string{callback})
	server := httptest.NewTLSServer(stub.handler())
	defer server.Close()
	stub.issuer = server.URL
	ctx := oidc.ClientContext(t.Context(), server.Client())
	provider, err := oidc.NewProvider(ctx, server.URL)
	if err != nil {
		t.Fatal(err)
	}
	client := oauth2.Config{ClientID: "id", ClientSecret: "secret", RedirectURL: callback, Endpoint: provider.Endpoint(), Scopes: []string{"openid", "email"}}
	u, err := url.Parse(client.AuthCodeURL("st", oidc.Nonce("no"), oauth2.S256ChallengeOption(verifier)))
	if err != nil {
		t.Fatal(err)
	}
	form := u.Query()
	form.Set("email", "a@example.org")
	browser := server.Client()
	browser.CheckRedirect = func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }
	req, err := http.NewRequestWithContext(t.Context(), http.MethodPost, server.URL+u.Path, strings.NewReader(form.Encode()))
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	resp, err := browser.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = resp.Body.Close() }()
	loc, err := resp.Location()
	if err != nil || loc.Query().Get("state") != "st" {
		t.Fatal("missing callback")
	}
	token, err := client.Exchange(ctx, loc.Query().Get("code"), oauth2.VerifierOption(verifier))
	if err != nil {
		t.Fatal(err)
	}
	raw, _ := token.Extra("id_token").(string)
	id, err := provider.VerifierContext(ctx, &oidc.Config{ClientID: "id"}).Verify(ctx, raw)
	if err != nil {
		t.Fatal(err)
	}
	var claims struct{ Email string }
	if err = id.Claims(&claims); err != nil || id.Issuer != server.URL || id.Nonce != "no" || claims.Email != "a@example.org" {
		t.Fatal("unexpected identity")
	}
}
