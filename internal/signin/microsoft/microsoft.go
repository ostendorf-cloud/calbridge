// SPDX-License-Identifier: Elastic-2.0

// Package microsoft is the OpenID Connect client of the sign-in with Microsoft. It builds the
// address that starts a sign-in, trades the code of the redirect for an ID token and checks
// the token. It is not the calendar connector: it has its own app registration and imports
// nothing from internal/connector.
//
// The endpoint of the common tenant issues tokens with the issuer of the tenant of the person.
// go-oidc checks signature, audience and expiry. The issuer is checked here against the tid
// claim. The e-mail address counts as verified only with the claim xms_edov.
//
// The package keeps no token and logs none.
package microsoft

import (
	"context"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/coreos/go-oidc/v3/oidc"
	"github.com/google/uuid"

	"github.com/ostendorf-cloud/calbridge/internal/config"
	"github.com/ostendorf-cloud/calbridge/internal/invitation"
)

const (
	scope          = "openid email"
	requestTimeout = 10 * time.Second
	maxAnswerBytes = 1 << 20
)

// ErrSignIn is the error of every failed exchange. The cause is not part of it, because it can
// quote what Microsoft sent. The caller shows one answer for all of them.
var ErrSignIn = errors.New("microsoft sign-in failed")

// Endpoints are the addresses of Microsoft. The tests point them at a fake server.
type Endpoints struct {
	// IssuerBase is the start of the issuer of a tenant: IssuerBase + tid + "/v2.0".
	IssuerBase string
	AuthURL    string
	TokenURL   string
	JWKSURL    string
}

// DefaultEndpoints are the endpoints of the common tenant. They are fixed, so the start of the
// server makes no network call.
func DefaultEndpoints() Endpoints {
	return Endpoints{ //nolint:gosec // G101: public addresses of Microsoft, not credentials.
		IssuerBase: "https://login.microsoftonline.com/",
		AuthURL:    "https://login.microsoftonline.com/common/oauth2/v2.0/authorize",
		TokenURL:   "https://login.microsoftonline.com/common/oauth2/v2.0/token",
		JWKSURL:    "https://login.microsoftonline.com/common/discovery/v2.0/keys",
	}
}

// Claims is what the sign-in takes from a verified ID token.
type Claims struct {
	Subject string
	// Email is normalized. Microsoft vouches for it with xms_edov.
	Email  string
	Name   string
	Locale string
}

// Client talks to Microsoft.
type Client struct {
	clientID     string
	clientSecret config.Secret
	redirectURL  string
	endpoints    Endpoints
	http         *http.Client
	verifier     *oidc.IDTokenVerifier
}

// New builds the client. A zero Endpoints means Microsoft's. A nil httpClient means one with a
// timeout.
func New(cfg config.SigninMicrosoft, redirectURL string, endpoints Endpoints, httpClient *http.Client) *Client {
	if endpoints == (Endpoints{}) {
		endpoints = DefaultEndpoints()
	}
	if httpClient == nil {
		httpClient = &http.Client{Timeout: requestTimeout}
	}
	// The key set keeps this context for its fetches of the keys, so it must outlive a request.
	ctx := oidc.ClientContext(context.Background(), httpClient)
	provider := (&oidc.ProviderConfig{
		IssuerURL: strings.TrimSuffix(endpoints.IssuerBase, "/"),
		AuthURL:   endpoints.AuthURL,
		TokenURL:  endpoints.TokenURL,
		JWKSURL:   endpoints.JWKSURL,
	}).NewProvider(ctx)
	return &Client{
		clientID:     cfg.ClientID,
		clientSecret: cfg.ClientSecret,
		redirectURL:  redirectURL,
		endpoints:    endpoints,
		http:         httpClient,
		// The issuer depends on the tenant of the person, so it is checked by hand.
		verifier: provider.Verifier(&oidc.Config{ClientID: cfg.ClientID, SkipIssuerCheck: true}),
	}
}

// challenge is the S256 challenge of a PKCE verifier. It is written here so that the package
// imports nothing of the calendar connector.
func challenge(verifier string) string {
	sum := sha256.Sum256([]byte(verifier))
	return base64.RawURLEncoding.EncodeToString(sum[:])
}

