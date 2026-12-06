// Copyright 2026 Simon Ostendorf
// SPDX-License-Identifier: Elastic-2.0

package auth

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"net/http"
	"slices"
	"strings"

	"github.com/google/uuid"

	"github.com/ostendorf-cloud/govue/account"
	"github.com/ostendorf-cloud/govue/account/page"
	"github.com/ostendorf-cloud/govue/oidc"
	"github.com/ostendorf-cloud/govue/session"

	"github.com/ostendorf-cloud/calbridge/internal/storage"
)

// ProviderDisplayName is what a sign-in button says for a well known
// provider whose configuration names no label of its own. Any other
// provider without a label shows its name.
var ProviderDisplayName = map[storage.IdentityProvider]string{
	storage.IdentityProviderGoogle:    "Google",
	storage.IdentityProviderMicrosoft: "Microsoft",
	storage.IdentityProviderApple:     "Apple",
}

// identityScopeSet is every scope a sign-in may ask for: OpenID Connect's
// three standard identity scopes. None of them grants access to anything
// but the account's own profile, and in particular no provider's calendar
// scope is among them.
var identityScopeSet = []string{"openid", "profile", "email"}

// ErrUnknownProvider is returned for a provider this deployment did not
// configure, or for an identity whose issuer none of them carries.
var ErrUnknownProvider = errors.New("auth: unknown or unconfigured sign-in provider")

// ErrAccountDisabled is returned when a sign-in or a link resolves to an
// account whose status is not active. It never reaches a browser as
// itself; see NewProviderHandlers.
var ErrAccountDisabled = errors.New("auth: this account is disabled")

// ErrEmailBelongsToAnotherAccount is returned when a first-time provider
// sign-in carries an email that already has a calbridge account behind
// it. The account is not adopted: an email claim is not proof of
// ownership of a calbridge account, and taking one over on the strength
// of it is the same mistake as matching a sign-in against somebody
// else's calendar connection. A person adds a provider to the account
// they are signed in to through the link flow instead.
var ErrEmailBelongsToAnotherAccount = errors.New("auth: an account already exists for this email")

// ProviderInfo is what internal/httpapi hands the UI so it can offer the
// right buttons: it carries no secret and no URL, only what a button
// needs to say.
type ProviderInfo struct {
	ID   storage.IdentityProvider
	Name string
	// IdentityOnly marks a provider that grants identity and nothing
	// else, so the UI can say so where the person decides. Apple is the
	// one: an iCloud calendar is connected separately over CalDAV with an
	// Apple ID and an app-specific password, and signing in with Apple
	// connects nothing.
	IdentityOnly bool

	// PlaceholderEmail marks a provider that never hands over an address
	// this application will believe, so an account created through it is
	// known by a placeholder instead. The UI says so before somebody
	// picks that provider rather than after; see placeholderEmail.
	PlaceholderEmail bool
}

// neverSendsAVerifiedEmail lists the providers whose accounts always end
// up on a placeholder address. Microsoft emits no email_verified claim
// at all and Apple is never asked for the email scope; see
// placeholderEmail for both. It is a fact about each provider rather than
// about a deployment, so it is fixed here and not configurable.
var neverSendsAVerifiedEmail = map[storage.IdentityProvider]bool{
	storage.IdentityProviderMicrosoft: true,
	storage.IdentityProviderApple:     true,
}

// Providers is the configured sign-in providers: govue's oidc.Set, and the
// mapping between a provider's name, which is what an identities row
// stores, and its issuer, which is what a verified identity carries. The
// zero value and a nil *Providers offer no provider.
type Providers struct {
	set      *oidc.Set
	byIssuer map[string]storage.IdentityProvider
	issuerOf map[storage.IdentityProvider]string
	scopes   map[storage.IdentityProvider][]string
	info     []ProviderInfo
}

