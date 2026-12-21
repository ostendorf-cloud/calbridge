// SPDX-License-Identifier: Elastic-2.0

package google_test

import (
	"crypto/rand"
	"crypto/rsa"
	"encoding/base64"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/go-jose/go-jose/v4"
	"github.com/go-jose/go-jose/v4/jwt"

	"github.com/ostendorf-cloud/calbridge/internal/config"
	"github.com/ostendorf-cloud/calbridge/internal/connector"
	"github.com/ostendorf-cloud/calbridge/internal/signin/google"
)

const (
	clientID = "client-1"
	verifier = "dBjftJeZ4CVP-mB92K27uhbUJU1p1r_wW1gFWFOEjXk"
	nonce    = "nonce-1"
)

// fake is a stand-in for Google: a JWKS and a token endpoint.
type fake struct {
	srv  *httptest.Server
	key  *rsa.PrivateKey
	mu   sync.Mutex
	form url.Values
	// claims is what the next ID token holds. token overrides the answer of the endpoint.
	claims map[string]any
	status int
	// signWith signs with another key when set.
	signWith *rsa.PrivateKey
}

func newFake(t *testing.T) *fake {
	t.Helper()
	key, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		t.Fatal(err)
	}
	f := &fake{key: key, status: http.StatusOK}
	mux := http.NewServeMux()
	mux.HandleFunc("/certs", func(w http.ResponseWriter, _ *http.Request) {
		set := jose.JSONWebKeySet{Keys: []jose.JSONWebKey{{Key: &key.PublicKey, KeyID: "k1", Algorithm: "RS256", Use: "sig"}}}
		_ = json.NewEncoder(w).Encode(set)
	})
	mux.HandleFunc("/token", func(w http.ResponseWriter, r *http.Request) {
		if err := r.ParseForm(); err != nil {
			t.Error(err)
		}
		f.mu.Lock()
		f.form = r.PostForm
		status := f.status
		f.mu.Unlock()
		if status != http.StatusOK {
			w.WriteHeader(status)
			_, _ = w.Write([]byte(`{"error":"invalid_grant"}`))
			return
		}
		_ = json.NewEncoder(w).Encode(map[string]string{"id_token": f.sign(t)})
	})
	f.srv = httptest.NewServer(mux)
	t.Cleanup(f.srv.Close)
	return f
}

func (f *fake) validClaims() map[string]any {
	now := time.Now()
	return map[string]any{
		"iss": f.srv.URL, "aud": clientID, "sub": "sub-1",
		"iat": now.Unix(), "exp": now.Add(time.Hour).Unix(),
		"nonce": nonce, "email": "Ada@Example.org", "email_verified": true,
		"name": "Ada", "locale": "en",
	}
}

func (f *fake) sign(t *testing.T) string {
	t.Helper()
	f.mu.Lock()
	claims, key := f.claims, f.key
	if f.signWith != nil {
		key = f.signWith
	}
	f.mu.Unlock()
	signer, err := jose.NewSigner(jose.SigningKey{Algorithm: jose.RS256, Key: key},
		(&jose.SignerOptions{}).WithType("JWT").WithHeader("kid", "k1"))
	if err != nil {
		t.Fatal(err)
	}
	raw, err := jwt.Signed(signer).Claims(claims).Serialize()
	if err != nil {
		t.Fatal(err)
	}
	return raw
}

func (f *fake) client() *google.Client {
	return google.New(config.Google{ClientID: clientID, ClientSecret: "secret-1"}, "https://api.example/v1/auth/google/callback",
		google.Endpoints{Issuer: f.srv.URL, AuthURL: f.srv.URL + "/auth", TokenURL: f.srv.URL + "/token", JWKSURL: f.srv.URL + "/certs"}, nil)
}

func TestAuthCodeURL(t *testing.T) {
	t.Parallel()

	f := newFake(t)
	u, err := url.Parse(f.client().AuthCodeURL("state-1", nonce, verifier))
	if err != nil {
		t.Fatal(err)
	}
	if u.Path != "/auth" {
		t.Errorf("path = %q", u.Path)
	}
	want := map[string]string{
		"client_id": clientID, "response_type": "code", "scope": "openid email profile",
		"redirect_uri": "https://api.example/v1/auth/google/callback",
		"state":        "state-1", "nonce": nonce, "prompt": "select_account",
		"code_challenge": connector.Challenge(verifier), "code_challenge_method": "S256",
	}
	for k, v := range want {
		if got := u.Query().Get(k); got != v {
			t.Errorf("%s = %q, want %q", k, got, v)
		}
	}
	if strings.Contains(u.RawQuery, verifier) || strings.Contains(u.RawQuery, "secret-1") {
		t.Error("the address holds the verifier or the secret")
	}
}

