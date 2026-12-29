// SPDX-License-Identifier: Elastic-2.0

package microsoft

import (
	"context"
	"encoding/json"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/ostendorf-cloud/calbridge/internal/config"
	"github.com/ostendorf-cloud/calbridge/internal/connector"
)

// AuthCodeURL returns the address that starts the sign-in with PKCE.
func (p *Provider) AuthCodeURL(state, verifier string) string {
	q := url.Values{
		"client_id":             {p.ClientID},
		"response_type":         {"code"},
		"redirect_uri":          {p.RedirectURL},
		"response_mode":         {"query"},
		"scope":                 {Scopes},
		"state":                 {state},
		"code_challenge":        {connector.Challenge(verifier)},
		"code_challenge_method": {"S256"},
		"prompt":                {"select_account"},
	}
	authorize := p.AuthURL
	if authorize == "" {
		authorize = p.login("authorize")
	}
	return authorize + "?" + q.Encode()
}

// tokenAnswer is the answer of the token endpoint.
type tokenAnswer struct {
	AccessToken  string `json:"access_token"`
	RefreshToken string `json:"refresh_token"`
	ExpiresIn    int64  `json:"expires_in"`
	Scope        string `json:"scope"`
}

// Exchange trades the code of the redirect for tokens and reads the account. An answer without
// WriteScope succeeds: the grant is a reader, see CanWrite. An answer that lists scopes without any
// that reads calendars is CodeCalendarReadRequired. Without a list, Graph decides at the first read.
func (p *Provider) Exchange(ctx context.Context, code, verifier string) (connector.Credential, connector.Account, error) {
	cred, err := p.token(ctx, url.Values{
		"grant_type":    {"authorization_code"},
		"code":          {code},
		"redirect_uri":  {p.RedirectURL},
		"code_verifier": {verifier},
		"scope":         {Scopes},
	}, connector.Credential{})
	if err != nil {
		return connector.Credential{}, connector.Account{}, err
	}
	if len(cred.Scopes) > 0 && !canRead(cred.Scopes) {
		return connector.Credential{}, connector.Account{}, &connector.Error{Code: connector.CodeCalendarReadRequired}
	}
	account, err := p.account(ctx, cred)
	if err != nil {
		return connector.Credential{}, connector.Account{}, err
	}
	return cred, account, nil
}

// refreshScopes is the scope of a renewal. A grant that consented only to reading asks for
// ReadScopes, because Microsoft refuses a scope the person did not consent to.
func refreshScopes(cred connector.Credential) string {
	if CanWrite(cred.Scopes) {
		return Scopes
	}
	return ReadScopes
}

// Refresh renews the access token. It keeps the old refresh token when the answer has none.
func (p *Provider) Refresh(ctx context.Context, cred connector.Credential) (connector.Credential, error) {
	return p.token(ctx, url.Values{
		"grant_type":    {"refresh_token"},
		"refresh_token": {cred.RefreshToken.Reveal()},
		"scope":         {refreshScopes(cred)},
	}, cred)
}

func (p *Provider) token(ctx context.Context, form url.Values, old connector.Credential) (connector.Credential, error) {
	form.Set("client_id", p.ClientID)
	form.Set("client_secret", p.ClientSecret.Reveal())
	body, err := p.do(ctx, request{
		method: http.MethodPost,
		url:    p.login("token"),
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
	if cred.RefreshToken == "" {
		// Without offline_access the grant cannot be renewed.
		return connector.Credential{}, &connector.Error{Code: connector.CodeForbidden}
	}
	return cred, nil
}

type me struct {
	ID                string `json:"id"`
	Mail              string `json:"mail"`
	UserPrincipalName string `json:"userPrincipalName"`
}

func (m me) address() string {
	if m.Mail != "" {
		return m.Mail
	}
	return m.UserPrincipalName
}

func (p *Provider) readMe(ctx context.Context, cred connector.Credential) (me, error) {
	var m me
	err := p.getJSON(ctx, cred.AccessToken.Reveal(), p.graph("/me?$select=id,mail,userPrincipalName"), nil, &m)
	if err != nil {
		return me{}, toError(err)
	}
	if m.ID == "" {
		return me{}, &connector.Error{Code: connector.CodeInvalidResponse}
	}
	return m, nil
}

func (p *Provider) account(ctx context.Context, cred connector.Credential) (connector.Account, error) {
	m, err := p.readMe(ctx, cred)
	if err != nil {
		return connector.Account{}, err
	}
	return connector.Account{ID: m.ID, Email: m.address()}, nil
}