// NewProviders builds the sign-in providers from the configuration
// internal/config read through govue's oidc.LoadConfigs. An empty list is
// a deployment offering local accounts only and is not an error.
//
// A provider without a label gets ProviderDisplayName's when it has one.
// The scopes are checked rather than trusted: a sign-in asks for openid
// and at most the other two identity scopes, and apple for openid alone.
// Apple requires response_mode=form_post whenever the name or email scope
// is asked for, which answers the callback with a POST that govue's
// callback refuses. Two providers with the same issuer are refused too,
// since a verified identity names its provider by issuer alone.
//
// No error carries a client secret.
func NewProviders(configs []oidc.ProviderConfig) (*Providers, error) {
	providers := &Providers{
		byIssuer: make(map[string]storage.IdentityProvider, len(configs)),
		issuerOf: make(map[storage.IdentityProvider]string, len(configs)),
		scopes:   make(map[storage.IdentityProvider][]string, len(configs)),
	}

	if len(configs) == 0 {
		return providers, nil
	}

	labelled := make([]oidc.ProviderConfig, len(configs))

	var problems []error

	for i, cfg := range configs {
		name := storage.IdentityProvider(cfg.Name)

		if cfg.Label == "" {
			cfg.Label = ProviderDisplayName[name]
		}

		if err := checkSignInScopes(name, cfg.Config.Scopes); err != nil {
			problems = append(problems, err)
		}

		cfg.Config.Scopes = slices.Clone(cfg.Config.Scopes)
		labelled[i] = cfg
	}

	if err := errors.Join(problems...); err != nil {
		return nil, err
	}

	set, err := oidc.NewSet(labelled...)
	if err != nil {
		return nil, fmt.Errorf("auth: configure sign-in providers: %w", err)
	}

	providers.set = set

	for _, cfg := range labelled {
		name := storage.IdentityProvider(cfg.Name)
		provider, _ := set.Provider(cfg.Name)

		// Provider.Issuer is the canonical form, trailing slash trimmed,
		// which is exactly what oidc.Identity.Issuer carries.
		issuer := provider.Issuer()
		if first, taken := providers.byIssuer[issuer]; taken {
			return nil, fmt.Errorf("auth: sign-in providers %s and %s name the same issuer", first, name)
		}

		providers.byIssuer[issuer] = name
		providers.issuerOf[name] = issuer
		providers.scopes[name] = scopesOf(cfg.Config.Scopes)
		providers.info = append(providers.info, ProviderInfo{
			ID:               name,
			Name:             set.Label(cfg.Name),
			IdentityOnly:     name == storage.IdentityProviderApple,
			PlaceholderEmail: neverSendsAVerifiedEmail[name],
		})
	}

	return providers, nil
}

// scopesOf is what oidc.New asks for given configured: its own default
// when the list is empty.
func scopesOf(configured []string) []string {
	if len(configured) == 0 {
		return slices.Clone(oidc.DefaultScopes)
	}

	return slices.Clone(configured)
}

// checkSignInScopes refuses a scope list that asks for more than identity.
func checkSignInScopes(name storage.IdentityProvider, configured []string) error {
	scopes := scopesOf(configured)

	if name == storage.IdentityProviderApple {
		if !slices.Equal(scopes, []string{"openid"}) {
			return fmt.Errorf("auth: sign-in provider %s must ask for the openid scope alone", name)
		}

		return nil
	}

	if !slices.Contains(scopes, "openid") {
		return fmt.Errorf("auth: sign-in provider %s must ask for the openid scope", name)
	}

	for _, scope := range scopes {
		if !slices.Contains(identityScopeSet, scope) {
			return fmt.Errorf("auth: sign-in provider %s asks for a scope beyond identity", name)
		}
	}

	return nil
}

// Len is the number of configured providers.
func (p *Providers) Len() int {
	if p == nil {
		return 0
	}

	return p.set.Len()
}

// Names are the provider names in configured order.
func (p *Providers) Names() []string {
	if p == nil {
		return nil
	}

	return p.set.Names()
}

// Set is govue's provider set, for the account page's link flow. It is
// nil when no provider is configured.
func (p *Providers) Set() *oidc.Set {
	if p == nil {
		return nil
	}

	return p.set
}

// Info describes every provider for the UI, in configured order.
func (p *Providers) Info() []ProviderInfo {
	if p == nil {
		return nil
	}

	return slices.Clone(p.info)
}

// nameOf is the provider an issuer belongs to.
func (p *Providers) nameOf(issuer string) (storage.IdentityProvider, bool) {
	if p == nil {
		return "", false
	}

	name, ok := p.byIssuer[issuer]

	return name, ok
}

// issuerFor is the issuer of the provider called name, empty for a name
// this deployment no longer configures.
func (p *Providers) issuerFor(name storage.IdentityProvider) string {
	if p == nil {
		return ""
	}

	return p.issuerOf[name]
}

