// SPDX-License-Identifier: Elastic-2.0

package httpserver

import (
	"context"
	"errors"

	"github.com/ostendorf-cloud/calbridge/internal/calendar"

	"github.com/google/uuid"

	"github.com/ostendorf-cloud/calbridge/internal/api/gen"
	"github.com/ostendorf-cloud/calbridge/internal/connection"
	"github.com/ostendorf-cloud/calbridge/internal/problem"
	"github.com/ostendorf-cloud/calbridge/internal/projection"
	"github.com/ostendorf-cloud/calbridge/internal/share"
)

// Connections implements the routes of the connections. They act for the personal
// organization of the session.
type Connections struct {
	Service       *connection.Service
	Organizations Organizations
}

func (h *Connections) acting(ctx context.Context) (account, org uuid.UUID, err error) {
	a, ok := AccountFrom(ctx)
	if !ok {
		return uuid.Nil, uuid.Nil, ErrUnauthenticated
	}
	if h == nil || h.Service == nil || h.Organizations == nil {
		return uuid.Nil, uuid.Nil, ErrNotFound
	}
	org, err = h.Organizations.PersonalOrganizationID(ctx, a.ID)
	if err != nil {
		return uuid.Nil, uuid.Nil, ErrInternal.WithCause(err)
	}
	return a.ID, org, nil
}

// connectionError maps the errors of connections to the answers of the contract.
func connectionError(err error) error {
	var invalid *connection.InvalidError
	switch {
	case errors.As(err, &invalid):
		code := gen.InvalidFormat
		if invalid.Reason == connection.ReasonNotUnique {
			code = gen.NotUnique
		}
		return problem.Invalid(problem.Field(invalid.Field, code))
	case errors.Is(err, calendar.ErrGone):
		return ErrCalendarGone
	case errors.Is(err, connection.ErrNotFound):
		return problem.ErrNotFound
	case errors.Is(err, connection.ErrUnavailable):
		return problem.InvalidState("The share needs an accepted offer and a source")
	case errors.Is(err, connection.ErrExists):
		return problem.ErrConnectionExists
	case errors.Is(err, connection.ErrLimit):
		return problem.ErrConnectionLimit
	case errors.Is(err, connection.ErrTargetNotWritable):
		return problem.ErrTargetNotWritable
	case errors.Is(err, connection.ErrEnding):
		return problem.InvalidState("The connection is ending")
	}
	return ErrInternal.WithCause(err)
}

// ListConnections lists the connections of the account, one page.
func (h *Connections) ListConnections(ctx context.Context, request gen.ListConnectionsRequestObject) (gen.ListConnectionsResponseObject, error) {
	account, org, err := h.acting(ctx)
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
	page, err := h.Service.List(ctx, account, org, (*connection.Cursor)(cursor), limit)
	if err != nil {
		return nil, connectionError(err)
	}
	items := make([]gen.Connection, 0, len(page.Connections))
	for _, c := range page.Connections {
		items = append(items, connectionOf(c))
	}
	return gen.ListConnections200JSONResponse{Items: items, NextCursor: encodeCursor((*share.Cursor)(page.Next))}, nil
}

// CreateConnection creates a connection.
func (h *Connections) CreateConnection(ctx context.Context, request gen.CreateConnectionRequestObject) (gen.CreateConnectionResponseObject, error) {
	account, org, err := h.acting(ctx)
	if err != nil {
		return nil, err
	}
	if request.Body == nil {
		return nil, problem.Invalid(problem.Field("body", gen.Required))
	}
	b, err := request.Body.AsLocalConnectionCreate()
	if err != nil {
		return nil, problem.Invalid(problem.Field("body", gen.InvalidFormat))
	}
	shared, err := request.Body.AsSharedConnectionCreate()
	if err != nil {
		return nil, problem.Invalid(problem.Field("body", gen.InvalidFormat))
	}
	in := connection.Create{
		SourceCalendarID: b.SourceCalendarId, TargetCalendarID: b.TargetCalendarId,
		Level: projection.Level(b.Level),
	}
	if shared.ShareId != uuid.Nil {
		in.ShareID = &shared.ShareId
	}
	if b.MaxLevel != nil {
		in.MaxLevel = projection.Level(*b.MaxLevel)
	}
	if b.Rules != nil {
		in.Rules = ruleInputs(*b.Rules)
	}
	c, err := h.Service.Create(ctx, account, org, in)
	if err != nil {
		return nil, connectionError(err)
	}
	return gen.CreateConnection201JSONResponse(detailOf(c)), nil
}

// GetConnection returns a connection with its rules.
func (h *Connections) GetConnection(ctx context.Context, request gen.GetConnectionRequestObject) (gen.GetConnectionResponseObject, error) {
	account, org, err := h.acting(ctx)
	if err != nil {
		return nil, err
	}
	c, err := h.Service.Get(ctx, account, org, request.ConnectionId)
	if err != nil {
		return nil, connectionError(err)
	}
	return gen.GetConnection200JSONResponse(detailOf(c)), nil
}

