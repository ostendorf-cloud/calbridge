// SPDX-License-Identifier: Elastic-2.0

// Package apple is the OpenID Connect client of the sign-in with Apple. It builds the address
// that starts a sign-in, trades the code of the return for an ID token and checks the token.
// The checks of the token (signature, issuer, audience, expiry) are the work of go-oidc: they
// are security checks and not written here.
//
// Apple differs from Google in three ways. The client secret is a short-lived JWT signed with
// ES256 by a key of the developer account, made new for each exchange. With a scope, Apple
// answers by a POST (response_mode form_post) and not by a GET. And Apple documents no PKCE,
// so the flow rests on the secret, the state, the nonce and the cookie of the attempt.
//
// The package keeps no token and logs none.
package apple

import (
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
	"github.com/go-jose/go-jose/v4"
	"github.com/go-jose/go-jose/v4/jwt"

	"github.com/ostendorf-cloud/calbridge/internal/config"
	"github.com/ostendorf-cloud/calbridge/internal/invitation"
)

const (
	// CallbackPath is the path of the return address, on the API.
	CallbackPath = "/v1/auth/apple/callback"

	scope          = "email"
	requestTimeout = 10 * time.Second
	maxAnswerBytes = 1 << 20
	// secretLifetime is how long a client secret is valid. Apple allows six months. The secret
	// is made for one exchange, so five minutes are enough.
	secretLifetime = 5 * time.Minute
	issuer         = "https://appleid.apple.com"
)

// relayDomains are the domains of the addresses Apple makes for a person who hides the real
// one. Apple's flag is_private_email can be missing for them, so the domain counts as well.
var relayDomains = []string{"privaterelay.appleid.com", "private.icloud.com"}

// ErrSignIn is the error of every failed exchange. The cause is not part of it, because it can
// quote what Apple sent. The caller shows one answer for all of them.
var ErrSignIn = errors.New("apple sign-in failed")

// Endpoints are the addresses of Apple. The tests point them at a fake server.
type Endpoints struct {
	Issuer   string
	AuthURL  string
	TokenURL string
	JWKSURL  string
}

// DefaultEndpoints are the endpoints of Apple. They are fixed, so the start of the server
// makes no network call.
func DefaultEndpoints() Endpoints {
	return Endpoints{ //nolint:gosec // G101: public addresses of Apple, not credentials.
		Issuer:   issuer,
		AuthURL:  "https://appleid.apple.com/auth/authorize",
		TokenURL: "https://appleid.apple.com/auth/token",
		JWKSURL:  "https://appleid.apple.com/auth/keys",
	}
}

// Claims is what the sign-in takes from a verified ID token.
type Claims struct {
	Subject string
	// Email is normalized and verified by Apple.
	Email string
	// Relay is true when the address is one Apple made for calbridge. It is kept as it comes
	// and never decides which account a person has.
	Relay bool
}

// Client talks to Apple.
type Client struct {
	cfg         config.Apple
	redirectURL string
	endpoints   Endpoints
	http        *http.Client
	verifier    *oidc.IDTokenVerifier
	now         func() time.Time
}

// New builds the client. A zero Endpoints means Apple's. A nil httpClient means one with a
// timeout.
func New(cfg config.Apple, redirectURL string, endpoints Endpoints, httpClient *http.Client) *Client {
	if endpoints == (Endpoints{}) {
		endpoints = DefaultEndpoints()
	}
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
		cfg:         cfg,
		redirectURL: redirectURL,
		endpoints:   endpoints,
		http:        httpClient,
		verifier:    provider.Verifier(&oidc.Config{ClientID: cfg.ServiceID}),
		now:         time.Now,
	}
}

// AuthCodeURL returns the address that starts the sign-in. Apple needs response_mode form_post
// when a scope is asked for: it then sends the browser back with a POST.
func (c *Client) AuthCodeURL(state, nonce string) string {
	q := url.Values{
		"client_id":     {c.cfg.ServiceID},
		"redirect_uri":  {c.redirectURL},
		"response_type": {"code"},
		"response_mode": {"form_post"},
		"scope":         {scope},
		"state":         {state},
		"nonce":         {nonce},
	}
	return c.endpoints.AuthURL + "?" + q.Encode()
}

type tokenAnswer struct {
	IDToken string `json:"id_token"`
}

type idClaims struct {
	Email string `json:"email"`
	// Apple sends both flags as a boolean or as the text "true" or "false".
	EmailVerified  json.RawMessage `json:"email_verified"`
	IsPrivateEmail json.RawMessage `json:"is_private_email"`
}

// Exchange trades the code for an ID token and checks it: signature, issuer, audience and
// expiry by go-oidc, then the nonce in constant time and the verified e-mail address.
func (c *Client) Exchange(ctx context.Context, code, nonce string) (Claims, error) {
	raw, err := c.token(ctx, code)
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
	if !isTrue(ic.EmailVerified) {
		return Claims{}, fmt.Errorf("%w: the e-mail address is not verified", ErrSignIn)
	}
	email, err := invitation.NormalizeEmail(ic.Email)
	if err != nil || token.Subject == "" {
		return Claims{}, fmt.Errorf("%w: the e-mail address or the subject is missing", ErrSignIn)
	}
	return Claims{Subject: token.Subject, Email: email, Relay: isTrue(ic.IsPrivateEmail) || relayAddress(email)}, nil
}

// isTrue reads a flag that is a boolean or the text "true". Anything else is false.
func isTrue(v json.RawMessage) bool {
	s := string(v)
	return s == "true" || s == `"true"`
}

// relayAddress reports whether the address is on a domain Apple uses for hidden addresses.
func relayAddress(email string) bool {
	at := strings.LastIndexByte(email, '@')
	if at < 0 {
		return false
	}
	domain := email[at+1:]
	for _, d := range relayDomains {
		if domain == d {
			return true
		}
	}
	return false
}

// clientSecret makes the JWT that Apple takes as the client secret: ES256, the key ID in the
// header, the team as issuer and the Services ID as subject.
func (c *Client) clientSecret() (string, error) {
	signer, err := jose.NewSigner(
		jose.SigningKey{Algorithm: jose.ES256, Key: c.cfg.PrivateKey.Key()},
		(&jose.SignerOptions{}).WithType("JWT").WithHeader("kid", c.cfg.KeyID),
	)
	if err != nil {
		return "", err
	}
	now := c.now()
	return jwt.Signed(signer).Claims(jwt.Claims{
		Issuer:   c.cfg.TeamID,
		Subject:  c.cfg.ServiceID,
		Audience: jwt.Audience{issuer},
		IssuedAt: jwt.NewNumericDate(now),
		Expiry:   jwt.NewNumericDate(now.Add(secretLifetime)),
	}).Serialize()
}

// token posts the code to the token endpoint and returns the raw ID token.
func (c *Client) token(ctx context.Context, code string) (string, error) {
	secret, err := c.clientSecret()
	if err != nil {
		return "", fmt.Errorf("%w: build the client secret", ErrSignIn)
	}
	form := url.Values{
		"grant_type":    {"authorization_code"},
		"code":          {code},
		"redirect_uri":  {c.redirectURL},
		"client_id":     {c.cfg.ServiceID},
		"client_secret": {secret},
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
