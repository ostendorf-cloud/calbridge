// SPDX-License-Identifier: Elastic-2.0

package httpserver

import (
	"context"

	"github.com/ostendorf-cloud/calbridge/internal/api/gen"
)

// UpdateMe changes the application language.
func (a *Auth) UpdateMe(ctx context.Context, request gen.UpdateMeRequestObject) (gen.UpdateMeResponseObject, error) {
	account, ok := AccountFrom(ctx)
	if !ok {
		return nil, ErrUnauthenticated
	}
	var locale *string
	if l := request.Body.Locale; l != nil {
		s := string(*l)
		locale = &s
	}
	updated, err := a.SignIn.UpdateProfile(ctx, account.ID, nil, locale)
	if err != nil {
		return nil, ErrInternal.WithCause(err)
	}
	org, err := a.SignIn.PersonalOrganizationID(ctx, account.ID)
	if err != nil {
		return nil, ErrInternal.WithCause(err)
	}
	return gen.UpdateMe200JSONResponse{
		Id: updated.ID, DisplayName: account.DisplayName, Locale: updated.Locale, PersonalOrganizationId: org,
	}, nil
}
