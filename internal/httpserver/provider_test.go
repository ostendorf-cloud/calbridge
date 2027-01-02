// SPDX-License-Identifier: Elastic-2.0

package httpserver_test

import (
	"context"
	"crypto/rand"
	"crypto/rsa"
	"encoding/json"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/go-jose/go-jose/v4"
	"github.com/go-jose/go-jose/v4/jwt"
	"golang.org/x/oauth2"

	"github.com/ostendorf-cloud/calbridge/internal/api/gen"
	"github.com/ostendorf-cloud/calbridge/internal/config"
	"github.com/ostendorf-cloud/calbridge/internal/db"
	"github.com/ostendorf-cloud/calbridge/internal/httpserver"
)

// The provider is local, including discovery, the token endpoint and signing keys.
// Use the original subject with a different address from the invited one.
func TestProviderReturnNeedsIndependentProof(t *testing.T) {
	key, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		t.Fatal(err)
	}
	signer, err := jose.NewSigner(jose.SigningKey{Algorithm: jose.RS256, Key: key}, (&jose.SignerOptions{}).WithHeader("kid", "local"))
	if err != nil {
		t.Fatal(err)
	}
	nonces := make(chan string, 1)
	var issuer string
	server := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		enc := json.NewEncoder(w)
		switch r.URL.Path {
		case "/.well-known/openid-configuration":
			_ = enc.Encode(map[string]any{"issuer": issuer, "authorization_endpoint": issuer + "/authorize", "token_endpoint": issuer + "/token", "jwks_uri": issuer + "/keys", "id_token_signing_alg_values_supported": []string{"RS256"}})
		case "/keys":
			_ = enc.Encode(jose.JSONWebKeySet{Keys: []jose.JSONWebKey{{Key: &key.PublicKey, KeyID: "local", Use: "sig", Algorithm: "RS256"}}})
		case "/token":
			if r.FormValue("code_verifier") == "" {
				http.Error(w, "missing PKCE", 400)
				return
			}
			nonce := <-nonces
			token, signErr := jwt.Signed(signer).Claims(map[string]any{"iss": issuer, "sub": "same", "aud": "client", "nonce": nonce, "exp": time.Now().Add(time.Minute).Unix(), "email": "changed@example.org", "email_verified": r.FormValue("code") == "verified"}).Serialize()
			if signErr != nil {
				t.Error(signErr)
				return
			}
			_ = enc.Encode(map[string]string{"id_token": token, "access_token": "test", "token_type": "Bearer"})
		default:
			http.NotFound(w, r)
		}
	}))
	defer server.Close()
	issuer = server.URL
	e := newAuthEnv(t, func(o *httpserver.Options) {
		if err := o.SignIn.Providers(context.WithValue(t.Context(), oauth2.HTTPClient, server.Client()), config.Config{AppURL: appURL, SigninOIDC: config.SigninOIDC{Issuer: issuer, Name: "Office", Icon: "keycloak", ClientID: "client", ClientSecret: "local"}}); err != nil {
			t.Fatal(err)
		}
	})
	methods := decode[struct {
		Providers []struct {
			Name string `json:"display_name"`
			Kind string `json:"kind"`
		} `json:"providers"`
	}](t, e.req("GET", "/auth/v1/sign-in-methods", nil))
	if len(methods.Providers) != 1 || methods.Providers[0].Name != "Office" || methods.Providers[0].Kind != "keycloak" {
		t.Fatal("missing OpenID provider metadata")
	}
	id, org := e.legacyOwner(t)
	if _, err = e.owner(t).Exec(t.Context(), `INSERT INTO public.identities(id,provider,issuer,subject,email,account_id,created_at,last_used_at)
 VALUES(uuidv7(),'oidc',$1,'same','original@example.org',$2,now(),now())`, issuer, id); err != nil {
		t.Fatal(err)
	}
	if err = db.ImportAccounts(t.Context(), e.url, "", slog.New(slog.DiscardHandler)); err != nil {
		t.Fatal(err)
	}
	for _, code := range []string{"unverified", "verified"} {
		begin := e.sharedWrite(t, "POST", "sessions/oidc/start", []byte(`{"provider":"oidc","redirect":true}`), nil, nil, 200)
		start := decode[struct {
			URL     string `json:"authorization_url"`
			Attempt string `json:"attempt_id"`
		}](t, begin)
		destination, err := url.Parse(start.URL)
		if err != nil {
			t.Fatal(err)
		}
		q := destination.Query()
		const callback = "/auth/v1/oidc/oidc/callback"
		if q.Get("redirect_uri") != appURL+callback || q.Get("code_challenge_method") != "S256" {
			t.Fatal("provider registration")
		}
		nonces <- q.Get("nonce")
		cookie := cookieNamed(begin, "__Host-calbridge_provider")
		if cookie == nil {
			t.Fatal("no browser binding")
		}
		result := e.req("GET", callback+"?code="+code+"&state="+url.QueryEscape(q.Get("state")), nil, cookie)
		if result.Code != 303 || result.Header().Get("Location") != "/account/return" {
			t.Fatalf("return %d", result.Code)
		}
		body := []byte(`{"attempt_id":"` + start.Attempt + `"}`)
		want := 502
		if code == "verified" {
			want = 200
		}
		claim := e.sharedWrite(t, "POST", "oidc/results", body, nil, cookie, want)
		if want == 200 {
			signed := cookieNamed(claim, httpserver.SessionCookie)
			if signed == nil {
				t.Fatal("missing session")
			}
			if me := decode[gen.Me](t, e.req("GET", "/v1/me", nil, signed)); me.Id != id || me.PersonalOrganizationId != org {
				t.Fatal("account changed")
			}
		}
		e.sharedWrite(t, "POST", "oidc/results", body, nil, cookie, 410)
		if strings.Contains(e.logs.String(), q.Get("state")) {
			t.Fatal("state in logs")
		}
	}
}
