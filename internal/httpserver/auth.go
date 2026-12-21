// SPDX-License-Identifier: Elastic-2.0

package httpserver

import (
	"context"
	"errors"
	"log/slog"
	"net/http"
	"net/url"

	"github.com/ostendorf-cloud/calbridge/internal/api/gen"
	"github.com/ostendorf-cloud/calbridge/internal/invitation"
	"github.com/ostendorf-cloud/calbridge/internal/signin"
	"github.com/ostendorf-cloud/calbridge/internal/signin/google"
)

// GoogleClient is the part of the Google client the sign-in uses.
type GoogleClient interface {
	AuthCodeURL(state, nonce, verifier string) string
	Exchange(ctx context.Context, code, verifier, nonce string) (google.Claims, error)
}

// Auth implements the operations of the sign-in: the two routes of Google, sign-out and the
// account of the session.
type Auth struct {
	SignIn *signin.Service
	// Google is nil when the sign-in with Google is off. Its routes answer not found then.
	Google GoogleClient
	// AppURL is the address of the web app. Every sign-in ends there.
	AppURL string
}

// The codes of a failed sign-in, the values of SigninError in the contract.
const (
	errInvitationInvalid  = string(gen.InvitationInvalid)
	errInvitationMismatch = string(gen.InvitationEmailMismatch)
	errEmailInUse         = string(gen.EmailInUse)
	errNotRegistered      = string(gen.NotRegistered)
	errSigninFailed       = string(gen.SigninFailed)
)

// redirect answers 302 with cookies. The generated response types cannot carry more than one
// Set-Cookie header, and they would escape the value of it.
type redirect struct {
	location string
	cookies  []*http.Cookie
}

func (r redirect) write(w http.ResponseWriter) {
	for _, c := range r.cookies {
		http.SetCookie(w, c)
	}
	w.Header().Set("Location", r.location)
	// An answer with a state or a cookie is not for a cache.
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(http.StatusFound)
}

func (r redirect) VisitStartGoogleSignInResponse(w http.ResponseWriter) error {
	r.write(w)
	return nil
}

func (r redirect) VisitFinishGoogleSignInResponse(w http.ResponseWriter) error {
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

// StartGoogleSignIn begins a sign-in and sends the browser to Google.
func (a *Auth) StartGoogleSignIn(ctx context.Context, request gen.StartGoogleSignInRequestObject) (gen.StartGoogleSignInResponseObject, error) {
	if a.Google == nil {
		return nil, ErrNotFound
	}
	var token string
	if request.Params.Invitation != nil {
		token = *request.Params.Invitation
	}
	started, err := a.SignIn.Start(ctx, signin.ProviderGoogle, token)
	switch {
	case errors.Is(err, invitation.ErrInvalid):
		loggerFrom(ctx).InfoContext(ctx, "sign-in not started", slog.String("result", errInvitationInvalid))
		return a.failed(errInvitationInvalid), nil
	case err != nil:
		return nil, ErrInternal.WithCause(err)
	}
	return redirect{
		location: a.Google.AuthCodeURL(started.State, started.Nonce, started.Verifier),
		cookies:  []*http.Cookie{attemptCookie(started.BrowserToken)},
	}, nil
}

// FinishGoogleSignIn ends a sign-in. It never answers anything but a redirect to the app.
func (a *Auth) FinishGoogleSignIn(ctx context.Context, request gen.FinishGoogleSignInRequestObject) (gen.FinishGoogleSignInResponseObject, error) {
	if a.Google == nil {
		return nil, ErrNotFound
	}
	creds := credentialsFrom(ctx)
	p := request.Params
	log := loggerFrom(ctx)

	// The attempt is taken first, so it is used up whatever the rest does.
	attempt, err := a.SignIn.Take(ctx, signin.ProviderGoogle, creds.attempt, deref(p.State))
	if err != nil {
		if !errors.Is(err, signin.ErrAttempt) {
			return nil, ErrInternal.WithCause(err)
		}
		log.InfoContext(ctx, "sign-in failed", slog.String("result", errSigninFailed), slog.String("reason", "attempt"))
		return a.failed(errSigninFailed), nil
	}
	if p.Error != nil || deref(p.Code) == "" {
		log.InfoContext(ctx, "sign-in failed", slog.String("result", errSigninFailed), slog.String("reason", "provider"))
		return a.failed(errSigninFailed), nil
	}
	claims, err := a.Google.Exchange(ctx, *p.Code, attempt.Verifier, attempt.Nonce)
	if err != nil {
		if ctx.Err() != nil {
			return nil, ErrInternal.WithCause(ctx.Err())
		}
		log.InfoContext(ctx, "sign-in failed", slog.String("result", errSigninFailed), slog.String("reason", "exchange"))
		return a.failed(errSigninFailed), nil
	}

	// Rotation: the session of an earlier sign-in ends before the new one begins.
	if creds.session != "" {
		if err := a.SignIn.RevokeSession(ctx, creds.session); err != nil {
			return nil, ErrInternal.WithCause(err)
		}
	}
	accountID, sessionToken, err := a.SignIn.SignIn(ctx, signin.ProviderGoogle, signin.Claims{
		Subject: claims.Subject, Email: claims.Email, Name: claims.Name, Locale: claims.Locale,
	}, attempt.InvitationToken)
	if err != nil {
		code, known := signInErrorCode(err)
		if !known {
			return nil, ErrInternal.WithCause(err)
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
