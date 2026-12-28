// SPDX-License-Identifier: Elastic-2.0

package httpserver

import (
	"context"
	"errors"
	"log/slog"
	"net/http"
	"net/url"

	"github.com/google/uuid"

	"github.com/ostendorf-cloud/calbridge/internal/api/gen"
	"github.com/ostendorf-cloud/calbridge/internal/invitation"
	"github.com/ostendorf-cloud/calbridge/internal/signin"
	"github.com/ostendorf-cloud/calbridge/internal/signin/apple"
	"github.com/ostendorf-cloud/calbridge/internal/signin/google"
	"github.com/ostendorf-cloud/calbridge/internal/signin/microsoft"
)

// GoogleClient is the part of the Google client the sign-in uses.
type GoogleClient interface {
	AuthCodeURL(state, nonce, verifier string) string
	Exchange(ctx context.Context, code, verifier, nonce string) (google.Claims, error)
}

// OIDCClient verifies identities at the configured issuer.
type OIDCClient interface {
	AuthCodeURL(state, nonce, verifier string) string
	Exchange(ctx context.Context, code, verifier, nonce string) (signin.Claims, error)
}

// MicrosoftClient is the part of the Microsoft client the sign-in uses.
type MicrosoftClient interface {
	AuthCodeURL(state, nonce, verifier string) string
	Exchange(ctx context.Context, code, verifier, nonce string) (microsoft.Claims, error)
}

// AppleClient is the part of the Apple client the sign-in uses. Apple takes no PKCE verifier.
type AppleClient interface {
	AuthCodeURL(state, nonce string) string
	Exchange(ctx context.Context, code, nonce string) (apple.Claims, error)
}

// Auth implements the operations of the sign-in: the routes of the providers, linking, the
// identities of the account, sign-out and the account of the session.
type Auth struct {
	SignIn *signin.Service
	// Google is nil when the sign-in with Google is off. Its routes answer not found then.
	Google GoogleClient
	// Microsoft is nil when the sign-in with Microsoft is off.
	Microsoft      MicrosoftClient
	OIDC           OIDCClient
	OIDCButtonName string
	// Apple is nil when the sign-in with Apple is off.
	Apple AppleClient
	// AppURL is the address of the web app. Every sign-in ends there.
	AppURL string
}

// The codes of a failed sign-in, the values of SigninError and LinkError in the contract.
const (
	errInvitationInvalid  = string(gen.SigninErrorInvitationInvalid)
	errInvitationMismatch = string(gen.SigninErrorInvitationEmailMismatch)
	errEmailInUse         = string(gen.SigninErrorEmailInUse)
	errNotRegistered      = string(gen.SigninErrorNotRegistered)
	errSigninFailed       = string(gen.SigninErrorSigninFailed)
	errIdentityInUse      = string(gen.LinkErrorIdentityInUse)
)

// provider is a provider of the sign-in, seen the same way for every one.
type provider struct {
	name     string
	authURL  func(state, nonce, verifier string) string
	exchange func(ctx context.Context, code, verifier, nonce string) (signin.Claims, error)
}

// provider returns the provider of the name, or nil when its sign-in is off.
func (a *Auth) provider(name string) *provider {
	switch name {
	case signin.ProviderGoogle:
		if a.Google == nil {
			return nil
		}
		return &provider{name: name, authURL: a.Google.AuthCodeURL, exchange: func(ctx context.Context, code, verifier, nonce string) (signin.Claims, error) {
			c, err := a.Google.Exchange(ctx, code, verifier, nonce)
			return signin.Claims{Subject: c.Subject, Email: c.Email, Name: c.Name, Locale: c.Locale}, err
		}}
	case signin.ProviderOIDC:
		if a.OIDC == nil {
			return nil
		}
		return &provider{name: name, authURL: a.OIDC.AuthCodeURL, exchange: a.OIDC.Exchange}
	case signin.ProviderMicrosoft:
		if a.Microsoft == nil {
			return nil
		}
		return &provider{name: name, authURL: a.Microsoft.AuthCodeURL, exchange: func(ctx context.Context, code, verifier, nonce string) (signin.Claims, error) {
			c, err := a.Microsoft.Exchange(ctx, code, verifier, nonce)
			return signin.Claims{Subject: c.Subject, Email: c.Email, Name: c.Name, Locale: c.Locale}, err
		}}
	case signin.ProviderApple:
		if a.Apple == nil {
			return nil
		}
		// Apple takes no verifier. The service still makes one, and it stays unused.
		authURL := func(state, nonce, _ string) string { return a.Apple.AuthCodeURL(state, nonce) }
		return &provider{name: name, authURL: authURL, exchange: func(ctx context.Context, code, _, nonce string) (signin.Claims, error) {
			c, err := a.Apple.Exchange(ctx, code, nonce)
			return signin.Claims{Subject: c.Subject, Email: c.Email, Relay: c.Relay}, err
		}}
	}
	return nil
}

