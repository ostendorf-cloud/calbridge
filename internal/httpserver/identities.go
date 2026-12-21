// SPDX-License-Identifier: Elastic-2.0

package httpserver

import (
	"context"
	"encoding/base64"
	"errors"
	"strings"
	"time"

	"github.com/google/uuid"

	"github.com/ostendorf-cloud/calbridge/internal/api/gen"
	"github.com/ostendorf-cloud/calbridge/internal/problem"
	"github.com/ostendorf-cloud/calbridge/internal/signin"
)

const (
	defaultIdentityLimit = 50
	maxIdentityLimit     = 100
)

// encodeIdentityCursor makes the opaque cursor of a page: the time and the ID of its last row.
func encodeIdentityCursor(c signin.IdentityCursor) string {
	return base64.RawURLEncoding.EncodeToString([]byte(c.At.UTC().Format(time.RFC3339Nano) + "|" + c.ID.String()))
}

func decodeIdentityCursor(s string) (*signin.IdentityCursor, error) {
	raw, err := base64.RawURLEncoding.DecodeString(s)
	if err != nil {
		return nil, err
	}
	at, id, ok := strings.Cut(string(raw), "|")
	if !ok {
		return nil, errors.New("no separator")
	}
	t, err := time.Parse(time.RFC3339Nano, at)
	if err != nil {
		return nil, err
	}
	u, err := uuid.Parse(id)
	if err != nil {
		return nil, err
	}
	return &signin.IdentityCursor{At: t, ID: u}, nil
}

// ListIdentities returns the sign-in identities of the account of the session.
func (a *Auth) ListIdentities(ctx context.Context, request gen.ListIdentitiesRequestObject) (gen.ListIdentitiesResponseObject, error) {
	account, ok := AccountFrom(ctx)
	if !ok {
		return nil, ErrUnauthenticated
	}
	limit := defaultIdentityLimit
	if request.Params.Limit != nil {
		limit = *request.Params.Limit
	}
	if limit < 1 || limit > maxIdentityLimit {
		return nil, problem.Invalid(problem.Field("limit", gen.OutOfRange))
	}
	var cursor *signin.IdentityCursor
	if c := deref(request.Params.Cursor); c != "" {
		var err error
		if cursor, err = decodeIdentityCursor(c); err != nil {
			return nil, problem.Invalid(problem.Field("cursor", gen.InvalidFormat))
		}
	}
	page, err := a.SignIn.ListIdentities(ctx, account.ID, limit, cursor)
	if err != nil {
		return nil, ErrInternal.WithCause(err)
	}
	out := gen.IdentityList{Items: make([]gen.Identity, 0, len(page.Items))}
	for _, i := range page.Items {
		out.Items = append(out.Items, gen.Identity{
			Id: i.ID, Provider: gen.IdentityKind(i.Provider), Email: i.Email, CreatedAt: i.CreatedAt, LastUsedAt: i.LastUsedAt,
		})
	}
	if page.Next != nil {
		next := encodeIdentityCursor(*page.Next)
		out.NextCursor = &next
	}
	return gen.ListIdentities200JSONResponse(out), nil
}

// DeleteIdentity removes an identity of the account of the session.
func (a *Auth) DeleteIdentity(ctx context.Context, request gen.DeleteIdentityRequestObject) (gen.DeleteIdentityResponseObject, error) {
	account, ok := AccountFrom(ctx)
	if !ok {
		return nil, ErrUnauthenticated
	}
	err := a.SignIn.RemoveIdentity(ctx, account.ID, request.IdentityId)
	switch {
	case errors.Is(err, signin.ErrNotFound):
		return nil, ErrNotFound
	case errors.Is(err, signin.ErrLastIdentity):
		return nil, ErrLastIdentity
	case err != nil:
		return nil, ErrInternal.WithCause(err)
	}
	return gen.DeleteIdentity204Response{}, nil
}
