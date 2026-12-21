// SPDX-License-Identifier: Elastic-2.0

package apple_test

import (
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/rsa"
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
	"github.com/ostendorf-cloud/calbridge/internal/signin/apple"
)

const (
	serviceID   = "de.calbridge.signin"
	teamID      = "TEAM123456"
	keyID       = "KEY1234567"
	redirectURL = "https://api.example/v1/auth/apple/callback"
	nonce       = "nonce-1"
)

// fake is a stand-in for Apple: a JWKS and a token endpoint.
type fake struct {
	srv *httptest.Server
	// idKey signs the ID tokens. Apple uses RS256.
	idKey *rsa.PrivateKey
	// secretKey is the key of the developer account, whose public half checks the client secret.
	secretKey *ecdsa.PrivateKey
	mu        sync.Mutex
	form      url.Values
	// claims is what the next ID token holds.
	claims map[string]any
	status int
	// big makes the token endpoint answer more than the client reads.
	big bool
}

func newFake(t *testing.T) *fake {
	t.Helper()
	idKey, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		t.Fatal(err)
	}
	secretKey, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	f := &fake{idKey: idKey, secretKey: secretKey, status: http.StatusOK}
	mux := http.NewServeMux()
	mux.HandleFunc("/keys", func(w http.ResponseWriter, _ *http.Request) {
		set := jose.JSONWebKeySet{Keys: []jose.JSONWebKey{{Key: &idKey.PublicKey, KeyID: "k1", Algorithm: "RS256", Use: "sig"}}}
		_ = json.NewEncoder(w).Encode(set)
	})
	mux.HandleFunc("/token", func(w http.ResponseWriter, r *http.Request) {
		if err := r.ParseForm(); err != nil {
			t.Error(err)
		}
		f.mu.Lock()
		f.form = r.PostForm
		status, big := f.status, f.big
		f.mu.Unlock()
		switch {
		case big:
			// Valid JSON that starts well and does not end within the limit.
			_, _ = w.Write([]byte(`{"id_token":"`))
			_, _ = w.Write([]byte(strings.Repeat("a", 2<<20)))
			_, _ = w.Write([]byte(`"}`))
		case status != http.StatusOK:
			w.WriteHeader(status)
			_, _ = w.Write([]byte(`{"error":"invalid_grant"}`))
		default:
			_ = json.NewEncoder(w).Encode(map[string]string{"id_token": f.sign(t)})
		}
	})
	f.srv = httptest.NewServer(mux)
	t.Cleanup(f.srv.Close)
	return f
}

func (f *fake) validClaims() map[string]any {
	now := time.Now()
	return map[string]any{
		"iss": f.srv.URL, "aud": serviceID, "sub": "001234.abcd",
		"iat": now.Unix(), "exp": now.Add(time.Hour).Unix(),
		"nonce": nonce, "email": "Ada@Example.org", "email_verified": "true",
	}
}