// redirect answers 302, or another status when set, with cookies. The generated response types cannot carry more than one
// Set-Cookie header, and they would escape the value of it.
type redirect struct {
	location string
	cookies  []*http.Cookie
	// status is the status of the answer. Zero means 302.
	status int
}

func (r redirect) write(w http.ResponseWriter) {
	for _, c := range r.cookies {
		http.SetCookie(w, c)
	}
	w.Header().Set("Location", r.location)
	// An answer with a state or a cookie is not for a cache.
	w.Header().Set("Cache-Control", "no-store")
	status := r.status
	if status == 0 {
		status = http.StatusFound
	}
	w.WriteHeader(status)
}

func (r redirect) VisitStartGoogleSignInResponse(w http.ResponseWriter) error {
	r.write(w)
	return nil
}

func (r redirect) VisitFinishGoogleSignInResponse(w http.ResponseWriter) error {
	r.write(w)
	return nil
}

func (r redirect) VisitStartOIDCSignInResponse(w http.ResponseWriter) error {
	r.write(w)
	return nil
}

func (r redirect) VisitFinishOIDCSignInResponse(w http.ResponseWriter) error {
	r.write(w)
	return nil
}

func (r redirect) VisitStartMicrosoftSignInResponse(w http.ResponseWriter) error {
	r.write(w)
	return nil
}

func (r redirect) VisitFinishMicrosoftSignInResponse(w http.ResponseWriter) error {
	r.write(w)
	return nil
}

func (r redirect) VisitStartAppleSignInResponse(w http.ResponseWriter) error {
	r.write(w)
	return nil
}

func (r redirect) VisitFinishAppleSignInResponse(w http.ResponseWriter) error {
	r.write(w)
	return nil
}

func (r redirect) VisitReceiveAppleSignInResponse(w http.ResponseWriter) error {
	r.write(w)
	return nil
}

func (r redirect) VisitStartIdentityLinkResponse(w http.ResponseWriter) error {
	r.write(w)
	return nil
}

// loggedOut answers 204 and clears the session cookie.
type loggedOut struct{}

func (loggedOut) VisitLogoutResponse(w http.ResponseWriter) error {
	http.SetCookie(w, clearedCookie(SessionCookie))
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(http.StatusNoContent)
	return nil
}

// failed sends the person to the app with the code of the failure, and clears the cookie of the
// sign-in.
func (a *Auth) failed(code string) redirect {
	return redirect{
		location: a.AppURL + "/sign-in?error=" + url.QueryEscape(code),
		cookies:  []*http.Cookie{clearedCookie(AttemptCookie)},
	}
}

// linkFailed sends the person back to the settings with the code of the failure.
func (a *Auth) linkFailed(code string) redirect {
	return redirect{
		location: a.AppURL + "/settings/identities?error=" + url.QueryEscape(code),
		cookies:  []*http.Cookie{clearedCookie(AttemptCookie)},
	}
}

// ListSignInProviders lists the providers whose sign-in is on. It asks the same check as the start
// and link routes, so the list and their not found cannot disagree.
func (a *Auth) ListSignInProviders(_ context.Context, _ gen.ListSignInProvidersRequestObject) (gen.ListSignInProvidersResponseObject, error) {
	items := []gen.IdentityProvider{}
	for _, name := range []gen.IdentityProvider{gen.IdentityProviderOidc, gen.IdentityProviderGoogle, gen.IdentityProviderMicrosoft, gen.IdentityProviderApple} {
		if a.provider(string(name)) != nil {
			items = append(items, name)
		}
	}
	list := gen.ListSignInProviders200JSONResponse{Items: items}
	if a.OIDC != nil && a.OIDCButtonName != "" {
		list.OidcButtonName = &a.OIDCButtonName
	}
	return list, nil
}

