// SPDX-License-Identifier: Elastic-2.0

package httpserver

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"time"

	"github.com/ostendorf-cloud/calbridge/internal/calendar"

	"github.com/google/uuid"

	"github.com/ostendorf-cloud/calbridge/internal/api/gen"
	"github.com/ostendorf-cloud/calbridge/internal/problem"
	"github.com/ostendorf-cloud/calbridge/internal/share"
	"github.com/ostendorf-cloud/calbridge/internal/signin"
)

// Shares implements the operations of sharing. The acting organization is the personal
// organization of the account of the session.
type Shares struct {
	Service *share.Service
	SignIn  *signin.Service
}

// actor returns the account of the session and its personal organization.
func (h *Shares) actor(ctx context.Context) (account, org uuid.UUID, err error) {
	a, ok := AccountFrom(ctx)
	if !ok {
		return uuid.Nil, uuid.Nil, ErrUnauthenticated
	}
	org, err = h.SignIn.PersonalOrganizationID(ctx, a.ID)
	if err != nil {
		return uuid.Nil, uuid.Nil, ErrInternal.WithCause(err)
	}
	return a.ID, org, nil
}

type pageCursor struct {
	At time.Time `json:"a"`
	ID uuid.UUID `json:"i"`
}

func encodeCursor(c *share.Cursor) *string {
	if c == nil {
		return nil
	}
	b, _ := json.Marshal(pageCursor{At: c.At, ID: c.ID}) //nolint:errchkjson // Cannot fail.
	s := base64.RawURLEncoding.EncodeToString(b)
	return &s
}

func decodeCursor(text *string) (*share.Cursor, error) {
	if text == nil || *text == "" {
		return nil, nil //nolint:nilnil // No cursor is a valid answer.
	}
	b, err := base64.RawURLEncoding.DecodeString(*text)
	if err != nil {
		return nil, problem.Invalid(problem.Field("cursor", gen.InvalidFormat))
	}
	var c pageCursor
	if err := json.Unmarshal(b, &c); err != nil || c.At.IsZero() || c.ID == uuid.Nil {
		return nil, problem.Invalid(problem.Field("cursor", gen.InvalidFormat))
	}
	return &share.Cursor{At: c.At, ID: c.ID}, nil
}

func shareOf(s share.Share) gen.Share {
	out := gen.Share{
		SourceGone: s.SourceGone, Bound: s.Bound, Connected: s.Connected, Ending: s.Ending, Trouble: s.Trouble, SourceCalendarId: s.SourceCalendarID, ConnectionId: s.ConnectionID, Id: s.ID, Side: gen.Received, OtherName: s.OtherName, Level: gen.ShareLevel(s.Level),
		State: gen.ShareState(s.State), ExpiresAt: s.ExpiresAt, CreatedAt: s.CreatedAt,
		AcceptedAt: s.AcceptedAt, EndedAt: s.EndedAt,
	}
	if s.ErrorCode != "" {
		code := gen.ConnectionErrorCode(s.ErrorCode)
		out.ErrorCode = &code
	}
	if s.OfferedByMe {
		out.Side = gen.Offered
		email := s.ToEmail
		out.ToEmail = &email
	}
	return out
}

// createdShareOf is the answer of a new offer: the share and whether its mail was sent.
func createdShareOf(s share.Share, emailSent bool) gen.CreateShareResponse {
	base := shareOf(s)
	return gen.CreateShareResponse{
		SourceGone: base.SourceGone, Bound: base.Bound, Connected: base.Connected, Ending: base.Ending, Trouble: base.Trouble,
		ErrorCode: base.ErrorCode, SourceCalendarId: base.SourceCalendarId, ConnectionId: base.ConnectionId,
		Id: base.Id, Side: base.Side, OtherName: base.OtherName, ToEmail: base.ToEmail, Level: base.Level,
		State: base.State, ExpiresAt: base.ExpiresAt, CreatedAt: base.CreatedAt,
		AcceptedAt: base.AcceptedAt, EndedAt: base.EndedAt, EmailSent: emailSent,
	}
}

func auditEntryOf(e share.AuditEntry, account uuid.UUID) gen.AuditEntry {
	return gen.AuditEntry{
		Id: e.ID, Action: string(e.Action), SubjectType: e.SubjectType, SubjectId: e.SubjectID,
		At: e.At, ByYou: e.ActorAccountID != nil && *e.ActorAccountID == account, OtherName: e.OtherName,
	}
}

// shareError maps the errors of sharing to the answers of the contract. A share of another
// organization is not found, and so is a share the receiving side may not change.
func shareError(err error) error {
	var limit *share.LimitError
	switch {
	case errors.As(err, &limit):
		e := *problem.ErrShareLimit
		e.Limit = gen.ShareLimit(limit.Limit)
		return &e
	case errors.Is(err, calendar.ErrGone):
		return ErrCalendarGone
	case errors.Is(err, share.ErrNotFound), errors.Is(err, share.ErrForbidden):
		return problem.ErrNotFound
	case errors.Is(err, share.ErrInvalid), errors.Is(err, share.ErrOwnShare):
		return problem.ErrShareTokenBad
	case errors.Is(err, share.ErrEmail):
		return problem.Invalid(problem.Field("email", gen.InvalidFormat))
	case errors.Is(err, share.ErrLevel):
		return problem.Invalid(problem.Field("level", gen.InvalidFormat))
	case errors.Is(err, share.ErrBound):
		return problem.InvalidState("The share already has a source")
	case errors.Is(err, share.ErrOpen):
		return problem.InvalidState("End the share or withdraw the offer first")
	case errors.Is(err, share.ErrEnding):
		return problem.InvalidState("The copies are still being removed")
	case errors.Is(err, share.ErrClosed):
		return problem.InvalidState("The share is ended or the offer expired")
	}
	return ErrInternal.WithCause(err)
}

