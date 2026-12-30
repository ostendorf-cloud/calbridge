// SPDX-License-Identifier: Elastic-2.0

package signin

import (
	"context"
	"fmt"
	"time"

	"github.com/go-jose/go-jose/v4"
	"github.com/go-jose/go-jose/v4/jwt"
	accounts "github.com/ostendorf-cloud/accounts-go"

	"github.com/ostendorf-cloud/calbridge/internal/config"
)

// Providers discovers the sign-in clients independently of calendar access.
func (s *Service) Providers(ctx context.Context, c config.Config) error {
	var providers []accounts.OIDCProvider
	add := func(id, name, issuer, client, secret, method string) {
		providers = append(providers, accounts.OIDCProvider{ID: id, DisplayName: name, Issuer: issuer, ClientID: client, ClientSecret: secret, AuthMethod: method, RedirectURI: c.AppURL + "/auth/v1/oidc/" + id + "/callback"})
	}
	if g := c.Google; g.Enabled() {
		add("google", "Google", "https://accounts.google.com", g.ClientID, g.ClientSecret.Reveal(), "client_secret_post")
	}
	if m := c.SigninMicrosoft; m.Enabled() {
		add("microsoft", "Microsoft", "https://login.microsoftonline.com/common/v2.0", m.ClientID, m.ClientSecret.Reveal(), "client_secret_post")
	}
	if o := c.SigninOIDC; o.Enabled() {
		if o.ButtonName == "" {
			o.ButtonName = "OpenID Connect"
		}
		add("oidc", o.ButtonName, o.Issuer, o.ClientID, o.ClientSecret.Reveal(), "client_secret_basic")
	}
	if a := c.Apple; a.Enabled() {
		const issuer = "https://appleid.apple.com"
		key := a.PrivateKey.Key()
		signer, err := jose.NewSigner(jose.SigningKey{Algorithm: jose.ES256, Key: key}, (&jose.SignerOptions{}).WithType("JWT").WithHeader("kid", a.KeyID))
		if err != nil {
			return fmt.Errorf("prepare Apple signer: %w", err)
		}
		now := s.now()
		secret, err := jwt.Signed(signer).Claims(jwt.Claims{Issuer: a.TeamID, Subject: a.ServiceID, Audience: jwt.Audience{issuer}, IssuedAt: jwt.NewNumericDate(now), Expiry: jwt.NewNumericDate(now.Add(179 * 24 * time.Hour))}).Serialize()
		if err != nil {
			return fmt.Errorf("prepare Apple client: %w", err)
		}
		add("apple", "Apple", issuer, a.ServiceID, secret, "client_secret_post")
		providers[len(providers)-1].AppleKey = &key.PublicKey
	}
	if len(providers) == 0 {
		return nil
	}
	svc, err := s.Shared.WithOIDC(ctx, "__Host-calbridge_provider", providers...)
	if err != nil {
		return fmt.Errorf("discover sign-in providers (clients must use RS256): %w", err)
	}
	svc, err = svc.WithOIDCReturn("/account/return")
	if err != nil {
		return fmt.Errorf("configure provider return: %w", err)
	}
	s.Shared = svc
	return nil
}