func (f *fake) sign(t *testing.T) string {
	t.Helper()
	f.mu.Lock()
	claims := f.claims
	f.mu.Unlock()
	signer, err := jose.NewSigner(jose.SigningKey{Algorithm: jose.RS256, Key: f.idKey},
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

func (f *fake) config() config.Apple {
	return config.Apple{ServiceID: serviceID, TeamID: teamID, KeyID: keyID, PrivateKey: config.NewSigningKey(f.secretKey)}
}

func (f *fake) client() *apple.Client {
	return apple.New(f.config(), redirectURL,
		apple.Endpoints{Issuer: f.srv.URL, AuthURL: f.srv.URL + "/authorize", TokenURL: f.srv.URL + "/token", JWKSURL: f.srv.URL + "/keys"}, nil)
}

func TestDefaultEndpoints(t *testing.T) {
	t.Parallel()

	want := apple.Endpoints{ //nolint:gosec // G101: public addresses of Apple, not credentials.
		Issuer:   "https://appleid.apple.com",
		AuthURL:  "https://appleid.apple.com/auth/authorize",
		TokenURL: "https://appleid.apple.com/auth/token",
		JWKSURL:  "https://appleid.apple.com/auth/keys",
	}
	if got := apple.DefaultEndpoints(); got != want {
		t.Errorf("DefaultEndpoints = %+v, want %+v", got, want)
	}
	if apple.CallbackPath != "/v1/auth/apple/callback" {
		t.Errorf("CallbackPath = %q", apple.CallbackPath)
	}
}

func TestAuthCodeURL(t *testing.T) {
	t.Parallel()

	f := newFake(t)
	u, err := url.Parse(f.client().AuthCodeURL("state-1", nonce))
	if err != nil {
		t.Fatal(err)
	}
	if u.Path != "/authorize" {
		t.Errorf("path = %q", u.Path)
	}
	want := map[string]string{
		"client_id": serviceID, "redirect_uri": redirectURL, "response_type": "code",
		"response_mode": "form_post", "scope": "email", "state": "state-1", "nonce": nonce,
	}
	for k, v := range want {
		if got := u.Query().Get(k); got != v {
			t.Errorf("%s = %q, want %q", k, got, v)
		}
	}
	if len(u.Query()) != len(want) {
		t.Errorf("the address has %d parameters, want %d: %s", len(u.Query()), len(want), u.RawQuery)
	}
}

func TestExchangeSendsASignedClientSecret(t *testing.T) {
	t.Parallel()

	f := newFake(t)
	f.claims = f.validClaims()
	if _, err := f.client().Exchange(t.Context(), "code-1", nonce); err != nil {
		t.Fatal(err)
	}
	want := map[string]string{
		"grant_type": "authorization_code", "code": "code-1", "client_id": serviceID, "redirect_uri": redirectURL,
	}
	for k, v := range want {
		if got := f.form.Get(k); got != v {
			t.Errorf("%s = %q, want %q", k, got, v)
		}
	}
	secret := f.form.Get("client_secret")
	parsed, err := jwt.ParseSigned(secret, []jose.SignatureAlgorithm{jose.ES256})
	if err != nil {
		t.Fatalf("the client secret is not an ES256 JWT: %v", err)
	}
	if h := parsed.Headers[0]; h.Algorithm != "ES256" || h.KeyID != keyID {
		t.Errorf("header alg = %q, kid = %q", h.Algorithm, h.KeyID)
	}
	var claims jwt.Claims
	if err := parsed.Claims(&f.secretKey.PublicKey, &claims); err != nil {
		t.Fatalf("the signature does not match the public key: %v", err)
	}
	if claims.Issuer != teamID || claims.Subject != serviceID || !claims.Audience.Contains("https://appleid.apple.com") {
		t.Errorf("claims = %+v", claims)
	}
	if claims.IssuedAt == nil || claims.Expiry == nil {
		t.Fatal("iat or exp is missing")
	}
	if lifetime := claims.Expiry.Time().Sub(claims.IssuedAt.Time()); lifetime <= 0 || lifetime > 5*time.Minute {
		t.Errorf("lifetime = %s, want at most 5 minutes", lifetime)
	}
	if time.Since(claims.IssuedAt.Time()) > time.Minute {
		t.Errorf("iat = %s is not now", claims.IssuedAt.Time())
	}
}

func TestExchange(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name    string
		mutate  func(f *fake, c map[string]any)
		nonce   string
		want    apple.Claims
		wantErr bool
	}{
		{name: "valid", nonce: nonce, want: apple.Claims{Subject: "001234.abcd", Email: "ada@example.org"}},
		{
			name: "boolean flag", nonce: nonce, want: apple.Claims{Subject: "001234.abcd", Email: "ada@example.org"},
			mutate: func(_ *fake, c map[string]any) { c["email_verified"] = true },
		},
		{name: "wrong audience", nonce: nonce, wantErr: true, mutate: func(_ *fake, c map[string]any) { c["aud"] = "other" }},
		{name: "wrong issuer", nonce: nonce, wantErr: true, mutate: func(_ *fake, c map[string]any) { c["iss"] = "https://evil.example" }},
		{name: "expired", nonce: nonce, wantErr: true, mutate: func(_ *fake, c map[string]any) { c["exp"] = time.Now().Add(-time.Hour).Unix() }},
		{name: "wrong nonce", nonce: "other", wantErr: true},
		{name: "empty nonce", nonce: "", wantErr: true, mutate: func(_ *fake, c map[string]any) { c["nonce"] = "" }},
		{name: "verified false", nonce: nonce, wantErr: true, mutate: func(_ *fake, c map[string]any) { c["email_verified"] = false }},
		{name: "verified text false", nonce: nonce, wantErr: true, mutate: func(_ *fake, c map[string]any) { c["email_verified"] = "false" }},
		{name: "verified missing", nonce: nonce, wantErr: true, mutate: func(_ *fake, c map[string]any) { delete(c, "email_verified") }},
		{name: "no e-mail", nonce: nonce, wantErr: true, mutate: func(_ *fake, c map[string]any) { delete(c, "email") }},
		{name: "no subject", nonce: nonce, wantErr: true, mutate: func(_ *fake, c map[string]any) { delete(c, "sub") }},
		{name: "bad signature", nonce: nonce, wantErr: true, mutate: func(f *fake, _ map[string]any) {
			other, err := rsa.GenerateKey(rand.Reader, 2048)
			if err != nil {
				t.Fatal(err)
			}
			f.idKey = other
		}},
		{name: "token endpoint error", nonce: nonce, wantErr: true, mutate: func(f *fake, _ map[string]any) { f.status = http.StatusBadRequest }},
		{name: "oversized answer", nonce: nonce, wantErr: true, mutate: func(f *fake, _ map[string]any) { f.big = true }},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			f := newFake(t)
			f.claims = f.validClaims()
			if tt.mutate != nil {
				tt.mutate(f, f.claims)
			}
			// A key swap must happen after the fake published its keys, so the client sees the old one.
			got, err := f.client().Exchange(t.Context(), "code-1", tt.nonce)
			if tt.wantErr {
				if err == nil {
					t.Fatalf("Exchange = %+v, want an error", got)
				}
				if !strings.HasPrefix(err.Error(), apple.ErrSignIn.Error()) {
					t.Errorf("error = %v, want ErrSignIn", err)
				}
				if strings.Contains(err.Error(), "code-1") || strings.Contains(err.Error(), "invalid_grant") {
					t.Errorf("the error shows a code or an answer: %v", err)
				}
				return
			}
			if err != nil {
				t.Fatalf("Exchange: %v", err)
			}
			if got != tt.want {
				t.Errorf("claims = %+v, want %+v", got, tt.want)
			}
		})
	}
}

