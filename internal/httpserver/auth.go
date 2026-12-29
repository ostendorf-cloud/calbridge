// SPDX-License-Identifier: Elastic-2.0

package httpserver

import (
	"context"
	"encoding/json"
	"net/http"

	"github.com/ostendorf-cloud/calbridge/internal/account"
	"github.com/ostendorf-cloud/calbridge/internal/api/gen"
	"github.com/ostendorf-cloud/calbridge/internal/signin"
)

// Auth exposes application context and the signed-in person's export.
type Auth struct{ SignIn *signin.Service }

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

func deref(s *string) string {
	if s == nil {
		return ""
	}
	return *s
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

type download struct{ data account.Export }

func (d download) VisitExportAccountResponse(w http.ResponseWriter) error {
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("Content-Disposition", `attachment; filename="calbridge.json"`)
	return json.NewEncoder(w).Encode(d.data)
}

// ExportAccount never accepts an account identifier from the caller.
func (a *Auth) ExportAccount(ctx context.Context, _ gen.ExportAccountRequestObject) (gen.ExportAccountResponseObject, error) {
	owner, ok := AccountFrom(ctx)
	if !ok {
		return nil, ErrUnauthenticated
	}
	data, err := (&account.Service{Pool: a.SignIn.Pool}).Export(ctx, owner.ID)
	if err != nil {
		return nil, ErrInternal.WithCause(err)
	}
	return download{data}, nil
}
