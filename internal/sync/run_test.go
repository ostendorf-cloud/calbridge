// Copyright 2026 Simon Ostendorf
// SPDX-License-Identifier: Elastic-2.0

package sync_test

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/ostendorf-cloud/calbridge/internal/provider"
	"github.com/ostendorf-cloud/calbridge/internal/storage"
	"github.com/ostendorf-cloud/calbridge/internal/sync"
)

// addSecondEdge gives the harness's user a second edge between a pair of
// calendars of its own, in providers apart from the first edge's, and
// returns the edge with the two connectors.
func addSecondEdge(t *testing.T, h *harness) (storage.Edge, *fakeConnector, *fakeConnector) {
	t.Helper()

	source := newFakeConnector(defaultSourceCaps)
	target := newFakeConnector(defaultTargetCaps)
	sourceCal := source.AddCalendar(testConnection, provider.Calendar{Name: "Familie", TimeZone: "Europe/Berlin"}).ID
	targetCal := target.AddCalendar(testConnection, provider.Calendar{Name: "Kunde", TimeZone: "Europe/Berlin"}).ID

	edge := h.store.addEdge(storage.Edge{
		UserID:           h.user,
		SourceCalendarID: h.store.addCalendar(h.user, sourceCal, false).ID,
		TargetCalendarID: h.store.addCalendar(h.user, targetCal, false).ID,
		DetailLevel:      storage.DetailLevelFull,
	})

	binding := h.binding
	binding.Edge = edge
	binding.Source = sync.Endpoint{Connector: source, Credential: testCredential(), CalendarID: sourceCal, TimeZone: "Europe/Berlin"}
	binding.Target = sync.Endpoint{Connector: target, Credential: testCredential(), CalendarID: targetCal, TimeZone: "Europe/Berlin"}
	h.binder.add(binding)

	return edge, source, target
}

// outcomes indexes a report's per-edge results by edge id.
func outcomes(t *testing.T, report sync.Report) map[uuid.UUID]error {
	t.Helper()

	out := make(map[uuid.UUID]error, len(report.Edges))
	for _, result := range report.Edges {
		if _, dup := out[result.EdgeID]; dup {
			t.Fatalf("edge %s reported twice", result.EdgeID)
		}
		out[result.EdgeID] = result.Err
	}

	return out
}

func TestEngine_Run_attributesARefusedCredentialToItsEdge(t *testing.T) {
	t.Parallel()

	h := newHarness(t, setup{})
	h.put(meeting("Jour fixe", 4, 9))

	second, source, target := addSecondEdge(t, h)
	source.Put(h.binder.bindings[second.ID].Source.CalendarID, meeting("Elternabend", 5, 18))
	target.RejectWritesAfter(0)

	report, err := h.engine.Run(context.Background(), h.user)
	if !errors.Is(err, provider.ErrCredentialRejected) {
		t.Fatalf("Run() error = %v, want ErrCredentialRejected", err)
	}

	got := outcomes(t, report)
	if len(got) != 2 {
		t.Fatalf("edges reported: got %d, want 2", len(got))
	}

	clean, ok := got[h.binding.Edge.ID]
	if !ok || clean != nil {
		t.Errorf("edge %s: got %v (reported %v), want a clean pass", h.binding.Edge.ID, clean, ok)
	}
	if refusal := got[second.ID]; !errors.Is(refusal, provider.ErrCredentialRejected) {
		t.Errorf("edge %s: got %v, want ErrCredentialRejected", second.ID, refusal)
	}
	if copies := len(h.copies()); copies != 1 {
		t.Errorf("copies of the clean edge: got %d, want 1: the refusal on one edge stopped another", copies)
	}
}

func TestEngine_Run_reportsATornDownEdgeAsClean(t *testing.T) {
	t.Parallel()

	h := newHarness(t, setup{})
	h.store.dropEdge(h.binding.Edge.ID)

	owner := uuid.New()
	sourceRow := h.store.addCalendar(owner, h.sourceCal, false)
	edge := h.store.addEdge(storage.Edge{
		UserID:           h.user,
		SourceCalendarID: sourceRow.ID,
		TargetCalendarID: h.binding.Edge.TargetCalendarID,
		DetailLevel:      storage.DetailLevelFull,
	})
	binding := h.binding
	binding.Edge = edge
	h.binder.add(binding)

	report, err := h.engine.Run(context.Background(), h.user)
	if err != nil {
		t.Fatalf("Run() error = %v", err)
	}

	got := outcomes(t, report)
	if result, ok := got[edge.ID]; !ok || result != nil {
		t.Errorf("edge %s: got %v (reported %v), want a clean pass", edge.ID, result, ok)
	}
	if h.store.hasEdge(edge.ID) {
		t.Error("the edge no grant covers is still stored")
	}
}

func TestEngine_Run_reportsNoEdgeWhenItCannotListThem(t *testing.T) {
	t.Parallel()

	h := newHarness(t, setup{})
	listFailure := errors.New("list edges")

	engine, err := sync.New(sync.Options{
		Scope:     h.store,
		Edges:     failingEdges{EdgeRepository: h.store.Edges(), err: listFailure},
		Calendars: h.store.Calendars(),
		Grants:    h.store.Grants(),
		Mappings:  h.store.Mappings(),
		Binder:    h.binder,
	})
	if err != nil {
		t.Fatalf("build engine: %v", err)
	}

	report, err := engine.Run(context.Background(), h.user)
	if !errors.Is(err, listFailure) {
		t.Fatalf("Run() error = %v, want the list failure", err)
	}
	if len(report.Edges) != 0 {
		t.Errorf("edges reported: got %d, want none", len(report.Edges))
	}
}

// failingEdges is an edge repository whose List fails.
type failingEdges struct {
	storage.EdgeRepository

	err error
}

func (f failingEdges) List(context.Context) ([]storage.Edge, error) { return nil, f.err }

func TestEngine_Run_stopsWhenItsContextEnds(t *testing.T) {
	t.Parallel()

	h := newHarness(t, setup{})
	h.put(meeting("Jour fixe", 4, 9))

	ctx, cancel := context.WithCancel(context.Background())
	cancel()

	report, err := h.engine.Run(ctx, h.user)
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("Run() error = %v, want context.Canceled", err)
	}
	if len(report.Edges) != 0 {
		t.Errorf("edges reported: got %d, want none: the pass ran after its context ended", len(report.Edges))
	}
	if got := len(h.copies()); got != 0 {
		t.Errorf("copies written: got %d, want none", got)
	}
}

// blockingBinder answers only when the context of the call ends.
type blockingBinder struct{}

func (blockingBinder) Bind(ctx context.Context, _ storage.Edge) (sync.Binding, error) {
	<-ctx.Done()

	return sync.Binding{}, ctx.Err()
}

func TestEngine_RunEdge_boundsAPassByTheEdgeTimeout(t *testing.T) {
	t.Parallel()

	h := newHarness(t, setup{})

	engine, err := sync.New(sync.Options{
		Scope:       h.store,
		Edges:       h.store.Edges(),
		Calendars:   h.store.Calendars(),
		Grants:      h.store.Grants(),
		Mappings:    h.store.Mappings(),
		Binder:      blockingBinder{},
		EdgeTimeout: 10 * time.Millisecond,
	})
	if err != nil {
		t.Fatalf("build engine: %v", err)
	}

	_, err = engine.RunEdge(context.Background(), h.binding.Edge)
	if !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("RunEdge() error = %v, want context.DeadlineExceeded", err)
	}
}