// SignIn resolves a verified provider identity to a calbridge account,
// creating one on first use.
//
// The lookup is on (provider, subject) and on nothing else. The provider
// is the configured one whose issuer the identity carries. The lookup
// never consults a calendar connection, and it cannot: Store exposes no
// connection repository at all, which is what makes the rule in the
// package doc structural. A provider account somebody else connected as
// a calendar is therefore invisible here, and a sign-in whose subject
// happens to name it gets its own, separate account.
//
// An identity that is linked signs in as its account, disabled accounts
// refused. For one that is not, the order is fixed: with
// WithRegistrationClosed the answer is ErrRegistrationClosed before
// anything is written. Then a provider in neverSendsAVerifiedEmail gets
// an account under a placeholder address, and every other provider goes
// through govue's page.OIDCRegistrar, which accepts a verified email
// only. Either way the account and its identity are written in one
// transaction.
func SignIn(
	r *http.Request,
	store Store,
	providers *Providers,
	verified oidc.Identity,
	opts ...Option,
) (Identity, error) {
	ctx := r.Context()
	o := newOptions(opts)

	verified.Subject = strings.TrimSpace(verified.Subject)
	if verified.Subject == "" {
		// govue verifies the ID token before this runs and an ID token
		// without a subject does not verify, so this is a guard against a
		// future caller rather than against a provider.
		return Identity{}, errors.New("auth: the verified identity carries no subject")
	}

	name, ok := providers.nameOf(verified.Issuer)
	if !ok {
		return Identity{}, ErrUnknownProvider
	}

	identity, err := store.Identities().FindByProviderSubject(ctx, name, verified.Subject)

	switch {
	case err == nil:
		return signInExisting(ctx, store, identity.UserID)
	case !errors.Is(err, storage.ErrNotFound):
		return Identity{}, fmt.Errorf("auth: resolve %s sign-in: %w", name, err)
	case o.registrationClosed:
		return Identity{}, ErrRegistrationClosed
	case neverSendsAVerifiedEmail[name]:
		return signUpWithPlaceholder(ctx, store, name, verified.Subject)
	default:
		return signUpWithVerifiedEmail(r, store, providers, name, verified)
	}
}

// signInExisting loads the account an identity already points at and
// refuses a disabled one.
func signInExisting(ctx context.Context, store Store, userID uuid.UUID) (Identity, error) {
	user, err := loadUser(ctx, store, userID)
	if err != nil {
		return Identity{}, fmt.Errorf("auth: load the account behind this sign-in: %w", err)
	}

	if user.Status != storage.UserStatusActive {
		return Identity{}, ErrAccountDisabled
	}

	return identityFromUser(user), nil
}

// loadUser reads one users row inside that user's own scope.
func loadUser(ctx context.Context, store Store, userID uuid.UUID) (storage.User, error) {
	var user storage.User

	err := store.WithUser(ctx, userID, func(ctx context.Context) error {
		found, err := store.Users().FindByID(ctx, userID)
		user = found

		return err
	})

	return user, err
}

// signUpWithPlaceholder creates the account a first-time sign-in through
// a provider in neverSendsAVerifiedEmail gets, under placeholderEmail and
// never under the email claim, with its identity in one transaction.
//
// When another sign-in of the same subject won the race, this one signs
// in as the winner's account, disabled accounts refused. The race shows
// as either collision: the placeholder is derived from the subject, so
// the winner holds the same address as well as the identity.
func signUpWithPlaceholder(
	ctx context.Context,
	store Store,
	name storage.IdentityProvider,
	subject string,
) (Identity, error) {
	user, _, err := store.Users().RegisterWithIdentity(ctx, storage.User{
		Email:  placeholderEmail(name, subject),
		Status: storage.UserStatusActive,
	}, name, subject)

	switch {
	case err == nil:
		return identityFromUser(user), nil
	case !errors.Is(err, storage.ErrIdentityLinked) && !errors.Is(err, storage.ErrConflict):
		return Identity{}, fmt.Errorf("auth: create an account for this %s sign-in: %w", name, err)
	}

	identity, lookup := store.Identities().FindByProviderSubject(ctx, name, subject)

	switch {
	case lookup == nil:
		return signInExisting(ctx, store, identity.UserID)
	case !errors.Is(lookup, storage.ErrNotFound):
		return Identity{}, fmt.Errorf("auth: resolve %s sign-in after a collision: %w", name, lookup)
	case errors.Is(err, storage.ErrConflict):
		return Identity{}, ErrEmailBelongsToAnotherAccount
	default:
		return Identity{}, fmt.Errorf("auth: create an account for this %s sign-in: %w", name, err)
	}
}

