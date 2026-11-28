// Copyright 2026 Simon Ostendorf
// SPDX-License-Identifier: Elastic-2.0

package sync_test

import (
	"context"
	"testing"

	"github.com/google/uuid"

	"github.com/ostendorf-cloud/calbridge/internal/provider"
	"github.com/ostendorf-cloud/calbridge/internal/storage"
	"github.com/ostendorf-cloud/calbridge/internal/sync"
)

// holdsCalendar reports whether the connector still lists the calendar.
func holdsCalendar(t *testing.T, c *fakeConnector, calendarID string) bool {
	t.Helper()

	calendars, err := c.Calendars(context.Background(), testCredential())
	if err != nil {
		t.Fatalf("list calendars: %v", err)
	}

	for _, calendar := range calendars {
		if calendar.ID == calendarID {
			return true
		}
	}

	return false
}

// writingIntoTheTarget is a second edge copying a calendar of its own into
// the managed calendar the harness edge writes into.
func writingIntoTheTarget(t *testing.T, h *harness) sync.Binding {
	t.Helper()

	cal := h.source.AddCalendar(testConnection, provider.Calendar{Name: "Zweitkalender", TimeZone: "Europe/Berlin"}).ID
	row := h.store.addCalendar(h.user, cal, false)
	binding := sync.Binding{
		Edge: h.store.addEdge(storage.Edge{
			UserID:           h.user,
			SourceCalendarID: row.ID,
			TargetCalendarID: h.binding.Edge.TargetCalendarID,
			DetailLevel:      storage.DetailLevelFull,
		}),
		Mask:   mustMask(t, storage.DetailLevelFull),
		Source: sync.Endpoint{Connector: h.source, Credential: testCredential(), CalendarID: cal, TimeZone: "Europe/Berlin"},
		Target: h.binding.Target,
	}
	h.binder.add(binding)
	h.source.Put(cal, meeting("Zweiter Termin", 9, 10))

	return binding
}

// readingFromTheTarget is a second edge copying the managed calendar the
// harness edge writes into onward to a calendar of its own.
func readingFromTheTarget(t *testing.T, h *harness) sync.Binding {
	t.Helper()

	onward := newFakeConnector(defaultTargetCaps)
	cal := onward.AddCalendar(testConnection, provider.Calendar{Name: "Weiter", TimeZone: "Europe/Berlin"}).ID
	row := h.store.addCalendar(h.user, cal, false)
	binding := sync.Binding{
		Edge: h.store.addEdge(storage.Edge{
			UserID:           h.user,
			SourceCalendarID: h.binding.Edge.TargetCalendarID,
			TargetCalendarID: row.ID,
			DetailLevel:      storage.DetailLevelFull,
		}),
		Mask:   mustMask(t, storage.DetailLevelFull),
		Source: h.binding.Target,
		Target: sync.Endpoint{Connector: onward, Credential: testCredential(), CalendarID: cal, TimeZone: "Europe/Berlin"},
	}
	h.binder.add(binding)

	return binding
}

func TestEngine_DeleteEdge_keepsAManagedCalendarAnotherEdgeUses(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name   string
		second func(t *testing.T, h *harness) sync.Binding
	}{
		{name: "another edge writes into it", second: writingIntoTheTarget},
		{name: "another edge reads from it", second: readingFromTheTarget},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			h := newHarness(t, setup{managed: true})
			h.put(meeting("Jour fixe", 4, 9))
			h.reconcile()

			second := tt.second(t, h)
			if _, err := h.engine.Reconcile(context.Background(), second); err != nil {
				t.Fatalf("reconcile the second edge: %v", err)
			}

			report, err := h.engine.DeleteEdge(context.Background(), h.binding)
			if err != nil {
				t.Fatalf("delete the first edge: %v", err)
			}

			if report.CalendarDeleted {
				t.Fatal("the first deletion reported the managed calendar as removed while another edge uses it")
			}
			if !holdsCalendar(t, h.target, h.targetCal) {
				t.Fatal("the first deletion removed a managed calendar another edge still uses")
			}
			if got := len(h.copies()); got != 0 {
				t.Fatalf("copies of the deleted edge left in the calendar: got %d, want none", got)
			}
		})
	}
}

