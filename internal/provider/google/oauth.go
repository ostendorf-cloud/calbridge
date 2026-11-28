// Copyright 2026 Simon Ostendorf
// SPDX-License-Identifier: Elastic-2.0

package google

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/ostendorf-cloud/calbridge/internal/provider"
)

// OAuthConfig is the application's own OAuth client, the one registered in
// the Google Cloud project. It is configuration, not a user credential.
//
// String, GoString and LogValue leave the client secret out, so the value
// is safe in a log line and in a failed test's output.
type OAuthConfig struct {
	ClientID     string
	ClientSecret string
	// RedirectURL is the address Google sends the browser back to with the
	// authorisation code. It must match one registered in the project.
	RedirectURL string
}

// String renders the config without its secret.
func (o OAuthConfig) String() string {
	return fmt.Sprintf("google oauth client %s", o.ClientID)
}

// GoString renders the config without its secret for the %#v verb.
func (o OAuthConfig) GoString() string { return o.String() }

// LogValue renders the config for log/slog, without its secret.
func (o OAuthConfig) LogValue() slog.Value {
	return slog.GroupValue(slog.String("client_id", o.ClientID))
}

func (o OAuthConfig) configured() bool {
	return o.ClientID != "" && o.ClientSecret != ""
}

// accessToken is one short lived bearer token and the moment it stops
// being worth sending.
type accessToken struct {
	value   string
	expires time.Time
}

// tokenKey keys the access token cache. The refresh token is part of the
// key so a connection that was connected again can never be served the
// access token of the grant it replaced.
type tokenKey struct {
	connection string
	refresh    string
}

// tokenMargin is how long before its expiry an access token is replaced,
// so a request never leaves with one that dies in flight.
const tokenMargin = time.Minute

// verifierBytes is the entropy of a PKCE code verifier. 32 bytes encode to
// 43 characters, the shortest verifier RFC 7636 allows.
const verifierBytes = 32

// NewVerifier returns a random PKCE code verifier. The caller keeps it
// beside the state value for the length of one consent, passes it to
// AuthURL and then to Exchange, and discards it.
func NewVerifier() (string, error) {
	b := make([]byte, verifierBytes)
	if _, err := rand.Read(b); err != nil {
		return "", fmt.Errorf("read random bytes: %w", err)
	}

	return base64.RawURLEncoding.EncodeToString(b), nil
}

// challengeOf returns the S256 code challenge for a verifier.
func challengeOf(verifier string) string {
	sum := sha256.Sum256([]byte(verifier))

	return base64.RawURLEncoding.EncodeToString(sum[:])
}

// AuthURL returns the address the browser goes to for the user's consent.
// state is the caller's anti-forgery value, which the caller checks when
// Google sends the browser back. verifier is the value NewVerifier
// returned. Only its challenge leaves the process.
//
// It asks for offline access and forces the consent screen. Google hands
// out a refresh token only on a user's first consent unless the screen is
// shown again, and a connection without one could not outlive its first
// access token.
func (c *Connector) AuthURL(state, verifier string) (string, error) {
	if !c.oauth.configured() || c.oauth.RedirectURL == "" {
		return "", ErrNotConfigured
	}
	if state == "" {
		return "", fmt.Errorf("google consent url needs a state value: %w", ErrNotConfigured)
	}
	if verifier == "" {
		return "", fmt.Errorf("google consent url needs a code verifier: %w", ErrNotConfigured)
	}

	q := url.Values{}
	q.Set("client_id", c.oauth.ClientID)
	q.Set("redirect_uri", c.oauth.RedirectURL)
	q.Set("response_type", "code")
	q.Set("scope", Scope)
	q.Set("access_type", "offline")
	q.Set("prompt", "consent")
	q.Set("state", state)
	q.Set("code_challenge", challengeOf(verifier))
	q.Set("code_challenge_method", "S256")

	return authURL + "?" + q.Encode(), nil
}

