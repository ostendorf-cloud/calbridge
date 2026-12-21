// SPDX-License-Identifier: Elastic-2.0

// Package google is the OpenID Connect client of the sign-in with Google. It builds the
// address that starts a sign-in, trades the code of the redirect for an ID token and checks
// the token. The checks of the token (signature, issuer, audience, expiry) are the work of
// go-oidc: they are security checks and not written here.
//
// The package keeps no token and logs none.
package google

import (
	"cmp"
	"context"
	"crypto/subtle"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/coreos/go-oidc/v3/oidc"

	"github.com/ostendorf-cloud/calbridge/internal/config"
	"github.com/ostendorf-cloud/calbridge/internal/connector"
	"github.com/ostendorf-cloud/calbridge/internal/invitation"
)

const (
	scope          = "openid email profile"
	requestTimeout = 10 * time.Second
	maxAnswerBytes = 1 << 20
)

// ErrSignIn is the error of every failed exchange. The cause is not part of it, because it can
// quote what Google sent. The caller shows one answer for all of them.
var ErrSignIn = errors.New("google sign-in failed")

// Endpoints are the addresses of Google. The tests point them at a fake server.
type Endpoints struct {
	Issuer   string
	AuthURL  string
	TokenURL string
	JWKSURL  string
}

// DefaultEndpoints are the endpoints of Google. They are fixed, so the start of the server
// makes no network call.
func DefaultEndpoints() Endpoints {
	return Endpoints{ //nolint:gosec // G101: public addresses of Google, not credentials.
		Issuer:   "https://accounts.google.com",
		AuthURL:  "https://accounts.google.com/o/oauth2/v2/auth",
		TokenURL: "https://oauth2.googleapis.com/token",
		JWKSURL:  "https://www.googleapis.com/oauth2/v3/certs",
	}
}

// Claims is what the sign-in takes from a verified ID token.
type Claims struct {
	Subject string
	// Email is normalized and verified by Google.
	Email  string
	Name   string
	Locale string
}

// Client talks to Google.
type Client struct {
	clientID     string
	clientSecret config.Secret
	redirectURL  string
	endpoints    Endpoints
	http         *http.Client
	verifier     *oidc.IDTokenVerifier
}

// New builds the client. An address that is empty is the one of Google. A nil httpClient means one with a
// timeout.
func New(cfg config.Google, redirectURL string, endpoints Endpoints, httpClient *http.Client) *Client {
	// An address that is not set is the one of Google.
	defaults := DefaultEndpoints()
	endpoints.Issuer = cmp.Or(endpoints.Issuer, defaults.Issuer)
	endpoints.AuthURL = cmp.Or(endpoints.AuthURL, defaults.AuthURL)
	endpoints.TokenURL = cmp.Or(endpoints.TokenURL, defaults.TokenURL)
	endpoints.JWKSURL = cmp.Or(endpoints.JWKSURL, defaults.JWKSURL)
	if httpClient == nil {
		httpClient = &http.Client{Timeout: requestTimeout}
	}
	// The key set keeps this context for its fetches of the keys, so it must outlive a request.
	ctx := oidc.ClientContext(context.Background(), httpClient)
	provider := (&oidc.ProviderConfig{
		IssuerURL: endpoints.Issuer,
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
		verifier:     provider.Verifier(&oidc.Config{ClientID: cfg.ClientID}),
	}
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
		"code_challenge":        {connector.Challenge(verifier)},
		"code_challenge_method": {"S256"},
		"prompt":                {"select_account"},
	}
	return c.endpoints.AuthURL + "?" + q.Encode()
}

type tokenAnswer struct {
	IDToken string `json:"id_token"`
}

type idClaims struct {
	Email         string          `json:"email"`
	EmailVerified json.RawMessage `json:"email_verified"`
	Name          string          `json:"name"`
	Locale        string          `json:"locale"`
}

// Exchange trades the code for an ID token and checks it: signature, issuer, audience and
// expiry by go-oidc, then the nonce in constant time and the verified e-mail address.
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
	if nonce == "" || subtle.ConstantTimeCompare([]byte(token.Nonce), []byte(nonce)) != 1 {
		return Claims{}, fmt.Errorf("%w: the nonce does not match", ErrSignIn)
	}
	var ic idClaims
	if err := token.Claims(&ic); err != nil {
		return Claims{}, fmt.Errorf("%w: the claims cannot be read", ErrSignIn)
	}
	// Google sends a boolean. Some old tokens carry the text "true".
	if v := string(ic.EmailVerified); v != "true" && v != `"true"` {
		return Claims{}, fmt.Errorf("%w: the e-mail address is not verified", ErrSignIn)
	}
	email, err := invitation.NormalizeEmail(ic.Email)
	if err != nil || token.Subject == "" {
		return Claims{}, fmt.Errorf("%w: the e-mail address or the subject is missing", ErrSignIn)
	}
	return Claims{Subject: token.Subject, Email: email, Name: ic.Name, Locale: ic.Locale}, nil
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