// AuthCodeURL returns the address that starts the sign-in with PKCE.
func (c *Client) AuthCodeURL(state, nonce, verifier string) string {
	q := url.Values{
		"client_id":             {c.clientID},
		"response_type":         {"code"},
		"redirect_uri":          {c.redirectURL},
		"scope":                 {scope},
		"state":                 {state},
		"nonce":                 {nonce},
		"code_challenge":        {challenge(verifier)},
		"code_challenge_method": {"S256"},
		"prompt":                {"select_account"},
	}
	return c.endpoints.AuthURL + "?" + q.Encode()
}

type tokenAnswer struct {
	IDToken string `json:"id_token"`
}

type idClaims struct {
	Email    string          `json:"email"`
	TenantID string          `json:"tid"`
	EmailOK  json.RawMessage `json:"xms_edov"`
	Name     string          `json:"name"`
}

// verifiedEmail reports whether xms_edov says the address is verified. Microsoft sends a
// boolean, and optional claims can arrive as the text "true" or "1".
func verifiedEmail(raw json.RawMessage) bool {
	switch string(raw) {
	case "true", `"true"`, `"1"`, "1":
		return true
	}
	return false
}

// Exchange trades the code for an ID token and checks it: signature, audience and expiry by
// go-oidc, then the issuer against the tenant, the nonce in constant time and the verified
// e-mail address.
func (c *Client) Exchange(ctx context.Context, code, verifier, nonce string) (Claims, error) {
	raw, err := c.token(ctx, code, verifier)
	if err != nil {
		return Claims{}, err
	}
	ctx = oidc.ClientContext(ctx, c.http)
	token, err := c.verifier.Verify(ctx, raw)
	if err != nil {
		return Claims{}, fmt.Errorf("%w: the ID token is not valid", ErrSignIn)
	}
	var ic idClaims
	if err := token.Claims(&ic); err != nil {
		return Claims{}, fmt.Errorf("%w: the claims cannot be read", ErrSignIn)
	}
	if _, err := uuid.Parse(ic.TenantID); err != nil || token.Issuer != c.endpoints.IssuerBase+ic.TenantID+"/v2.0" {
		return Claims{}, fmt.Errorf("%w: the issuer does not match the tenant", ErrSignIn)
	}
	if nonce == "" || subtle.ConstantTimeCompare([]byte(token.Nonce), []byte(nonce)) != 1 {
		return Claims{}, fmt.Errorf("%w: the nonce does not match", ErrSignIn)
	}
	if !verifiedEmail(ic.EmailOK) {
		return Claims{}, fmt.Errorf("%w: the e-mail address is not verified", ErrSignIn)
	}
	email, err := invitation.NormalizeEmail(ic.Email)
	if err != nil || token.Subject == "" {
		return Claims{}, fmt.Errorf("%w: the e-mail address or the subject is missing", ErrSignIn)
	}
	return Claims{Subject: token.Subject, Email: email, Name: ic.Name}, nil
}

// token posts the code to the token endpoint and returns the raw ID token.
func (c *Client) token(ctx context.Context, code, verifier string) (string, error) {
	form := url.Values{
		"grant_type":    {"authorization_code"},
		"code":          {code},
		"redirect_uri":  {c.redirectURL},
		"code_verifier": {verifier},
		"client_id":     {c.clientID},
		"client_secret": {c.clientSecret.Reveal()},
		"scope":         {scope},
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, c.endpoints.TokenURL, strings.NewReader(form.Encode()))
	if err != nil {
		return "", fmt.Errorf("%w: build the request", ErrSignIn)
	}
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	req.Header.Set("Accept", "application/json")
	resp, err := c.http.Do(req)
	if err != nil {
		// The error of the client can quote the address and its query. It stays out.
		return "", fmt.Errorf("%w: the token endpoint did not answer", ErrSignIn)
	}
	defer func() { _ = resp.Body.Close() }()
	body, err := io.ReadAll(io.LimitReader(resp.Body, maxAnswerBytes))
	if err != nil || resp.StatusCode != http.StatusOK {
		return "", fmt.Errorf("%w: the token endpoint answered %d", ErrSignIn, resp.StatusCode)
	}
	var a tokenAnswer
	if json.Unmarshal(body, &a) != nil || a.IDToken == "" {
		return "", fmt.Errorf("%w: the answer has no ID token", ErrSignIn)
	}
	return a.IDToken, nil
}
