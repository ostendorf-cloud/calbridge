// SPDX-License-Identifier: Elastic-2.0

package httpserver

import (
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"net/http"
	"strconv"

	"github.com/ostendorf-cloud/calbridge/internal/api/gen"
	"github.com/ostendorf-cloud/calbridge/internal/signin"
)

// jsonAnswer answers with a JSON body, a status and cookies. The generated response types cannot
// carry more than one Set-Cookie header, and they would escape the value of it.
type jsonAnswer struct {
	status  int
	body    []byte
	cookies []*http.Cookie
}

func (a jsonAnswer) write(w http.ResponseWriter) error {
	for _, c := range a.cookies {
		http.SetCookie(w, c)
	}
	// An answer with a challenge or a cookie is not for a cache.
	w.Header().Set("Cache-Control", "no-store")
	if a.body != nil {
		w.Header().Set("Content-Type", "application/json")
		w.Header().Set("Content-Length", strconv.Itoa(len(a.body)))
	}
	w.WriteHeader(a.status)
	if a.body != nil {
		_, err := w.Write(a.body)
		return err
	}
	return nil
}

func (a jsonAnswer) VisitStartPasskeyRegistrationResponse(w http.ResponseWriter) error {
	return a.write(w)
}

func (a jsonAnswer) VisitFinishPasskeyRegistrationResponse(w http.ResponseWriter) error {
	return a.write(w)
}

func (a jsonAnswer) VisitStartPasskeySignInResponse(w http.ResponseWriter) error {
	return a.write(w)
}

func (a jsonAnswer) VisitFinishPasskeySignInResponse(w http.ResponseWriter) error {
	return a.write(w)
}

// withClearedPasskeyCookie returns the error with a header that clears the cookie of the ceremony,
// because an error answer carries no cookie of its own.
func withClearedPasskeyCookie(e *Error) *Error {
	c := *e
	c.Header = http.Header{"Set-Cookie": {clearedCookie(PasskeyCookie).String()}}
	return &c
}

// passkeyBody turns the free-form body of a request into the bytes the library parses.
func passkeyBody(body *gen.PasskeyCredential) ([]byte, error) {
	if body == nil {
		return nil, errors.New("no body")
	}
	return json.Marshal(*body)
}

// StartPasskeyRegistration starts the registration of a passkey for the account of the session.
func (a *Auth) StartPasskeyRegistration(ctx context.Context, _ gen.StartPasskeyRegistrationRequestObject) (gen.StartPasskeyRegistrationResponseObject, error) {
	account, ok := AccountFrom(ctx)
	if !ok {
		return nil, ErrUnauthenticated
	}
	options, token, err := a.SignIn.BeginRegistration(ctx, account.ID)
	switch {
	case errors.Is(err, signin.ErrPasskeysOff):
		return nil, ErrNotFound
	case err != nil:
		return nil, ErrInternal.WithCause(err)
	}
	return jsonAnswer{status: http.StatusOK, body: options, cookies: []*http.Cookie{passkeyCookie(token)}}, nil
}

// FinishPasskeyRegistration checks the answer of the device and adds the passkey.
func (a *Auth) FinishPasskeyRegistration(ctx context.Context, request gen.FinishPasskeyRegistrationRequestObject) (gen.FinishPasskeyRegistrationResponseObject, error) {
	account, ok := AccountFrom(ctx)
	if !ok {
		return nil, ErrUnauthenticated
	}
	log := loggerFrom(ctx)
	body, err := passkeyBody(request.Body)
	if err != nil {
		return nil, withClearedPasskeyCookie(ErrPasskeyInvalid.WithCause(err))
	}
	added, err := a.SignIn.FinishRegistration(ctx, account.ID, credentialsFrom(ctx).passkey, body)
	switch {
	case errors.Is(err, signin.ErrPasskeysOff):
		return nil, ErrNotFound
	case errors.Is(err, signin.ErrAttempt):
		log.InfoContext(ctx, "passkey not added", slog.String("result", string(gen.ErrorCodePasskeyInvalid)))
		return nil, withClearedPasskeyCookie(ErrPasskeyInvalid)
	case errors.Is(err, signin.ErrIdentityInUse):
		log.InfoContext(ctx, "passkey not added", slog.String("result", string(gen.ErrorCodeIdentityInUse)))
		return nil, withClearedPasskeyCookie(ErrIdentityInUse)
	case err != nil:
		return nil, ErrInternal.WithCause(err)
	}
	log.InfoContext(ctx, "passkey added", slog.String("result", "ok"), slog.String("account_id", account.ID.String()))
	out, err := json.Marshal(gen.Identity{
		Id: added.ID, Provider: gen.IdentityKind(added.Provider), Email: added.Email, CreatedAt: added.CreatedAt, LastUsedAt: added.LastUsedAt,
	})
	if err != nil {
		return nil, ErrInternal.WithCause(err)
	}
	return jsonAnswer{status: http.StatusCreated, body: out, cookies: []*http.Cookie{clearedCookie(PasskeyCookie)}}, nil
}

// StartPasskeySignIn starts a sign-in with a discoverable passkey.
func (a *Auth) StartPasskeySignIn(ctx context.Context, _ gen.StartPasskeySignInRequestObject) (gen.StartPasskeySignInResponseObject, error) {
	options, token, err := a.SignIn.BeginLogin(ctx)
	switch {
	case errors.Is(err, signin.ErrPasskeysOff):
		return nil, ErrNotFound
	case err != nil:
		return nil, ErrInternal.WithCause(err)
	}
	return jsonAnswer{status: http.StatusOK, body: options, cookies: []*http.Cookie{passkeyCookie(token)}}, nil
}

// FinishPasskeySignIn checks the answer of the device and opens a session. Every failure is the
// same 401, so the answer does not say whether the passkey is known.
func (a *Auth) FinishPasskeySignIn(ctx context.Context, request gen.FinishPasskeySignInRequestObject) (gen.FinishPasskeySignInResponseObject, error) {
	creds := credentialsFrom(ctx)
	log := loggerFrom(ctx)
	fail := func(reason string) (gen.FinishPasskeySignInResponseObject, error) {
		log.InfoContext(ctx, "sign-in failed", slog.String("result", errSigninFailed), slog.String("reason", reason))
		return nil, withClearedPasskeyCookie(ErrSigninFailed)
	}
	body, err := passkeyBody(request.Body)
	if err != nil {
		return fail("body")
	}
	accountID, token, err := a.SignIn.FinishLogin(ctx, creds.passkey, body)
	switch {
	case errors.Is(err, signin.ErrPasskeysOff):
		return nil, ErrNotFound
	case errors.Is(err, signin.ErrAttempt):
		return fail("attempt")
	case errors.Is(err, signin.ErrCounterRegression):
		return fail("counter")
	case errors.Is(err, signin.ErrNotAllowed):
		return fail("account")
	case err != nil:
		return nil, ErrInternal.WithCause(err)
	}
	// Rotation: the session of an earlier sign-in ends as the new one begins.
	if creds.session != "" {
		if err := a.SignIn.RevokeSession(ctx, creds.session); err != nil {
			return nil, ErrInternal.WithCause(err)
		}
	}
	log.InfoContext(ctx, "signed in", slog.String("result", "ok"), slog.String("account_id", accountID.String()))
	return jsonAnswer{status: http.StatusNoContent, cookies: []*http.Cookie{sessionCookie(token), clearedCookie(PasskeyCookie)}}, nil
}