// tokenResponse is what the token endpoint answers with.
type tokenResponse struct {
	AccessToken  string `json:"access_token"`
	RefreshToken string `json:"refresh_token"`
	ExpiresIn    int64  `json:"expires_in"`
	Scope        string `json:"scope"`
	TokenType    string `json:"token_type"`
	Error        string `json:"error"`
}

// Exchange trades the authorisation code the browser came back with for a
// credential holding the refresh token. connection names the stored
// provider connection the credential belongs to, and verifier is the one
// AuthURL derived its challenge from.
//
// It refuses a grant that lacks the calendar scope, because Google lets
// the user untick one on the consent screen, and a grant that came back
// without a refresh token, because it would die within the hour.
func (c *Connector) Exchange(ctx context.Context, connection, code, verifier string) (Credential, error) {
	if !c.oauth.configured() || c.oauth.RedirectURL == "" {
		return Credential{}, ErrNotConfigured
	}
	if code == "" {
		return Credential{}, fmt.Errorf("google code exchange needs a code: %w", ErrAuthentication)
	}

	if verifier == "" {
		return Credential{}, fmt.Errorf("google code exchange needs a code verifier: %w", ErrNotConfigured)
	}

	form := url.Values{}
	form.Set("client_id", c.oauth.ClientID)
	form.Set("client_secret", c.oauth.ClientSecret)
	form.Set("redirect_uri", c.oauth.RedirectURL)
	form.Set("grant_type", "authorization_code")
	form.Set("code", code)
	form.Set("code_verifier", verifier)

	tok, err := c.tokenRequest(ctx, form)
	if err != nil {
		return Credential{}, err
	}
	if !hasScope(tok.Scope, Scope) {
		return Credential{}, ErrScopeNotGranted
	}
	if tok.RefreshToken == "" {
		return Credential{}, ErrNoRefreshToken
	}

	cred, err := NewCredential(connection, tok.RefreshToken)
	if err != nil {
		return Credential{}, err
	}
	// The access token that came with the code serves the first request
	// without another round trip.
	c.store(cred, tok)

	return cred, nil
}

// Revoke ends the grant at Google, so the refresh token and every access
// token made from it stop working. A token Google already does not know
// counts as revoked, so repeating the call is safe.
func (c *Connector) Revoke(ctx context.Context, cred provider.Credential) error {
	gc, err := asCredential(cred)
	if err != nil {
		return err
	}

	form := url.Values{}
	form.Set("token", gc.refreshToken)

	status, body, err := c.post(ctx, revokeURL, form)
	if err != nil {
		return err
	}
	c.forget(gc)

	switch {
	case status == http.StatusOK:
		return nil
	case status == http.StatusBadRequest && oauthErrorCode(body) == "invalid_token":
		return nil
	default:
		return fmt.Errorf("google revoke answered %d: %w", status, ErrServer)
	}
}

// accessTokenFor returns a bearer token for the credential, refreshing it
// when the cached one is missing or about to expire.
func (c *Connector) accessTokenFor(ctx context.Context, gc Credential) (string, error) {
	key := tokenKey{connection: gc.connection, refresh: gc.refreshToken}

	c.mu.Lock()
	cached, ok := c.tokens[key]
	c.mu.Unlock()
	if ok && c.now().Add(tokenMargin).Before(cached.expires) {
		return cached.value, nil
	}

	if !c.oauth.configured() {
		return "", ErrNotConfigured
	}

	form := url.Values{}
	form.Set("client_id", c.oauth.ClientID)
	form.Set("client_secret", c.oauth.ClientSecret)
	form.Set("grant_type", "refresh_token")
	form.Set("refresh_token", gc.refreshToken)

	tok, err := c.tokenRequest(ctx, form)
	if err != nil {
		return "", err
	}

	return c.store(gc, tok), nil
}

