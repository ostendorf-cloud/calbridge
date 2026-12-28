// SPDX-License-Identifier: Elastic-2.0

// Package oidc signs people in at the operator's OpenID Connect issuer.
package oidc

import (
	"context"
	"errors"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/coreos/go-oidc/v3/oidc"
	"golang.org/x/oauth2"

	"github.com/ostendorf-cloud/calbridge/internal/config"
	"github.com/ostendorf-cloud/calbridge/internal/invitation"
	"github.com/ostendorf-cloud/calbridge/internal/signin"
)

// Match the clock skew go-oidc permits for the not-before claim.
const clockSkew = 5 * time.Minute

// Client uses the endpoints discovered at startup.
type Client struct {
	issuer   string
	oauth    oauth2.Config
	http     *http.Client
	verifier *oidc.IDTokenVerifier
}

var (
	errDiscovery = errors.New("invalid or unavailable OpenID Connect discovery")
	errToken     = errors.New("OpenID Connect sign-in failed")
)

func secure(raw string) bool {
	u, err := url.Parse(raw)
	return err == nil && u.Scheme == "https" && u.Hostname() != "" && u.User == nil && !strings.Contains(raw, "#")
}

// New discovers the issuer. The transport is optional and lets tests trust a local CA.
func New(cfg config.SigninOIDC, callback string, transport http.RoundTripper) (*Client, error) {
	if !secure(cfg.Issuer) || strings.Contains(cfg.Issuer, "?") {
		return nil, errDiscovery
	}
	h := &http.Client{Transport: transport, Timeout: 10 * time.Second, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	p, err := oidc.NewProvider(oidc.ClientContext(context.Background(), h), cfg.Issuer)
	if err != nil {
		return nil, errDiscovery
	}
	var metadata struct {
		Issuer string `json:"issuer"`
		Keys   string `json:"jwks_uri"`
	}
	ep := p.Endpoint()
	if p.Claims(&metadata) != nil || metadata.Issuer != cfg.Issuer || !secure(ep.AuthURL) || !secure(ep.TokenURL) || !secure(metadata.Keys) {
		return nil, errDiscovery
	}
	return &Client{
		issuer: cfg.Issuer, http: h,
		oauth: oauth2.Config{
			Endpoint: ep, ClientID: cfg.ClientID, ClientSecret: cfg.ClientSecret.Reveal(),
			RedirectURL: callback, Scopes: []string{oidc.ScopeOpenID, "email"},
		},
		verifier: p.Verifier(&oidc.Config{ClientID: cfg.ClientID}),
	}, nil
}

// AuthCodeURL binds the authorization to this browser attempt.
func (c *Client) AuthCodeURL(state, nonce, verifier string) string {
	return c.oauth.AuthCodeURL(state, oidc.Nonce(nonce), oauth2.S256ChallengeOption(verifier))
}

// Exchange returns only verified identity data. Provider errors can contain credentials.
func (c *Client) Exchange(ctx context.Context, code, verifier, nonce string) (signin.Claims, error) {
	ctx, cancel := context.WithTimeout(oidc.ClientContext(ctx, c.http), 15*time.Second)
	defer cancel()
	tok, err := c.oauth.Exchange(ctx, code, oauth2.VerifierOption(verifier))
	if err != nil {
		return signin.Claims{}, errToken
	}
	raw, _ := tok.Extra("id_token").(string)
	id, err := c.verifier.Verify(ctx, raw)
	if err != nil || id.Issuer != c.issuer || id.Subject == "" || nonce == "" || id.Nonce != nonce ||
		id.IssuedAt.IsZero() || id.IssuedAt.After(time.Now().Add(clockSkew)) {
		return signin.Claims{}, errToken
	}
	var claims struct {
		Email    string  `json:"email"`
		Verified bool    `json:"email_verified"`
		Party    *string `json:"azp"`
	}
	if id.Claims(&claims) != nil || !claims.Verified ||
		(claims.Party != nil && *claims.Party != c.oauth.ClientID) || (len(id.Audience) > 1 && claims.Party == nil) {
		return signin.Claims{}, errToken
	}
	email, err := invitation.NormalizeEmail(claims.Email)
	if err != nil {
		return signin.Claims{}, errToken
	}
	return signin.Claims{Issuer: id.Issuer, Subject: id.Subject, Email: email}, nil
}