// ListShares lists the shares of the account, one page.
func (h *Shares) ListShares(ctx context.Context, request gen.ListSharesRequestObject) (gen.ListSharesResponseObject, error) {
	account, org, err := h.actor(ctx)
	if err != nil {
		return nil, err
	}
	cursor, err := decodeCursor(request.Params.Cursor)
	if err != nil {
		return nil, err
	}
	limit := 0
	if request.Params.Limit != nil {
		limit = *request.Params.Limit
	}
	page, err := h.Service.List(ctx, account, org, cursor, limit)
	if err != nil {
		return nil, shareError(err)
	}
	items := make([]gen.Share, 0, len(page.Shares))
	for _, s := range page.Shares {
		items = append(items, shareOf(s))
	}
	return gen.ListShares200JSONResponse{Items: items, NextCursor: encodeCursor(page.Next)}, nil
}

// ListAuditEntries lists the audit entries of the personal organization, one page.
func (h *Shares) ListAuditEntries(ctx context.Context, request gen.ListAuditEntriesRequestObject) (gen.ListAuditEntriesResponseObject, error) {
	account, org, err := h.actor(ctx)
	if err != nil {
		return nil, err
	}
	cursor, err := decodeCursor(request.Params.Cursor)
	if err != nil {
		return nil, err
	}
	limit := 0
	if request.Params.Limit != nil {
		limit = *request.Params.Limit
	}
	page, err := h.Service.Audit(ctx, account, org, cursor, limit)
	if err != nil {
		return nil, shareError(err)
	}
	items := make([]gen.AuditEntry, 0, len(page.Entries))
	for _, e := range page.Entries {
		items = append(items, auditEntryOf(e, account))
	}
	return gen.ListAuditEntries200JSONResponse{Items: items, NextCursor: encodeCursor(page.Next)}, nil
}

// CreateShare offers a share.
func (h *Shares) CreateShare(ctx context.Context, request gen.CreateShareRequestObject) (gen.CreateShareResponseObject, error) {
	account, org, err := h.actor(ctx)
	if err != nil {
		return nil, err
	}
	s, err := h.Service.OfferSource(ctx, account, org, request.Body.Email, share.Level(request.Body.Level), request.Body.SourceCalendarId)
	// A mail that failed leaves the offer in place. The person can end it and offer again.
	notSent := errors.Is(err, share.ErrNotify)
	if err != nil && !notSent {
		return nil, shareError(err)
	}
	return gen.CreateShare201JSONResponse(createdShareOf(s, !notSent)), nil
}

// AcceptShare accepts an offer by its token.
func (h *Shares) AcceptShare(ctx context.Context, request gen.AcceptShareRequestObject) (gen.AcceptShareResponseObject, error) {
	account, _, err := h.actor(ctx)
	if err != nil {
		return nil, err
	}
	s, err := h.Service.Accept(ctx, account, request.Body.Token)
	if err != nil {
		return nil, shareError(err)
	}
	return gen.AcceptShare200JSONResponse(shareOf(s)), nil
}

// UpdateShare sets a source or changes the level of a share.
func (h *Shares) UpdateShare(ctx context.Context, request gen.UpdateShareRequestObject) (gen.UpdateShareResponseObject, error) {
	account, org, err := h.actor(ctx)
	if err != nil {
		return nil, err
	}
	s, err := h.Service.Change(ctx, account, org, request.Id, (*share.Level)(request.Body.Level), request.Body.SourceCalendarId)
	if err != nil {
		return nil, shareError(err)
	}
	return gen.UpdateShare200JSONResponse(shareOf(s)), nil
}

// EndShare ends a share.
func (h *Shares) EndShare(ctx context.Context, request gen.EndShareRequestObject) (gen.EndShareResponseObject, error) {
	account, org, err := h.actor(ctx)
	if err != nil {
		return nil, err
	}
	if err := h.Service.End(ctx, account, org, request.Id); err != nil {
		return nil, shareError(err)
	}
	return gen.EndShare204Response{}, nil
}

// HideShare removes one closed entry from the caller’s list.
func (h *Shares) HideShare(ctx context.Context, request gen.HideShareRequestObject) (gen.HideShareResponseObject, error) {
	account, org, err := h.actor(ctx)
	if err != nil {
		return nil, err
	}
	if err := h.Service.Hide(ctx, account, org, request.Id); err != nil {
		return nil, shareError(err)
	}
	return gen.HideShare204Response{}, nil
}

// HideEndedShares removes every eligible entry from the caller’s list.
func (h *Shares) HideEndedShares(ctx context.Context, _ gen.HideEndedSharesRequestObject) (gen.HideEndedSharesResponseObject, error) {
	account, org, err := h.actor(ctx)
	if err != nil {
		return nil, err
	}
	if err := h.Service.HideAll(ctx, account, org); err != nil {
		return nil, shareError(err)
	}
	return gen.HideEndedShares204Response{}, nil
}