// store caches the access token of one response and returns its value.
func (c *Connector) store(gc Credential, tok tokenResponse) string {
	lifetime := time.Duration(tok.ExpiresIn) * time.Second

	c.mu.Lock()
	defer c.mu.Unlock()

	c.tokens[tokenKey{connection: gc.connection, refresh: gc.refreshToken}] = accessToken{
		value:   tok.AccessToken,
		expires: c.now().Add(lifetime),
	}

	return tok.AccessToken
}

// forget drops the cached access token of one credential, which is what a
// 401 and a revocation both call for.
func (c *Connector) forget(gc Credential) {
	c.mu.Lock()
	defer c.mu.Unlock()

	delete(c.tokens, tokenKey{connection: gc.connection, refresh: gc.refreshToken})
}

// tokenRequest posts to the token endpoint and reads the answer.
//
// invalid_grant is the one answer that means the user's grant is over: the
// refresh token was revoked, expired or replaced. It maps to
// ErrAuthentication. invalid_client and unauthorized_client mean the
// application's own client is wrong, which no reconnection fixes.
func (c *Connector) tokenRequest(ctx context.Context, form url.Values) (tokenResponse, error) {
	status, body, err := c.post(ctx, tokenURL, form)
	if err != nil {
		return tokenResponse{}, err
	}

	var tok tokenResponse
	if err := json.Unmarshal(body, &tok); err != nil && status == http.StatusOK {
		return tokenResponse{}, fmt.Errorf("decode google token response: %w", ErrServer)
	}

	switch {
	case status == http.StatusOK && tok.AccessToken != "":
		return tok, nil
	case status == http.StatusOK:
		return tokenResponse{}, fmt.Errorf("google token response carries no access token: %w", ErrServer)
	}

	switch tok.Error {
	case "invalid_grant":
		return tokenResponse{}, ErrAuthentication
	case "invalid_client", "unauthorized_client":
		return tokenResponse{}, ErrOAuthClient
	default:
		return tokenResponse{}, fmt.Errorf("google token endpoint answered %d %q: %w", status, tok.Error, ErrServer)
	}
}

// post sends a form to one of the two OAuth endpoints and returns the
// status and the bounded body.
func (c *Connector) post(ctx context.Context, endpoint string, form url.Values) (int, []byte, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, strings.NewReader(form.Encode()))
	if err != nil {
		return 0, nil, fmt.Errorf("build google oauth request: %w", err)
	}
	req.Header.Set("Content-Type", contentForm)
	req.Header.Set("Accept", contentJSON)

	res, err := c.client.Do(req)
	if err != nil {
		// The error names the endpoint, never the form, so no secret is in it.
		return 0, nil, fmt.Errorf("google oauth request: %w", err)
	}
	// A failure to close a body that was read tells the caller nothing it can act on.
	defer func() { _ = res.Body.Close() }()

	body, err := io.ReadAll(io.LimitReader(res.Body, maxResponseBytes))
	if err != nil {
		return 0, nil, fmt.Errorf("read google oauth response: %w", err)
	}

	return res.StatusCode, body, nil
}

// oauthErrorCode reads the error code off an OAuth error body.
func oauthErrorCode(body []byte) string {
	var e struct {
		Error string `json:"error"`
	}
	if json.Unmarshal(body, &e) != nil {
		return ""
	}

	return e.Error
}

// hasScope reports whether a space separated scope list holds want.
func hasScope(list, want string) bool {
	for _, s := range strings.Fields(list) {
		if s == want {
			return true
		}
	}

	return false
}

// asCredential checks that cred is a Google credential and returns it.
func asCredential(cred provider.Credential) (Credential, error) {
	if err := provider.CheckCredential(ID, cred); err != nil {
		return Credential{}, err
	}
	gc, ok := cred.(Credential)
	if !ok {
		return Credential{}, fmt.Errorf("google connector got credential type %T: %w", cred, provider.ErrCredentialMismatch)
	}
	if gc.refreshToken == "" {
		return Credential{}, fmt.Errorf("google credential carries no refresh token: %w", provider.ErrCredentialMissing)
	}

	return gc, nil
}