// signUpWithVerifiedEmail runs govue's registrar for a provider that
// vouches for its email claim. The registrar refuses an identity whose
// email is missing or not verified, and an address an account holds
// already, before anything is written.
func signUpWithVerifiedEmail(
	r *http.Request,
	store Store,
	providers *Providers,
	name storage.IdentityProvider,
	verified oidc.Identity,
) (Identity, error) {
	registrar, err := page.NewOIDCRegistrar(page.OIDCRegistrarConfig{
		Accounts: &oidcAccounts{store: store, providers: providers},
		// SignIn already refused a closed instance, so this only answers
		// for one that is open.
		AllowRegistration: func(*http.Request) error { return nil },
		Fields:            verifiedEmailFields,
	})
	if err != nil {
		return Identity{}, fmt.Errorf("auth: build the %s registrar: %w", name, err)
	}

	resolved, _, err := registrar.Resolve(r, verified)

	switch {
	case err == nil:
	case errors.Is(err, page.ErrEmailTaken):
		return Identity{}, ErrEmailBelongsToAnotherAccount
	default:
		return Identity{}, fmt.Errorf("auth: register this %s sign-in: %w", name, err)
	}

	userID, err := uuid.Parse(resolved.ID)
	if err != nil {
		return Identity{}, fmt.Errorf("auth: register this %s sign-in: the account id does not parse", name)
	}

	return Identity{UserID: userID, Email: resolved.Login}, nil
}

// errLinkAtSignIn refuses a login started to link an identity, or one
// whose login cookie no longer reads, at the sign-in callback.
var errLinkAtSignIn = errors.New("auth: the login was started to link an identity, not to sign in")

// errPlaceholderClaim refuses an email claim in calbridge's own
// placeholder namespace.
var errPlaceholderClaim = errors.New("auth: the email claim is in the placeholder domain")

// verifiedEmailFields is the registrar's Fields hook. A placeholder
// address never counts as verified, whatever a provider claims: an
// account under one could otherwise take the slot a Microsoft or Apple
// account is going to land in.
func verifiedEmailFields(_ context.Context, id oidc.Identity) (account.Record, error) {
	if isPlaceholderEmail(id.Email) {
		return account.Record{}, errPlaceholderClaim
	}

	return account.Record{Login: id.Email}, nil
}

// PlaceholderEmailDomain is the domain placeholderEmail puts an account
// under. It is a subdomain of the .invalid top level domain RFC 2606
// section 2 reserves precisely so that a name can be guaranteed never to
// resolve, so nothing can ever be sent to one of these by accident.
//
// It is this application's own namespace, which is why Local.SignUp and
// the registrar refuse an address in it: a signup able to pick one could
// otherwise claim the slot a particular provider account is going to
// land in, before that person ever arrives.
const PlaceholderEmailDomain = "sign-in.calbridge.invalid"

// placeholderEmail is the address a first-time sign-in through a provider
// in neverSendsAVerifiedEmail creates its account under. The email claim
// is never used for these:
//
//   - Microsoft Entra ID emits no email_verified claim at all, in either
//     token version. Its own ID token claims reference says of email that
//     the value "isn't guaranteed to be correct and is mutable over time"
//     and to "never use it for authorization or to save data for a user".
//     Believing it would let a tenant administrator name somebody else's
//     address.
//   - Apple is never asked for the email scope at all; see
//     checkSignInScopes.
//
// That is the address GET /api/v1/me reports and the UI shows. There is
// no way to set or change an account's address in this package. An
// address the person can confirm and correct is its own issue; until it
// exists, charts/calbridge/README.md tells an operator enabling those
// providers what to expect, and the login view says so where somebody
// chooses a provider.
//
// The placeholder is derived from the subject, so it is stable across
// that account's sign-ins and unique to it. Only a hash of the subject
// goes into it, never the subject itself, so an address that does end up
// displayed does not also publish the provider's identifier for that
// account.
func placeholderEmail(provider storage.IdentityProvider, subject string) string {
	sum := sha256.Sum256([]byte(string(provider) + "\x00" + subject))

	return fmt.Sprintf("%s-%s@%s", provider, hex.EncodeToString(sum[:8]), PlaceholderEmailDomain)
}