// StartGoogleSignIn begins a sign-in and sends the browser to Google.
func (a *Auth) StartGoogleSignIn(ctx context.Context, request gen.StartGoogleSignInRequestObject) (gen.StartGoogleSignInResponseObject, error) {
	return a.startSignIn(ctx, signin.ProviderGoogle, request.Params.Invitation)
}

// StartOIDCSignIn begins a sign-in and sends the browser to OIDC.
func (a *Auth) StartOIDCSignIn(ctx context.Context, request gen.StartOIDCSignInRequestObject) (gen.StartOIDCSignInResponseObject, error) {
	return a.startSignIn(ctx, signin.ProviderOIDC, request.Params.Invitation)
}

// StartMicrosoftSignIn begins a sign-in and sends the browser to Microsoft.
func (a *Auth) StartMicrosoftSignIn(ctx context.Context, request gen.StartMicrosoftSignInRequestObject) (gen.StartMicrosoftSignInResponseObject, error) {
	return a.startSignIn(ctx, signin.ProviderMicrosoft, request.Params.Invitation)
}

// StartAppleSignIn begins a sign-in and sends the browser to Apple.
func (a *Auth) StartAppleSignIn(ctx context.Context, request gen.StartAppleSignInRequestObject) (gen.StartAppleSignInResponseObject, error) {
	return a.startSignIn(ctx, signin.ProviderApple, request.Params.Invitation)
}

func (a *Auth) startSignIn(ctx context.Context, name string, invitationToken *string) (redirect, error) {
	p := a.provider(name)
	if p == nil {
		return redirect{}, ErrNotFound
	}
	started, err := a.SignIn.Start(ctx, name, deref(invitationToken))
	switch {
	case errors.Is(err, invitation.ErrInvalid):
		loggerFrom(ctx).InfoContext(ctx, "sign-in not started",
			slog.String("provider", name), slog.String("result", errInvitationInvalid))
		return a.failed(errInvitationInvalid), nil
	case err != nil:
		return redirect{}, ErrInternal.WithCause(err)
	}
	return redirect{
		location: p.authURL(started.State, started.Nonce, started.Verifier),
		cookies:  []*http.Cookie{attemptCookie(started.BrowserToken)},
	}, nil
}

// StartIdentityLink begins the link of an identity to the account of the session.
func (a *Auth) StartIdentityLink(ctx context.Context, request gen.StartIdentityLinkRequestObject) (gen.StartIdentityLinkResponseObject, error) {
	account, ok := AccountFrom(ctx)
	if !ok {
		return nil, ErrUnauthenticated
	}
	p := a.provider(string(request.Provider))
	if p == nil {
		return nil, ErrNotFound
	}
	started, err := a.SignIn.StartLink(ctx, p.name, account.ID)
	if err != nil {
		return nil, ErrInternal.WithCause(err)
	}
	return redirect{
		location: p.authURL(started.State, started.Nonce, started.Verifier),
		cookies:  []*http.Cookie{attemptCookie(started.BrowserToken)},
	}, nil
}

// FinishGoogleSignIn ends a sign-in or a link. It never answers anything but a redirect to the
// app.
func (a *Auth) FinishGoogleSignIn(ctx context.Context, request gen.FinishGoogleSignInRequestObject) (gen.FinishGoogleSignInResponseObject, error) {
	p := request.Params
	return a.finish(ctx, signin.ProviderGoogle, p.Code, p.State, p.Error)
}

// FinishOIDCSignIn ends a sign-in or a link. It never answers anything but a redirect to
// the app.
func (a *Auth) FinishOIDCSignIn(ctx context.Context, request gen.FinishOIDCSignInRequestObject) (gen.FinishOIDCSignInResponseObject, error) {
	p := request.Params
	return a.finish(ctx, signin.ProviderOIDC, p.Code, p.State, p.Error)
}

