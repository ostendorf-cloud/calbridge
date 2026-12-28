// SPDX-License-Identifier: Elastic-2.0

package main

import (
	"crypto"
	"crypto/rand"
	"crypto/rsa"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"html/template"
	"math/big"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"sync"
	"time"
)

const codeTTL = 5 * time.Minute

// stub is a fake Google for local runs and tests. It signs in anyone who types an e-mail
// address. It never runs in production.
type stub struct {
	issuer       string
	clientID     string
	clientSecret string
	redirectURIs []string
	now          func() time.Time
	// key signs the ID tokens. It is new at every start, and the server reads its public half
	// from /jwks.
	key *rsa.PrivateKey

	mu    sync.Mutex
	codes map[string]grant
}

// grant is what a code stands for.
type grant struct {
	email       string
	nonce       string
	challenge   string
	redirectURI string
	expires     time.Time
}

const keyID = "stub"

func newStub(issuer, clientID, secret string, redirectURIs []string) *stub {
	key, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		panic(fmt.Sprintf("generate the signing key: %v", err))
	}
	return &stub{
		issuer: issuer, clientID: clientID, clientSecret: secret, redirectURIs: redirectURIs,
		now: time.Now, key: key, codes: map[string]grant{},
	}
}

func (s *stub) handler() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /healthz", func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write([]byte("ok\n"))
	})
	mux.HandleFunc("GET /.well-known/openid-configuration", func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{"issuer": s.issuer, "authorization_endpoint": s.issuer + "/authorize", "token_endpoint": s.issuer + "/token", "jwks_uri": s.issuer + "/jwks", "id_token_signing_alg_values_supported": []string{"RS256"}})
	})
	mux.HandleFunc("GET /authorize", s.showForm)
	mux.HandleFunc("POST /authorize", s.approve)
	mux.HandleFunc("POST /token", s.token)
	mux.HandleFunc("GET /jwks", s.jwks)
	return mux
}

// request holds the parameters of an authorization request.
type request struct {
	ClientID, RedirectURI, State, Nonce, Challenge string
}

// check validates the parameters of an authorization request.
func (s *stub) check(p url.Values) (request, string) {
	r := request{
		ClientID: p.Get("client_id"), RedirectURI: p.Get("redirect_uri"), State: p.Get("state"),
		Nonce: p.Get("nonce"), Challenge: p.Get("code_challenge"),
	}
	switch {
	case r.ClientID != s.clientID:
		return r, "unknown client_id"
	case !slices.Contains(s.redirectURIs, r.RedirectURI):
		return r, "redirect_uri is not registered"
	case p.Get("response_type") != "code":
		return r, "response_type must be code"
	case p.Get("code_challenge_method") != "S256" || r.Challenge == "":
		return r, "code_challenge_method must be S256"
	}
	return r, ""
}

var formPage = template.Must(template.New("form").Parse(`<!doctype html>
<html lang="en">
<head><meta charset="utf-8"><meta name="viewport" content="width=device-width, initial-scale=1"><title>Google stub</title>
<style>body{font:16px/1.5 system-ui,sans-serif;max-width:24rem;margin:4rem auto;padding:0 1rem}label,input,button{display:block;width:100%;box-sizing:border-box;margin:.5rem 0;font:inherit}input,button{padding:.5rem}</style></head>
<body>
<h1>Sign in with Google (stub)</h1>
<p>This is a stand-in for Google, for local use and tests. Type any e-mail address.</p>
<form method="post" action="/authorize">
<input type="hidden" name="client_id" value="{{.ClientID}}">
<input type="hidden" name="redirect_uri" value="{{.RedirectURI}}">
<input type="hidden" name="response_type" value="code">
<input type="hidden" name="state" value="{{.State}}">
<input type="hidden" name="nonce" value="{{.Nonce}}">
<input type="hidden" name="code_challenge" value="{{.Challenge}}">
<input type="hidden" name="code_challenge_method" value="S256">
<label for="email">E-mail address</label>
<input id="email" name="email" type="email" autocomplete="email" required>
<button type="submit">Sign in</button>
</form>
</body></html>
`))

func (s *stub) showForm(w http.ResponseWriter, r *http.Request) {
	req, bad := s.check(r.URL.Query())
	if bad != "" {
		http.Error(w, bad, http.StatusBadRequest)
		return
	}
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("Content-Security-Policy", "default-src 'none'; style-src 'unsafe-inline'; form-action 'self' *; frame-ancestors 'none'")
	_ = formPage.Execute(w, req)
}