// ProviderHandlerConfig is what NewProviderHandlers needs beyond the
// providers themselves.
type ProviderHandlerConfig struct {
	// Logins keeps the login in flight between the redirect to the
	// provider and the callback that comes back. internal/httpapi passes
	// one session.Codec for every provider.
	Logins oidc.LoginStore

	// Sessions is the manager a finished sign-in starts a session with,
	// the same one the local path's caller uses.
	Sessions *session.Manager

	// Store is where the sign-in is resolved; see SignIn.
	Store Store

	// Success is where the browser goes once the sign-in is done. Zero is
	// "/".
	Success string

	// OnError replaces what a refused sign-in is answered with. Zero is
	// govue's own plain-text answer. A sign-in refused because registration
	// is closed reaches it as ErrRegistrationClosed, not as govue's opaque
	// error.
	OnError func(w http.ResponseWriter, r *http.Request, err error)

	// Options are passed to SignIn. See WithRegistrationClosed.
	Options []Option
}

// ProviderHandlers is the pair of http.Handler values each provider is
// mounted as.
type ProviderHandlers struct {
	handlers *oidc.SetHandlers
}

// Login starts a sign-in at the provider called name with a redirect to
// it. An unknown name is a 404.
func (p *ProviderHandlers) Login(name string) http.Handler { return p.handlers.Login(name) }

// Callback finishes a sign-in at the provider called name and starts the
// session. A refusal SignIn recorded reaches OnError as itself; see
// trackRefusal. An unknown name is a 404.
func (p *ProviderHandlers) Callback(name string) http.Handler {
	return trackRefusal(p.handlers.Callback(name))
}

// NewProviderHandlers wires govue's oidc.NewSetHandlers so that a verified
// callback resolves to an Identity through SignIn and starts a session
// with sessions.Start(ctx, w, identity.Session()), the exact call a
// successful local login also ends at. providers must offer at least one
// provider.
//
// NoNext is set: govue's own next parameter would let a query string
// pick where a finished sign-in lands, and calbridge's SPA decides that
// itself. A refusal from SignIn reaches the browser as govue's opaque
// oidc.ErrProvider and never as itself, which is what that package
// documents StartSession's error to mean.
//
// The one exception is ErrRegistrationClosed. It is a refusal of policy
// the person can read and act on, not a failure to retry, so it is
// recorded on the request and handed to OnError as itself.
//
// A login the account page started to link an identity is refused before
// SignIn runs. OnError gets an error that matches neither ErrProvider nor
// ErrRegistrationClosed, so it answers the generic failed sign-in.
func NewProviderHandlers(providers *Providers, cfg ProviderHandlerConfig) (*ProviderHandlers, error) {
	onError := cfg.OnError

	if onError != nil {
		inner := onError
		onError = func(w http.ResponseWriter, r *http.Request, err error) {
			refusal := recordedRefusal(r.Context())
			if errors.Is(refusal, ErrRegistrationClosed) || errors.Is(refusal, errLinkAtSignIn) {
				err = refusal
			}

			inner(w, r, err)
		}
	}

	handlers, err := oidc.NewSetHandlers(providers.Set(), oidc.SetHandlerConfig{
		Logins: cfg.Logins,
		StartSession: func(ctx context.Context, w http.ResponseWriter, r *http.Request, verified oidc.Identity) error {
			// govue's callback read this login already and checked its
			// provider, not its purpose. A login the account page started
			// to link an identity never signs anybody in.
			var login oidc.Login
			if err := cfg.Logins.ReadLoginCookie(w, r, &login); err != nil || login.Link {
				recordRefusal(ctx, errLinkAtSignIn)

				return errLinkAtSignIn
			}

			identity, err := SignIn(r, cfg.Store, providers, verified, cfg.Options...)
			if err != nil {
				recordRefusal(ctx, err)

				return err
			}

			if _, err := cfg.Sessions.Start(ctx, w, identity.Session()); err != nil {
				return fmt.Errorf("auth: start session for a provider sign-in: %w", err)
			}

			return nil
		},
		Success: cfg.Success,
		NoNext:  true,
		OnError: onError,
	})
	if err != nil {
		return nil, fmt.Errorf("auth: wire sign-in handlers: %w", err)
	}

	return &ProviderHandlers{handlers: handlers}, nil
}
