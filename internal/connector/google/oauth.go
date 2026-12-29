// SPDX-License-Identifier: Elastic-2.0

package google

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"time"

	"github.com/ostendorf-cloud/calbridge/internal/config"
	"github.com/ostendorf-cloud/calbridge/internal/connector"
)

// AuthCodeURL returns the address that starts the sign-in with PKCE. offline access and the
// consent screen make Google return a refresh token every time.
func (p *Provider) AuthCodeURL(state, verifier string) string {
	q := url.Values{
		"client_id":              {p.ClientID},
		"response_type":          {"code"},
		"redirect_uri":           {p.RedirectURL},
		"scope":                  {Scopes},
		"state":                  {state},
		"code_challenge":         {connector.Challenge(verifier)},
		"code_challenge_method":  {"S256"},
		"access_type":            {"offline"},
		"prompt":                 {"consent"},
		"include_granted_scopes": {"true"},
	}
	return p.AuthURL + "?" + q.Encode()
}

// tokenAnswer is the answer of the token endpoint.
type tokenAnswer struct {
	AccessToken  string `json:"access_token"`
	RefreshToken string `json:"refresh_token"`
	ExpiresIn    int64  `json:"expires_in"`
	Scope        string `json:"scope"`
}

// Exchange trades the code of the redirect for tokens and reads the account. It needs a
// refresh token and the read scope: without them the grant would die in an hour or could not
// read. An answer that lists scopes without CalendarScope is CodeCalendarReadRequired, also when
// it holds WriteScope, which cannot list calendars. An answer without WriteScope succeeds: the
// grant is a reader, see CanWrite.
func (p *Provider) Exchange(ctx context.Context, code, verifier string) (connector.Credential, connector.Account, error) {
	cred, err := p.token(ctx, url.Values{
		"grant_type":    {"authorization_code"},
		"code":          {code},
		"redirect_uri":  {p.RedirectURL},
		"code_verifier": {verifier},
	}, connector.Credential{})
	if err != nil {
		return connector.Credential{}, connector.Account{}, err
	}
	if cred.RefreshToken == "" || len(cred.Scopes) == 0 {
		return connector.Credential{}, connector.Account{}, &connector.Error{Code: connector.CodeInvalidResponse}
	}
	if !slices.Contains(cred.Scopes, CalendarScope) {
		return connector.Credential{}, connector.Account{}, &connector.Error{Code: connector.CodeCalendarReadRequired}
	}
	account, err := p.account(ctx, cred)
	if err != nil {
		return connector.Credential{}, connector.Account{}, err
	}
	return cred, account, nil
}

// Refresh renews the access token. It keeps the old refresh token when the answer has none,
// which is what Google does. An expired or revoked refresh token is CodeReauthorize.
func (p *Provider) Refresh(ctx context.Context, cred connector.Credential) (connector.Credential, error) {
	return p.token(ctx, url.Values{
		"grant_type":    {"refresh_token"},
		"refresh_token": {cred.RefreshToken.Reveal()},
	}, cred)
}

func (p *Provider) token(ctx context.Context, form url.Values, old connector.Credential) (connector.Credential, error) {
	form.Set("client_id", p.ClientID)
	form.Set("client_secret", p.ClientSecret.Reveal())
	body, err := p.do(ctx, request{
		method: http.MethodPost,
		url:    p.TokenURL,
		header: http.Header{"Content-Type": {"application/x-www-form-urlencoded"}},
		body:   []byte(form.Encode()),
	})
	if err != nil {
		return connector.Credential{}, toError(err)
	}
	var a tokenAnswer
	if json.Unmarshal(body, &a) != nil || a.AccessToken == "" || a.ExpiresIn <= 0 {
		return connector.Credential{}, &connector.Error{Code: connector.CodeInvalidResponse}
	}
	cred := connector.Credential{
		AccessToken:  config.Secret(a.AccessToken),
		RefreshToken: config.Secret(a.RefreshToken),
		Expiry:       p.Now().Add(time.Duration(a.ExpiresIn) * time.Second).UTC(),
		Scopes:       strings.Fields(a.Scope),
	}
	if cred.RefreshToken == "" {
		cred.RefreshToken = old.RefreshToken
	}
	if len(cred.Scopes) == 0 {
		cred.Scopes = old.Scopes
	}
	return cred, nil
}

type userinfo struct {
	Sub   string `json:"sub"`
	Email string `json:"email"`
}

func (p *Provider) account(ctx context.Context, cred connector.Credential) (connector.Account, error) {
	var u userinfo
	if err := p.getJSON(ctx, cred.AccessToken.Reveal(), p.UserinfoURL, &u); err != nil {
		return connector.Account{}, toError(err)
	}
	if u.Sub == "" {
		return connector.Account{}, &connector.Error{Code: connector.CodeInvalidResponse}
	}
	return connector.Account{ID: u.Sub, Email: u.Email}, nil
}

// Revoke ends the access of the credential at Google: it sends the refresh token, or the access
// token when there is none. Google revokes both tokens of the grant. A token that is already
// revoked or expired (invalid_token) counts as revoked, so the call is safe to repeat.
func (p *Provider) Revoke(ctx context.Context, cred connector.Credential) error {
	token := cred.RefreshToken.Reveal()
	if token == "" {
		token = cred.AccessToken.Reveal()
	}
	if token == "" {
		return nil
	}
	_, err := p.do(ctx, request{
		method: http.MethodPost,
		url:    p.RevokeURL,
		header: http.Header{"Content-Type": {"application/x-www-form-urlencoded"}},
		body:   []byte(url.Values{"token": {token}}.Encode()),
	})
	var ae *apiError
	if errors.As(err, &ae) && ae.status == http.StatusBadRequest && ae.code == "invalid_token" {
		return nil
	}
	return toError(err)
}