// FinishMicrosoftSignIn ends a sign-in or a link. It never answers anything but a redirect to
// the app.
func (a *Auth) FinishMicrosoftSignIn(ctx context.Context, request gen.FinishMicrosoftSignInRequestObject) (gen.FinishMicrosoftSignInResponseObject, error) {
	p := request.Params
	return a.finish(ctx, signin.ProviderMicrosoft, p.Code, p.State, p.Error)
}

// FinishAppleSignIn ends a sign-in or a link. It never answers anything but a redirect to the
// app.
func (a *Auth) FinishAppleSignIn(ctx context.Context, request gen.FinishAppleSignInRequestObject) (gen.FinishAppleSignInResponseObject, error) {
	p := request.Params
	return a.finish(ctx, signin.ProviderApple, p.Code, p.State, p.Error)
}

// Limits of the fields of the form Apple posts, as in the contract. The validation does not read
// a form body, so the handler checks them.
const (
	maxFormCode  = 2048
	maxFormState = 256
	maxFormError = 256
	maxFormUser  = 4096
)

// ReceiveAppleSignIn takes the POST of Apple (response_mode form_post) and sends the browser on
// to the GET route with the same query. It reads no cookie, sets none and writes nothing, so the
// check of the Origin does not apply to it: the browser sends no cookie with a cross-site POST,
// and the GET that follows is a navigation, which carries the cookie of the sign-in.
func (a *Auth) ReceiveAppleSignIn(_ context.Context, request gen.ReceiveAppleSignInRequestObject) (gen.ReceiveAppleSignInResponseObject, error) {
	if a.Apple == nil {
		return nil, ErrNotFound
	}
	var body gen.ReceiveAppleSignInFormdataRequestBody
	if request.Body != nil {
		body = *request.Body
	}
	var fields []gen.FieldError
	for _, f := range []struct {
		name  string
		value *string
		max   int
	}{{"code", body.Code, maxFormCode}, {"state", body.State, maxFormState}, {"error", body.Error, maxFormError}, {"user", body.User, maxFormUser}} {
		if len(deref(f.value)) > f.max {
			fields = append(fields, gen.FieldError{Field: f.name, Code: gen.TooLong})
		}
	}
	if len(fields) > 0 {
		e := *ErrValidation
		e.Fields = fields
		return nil, &e
	}
	// The field user is dropped on purpose: with the scope email it holds no name.
	q := url.Values{}
	for name, value := range map[string]*string{"code": body.Code, "state": body.State, "error": body.Error} {
		if v := deref(value); v != "" {
			q.Set(name, v)
		}
	}
	location := apple.CallbackPath
	if len(q) > 0 {
		location += "?" + q.Encode()
	}
	return redirect{location: location, status: http.StatusSeeOther}, nil
}

func (a *Auth) finish(ctx context.Context, name string, code, state, providerError *string) (redirect, error) {
	p := a.provider(name)
	if p == nil {
		return redirect{}, ErrNotFound
	}
	creds := credentialsFrom(ctx)
	log := loggerFrom(ctx).With(slog.String("provider", name))

	// The attempt is taken first, so it is used up whatever the rest does.
	attempt, err := a.SignIn.Take(ctx, name, creds.attempt, deref(state))
	if err != nil {
		if !errors.Is(err, signin.ErrAttempt) {
			return redirect{}, ErrInternal.WithCause(err)
		}
		log.InfoContext(ctx, "sign-in failed", slog.String("result", errSigninFailed), slog.String("reason", "attempt"))
		return a.failed(errSigninFailed), nil
	}
	linking := attempt.LinkAccountID != uuid.Nil
	fail := a.failed
	if linking {
		fail = a.linkFailed
	}
	if providerError != nil || deref(code) == "" {
		log.InfoContext(ctx, "sign-in failed", slog.String("result", errSigninFailed), slog.String("reason", "provider"))
		return fail(errSigninFailed), nil
	}
	if linking {
		// The session must still be the one that started the link.
		account, err := a.SignIn.Authenticate(ctx, creds.session)
		switch {
		case errors.Is(err, signin.ErrUnauthenticated), err == nil && account.ID != attempt.LinkAccountID:
			log.InfoContext(ctx, "link failed", slog.String("result", errSigninFailed), slog.String("reason", "session"))
			return a.linkFailed(errSigninFailed), nil
		case err != nil:
			return redirect{}, ErrInternal.WithCause(err)
		}
	}
	claims, err := p.exchange(ctx, *code, attempt.Verifier, attempt.Nonce)
	if err != nil {
		if ctx.Err() != nil {
			return redirect{}, ErrInternal.WithCause(ctx.Err())
		}
		log.InfoContext(ctx, "sign-in failed", slog.String("result", errSigninFailed), slog.String("reason", "exchange"))
		return fail(errSigninFailed), nil
	}
	if linking {
		return a.finishLink(ctx, p.name, claims, attempt.LinkAccountID)
	}

	// Rotation: the session of an earlier sign-in ends before the new one begins.
	if creds.session != "" {
		if err := a.SignIn.RevokeSession(ctx, creds.session); err != nil {
			return redirect{}, ErrInternal.WithCause(err)
		}
	}
	accountID, sessionToken, err := a.SignIn.SignIn(ctx, name, claims, attempt.InvitationToken)
	if err != nil {
		code, known := signInErrorCode(err)
		if !known {
			return redirect{}, ErrInternal.WithCause(err)
		}
		log.InfoContext(ctx, "sign-in refused", slog.String("result", code))
		return a.failed(code), nil
	}
	log.InfoContext(ctx, "signed in", slog.String("result", "ok"), slog.String("account_id", accountID.String()))
	return redirect{
		location: a.AppURL + "/",
		cookies:  []*http.Cookie{sessionCookie(sessionToken), clearedCookie(AttemptCookie)},
	}, nil
}

