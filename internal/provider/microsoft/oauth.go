// Copyright 2026 Simon Ostendorf
// SPDX-License-Identifier: Elastic-2.0

package microsoft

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
	"regexp"
	"strings"
	"time"

	"github.com/ostendorf-cloud/calbridge/internal/provider"
)

// defaultTenant is the authority used when the config names none. It
// admits work and school accounts and no personal ones.
const defaultTenant = "organizations"

// tenantPattern is what a tenant segment may be: one of the well known
// names, a tenant id or a verified domain. The segment goes into a URL
// path, so nothing else is let through.
var tenantPattern = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9.-]*$`)

// OAuthConfig is the application's own OAuth client, the one registered in
// the Entra app registration. It is configuration, not a user credential.
//
// String, GoString and LogValue leave the client secret out, so the value
// is safe in a log line and in a failed test's output.
type OAuthConfig struct {
	ClientID     string
	ClientSecret string
	// RedirectURL is the address the browser comes back to with the
	// authorisation code. It must match one registered for the app.
	RedirectURL string
	// Tenant is the authority: a tenant id, a verified domain, or one of
	// organizations, common and consumers. It is organizations when empty.
	Tenant string
}

// String renders the config without its secret.
func (o OAuthConfig) String() string {
	return fmt.Sprintf("microsoft oauth client %s", o.ClientID)
}

// GoString renders the config without its secret for the %#v verb.
func (o OAuthConfig) GoString() string { return o.String() }

// LogValue renders the config for log/slog, without its secret.
func (o OAuthConfig) LogValue() slog.Value {
	return slog.GroupValue(slog.String("client_id", o.ClientID))
}

// tenant returns the authority segment, defaulted.
func (o OAuthConfig) tenant() string {
	if o.Tenant == "" {
		return defaultTenant
	}

	return o.Tenant
}

func (o OAuthConfig) configured() bool {
	return o.ClientID != "" && o.ClientSecret != "" && tenantPattern.MatchString(o.tenant())
}

func (o OAuthConfig) authorizeURL() string {
	return authorityBase + "/" + o.tenant() + "/oauth2/v2.0/authorize"
}

func (o OAuthConfig) tokenURL() string {
	return authorityBase + "/" + o.tenant() + "/oauth2/v2.0/token"
}

// accessToken is one short lived bearer token, the moment it stops being
// worth sending, and the refresh tokens of the grant it came from.
//
// The cache holds one entry per connection. The entry answers only a
// credential whose refresh token it knows: refresh, the newest the platform
// issued, and held, the one the caller's credential carried when it was
// last refreshed. A connection that was connected again therefore never
// gets the access token of the grant it replaced, and a caller that has not
// yet loaded the rotated credential still reads the cached token. Older
// refresh tokens of the same grant are dropped at each rotation.
type accessToken struct {
	value   string
	expires time.Time
	refresh string
	held    string
}

// String renders the entry without its tokens.
func (a accessToken) String() string { return "microsoft access token" }

// GoString renders the entry without its tokens for the %#v verb.
func (a accessToken) GoString() string { return a.String() }

// knows reports whether the entry belongs to the grant a credential's
// refresh token came from.
func (a accessToken) knows(refreshToken string) bool {
	return refreshToken == a.refresh || refreshToken == a.held
}

// tokenMargin is how long before its expiry an access token is replaced,
// so a request never leaves with one that dies in flight.
const tokenMargin = time.Minute

// verifierBytes is the entropy of a PKCE code verifier. 32 bytes encode to
// 43 characters, the shortest verifier RFC 7636 allows.
const verifierBytes = 32

// NewVerifier returns a random PKCE code verifier. The caller keeps it
// beside the state value for the length of one sign-in, passes it to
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
// the browser comes back. verifier is the value NewVerifier returned. Only
// its challenge leaves the process.
func (c *Connector) AuthURL(state, verifier string) (string, error) {
	if !c.oauth.configured() || c.oauth.RedirectURL == "" {
		return "", ErrNotConfigured
	}
	if state == "" {
		return "", fmt.Errorf("microsoft consent url needs a state value: %w", ErrNotConfigured)
	}
	if verifier == "" {
		return "", fmt.Errorf("microsoft consent url needs a code verifier: %w", ErrNotConfigured)
	}

	q := url.Values{}
	q.Set("client_id", c.oauth.ClientID)
	q.Set("redirect_uri", c.oauth.RedirectURL)
	q.Set("response_type", "code")
	q.Set("response_mode", "query")
	q.Set("scope", offlineScope+" "+Scope)
	q.Set("state", state)
	q.Set("code_challenge", challengeOf(verifier))
	q.Set("code_challenge_method", "S256")

	return c.oauth.authorizeURL() + "?" + q.Encode(), nil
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

// String renders the response without its tokens.
func (t tokenResponse) String() string { return "microsoft token response" }

// GoString renders the response without its tokens for the %#v verb.
func (t tokenResponse) GoString() string { return t.String() }

// Exchange trades the authorisation code the browser came back with for a
// credential holding the refresh token. connection names the stored
// provider connection the credential belongs to, and verifier is the one
// AuthURL derived its challenge from.
//
// It refuses a grant that lacks the calendar permission, and a grant that
// came back without a refresh token, because it would die within the hour.
func (c *Connector) Exchange(ctx context.Context, connection, code, verifier string) (Credential, error) {
	if !c.oauth.configured() || c.oauth.RedirectURL == "" {
		return Credential{}, ErrNotConfigured
	}
	if code == "" {
		return Credential{}, fmt.Errorf("microsoft code exchange needs a code: %w", ErrAuthentication)
	}
	if verifier == "" {
		return Credential{}, fmt.Errorf("microsoft code exchange needs a code verifier: %w", ErrNotConfigured)
	}

	form := url.Values{}
	form.Set("client_id", c.oauth.ClientID)
	form.Set("client_secret", c.oauth.ClientSecret)
	form.Set("redirect_uri", c.oauth.RedirectURL)
	form.Set("grant_type", "authorization_code")
	form.Set("code", code)
	form.Set("code_verifier", verifier)
	form.Set("scope", offlineScope+" "+Scope)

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

// Revoke drops every token this connector holds for the credential, and
// then reports ErrGrantRemains.
//
// The identity platform has no endpoint that revokes one refresh token.
// The only call that ends sessions, revokeSignInSessions, signs the user
// out of every application and needs a permission this connector does not
// ask for. The grant ends when the user removes the application's access
// in their account, or an administrator withdraws the consent. A caller
// that disconnects an account treats ErrGrantRemains as done and tells the
// user where to finish.
func (c *Connector) Revoke(_ context.Context, cred provider.Credential) error {
	mc, err := asCredential(cred)
	if err != nil {
		return err
	}
	c.forget(mc)

	return ErrGrantRemains
}

// accessTokenFor returns a bearer token for the credential, refreshing it
// when the cached one is missing or about to expire.
//
// The refresh sends the newest refresh token this process knows for the
// grant. When the platform answers with a new one, the rotation hook gets
// it before anything is cached, so a failing hook leaves the cache as it
// was and the next call tries again.
func (c *Connector) accessTokenFor(ctx context.Context, mc Credential) (string, error) {
	c.mu.Lock()
	cached, ok := c.tokens[mc.connection]
	generation := c.generations[mc.connection]
	c.mu.Unlock()
	// An entry of another grant of the same connection is no hit.
	ok = ok && cached.knows(mc.refreshToken)
	if ok && c.now().Add(tokenMargin).Before(cached.expires) {
		return cached.value, nil
	}

	if !c.oauth.configured() {
		return "", ErrNotConfigured
	}

	used := mc.refreshToken
	if ok && cached.refresh != "" {
		used = cached.refresh
	}

	form := url.Values{}
	form.Set("client_id", c.oauth.ClientID)
	form.Set("client_secret", c.oauth.ClientSecret)
	form.Set("grant_type", "refresh_token")
	form.Set("refresh_token", used)
	form.Set("scope", offlineScope+" "+Scope)

	tok, err := c.tokenRequest(ctx, form)
	if err != nil {
		return "", err
	}

	if tok.RefreshToken != "" && tok.RefreshToken != used && c.rotation != nil {
		rotated, err := NewCredential(mc.connection, tok.RefreshToken)
		if err != nil {
			return "", err
		}
		if err := c.rotation(ctx, rotated); err != nil {
			return "", fmt.Errorf("hand over the rotated microsoft credential: %w", err)
		}
	}

	return c.storeFor(mc, used, generation, tok), nil
}

// store caches the access token of one response for a credential and
// returns its value.
func (c *Connector) store(mc Credential, tok tokenResponse) string {
	c.mu.Lock()
	generation := c.generations[mc.connection]
	c.mu.Unlock()

	return c.storeFor(mc, mc.refreshToken, generation, tok)
}

// storeFor caches the access token of one response as the connection's one
// entry, and remembers the newest refresh token for the next refresh. A
// response with no refresh token keeps the one that was used. The entry it
// replaces goes, so a rotation never leaves the replaced refresh token
// behind. The credential the caller holds stays known, so a caller that has
// not loaded the rotated credential finds the entry instead of refreshing a
// second time.
//
// generation is the connection's revocation count from before the request
// that produced tok started. When a revocation has bumped it since, the
// response belongs to a grant the caller dropped, so it is returned for the
// call in flight and never cached.
func (c *Connector) storeFor(mc Credential, used string, generation uint64, tok tokenResponse) string {
	refresh := used
	if tok.RefreshToken != "" {
		refresh = tok.RefreshToken
	}
	entry := accessToken{
		value:   tok.AccessToken,
		expires: c.now().Add(time.Duration(tok.ExpiresIn) * time.Second),
		refresh: refresh,
	}
	if mc.refreshToken != refresh {
		entry.held = mc.refreshToken
	}

	c.mu.Lock()
	defer c.mu.Unlock()

	if c.generations[mc.connection] != generation {
		return tok.AccessToken
	}
	c.tokens[mc.connection] = entry

	return tok.AccessToken
}

// invalidate marks the cached access token of one credential as spent,
// which is what a 401 calls for. The newest refresh token stays, so the
// next refresh does not fall back to one the platform already replaced.
func (c *Connector) invalidate(mc Credential) {
	c.mu.Lock()
	defer c.mu.Unlock()

	entry, ok := c.tokens[mc.connection]
	if !ok || !entry.knows(mc.refreshToken) {
		return
	}
	entry.expires = time.Time{}
	c.tokens[mc.connection] = entry
}

// forget drops the cached access token of a credential's connection, which
// is what a revocation calls for. It does not matter which credential of the
// connection the caller holds, the old one or the rotated one: the access
// token is the connection's and is gone either way.
//
// It also bumps the connection's generation, so a refresh that started before
// the revocation does not cache its answer when it returns.
func (c *Connector) forget(mc Credential) {
	c.mu.Lock()
	defer c.mu.Unlock()

	c.generations[mc.connection]++
	delete(c.tokens, mc.connection)
}

// tokenRequest posts to the token endpoint and reads the answer.
//
// invalid_grant, interaction_required and consent_required mean the user's
// grant is over or needs the user: the refresh token was revoked, expired
// or replaced, a policy asks for a new sign in, or consent was withdrawn.
// They map to ErrAuthentication. invalid_client and unauthorized_client
// mean the application's own client is wrong, which no reconnection fixes.
func (c *Connector) tokenRequest(ctx context.Context, form url.Values) (tokenResponse, error) {
	res, err := c.post(ctx, c.oauth.tokenURL(), form)
	if err != nil {
		return tokenResponse{}, err
	}

	if limited := c.throttled(res); limited != nil {
		return tokenResponse{}, limited
	}

	var tok tokenResponse
	if err := json.Unmarshal(res.body, &tok); err != nil && res.status == http.StatusOK {
		return tokenResponse{}, fmt.Errorf("decode microsoft token response: %w", ErrServer)
	}

	switch {
	case res.status == http.StatusOK && tok.AccessToken != "":
		return tok, nil
	case res.status == http.StatusOK:
		return tokenResponse{}, fmt.Errorf("microsoft token response carries no access token: %w", ErrServer)
	}

	switch tok.Error {
	case "invalid_grant", "interaction_required", "consent_required":
		return tokenResponse{}, ErrAuthentication
	case "invalid_client", "unauthorized_client":
		return tokenResponse{}, ErrOAuthClient
	case "invalid_scope":
		return tokenResponse{}, ErrScopeNotGranted
	default:
		return tokenResponse{}, fmt.Errorf("microsoft token endpoint answered %d %q: %w", res.status, tok.Error, ErrServer)
	}
}

// post sends a form to the token endpoint and returns the answer with its
// bounded body.
func (c *Connector) post(ctx context.Context, endpoint string, form url.Values) (response, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, strings.NewReader(form.Encode()))
	if err != nil {
		return response{}, fmt.Errorf("build microsoft oauth request: %w", err)
	}
	req.Header.Set("Content-Type", contentForm)
	req.Header.Set("Accept", contentJSON)

	res, err := c.client.Do(req)
	if err != nil {
		// The error names neither the endpoint nor the form, so no secret is in it.
		return response{}, fmt.Errorf("microsoft oauth request: %w", withoutURL(err))
	}
	// A failure to close a body that was read tells the caller nothing it can act on.
	defer func() { _ = res.Body.Close() }()

	body, err := io.ReadAll(io.LimitReader(res.Body, maxResponseBytes))
	if err != nil {
		return response{}, fmt.Errorf("read microsoft oauth response: %w", err)
	}

	return response{status: res.StatusCode, header: res.Header, body: body}, nil
}

// hasScope reports whether a space separated scope list holds want. The
// platform may return a permission bare or under its resource, and
// compares permission names without regard to case.
func hasScope(list, want string) bool {
	for _, s := range strings.Fields(list) {
		s = strings.TrimPrefix(s, "https://graph.microsoft.com/")
		if strings.EqualFold(s, want) {
			return true
		}
	}

	return false
}

// asCredential checks that cred is a Microsoft credential and returns it.
func asCredential(cred provider.Credential) (Credential, error) {
	if err := provider.CheckCredential(ID, cred); err != nil {
		return Credential{}, err
	}
	mc, ok := cred.(Credential)
	if !ok {
		return Credential{}, fmt.Errorf("microsoft connector got credential type %T: %w", cred, provider.ErrCredentialMismatch)
	}
	if mc.refreshToken == "" {
		return Credential{}, fmt.Errorf("microsoft credential carries no refresh token: %w", provider.ErrCredentialMissing)
	}

	return mc, nil
}