func TestEngine_DeleteEdge_removesTheSharedManagedCalendarWithTheLastWriter(t *testing.T) {
	t.Parallel()

	h := newHarness(t, setup{managed: true})
	h.put(meeting("Jour fixe", 4, 9))
	h.reconcile()

	second := writingIntoTheTarget(t, h)
	if _, err := h.engine.Reconcile(context.Background(), second); err != nil {
		t.Fatalf("reconcile the second edge: %v", err)
	}

	if _, err := h.engine.DeleteEdge(context.Background(), h.binding); err != nil {
		t.Fatalf("delete the first edge: %v", err)
	}

	report, err := h.engine.DeleteEdge(context.Background(), second)
	if err != nil {
		t.Fatalf("delete the second edge: %v", err)
	}

	if !report.CalendarDeleted {
		t.Fatal("the last deletion kept the managed calendar no edge uses")
	}
	if holdsCalendar(t, h.target, h.targetCal) {
		t.Fatal("the managed calendar outlived its last edge")
	}
}

func TestEngine_DeleteEdge_removesAManagedCalendarWithTheLastEdgeWhicheverItIs(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name string
		// readerFirst is whether the edge reading the calendar goes before
		// the edge writing into it.
		readerFirst bool
	}{
		{name: "the writer goes last", readerFirst: true},
		{name: "the reader goes last", readerFirst: false},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			h := newHarness(t, setup{managed: true})
			h.put(meeting("Jour fixe", 4, 9))
			h.reconcile()

			reader := readingFromTheTarget(t, h)
			if _, err := h.engine.Reconcile(context.Background(), reader); err != nil {
				t.Fatalf("reconcile the reader edge: %v", err)
			}

			first, last := h.binding, reader
			if tt.readerFirst {
				first, last = reader, h.binding
			}

			kept, err := h.engine.DeleteEdge(context.Background(), first)
			if err != nil {
				t.Fatalf("delete the first edge: %v", err)
			}
			if kept.CalendarDeleted || !holdsCalendar(t, h.target, h.targetCal) {
				t.Fatal("the first deletion removed a managed calendar the other edge still names")
			}

			report, err := h.engine.DeleteEdge(context.Background(), last)
			if err != nil {
				t.Fatalf("delete the last edge: %v", err)
			}
			if !report.CalendarDeleted {
				t.Fatal("the last deletion kept the managed calendar no edge names")
			}
			if holdsCalendar(t, h.target, h.targetCal) {
				t.Fatal("the managed calendar outlived its last edge")
			}
		})
	}
}

func TestEngine_DeleteEdge_neverRemovesACalendarCalbridgeDidNotCreate(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name        string
		readerFirst bool
	}{
		{name: "the writer goes last", readerFirst: true},
		{name: "the reader goes last", readerFirst: false},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			h := newHarness(t, setup{managed: false})
			h.put(meeting("Jour fixe", 4, 9))
			h.reconcile()

			reader := readingFromTheTarget(t, h)
			if _, err := h.engine.Reconcile(context.Background(), reader); err != nil {
				t.Fatalf("reconcile the reader edge: %v", err)
			}

			order := []sync.Binding{h.binding, reader}
			if tt.readerFirst {
				order = []sync.Binding{reader, h.binding}
			}

			for _, binding := range order {
				report, err := h.engine.DeleteEdge(context.Background(), binding)
				if err != nil {
					t.Fatalf("delete edge %s: %v", binding.Edge.ID, err)
				}
				if report.CalendarDeleted {
					t.Fatalf("the deletion of edge %s reported a calendar calbridge did not create as removed", binding.Edge.ID)
				}
			}

			if !holdsCalendar(t, h.target, h.targetCal) {
				t.Fatal("a calendar calbridge did not create was removed")
			}
		})
	}
}

func TestEngine_DeleteEdge_keepsTheCopiesOfTheEdgeThatStays(t *testing.T) {
	t.Parallel()

	h := newHarness(t, setup{managed: true})
	h.put(meeting("Jour fixe", 4, 9))
	h.reconcile()

	second := writingIntoTheTarget(t, h)
	if _, err := h.engine.Reconcile(context.Background(), second); err != nil {
		t.Fatalf("reconcile the second edge: %v", err)
	}

	if _, err := h.engine.DeleteEdge(context.Background(), h.binding); err != nil {
		t.Fatalf("delete the first edge: %v", err)
	}

	var kept int
	for _, event := range h.target.Events(h.targetCal) {
		if sync.WrittenBy(event, second.Edge.ID) {
			kept++
		}
	}
	if kept != 1 {
		t.Fatalf("copies of the remaining edge in the shared calendar: got %d, want 1", kept)
	}
}