// finishLink adds the identity to the account. The session stays as it is.
func (a *Auth) finishLink(ctx context.Context, name string, claims signin.Claims, accountID uuid.UUID) (redirect, error) {
	log := loggerFrom(ctx)
	if err := a.SignIn.Link(ctx, name, claims, accountID); err != nil {
		if errors.Is(err, signin.ErrIdentityInUse) {
			log.InfoContext(ctx, "link refused", slog.String("result", errIdentityInUse))
			return a.linkFailed(errIdentityInUse), nil
		}
		return redirect{}, ErrInternal.WithCause(err)
	}
	log.InfoContext(ctx, "identity linked", slog.String("result", "ok"), slog.String("account_id", accountID.String()), slog.String("provider", name))
	return redirect{
		location: a.AppURL + "/settings/identities?linked=" + url.QueryEscape(name),
		cookies:  []*http.Cookie{clearedCookie(AttemptCookie)},
	}, nil
}

// signInErrorCode maps the error of a sign-in to the code the app shows. The three failures of
// an invitation that say nothing about who holds an address share one code.
func signInErrorCode(err error) (string, bool) {
	switch {
	case errors.Is(err, invitation.ErrInvalid), errors.Is(err, invitation.ErrUsed), errors.Is(err, invitation.ErrExpired):
		return errInvitationInvalid, true
	case errors.Is(err, invitation.ErrEmailMismatch):
		return errInvitationMismatch, true
	case errors.Is(err, signin.ErrEmailInUse):
		return errEmailInUse, true
	case errors.Is(err, signin.ErrNotRegistered):
		return errNotRegistered, true
	case errors.Is(err, signin.ErrNotAllowed):
		return errSigninFailed, true
	}
	return "", false
}

func deref(s *string) string {
	if s == nil {
		return ""
	}
	return *s
}

// Logout revokes the session of the request and clears its cookie.
func (a *Auth) Logout(ctx context.Context, _ gen.LogoutRequestObject) (gen.LogoutResponseObject, error) {
	if err := a.SignIn.RevokeSession(ctx, credentialsFrom(ctx).session); err != nil {
		return nil, ErrInternal.WithCause(err)
	}
	return loggedOut{}, nil
}

// GetMe returns the account of the session.
func (a *Auth) GetMe(ctx context.Context, _ gen.GetMeRequestObject) (gen.GetMeResponseObject, error) {
	account, ok := AccountFrom(ctx)
	if !ok {
		return nil, ErrUnauthenticated
	}
	org, err := a.SignIn.PersonalOrganizationID(ctx, account.ID)
	if err != nil {
		return nil, ErrInternal.WithCause(err)
	}
	return gen.GetMe200JSONResponse{
		Id: account.ID, DisplayName: account.DisplayName, Locale: account.Locale, PersonalOrganizationId: org,
	}, nil
}
