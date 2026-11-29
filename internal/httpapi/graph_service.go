// Copyright 2026 Simon Ostendorf
// SPDX-License-Identifier: Elastic-2.0

package httpapi

import (
	"context"
	"errors"
	"log/slog"
	"net/http"

	"github.com/google/uuid"

	"github.com/ostendorf-cloud/govue/api"
)

// This file is the way a process other than the web service reaches the
// graph rules. cmd/calbridge-mcp is the one caller. The rules themselves
// stay in graph.go, as methods the web handlers call too, so the two
// entrances cannot give two answers to one question: see
// docs/adr/0004-the-mcp-server-shares-the-graph-rules-and-starts-with-api-tokens.md.
//
// Every method opens its own Store.WithUser scope for the user it is
// given. The caller has authenticated that user and holds no session, so
// there is no request to resolve one from.

// Topology is the answer of GET /api/v1/graph. The MCP server answers with
// the same fields the web API does.
type Topology = graphResponse

// Edge is one edge of a Topology.
type Edge = edgeResponse

// Grant is one calendar grant.
type Grant = grantResponse

// GrantInput is the body of POST /api/v1/grants.
type GrantInput = createGrantRequest

// EdgeInput names an edge between two existing calendars. It has no
// target to create: that is a provider call, and the MCP server makes none.
type EdgeInput struct {
	SourceCalendarID string
	TargetCalendarID string
	DetailLevel      string
}

// Graph is the graph rules without the web session. It is safe for
// concurrent use.
type Graph struct {
	core *app
}

// NewGraph builds a Graph over a store and a mirror. The mirror is needed
// for its lock and its two notifications, EdgeCreated and
// CredentialRefused. A caller that cannot reach providers passes a mirror
// whose provider methods refuse.
func NewGraph(store Store, mirror Mirror, logger *slog.Logger) (*Graph, error) {
	switch {
	case store == nil:
		return nil, errors.New("httpapi: a graph needs a store")
	case mirror == nil:
		return nil, errors.New("httpapi: a graph needs a mirror")
	case logger == nil:
		return nil, errors.New("httpapi: a graph needs a logger")
	}

	return &Graph{core: &app{store: store, mirror: mirror, logger: logger}}, nil
}

// Topology reads the whole canvas of one user in one scope.
func (g *Graph) Topology(ctx context.Context, userID uuid.UUID) (Topology, error) {
	var body Topology

	err := g.core.store.WithUser(ctx, userID, func(ctx context.Context) error {
		var err error

		body, err = g.core.buildGraph(ctx, userID)

		return err
	})

	return body, err
}

// CreateEdge draws an edge between two calendars that exist. audit runs in
// the transaction of the write, or is nil.
func (g *Graph) CreateEdge(ctx context.Context, userID uuid.UUID, in EdgeInput, audit Audit) (Edge, error) {
	level, err := detailLevelFrom(in.DetailLevel)
	if err != nil {
		return Edge{}, err
	}

	sourceID, err := calendarIDFrom(in.SourceCalendarID)
	if err != nil {
		return Edge{}, err
	}

	if _, err := calendarIDFrom(in.TargetCalendarID); err != nil {
		return Edge{}, err
	}

	created, edgeID, err := g.core.storeEdge(ctx, userID, createEdgeRequest{
		SourceCalendarID: in.SourceCalendarID,
		TargetCalendarID: in.TargetCalendarID,
		DetailLevel:      in.DetailLevel,
	}, sourceID, level, nil, audit)
	if err != nil {
		return Edge{}, err
	}

	g.core.mirror.EdgeCreated(userID, edgeID)

	return created, nil
}

// UpdateEdge changes the detail level of one edge of the user.
func (g *Graph) UpdateEdge(
	ctx context.Context,
	userID uuid.UUID,
	edgeID, detailLevel string,
	audit Audit,
) (Edge, error) {
	id, err := uuid.Parse(edgeID)
	if err != nil {
		return Edge{}, errEdgeNotFound()
	}

	level, err := detailLevelFrom(detailLevel)
	if err != nil {
		return Edge{}, err
	}

	var updated Edge

	err = g.core.store.WithUser(ctx, userID, func(ctx context.Context) error {
		var err error

		updated, err = g.core.updateEdgeLevel(ctx, id, level, audit)

		return err
	})

	return updated, err
}

// CreateGrant shares one calendar of the user with another account.
func (g *Graph) CreateGrant(ctx context.Context, userID uuid.UUID, in GrantInput, audit Audit) (Grant, error) {
	var created Grant

	err := g.core.store.WithUser(ctx, userID, func(ctx context.Context) error {
		var err error

		created, err = g.core.createGrant(ctx, userID, in, audit)

		return err
	})

	return created, err
}

// UpdateGrant changes the maximum detail level of a grant the user gave.
func (g *Graph) UpdateGrant(
	ctx context.Context,
	userID uuid.UUID,
	grantID, maxDetailLevel string,
	audit Audit,
) (Grant, error) {
	var updated Grant

	err := g.core.store.WithUser(ctx, userID, func(ctx context.Context) error {
		var err error

		updated, err = g.core.updateGrant(ctx, userID, grantID, maxDetailLevel, audit)

		return err
	})

	return updated, err
}

// Refusal turns an error the graph rules returned into what a caller may
// tell its own client: an HTTP status, a stable code and a message.
//
// A 5xx collapses to a generic answer, as it does on the web API, except
// the busy answer, which says to try again and carries no cause. The
// message of every other error is one this package wrote for a person.
func Refusal(err error) (status int, code, message string) {
	apiErr := api.AsError(err)

	if apiErr.Status >= http.StatusInternalServerError && apiErr.Code != busyCode {
		return http.StatusInternalServerError, api.CodeInternal, "internal error"
	}

	return apiErr.Status, apiErr.Code, apiErr.Message
}
