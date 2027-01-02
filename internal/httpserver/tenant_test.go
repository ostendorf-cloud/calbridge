// SPDX-License-Identifier: Elastic-2.0

package httpserver_test

import (
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/rsa"
	"encoding/json"
	"fmt"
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

const (
	tenantID  = "aaaaaaaa-aaaa-4aaa-8aaa-aaaaaaaaaaaa"
	tenantURL = "https://login.microsoftonline.com/" + tenantID + "/v2.0"
	appleURL  = "https://appleid.apple.com"
)

type testAuthority struct {
	key    *rsa.PrivateKey
	signer jose.Signer
	nonce  string
}

func (a *testAuthority) RoundTrip(r *http.Request) (*http.Response, error) {
	issuer := "https://" + r.URL.Host
	metadata := issuer
	if r.URL.Host == "login.microsoftonline.com" {
		metadata = issuer + "/{tenantid}/v2.0"
		issuer = tenantURL
	}
	w := httptest.NewRecorder()
	w.Header().Set("Content-Type", "application/json")
	var data any
	switch r.URL.Path {
	case "/.well-known/openid-configuration", "/common/v2.0/.well-known/openid-configuration":
		base := "https://" + r.URL.Host
		data = map[string]any{"issuer": metadata, "authorization_endpoint": base + "/authorize", "token_endpoint": base + "/token", "jwks_uri": base + "/keys", "id_token_signing_alg_values_supported": []string{"RS256"}}
	case "/keys":
		raw, err := json.Marshal(jose.JSONWebKey{Key: &a.key.PublicKey, KeyID: "test", Algorithm: "RS256", Use: "sig"})
		if err != nil {
			return nil, err
		}
		var key map[string]any
		if err = json.Unmarshal(raw, &key); err != nil {
			return nil, err
		}
		key["issuer"] = metadata
		data = map[string]any{"keys": []any{key}}
	case "/token":
		if r.FormValue("code_verifier") == "" {
			return nil, fmt.Errorf("missing verifier")
		}
		token, err := jwt.Signed(a.signer).Claims(map[string]any{"iss": issuer, "tid": tenantID, "sub": "same", "aud": "client", "nonce": a.nonce, "exp": time.Now().Add(time.Minute).Unix(), "email": "owner@example.org", "xms_edov": true, "email_verified": true}).Serialize()
		if err != nil {
			return nil, err
		}
		data = map[string]string{"id_token": token, "access_token": "test", "token_type": "Bearer"}
	default:
		return nil, fmt.Errorf("unexpected path %s", r.URL.Path)
	}
	if err := json.NewEncoder(w).Encode(data); err != nil {
		return nil, err
	}
	return w.Result(), nil
}

func providerEnv(t *testing.T) (*authEnv, *testAuthority) {
	t.Helper()
	key, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		t.Fatal(err)
	}
	signer, err := jose.NewSigner(jose.SigningKey{Algorithm: jose.RS256, Key: key}, (&jose.SignerOptions{}).WithHeader("kid", "test"))
	if err != nil {
		t.Fatal(err)
	}
	apple, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	a := &testAuthority{key: key, signer: signer}
	cfg := config.Config{AppURL: appURL, SigninMicrosoft: config.SigninMicrosoft{ClientID: "client", ClientSecret: "local"}, Google: config.Google{ClientID: "client", ClientSecret: "local"}, Apple: config.Apple{ServiceID: "apple", TeamID: "team", KeyID: "key", PrivateKey: config.NewSigningKey(apple)}}
	e := newAuthEnv(t, func(o *httpserver.Options) {
		if err := o.SignIn.Providers(context.WithValue(t.Context(), oauth2.HTTPClient, &http.Client{Transport: a}), cfg); err != nil {
			t.Fatal(err)
		}
	})
	return e, a
}

func (e *authEnv) providerPost(path, body string, cookies ...*http.Cookie) *httptest.ResponseRecorder {
	r := httptest.NewRequestWithContext(context.Background(), "POST", "/auth/v1/"+path, strings.NewReader(body))
	r.Host = apiHost
	r.Header.Set("Origin", appURL)
	r.Header.Set("Content-Type", "application/json")
	for _, c := range cookies {
		r.AddCookie(c)
		if c.Name == "__Host-calbridge_csrf" {
			r.Header.Set("X-CSRF-Token", c.Value)
		}
	}
	w := httptest.NewRecorder()
	e.h.ServeHTTP(w, r)
	return w
}