func TestExchangeRelayDetection(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name  string
		email string
		flag  any // is_private_email; nil leaves it out
		want  bool
	}{
		{"flag true", "abc@example.org", true, true},
		{"flag text true", "abc@example.org", "true", true},
		{"flag false", "abc@example.org", false, false},
		{"flag text false", "abc@example.org", "false", false},
		{"missing flag, real address", "abc@example.org", nil, false},
		{"missing flag, privaterelay.appleid.com", "abc@privaterelay.appleid.com", nil, true},
		{"missing flag, private.icloud.com", "abc@private.icloud.com", nil, true},
		{"flag false, relay domain", "abc@privaterelay.appleid.com", false, true},
		{"mixed case relay domain", "abc@PrivateRelay.AppleID.com", nil, true},
		{"icloud address of a person", "abc@icloud.com", nil, false},
		{"domain that only ends like the relay", "abc@evil-privaterelay.appleid.com.example.org", nil, false},
		{"relay name in the local part", "privaterelay.appleid.com@example.org", nil, false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			f := newFake(t)
			f.claims = f.validClaims()
			f.claims["email"] = tt.email
			if tt.flag != nil {
				f.claims["is_private_email"] = tt.flag
			}
			got, err := f.client().Exchange(t.Context(), "code-1", nonce)
			if err != nil {
				t.Fatalf("Exchange: %v", err)
			}
			if got.Relay != tt.want {
				t.Errorf("Relay = %v, want %v", got.Relay, tt.want)
			}
			if got.Email != strings.ToLower(tt.email) {
				t.Errorf("Email = %q, want it normalized", got.Email)
			}
		})
	}
}
