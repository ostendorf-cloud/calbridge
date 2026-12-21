// SPDX-License-Identifier: Elastic-2.0

package httpserver

import (
	"context"
	"strings"
	"unicode/utf8"

	"github.com/ostendorf-cloud/calbridge/internal/api/gen"
	"github.com/ostendorf-cloud/calbridge/internal/problem"
)

const maxDisplayName = 100

// UpdateMe changes the display name and the language of the account of the session.
func (a *Auth) UpdateMe(ctx context.Context, request gen.UpdateMeRequestObject) (gen.UpdateMeResponseObject, error) {
	account, ok := AccountFrom(ctx)
	if !ok {
		return nil, ErrUnauthenticated
	}
	var name, locale *string
	if n := request.Body.DisplayName; n != nil {
		trimmed := strings.TrimSpace(*n)
		switch {
		case trimmed == "":
			return nil, problem.Invalid(problem.Field("display_name", gen.TooShort))
		case utf8.RuneCountInString(trimmed) > maxDisplayName:
			return nil, problem.Invalid(problem.Field("display_name", gen.TooLong))
		case !utf8.ValidString(trimmed) || strings.ContainsRune(trimmed, 0):
			return nil, problem.Invalid(problem.Field("display_name", gen.InvalidFormat))
		}
		name = &trimmed
	}
	if l := request.Body.Locale; l != nil {
		s := string(*l)
		locale = &s
	}
	updated, err := a.SignIn.UpdateProfile(ctx, account.ID, name, locale)
	if err != nil {
		return nil, ErrInternal.WithCause(err)
	}
	org, err := a.SignIn.PersonalOrganizationID(ctx, account.ID)
	if err != nil {
		return nil, ErrInternal.WithCause(err)
	}
	return gen.UpdateMe200JSONResponse{
		Id: updated.ID, DisplayName: updated.DisplayName, Locale: updated.Locale, PersonalOrganizationId: org,
	}, nil
}