func (a *testAuthority) grant(t *testing.T, e *authEnv, provider string, want int, cookies ...*http.Cookie) *httptest.ResponseRecorder {
	t.Helper()
	path := "sessions/oidc/start"
	if len(cookies) > 0 {
		path = "accounts/current/oidc/start"
	}
	begin := e.providerPost(path, `{"provider":"`+provider+`","redirect":true}`, cookies...)
	if begin.Code != 200 {
		t.Fatalf("start %d", begin.Code)
	}
	start := decode[struct {
		URL     string `json:"authorization_url"`
		Attempt string `json:"attempt_id"`
	}](t, begin)
	u, err := url.Parse(start.URL)
	if err != nil {
		t.Fatal(err)
	}
	a.nonce = u.Query().Get("nonce")
	binding := cookieNamed(begin, "__Host-calbridge_provider")
	if binding == nil {
		t.Fatal("missing binding")
	}
	callback := e.req("GET", "/auth/v1/oidc/"+provider+"/callback?code=approved&state="+url.QueryEscape(u.Query().Get("state")), nil, binding)
	if callback.Code != 303 {
		t.Fatalf("callback %d", callback.Code)
	}
	result := e.providerPost("oidc/results", `{"attempt_id":"`+start.Attempt+`"}`, append(cookies, binding)...)
	if result.Code != want {
		t.Fatalf("%s result %d, want %d", provider, result.Code, want)
	}
	return result
}

func TestMicrosoftBindingAndConcurrentUnlink(t *testing.T) {
	for _, client := range []string{"wrong", "client"} {
		t.Run(client, func(t *testing.T) {
			e, a := providerEnv(t)
			id, _ := e.legacyOwner(t)
			ctx := t.Context()
			owner := e.owner(t)
			if _, err := owner.Exec(ctx, `INSERT INTO public.identities(id,provider,subject,email,account_id,created_at,last_used_at)
 VALUES(uuidv7(),'microsoft','same','original@example.org',$1,now(),now())`, id); err != nil {
				t.Fatal(err)
			}
			if err := db.ImportAccounts(ctx, e.url, client, slog.New(slog.DiscardHandler)); err != nil {
				t.Fatal(err)
			}
			var ok bool
			if client == "wrong" {
				a.grant(t, e, "microsoft", 401)
				if err := owner.QueryRow(ctx, `SELECT EXISTS(SELECT FROM accounts_go.microsoft_identity_imports) AND NOT EXISTS(SELECT FROM accounts_go.sessions)`).Scan(&ok); err != nil || !ok {
					t.Fatalf("wrong client consumed import: %v", err)
				}
				return
			}
			result := a.grant(t, e, "microsoft", 200)
			session, csrf := cookieNamed(result, httpserver.SessionCookie), cookieNamed(result, "__Host-calbridge_csrf")
			if session == nil || csrf == nil || decode[gen.Me](t, e.req("GET", "/v1/me", nil, session)).Id != id {
				t.Fatal("original account missing")
			}
			if err := owner.QueryRow(ctx, `SELECT EXISTS(SELECT FROM accounts_go.oidc_identities WHERE issuer=$1 AND account_id=$2 AND subject='same') AND NOT EXISTS(SELECT FROM accounts_go.microsoft_identity_imports) AND NOT EXISTS(SELECT FROM public.audit_events WHERE action='identity.added')`, tenantURL, id).Scan(&ok); err != nil || !ok {
				t.Fatalf("incorrect tenant or audit: %v", err)
			}
			a.grant(t, e, "google", 204, session, csrf)
			results := make(chan int, 2)
			for _, body := range []string{`{"provider":"microsoft","issuer":"` + tenantURL + `","subject":"same"}`, `{"provider":"google","subject":"same"}`} {
				go func() { results <- e.providerPost("accounts/current/oidc/unlink", body, session, csrf).Code }()
			}
			x, y := <-results, <-results
			if y == 204 {
				x, y = y, x
			}
			if x != 204 || y != 409 {
				t.Fatalf("unlink %d and %d", x, y)
			}
			if err := owner.QueryRow(ctx, `SELECT (SELECT count(*) FROM accounts_go.oidc_identities)=1 AND (SELECT count(*) FROM public.audit_events WHERE action='identity.added')=1 AND (SELECT count(*) FROM public.audit_events WHERE action='identity.removed')=1`).Scan(&ok); err != nil || !ok {
				t.Fatalf("method or audit count: %v", err)
			}
		})
	}
}

func TestAppleCallbackOrigin(t *testing.T) {
	e, _ := providerEnv(t)
	begin := e.sharedWrite(t, "POST", "sessions/oidc/start", []byte(`{"provider":"apple","redirect":true}`), nil, nil, 200)
	u, err := url.Parse(decode[struct {
		URL string `json:"authorization_url"`
	}](t, begin).URL)
	if err != nil {
		t.Fatal(err)
	}
	binding := cookieNamed(begin, "__Host-calbridge_provider")
	if binding == nil || u.Query().Get("response_mode") != "form_post" {
		t.Fatal("Apple form binding missing")
	}
	for _, tc := range []struct {
		path, origin string
		want         int
	}{
		{"sessions", appleURL, 403}, {"oidc/apple/callback", "https://other.example.org", 403}, {"oidc/apple/callback", appleURL, 303},
	} {
		r := httptest.NewRequestWithContext(t.Context(), "POST", "/auth/v1/"+tc.path, strings.NewReader("error=access_denied&state="+url.QueryEscape(u.Query().Get("state"))))
		r.Host = apiHost
		r.Header.Set("Origin", tc.origin)
		r.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		r.AddCookie(binding)
		w := httptest.NewRecorder()
		e.h.ServeHTTP(w, r)
		if w.Code != tc.want {
			t.Fatalf("%s %s: %d", tc.path, tc.origin, w.Code)
		}
	}
}