// UpdateConnection changes the level and the rules of a connection.
func (h *Connections) UpdateConnection(ctx context.Context, request gen.UpdateConnectionRequestObject) (gen.UpdateConnectionResponseObject, error) {
	account, org, err := h.acting(ctx)
	if err != nil {
		return nil, err
	}
	if request.Body == nil {
		return nil, problem.Invalid(problem.Field("body", gen.Required))
	}
	b := *request.Body
	in := connection.Update{Level: (*projection.Level)(b.Level), MaxLevel: (*projection.Level)(b.MaxLevel)}
	if b.Rules != nil {
		rules := ruleInputs(*b.Rules)
		in.Rules = &rules
	}
	c, err := h.Service.Update(ctx, account, org, request.ConnectionId, in)
	if err != nil {
		return nil, connectionError(err)
	}
	return gen.UpdateConnection200JSONResponse(detailOf(c)), nil
}

// DeleteConnection ends a connection.
func (h *Connections) DeleteConnection(ctx context.Context, request gen.DeleteConnectionRequestObject) (gen.DeleteConnectionResponseObject, error) {
	account, org, err := h.acting(ctx)
	if err != nil {
		return nil, err
	}
	keep := request.Params.Copies == gen.Keep
	if err := h.Service.Delete(ctx, account, org, request.ConnectionId, keep); err != nil {
		return nil, connectionError(err)
	}
	return gen.DeleteConnection202Response{}, nil
}

// PauseConnection pauses a connection.
func (h *Connections) PauseConnection(ctx context.Context, request gen.PauseConnectionRequestObject) (gen.PauseConnectionResponseObject, error) {
	account, org, err := h.acting(ctx)
	if err != nil {
		return nil, err
	}
	c, err := h.Service.Pause(ctx, account, org, request.ConnectionId)
	if err != nil {
		return nil, connectionError(err)
	}
	return gen.PauseConnection200JSONResponse(detailOf(c)), nil
}

// ResumeConnection resumes a connection.
func (h *Connections) ResumeConnection(ctx context.Context, request gen.ResumeConnectionRequestObject) (gen.ResumeConnectionResponseObject, error) {
	account, org, err := h.acting(ctx)
	if err != nil {
		return nil, err
	}
	c, err := h.Service.Resume(ctx, account, org, request.ConnectionId)
	if err != nil {
		return nil, connectionError(err)
	}
	return gen.ResumeConnection200JSONResponse(detailOf(c)), nil
}

func ruleInputs(in []gen.ConnectionRuleInput) []connection.RuleInput {
	out := make([]connection.RuleInput, 0, len(in))
	for _, r := range in {
		m := projection.Match{}
		if r.Match.Private != nil {
			m.Private = *r.Match.Private
		}
		if r.Match.AllDay != nil {
			m.AllDay = *r.Match.AllDay
		}
		if r.Match.Weekend != nil {
			m.Weekend = *r.Match.Weekend
		}
		if r.Match.TitleWord != nil {
			m.TitleWord = *r.Match.TitleWord
		}
		out = append(out, connection.RuleInput{ID: r.Id, Match: m, Action: projection.Action(r.Action)})
	}
	return out
}

func matchOf(m projection.Match) gen.ConnectionRuleMatch {
	var out gen.ConnectionRuleMatch
	if m.Private {
		out.Private = &m.Private
	}
	if m.AllDay {
		out.AllDay = &m.AllDay
	}
	if m.Weekend {
		out.Weekend = &m.Weekend
	}
	if m.TitleWord != "" {
		out.TitleWord = &m.TitleWord
	}
	return out
}

func connectionOf(c connection.Connection) gen.Connection {
	status := gen.ConnectionStatus{
		CopiesSynced: c.CopiesSynced, CopiesNeedsAttention: c.CopiesNeedsAttention,
		LastRunAt: c.LastRunAt, LastSyncedAt: c.LastSyncedAt, NextRunAt: c.NextRunAt,
	}
	if c.ErrorCode != "" {
		e := gen.ConnectionError{Code: gen.ConnectionErrorCode(c.ErrorCode)}
		if c.ErrorSide != "" {
			side := gen.ConnectionSide(c.ErrorSide)
			e.Calendar = &side
		}
		status.Error = &e
	}
	out := gen.Connection{
		Id: c.ID, SourceCalendarId: &c.SourceCalendarID, TargetCalendarId: c.TargetCalendarID,
		Level: gen.ConnectionLevel(c.Level), MaxLevel: gen.ConnectionLevel(c.MaxLevel),
		State: gen.ConnectionState(c.State), KeepCopies: c.KeepCopies, Status: status, UpdatedAt: c.UpdatedAt,
	}
	if c.ShareID != nil {
		out.SourceCalendarId = nil
		out.ShareId = c.ShareID
		out.ShareLabel = &c.ShareLabel
		out.Trouble = &c.Trouble
	}
	return out
}

func detailOf(c connection.Connection) gen.ConnectionDetail {
	base := connectionOf(c)
	rules := make([]gen.ConnectionRule, 0, len(c.Rules))
	for i, r := range c.Rules {
		rules = append(rules, gen.ConnectionRule{
			Id: r.ID, Position: i, Match: matchOf(r.Match), Action: gen.ConnectionRuleAction(r.Action),
		})
	}
	return gen.ConnectionDetail{
		ShareId: base.ShareId, ShareLabel: base.ShareLabel, Trouble: base.Trouble, Id: base.Id, SourceCalendarId: base.SourceCalendarId, TargetCalendarId: base.TargetCalendarId,
		Level: base.Level, MaxLevel: base.MaxLevel, State: base.State, KeepCopies: base.KeepCopies,
		Status: base.Status, UpdatedAt: base.UpdatedAt, Rules: rules,
	}
}
