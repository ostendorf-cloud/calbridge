// Copyright 2026 Simon Ostendorf
// SPDX-License-Identifier: Elastic-2.0

package httpapi_test

import (
	"context"
	"errors"
	"log/slog"
	"net/http"
	"testing"

	"github.com/google/uuid"

	"github.com/ostendorf-cloud/calbridge/internal/httpapi"
	"github.com/ostendorf-cloud/calbridge/internal/storage"
	"github.com/ostendorf-cloud/calbridge/internal/storage/storagetest"
)

// graphFixture is a Graph over the in-memory store with two users who
// each own one calendar, and the mirror it was built with.
type graphFixture struct {
	graph  *httpapi.Graph
	store  *storagetest.Store
	mirror *fakeMirror

	owner, other                 storage.User
	ownerCalendar, otherCalendar storage.Calendar
	ownerSecond                  storage.Calendar
}

func newGraphFixture(t *testing.T) graphFixture {
	t.Helper()

	store := storagetest.NewStore()
	mirror := &fakeMirror{store: store}

	graph, err := httpapi.NewGraph(store, mirror, slog.New(slog.DiscardHandler))
	if err != nil {
		t.Fatalf("NewGraph() error = %v", err)
	}

	newUser := func(email string) storage.User {
		user, err := store.Users().Create(t.Context(), storage.User{Email: email, Status: storage.UserStatusActive})
		if err != nil {
			t.Fatalf("create %s: %v", email, err)
		}

		return user
	}

	f := graphFixture{graph: graph, store: store, mirror: mirror}
	f.owner = newUser(testEmail)
	f.other = newUser(testOtherEmail)

	_, f.ownerCalendar = seedAccountCalendar(t, store, f.owner.ID, "Work Google", "Work")
	_, f.ownerSecond = seedAccountCalendar(t, store, f.owner.ID, "Home Google", "Home")
	_, f.otherCalendar = seedAccountCalendar(t, store, f.other.ID, "Private Google", "Private")

	return f
}

// refusalOf is what a caller of the graph may observe about a failure.
func refusalOf(t *testing.T, err error) refusal {
	t.Helper()

	if err == nil {
		t.Fatal("got no error, want a refusal")
	}

	status, code, message := httpapi.Refusal(err)

	return refusal{status: status, code: code, message: message}
}

func TestNewGraphRefusesAMissingDependency(t *testing.T) {
	t.Parallel()

	logger := slog.New(slog.DiscardHandler)
	store := storagetest.NewStore()

	tests := []struct {
		name   string
		store  httpapi.Store
		mirror httpapi.Mirror
		logger *slog.Logger
	}{
		{"no store", nil, &fakeMirror{}, logger},
		{"no mirror", store, nil, logger},
		{"no logger", store, &fakeMirror{}, nil},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			t.Parallel()

			if _, err := httpapi.NewGraph(test.store, test.mirror, test.logger); err == nil {
				t.Fatal("NewGraph() error = nil, want a refusal")
			}
		})
	}
}

func TestGraphTopologyShowsOnlyTheUsersOwnRows(t *testing.T) {
	serial(t)

	f := newGraphFixture(t)

	topology, err := f.graph.Topology(t.Context(), f.owner.ID)
	if err != nil {
		t.Fatalf("Topology() error = %v", err)
	}

	if len(topology.Calendars) != 2 {
		t.Fatalf("calendars = %d, want the owner's two", len(topology.Calendars))
	}

	for _, calendar := range topology.Calendars {
		if calendar.ID == f.otherCalendar.ID.String() {
			t.Fatal("the topology carries another user's calendar")
		}
	}

	if len(topology.DetailLevels) != 3 {
		t.Fatalf("detail levels = %d, want the three presets", len(topology.DetailLevels))
	}
}

func TestGraphCreateEdgeRecordsTheAuditRowAndQueuesTheEdge(t *testing.T) {
	serial(t)

	f := newGraphFixture(t)

	var (
		gotAction  storage.MCPAuditAction
		gotSubject uuid.UUID
	)

	edge, err := f.graph.CreateEdge(t.Context(), f.owner.ID, httpapi.EdgeInput{
		SourceCalendarID: f.ownerCalendar.ID.String(),
		TargetCalendarID: f.ownerSecond.ID.String(),
		DetailLevel:      string(storage.DetailLevelTitleTime),
	}, func(_ context.Context, action storage.MCPAuditAction, subject uuid.UUID) error {
		gotAction, gotSubject = action, subject

		return nil
	})
	if err != nil {
		t.Fatalf("CreateEdge() error = %v", err)
	}

	if gotAction != storage.MCPAuditActionCreateEdge || gotSubject.String() != edge.ID {
		t.Errorf("audit = (%q, %s), want (%q, %s)", gotAction, gotSubject, storage.MCPAuditActionCreateEdge, edge.ID)
	}

	if len(f.mirror.queued) != 1 || f.mirror.queued[0].String() != edge.ID {
		t.Errorf("queued edges = %v, want the new edge", f.mirror.queued)
	}
}