func TestExchange(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name    string
		mutate  func(f *fake, c map[string]any)
		nonce   string
		wantErr bool
	}{
		{name: "valid", nonce: nonce},
		{name: "text true", nonce: nonce, mutate: func(_ *fake, c map[string]any) { c["email_verified"] = "true" }},
		{name: "wrong audience", nonce: nonce, wantErr: true, mutate: func(_ *fake, c map[string]any) { c["aud"] = "other" }},
		{name: "wrong issuer", nonce: nonce, wantErr: true, mutate: func(_ *fake, c map[string]any) { c["iss"] = "https://evil.example" }},
		{name: "expired", nonce: nonce, wantErr: true, mutate: func(_ *fake, c map[string]any) { c["exp"] = time.Now().Add(-time.Hour).Unix() }},
		{name: "wrong nonce", nonce: "other", wantErr: true},
		{name: "empty nonce", nonce: "", wantErr: true, mutate: func(_ *fake, c map[string]any) { c["nonce"] = "" }},
		{name: "unverified e-mail", nonce: nonce, wantErr: true, mutate: func(_ *fake, c map[string]any) { c["email_verified"] = false }},
		{name: "no verified claim", nonce: nonce, wantErr: true, mutate: func(_ *fake, c map[string]any) { delete(c, "email_verified") }},
		{name: "no e-mail", nonce: nonce, wantErr: true, mutate: func(_ *fake, c map[string]any) { delete(c, "email") }},
		{name: "no subject", nonce: nonce, wantErr: true, mutate: func(_ *fake, c map[string]any) { delete(c, "sub") }},
		{name: "bad signature", nonce: nonce, wantErr: true, mutate: func(f *fake, _ map[string]any) {
			other, err := rsa.GenerateKey(rand.Reader, 2048)
			if err != nil {
				t.Fatal(err)
			}
			f.signWith = other
		}},
		{name: "token endpoint error", nonce: nonce, wantErr: true, mutate: func(f *fake, _ map[string]any) { f.status = http.StatusBadRequest }},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			f := newFake(t)
			f.claims = f.validClaims()
			if tt.mutate != nil {
				tt.mutate(f, f.claims)
			}
			got, err := f.client().Exchange(t.Context(), "code-1", verifier, tt.nonce)
			if tt.wantErr {
				if err == nil {
					t.Fatalf("Exchange = %+v, want an error", got)
				}
				if strings.Contains(err.Error(), "code-1") || strings.Contains(err.Error(), "secret-1") {
					t.Errorf("the error shows a secret: %v", err)
				}
				return
			}
			if err != nil {
				t.Fatalf("Exchange: %v", err)
			}
			want := google.Claims{Subject: "sub-1", Email: "ada@example.org", Name: "Ada", Locale: "en"}
			if got != want {
				t.Errorf("claims = %+v, want %+v", got, want)
			}
		})
	}
}

func TestExchangeSendsTheVerifier(t *testing.T) {
	t.Parallel()

	f := newFake(t)
	f.claims = f.validClaims()
	if _, err := f.client().Exchange(t.Context(), "code-1", verifier, nonce); err != nil {
		t.Fatal(err)
	}
	want := map[string]string{
		"grant_type": "authorization_code", "code": "code-1", "code_verifier": verifier,
		"client_id": clientID, "client_secret": "secret-1",
		"redirect_uri": "https://api.example/v1/auth/google/callback",
	}
	for k, v := range want {
		if got := f.form.Get(k); got != v {
			t.Errorf("%s = %q, want %q", k, got, v)
		}
	}
}

func TestExchangeRejectsAnUnsignedToken(t *testing.T) {
	t.Parallel()

	f := newFake(t)
	f.claims = f.validClaims()
	// A token with the algorithm none.
	header := base64.RawURLEncoding.EncodeToString([]byte(`{"alg":"none","typ":"JWT"}`))
	payload, _ := json.Marshal(f.claims)
	unsigned := header + "." + base64.RawURLEncoding.EncodeToString(payload) + "."
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_ = json.NewEncoder(w).Encode(map[string]string{"id_token": unsigned})
	}))
	t.Cleanup(srv.Close)
	c := google.New(config.Google{ClientID: clientID, ClientSecret: "s"}, "https://api.example/cb",
		google.Endpoints{Issuer: f.srv.URL, AuthURL: srv.URL, TokenURL: srv.URL, JWKSURL: f.srv.URL + "/certs"}, nil)
	if _, err := c.Exchange(t.Context(), "c", verifier, nonce); err == nil {
		t.Fatal("an unsigned token was accepted")
	}
}