func (s *stub) approve(w http.ResponseWriter, r *http.Request) {
	if err := r.ParseForm(); err != nil {
		http.Error(w, "bad form", http.StatusBadRequest)
		return
	}
	req, bad := s.check(r.PostForm)
	email := strings.ToLower(strings.TrimSpace(r.PostForm.Get("email")))
	switch {
	case bad != "":
		http.Error(w, bad, http.StatusBadRequest)
		return
	case !strings.Contains(email, "@") || len(email) > 254:
		http.Error(w, "an e-mail address is required", http.StatusBadRequest)
		return
	}
	code := randomHex(16)
	s.mu.Lock()
	s.codes[code] = grant{email: email, nonce: req.Nonce, challenge: req.Challenge, redirectURI: req.RedirectURI, expires: s.now().Add(codeTTL)}
	s.mu.Unlock()

	u, _ := url.Parse(req.RedirectURI)
	q := u.Query()
	q.Set("code", code)
	q.Set("state", req.State)
	u.RawQuery = q.Encode()
	http.Redirect(w, r, u.String(), http.StatusSeeOther)
}

func (s *stub) token(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	if err := r.ParseForm(); err != nil {
		tokenError(w, "invalid_request")
		return
	}
	id, secret := r.PostForm.Get("client_id"), r.PostForm.Get("client_secret")
	if u, p, ok := r.BasicAuth(); ok {
		id, secret = u, p
	}
	if id != s.clientID || subtle.ConstantTimeCompare([]byte(secret), []byte(s.clientSecret)) != 1 {
		tokenError(w, "invalid_client")
		return
	}
	if r.PostForm.Get("grant_type") != "authorization_code" {
		tokenError(w, "unsupported_grant_type")
		return
	}
	// A code works once, whatever the rest of the request says.
	s.mu.Lock()
	g, ok := s.codes[r.PostForm.Get("code")]
	delete(s.codes, r.PostForm.Get("code"))
	s.mu.Unlock()
	if !ok || !s.now().Before(g.expires) || g.redirectURI != r.PostForm.Get("redirect_uri") ||
		!pkceMatches(g.challenge, r.PostForm.Get("code_verifier")) {
		tokenError(w, "invalid_grant")
		return
	}
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(map[string]any{
		"access_token": randomHex(16), "token_type": "Bearer", "expires_in": 3600,
		"id_token": s.idToken(g),
	})
}

func tokenError(w http.ResponseWriter, code string) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(http.StatusBadRequest)
	_ = json.NewEncoder(w).Encode(map[string]string{"error": code})
}

// pkceMatches checks a code verifier against the S256 challenge.
func pkceMatches(challenge, verifier string) bool {
	if verifier == "" {
		return false
	}
	sum := sha256.Sum256([]byte(verifier))
	got := base64.RawURLEncoding.EncodeToString(sum[:])
	return subtle.ConstantTimeCompare([]byte(got), []byte(challenge)) == 1
}

// jwks answers the public key that signs the ID tokens.
func (s *stub) jwks(w http.ResponseWriter, _ *http.Request) {
	pub := s.key.PublicKey
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(map[string]any{"keys": []map[string]string{{
		"kty": "RSA", "use": "sig", "alg": "RS256", "kid": keyID,
		"n": base64.RawURLEncoding.EncodeToString(pub.N.Bytes()),
		"e": base64.RawURLEncoding.EncodeToString(big.NewInt(int64(pub.E)).Bytes()),
	}}})
}

// idToken signs the claims with RS256, the algorithm of Google.
func (s *stub) idToken(g grant) string {
	sub := sha256.Sum256([]byte(g.email))
	name, _, _ := strings.Cut(g.email, "@")
	now := s.now()
	enc := func(v any) string {
		b, _ := json.Marshal(v)
		return base64.RawURLEncoding.EncodeToString(b)
	}
	signing := enc(map[string]string{"alg": "RS256", "typ": "JWT", "kid": keyID}) + "." + enc(map[string]any{
		"iss": s.issuer, "aud": s.clientID, "sub": hex.EncodeToString(sub[:]),
		"email": g.email, "email_verified": true, "name": name, "locale": "en", "nonce": g.nonce,
		"iat": now.Unix(), "exp": now.Add(time.Hour).Unix(),
	})
	digest := sha256.Sum256([]byte(signing))
	sig, err := rsa.SignPKCS1v15(rand.Reader, s.key, crypto.SHA256, digest[:])
	if err != nil {
		panic(fmt.Sprintf("sign the ID token: %v", err))
	}
	return signing + "." + base64.RawURLEncoding.EncodeToString(sig)
}

func randomHex(n int) string {
	b := make([]byte, n)
	if _, err := rand.Read(b); err != nil {
		panic(fmt.Sprintf("random: %v", err))
	}
	return hex.EncodeToString(b)
}