func TestGraphCreateEdgeRollsBackWhenTheAuditRowFails(t *testing.T) {
	serial(t)

	f := newGraphFixture(t)

	failure := errors.New("the audit table is gone")

	_, err := f.graph.CreateEdge(t.Context(), f.owner.ID, httpapi.EdgeInput{
		SourceCalendarID: f.ownerCalendar.ID.String(),
		TargetCalendarID: f.ownerSecond.ID.String(),
		DetailLevel:      string(storage.DetailLevelFull),
	}, func(context.Context, storage.MCPAuditAction, uuid.UUID) error { return failure })
	if !errors.Is(err, failure) {
		t.Fatalf("CreateEdge() error = %v, want the audit failure", err)
	}

	if status, _, _ := httpapi.Refusal(err); status != http.StatusInternalServerError {
		t.Errorf("an audit failure answers %d, want %d", status, http.StatusInternalServerError)
	}

	if len(f.mirror.queued) != 0 {
		t.Errorf("queued edges = %v, want none for a change that failed", f.mirror.queued)
	}
}

// TestGraphRefusesAMissingRowAndARowOfSomeoneElseIdentically is the
// property docs/calbridge-mcp.md promises every tool: the answer for an
// id that was never there and for an id under another account is the
// same status, code and message.
func TestGraphRefusesAMissingRowAndARowOfSomeoneElseIdentically(t *testing.T) {
	serial(t)

	f := newGraphFixture(t)

	_, otherSecond := seedAccountCalendar(t, f.store, f.other.ID, "Other Home Google", "Other Home")

	var otherEdge storage.Edge

	if err := f.store.WithUser(t.Context(), f.other.ID, func(ctx context.Context) error {
		var err error

		otherEdge, err = f.store.Edges().Create(ctx, storage.Edge{
			UserID:           f.other.ID,
			SourceCalendarID: f.otherCalendar.ID,
			TargetCalendarID: otherSecond.ID,
			DetailLevel:      storage.DetailLevelFull,
		})

		return err
	}); err != nil {
		t.Fatalf("seed the other user's edge: %v", err)
	}

	foreignCalendar := f.otherCalendar.ID.String()
	missing := uuid.NewString()

	ownLevel := string(storage.DetailLevelBusyBlock)

	tests := []struct {
		name string
		call func(id string) error
	}{
		{"edge source", func(id string) error {
			_, err := f.graph.CreateEdge(t.Context(), f.owner.ID, httpapi.EdgeInput{
				SourceCalendarID: id, TargetCalendarID: f.ownerSecond.ID.String(), DetailLevel: ownLevel,
			}, nil)

			return err
		}},
		{"edge target", func(id string) error {
			_, err := f.graph.CreateEdge(t.Context(), f.owner.ID, httpapi.EdgeInput{
				SourceCalendarID: f.ownerCalendar.ID.String(), TargetCalendarID: id, DetailLevel: ownLevel,
			}, nil)

			return err
		}},
		{"grant calendar", func(id string) error {
			_, err := f.graph.CreateGrant(t.Context(), f.owner.ID, httpapi.GrantInput{
				GranteeEmail: testOtherEmail, CalendarID: id, MaxDetailLevel: ownLevel,
			}, nil)

			return err
		}},
		{"an unparseable calendar id", func(string) error {
			_, err := f.graph.CreateGrant(t.Context(), f.owner.ID, httpapi.GrantInput{
				GranteeEmail: testOtherEmail, CalendarID: "not-a-uuid", MaxDetailLevel: ownLevel,
			}, nil)

			return err
		}},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			hidden := refusalOf(t, test.call(foreignCalendar))
			never := refusalOf(t, test.call(missing))

			if hidden != never {
				t.Fatalf("a hidden id answers %+v and a missing id answers %+v, want one answer", hidden, never)
			}

			if hidden.status != http.StatusNotFound {
				t.Errorf("status = %d, want %d", hidden.status, http.StatusNotFound)
			}
		})
	}

	t.Run("edge update", func(t *testing.T) {
		hidden := refusalOf(t, updateErr(t, f, otherEdge.ID.String(), ownLevel))
		never := refusalOf(t, updateErr(t, f, missing, ownLevel))
		garbled := refusalOf(t, updateErr(t, f, "not-a-uuid", ownLevel))

		if hidden != never || never != garbled {
			t.Fatalf("answers differ: hidden %+v, missing %+v, unparseable %+v", hidden, never, garbled)
		}

		if hidden.status != http.StatusNotFound {
			t.Errorf("status = %d, want %d", hidden.status, http.StatusNotFound)
		}
	})
}