// granteeWritingIntoTheTarget is an edge of another user, a grantee, that
// writes into the managed calendar the harness edge writes into. The edge
// row belongs to the grantee, so the harness user's scope cannot see it.
func granteeWritingIntoTheTarget(t *testing.T, h *harness) sync.Binding {
	t.Helper()

	grantee := uuid.New()
	cal := h.source.AddCalendar(testConnection, provider.Calendar{Name: "Gastkalender", TimeZone: "Europe/Berlin"}).ID
	row := h.store.addCalendar(grantee, cal, false)
	binding := sync.Binding{
		Edge: h.store.addEdge(storage.Edge{
			UserID:           grantee,
			SourceCalendarID: row.ID,
			TargetCalendarID: h.binding.Edge.TargetCalendarID,
			DetailLevel:      storage.DetailLevelFull,
		}),
		Mask:   mustMask(t, storage.DetailLevelFull),
		Source: sync.Endpoint{Connector: h.source, Credential: testCredential(), CalendarID: cal, TimeZone: "Europe/Berlin"},
		Target: h.binding.Target,
	}
	h.binder.add(binding)
	h.source.Put(cal, meeting("Gasttermin", 9, 10))

	return binding
}

// granteeReadingFromTheTarget is an edge of another user, a grantee, that
// reads the managed calendar the harness edge writes into and copies it
// onward into a calendar of their own.
func granteeReadingFromTheTarget(t *testing.T, h *harness) sync.Binding {
	t.Helper()

	grantee := uuid.New()
	onward := newFakeConnector(defaultTargetCaps)
	cal := onward.AddCalendar(testConnection, provider.Calendar{Name: "Weiter", TimeZone: "Europe/Berlin"}).ID
	row := h.store.addCalendar(grantee, cal, false)
	binding := sync.Binding{
		Edge: h.store.addEdge(storage.Edge{
			UserID:           grantee,
			SourceCalendarID: h.binding.Edge.TargetCalendarID,
			TargetCalendarID: row.ID,
			DetailLevel:      storage.DetailLevelFull,
		}),
		Mask:   mustMask(t, storage.DetailLevelFull),
		Source: h.binding.Target,
		Target: sync.Endpoint{Connector: onward, Credential: testCredential(), CalendarID: cal, TimeZone: "Europe/Berlin"},
	}
	h.binder.add(binding)

	return binding
}

func TestEngine_DeleteEdge_keepsAManagedCalendarAnEdgeOfAnotherUserUses(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name   string
		second func(t *testing.T, h *harness) sync.Binding
		// firstIsOwner is whether the harness edge, the owner's, is the
		// one torn down first.
		firstIsOwner bool
	}{
		{name: "owner's teardown, grantee's edge writes into it", second: granteeWritingIntoTheTarget, firstIsOwner: true},
		{name: "owner's teardown, grantee's edge reads from it", second: granteeReadingFromTheTarget, firstIsOwner: true},
		{name: "grantee's teardown, owner's edge writes into it", second: granteeWritingIntoTheTarget, firstIsOwner: false},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			h := newHarness(t, setup{managed: true})
			h.put(meeting("Jour fixe", 4, 9))
			h.reconcile()

			second := tt.second(t, h)
			if _, err := h.engine.Reconcile(context.Background(), second); err != nil {
				t.Fatalf("reconcile the grantee's edge: %v", err)
			}

			first := h.binding
			if !tt.firstIsOwner {
				first = second
			}

			report, err := h.engine.DeleteEdge(context.Background(), first)
			if err != nil {
				t.Fatalf("delete the first edge: %v", err)
			}

			if report.CalendarDeleted {
				t.Fatal("the teardown reported the managed calendar as removed while an edge of another user uses it")
			}
			if !holdsCalendar(t, h.target, h.targetCal) {
				t.Fatal("the teardown removed a managed calendar an edge of another user still uses")
			}
		})
	}
}

func TestEngine_DeleteEdge_removesTheManagedCalendarWithTheLastEdgeOfAnotherUser(t *testing.T) {
	t.Parallel()

	h := newHarness(t, setup{managed: true})
	h.put(meeting("Jour fixe", 4, 9))
	h.reconcile()

	second := granteeWritingIntoTheTarget(t, h)
	if _, err := h.engine.Reconcile(context.Background(), second); err != nil {
		t.Fatalf("reconcile the grantee's edge: %v", err)
	}

	if _, err := h.engine.DeleteEdge(context.Background(), h.binding); err != nil {
		t.Fatalf("delete the owner's edge: %v", err)
	}

	report, err := h.engine.DeleteEdge(context.Background(), second)
	if err != nil {
		t.Fatalf("delete the grantee's edge: %v", err)
	}

	if !report.CalendarDeleted {
		t.Fatal("the last deletion kept the managed calendar no edge uses")
	}
	if holdsCalendar(t, h.target, h.targetCal) {
		t.Fatal("the managed calendar outlived the last edge of either user")
	}
}