func updateErr(t *testing.T, f graphFixture, edgeID, level string) error {
	t.Helper()

	_, err := f.graph.UpdateEdge(t.Context(), f.owner.ID, edgeID, level, nil)

	return err
}

func TestGraphHoldsAnAgentToTheGrantItWasGiven(t *testing.T) {
	serial(t)

	f := newGraphFixture(t)

	// The other user shares their calendar with the owner at busy_block.
	if err := f.store.WithUser(t.Context(), f.other.ID, func(ctx context.Context) error {
		_, err := f.store.CalendarGrants().Create(ctx, storage.CalendarGrant{
			OwnerUserID:    f.other.ID,
			GranteeUserID:  f.owner.ID,
			CalendarID:     f.otherCalendar.ID,
			MaxDetailLevel: storage.DetailLevelBusyBlock,
		})

		return err
	}); err != nil {
		t.Fatalf("seed the grant: %v", err)
	}

	create := func(level storage.DetailLevel) error {
		_, err := f.graph.CreateEdge(t.Context(), f.owner.ID, httpapi.EdgeInput{
			SourceCalendarID: f.otherCalendar.ID.String(),
			TargetCalendarID: f.ownerCalendar.ID.String(),
			DetailLevel:      string(level),
		}, nil)

		return err
	}

	for _, level := range []storage.DetailLevel{storage.DetailLevelFull, storage.DetailLevelTitleTime} {
		got := refusalOf(t, create(level))
		if got.status != http.StatusForbidden || got.code != "permission_denied" {
			t.Errorf("an edge at %q answers %+v, want a 403 permission_denied", level, got)
		}
	}

	if err := create(storage.DetailLevelBusyBlock); err != nil {
		t.Fatalf("an edge inside the grant: %v", err)
	}

	// Widening the stored edge is the same refusal.
	edges, err := f.graph.Topology(t.Context(), f.owner.ID)
	if err != nil || len(edges.Edges) != 1 {
		t.Fatalf("Topology() = %+v, %v, want the one edge", edges.Edges, err)
	}

	_, err = f.graph.UpdateEdge(t.Context(), f.owner.ID, edges.Edges[0].ID, string(storage.DetailLevelFull), nil)
	if got := refusalOf(t, err); got.status != http.StatusForbidden || got.code != "permission_denied" {
		t.Errorf("widening an edge answers %+v, want a 403 permission_denied", got)
	}
}

func TestGraphCreateGrantRecordsTheAuditRow(t *testing.T) {
	serial(t)

	f := newGraphFixture(t)

	var gotAction storage.MCPAuditAction

	grant, err := f.graph.CreateGrant(t.Context(), f.owner.ID, httpapi.GrantInput{
		GranteeEmail:   testOtherEmail,
		CalendarID:     f.ownerCalendar.ID.String(),
		MaxDetailLevel: string(storage.DetailLevelTitleTime),
	}, func(_ context.Context, action storage.MCPAuditAction, subject uuid.UUID) error {
		gotAction = action

		if subject.String() == "" || subject == uuid.Nil {
			t.Error("the audit subject is empty")
		}

		return nil
	})
	if err != nil {
		t.Fatalf("CreateGrant() error = %v", err)
	}

	if gotAction != storage.MCPAuditActionCreateGrant || grant.ID == "" {
		t.Errorf("audit action = %q, grant id = %q", gotAction, grant.ID)
	}

	_, err = f.graph.CreateGrant(t.Context(), f.owner.ID, httpapi.GrantInput{
		GranteeEmail:   testOtherEmail,
		CalendarID:     f.ownerCalendar.ID.String(),
		MaxDetailLevel: string(storage.DetailLevelTitleTime),
	}, nil)
	if got := refusalOf(t, err); got.status != http.StatusConflict {
		t.Errorf("a second identical grant answers %d, want %d", got.status, http.StatusConflict)
	}
}

func TestGraphUpdateGrant(t *testing.T) {
	serial(t)

	f := newGraphFixture(t)

	grant, err := f.graph.CreateGrant(t.Context(), f.owner.ID, httpapi.GrantInput{
		GranteeEmail:   testOtherEmail,
		CalendarID:     f.ownerCalendar.ID.String(),
		MaxDetailLevel: string(storage.DetailLevelFull),
	}, nil)
	if err != nil {
		t.Fatalf("CreateGrant() error = %v", err)
	}

	t.Run("the owner changes the level and the audit row names the grant", func(t *testing.T) {
		var (
			gotAction  storage.MCPAuditAction
			gotSubject uuid.UUID
		)

		got, err := f.graph.UpdateGrant(t.Context(), f.owner.ID, grant.ID, string(storage.DetailLevelBusyBlock),
			func(_ context.Context, action storage.MCPAuditAction, subject uuid.UUID) error {
				gotAction, gotSubject = action, subject

				return nil
			})
		if err != nil {
			t.Fatalf("UpdateGrant() error = %v", err)
		}

		if got.ID != grant.ID || got.MaxDetailLevel != string(storage.DetailLevelBusyBlock) {
			t.Errorf("UpdateGrant() = %+v, want the same grant at busy_block", got)
		}

		if gotAction != storage.MCPAuditActionUpdateGrant || gotSubject.String() != grant.ID {
			t.Errorf("audit = %q on %s, want update_grant on %s", gotAction, gotSubject, grant.ID)
		}

		topology, err := f.graph.Topology(t.Context(), f.owner.ID)
		if err != nil {
			t.Fatalf("Topology() error = %v", err)
		}

		if len(topology.Grants.Given) != 1 || topology.Grants.Given[0].MaxDetailLevel != string(storage.DetailLevelBusyBlock) {
			t.Errorf("given grants = %+v, want one at busy_block", topology.Grants.Given)
		}
	})

	// The in-memory store has no transaction, so the roll back itself is
	// the real store's property. This pins that the failure is returned,
	// which is what makes the real transaction roll back.
	t.Run("a failed audit write fails the change", func(t *testing.T) {
		failure := errors.New("the audit table is gone")

		_, err := f.graph.UpdateGrant(t.Context(), f.owner.ID, grant.ID, string(storage.DetailLevelFull),
			func(context.Context, storage.MCPAuditAction, uuid.UUID) error { return failure })
		if !errors.Is(err, failure) {
			t.Fatalf("UpdateGrant() error = %v, want the audit failure", err)
		}
	})

	t.Run("the grantee may not change it", func(t *testing.T) {
		_, err := f.graph.UpdateGrant(t.Context(), f.other.ID, grant.ID, string(storage.DetailLevelFull), nil)
		if got := refusalOf(t, err); got.status != http.StatusForbidden || got.code != "permission_denied" {
			t.Errorf("a grantee answers %+v, want a 403 permission_denied", got)
		}
	})

	t.Run("a missing, foreign and unparseable id are one answer", func(t *testing.T) {
		ownLevel := string(storage.DetailLevelFull)

		call := func(userID uuid.UUID, id string) refusal {
			_, err := f.graph.UpdateGrant(t.Context(), userID, id, ownLevel, nil)

			return refusalOf(t, err)
		}

		// A user with no part in the grant sees no row at all.
		stranger, err := f.store.Users().Create(t.Context(), storage.User{Email: "stranger@example.com", Status: storage.UserStatusActive})
		if err != nil {
			t.Fatalf("create a stranger: %v", err)
		}

		hidden := call(stranger.ID, grant.ID)
		never := call(stranger.ID, uuid.NewString())
		garbled := call(stranger.ID, "not-a-uuid")

		if hidden != never || never != garbled {
			t.Fatalf("answers differ: hidden %+v, missing %+v, unparseable %+v", hidden, never, garbled)
		}

		if hidden.status != http.StatusNotFound {
			t.Errorf("status = %d, want %d", hidden.status, http.StatusNotFound)
		}
	})

	t.Run("a level that is not one is refused", func(t *testing.T) {
		_, err := f.graph.UpdateGrant(t.Context(), f.owner.ID, grant.ID, "everything", nil)
		if got := refusalOf(t, err); got.status != http.StatusBadRequest {
			t.Errorf("an unknown level answers %+v, want 400", got)
		}
	})
}

func TestRefusalCollapsesAServerFaultButNotTheBusyAnswer(t *testing.T) {
	t.Parallel()

	status, code, message := httpapi.Refusal(errors.New("dial tcp 10.0.0.7:5432: connection refused"))
	if status != http.StatusInternalServerError || code != "internal" || message != "internal error" {
		t.Fatalf("Refusal() = %d %q %q, want a generic 500", status, code, message)
	}

	f := newGraphFixture(t)
	f.mirror.lockErr = errors.New("lock wait ended")

	_, err := f.graph.CreateEdge(t.Context(), f.owner.ID, httpapi.EdgeInput{
		SourceCalendarID: f.ownerCalendar.ID.String(),
		TargetCalendarID: f.ownerSecond.ID.String(),
		DetailLevel:      string(storage.DetailLevelFull),
	}, nil)

	got := refusalOf(t, err)
	if got.status != http.StatusServiceUnavailable || got.code != "busy" {
		t.Fatalf("a busy lock answers %+v, want a 503 busy", got)
	}
}
