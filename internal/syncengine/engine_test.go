// SPDX-License-Identifier: Elastic-2.0

package syncengine_test

import (
	"context"
	"fmt"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/google/go-cmp/cmp"
	"github.com/google/uuid"

	"github.com/ostendorf-cloud/calbridge/internal/connector"
	"github.com/ostendorf-cloud/calbridge/internal/projection"
	"github.com/ostendorf-cloud/calbridge/internal/syncengine"
)

func TestAtoB(t *testing.T) {
	t.Parallel()

	h := newHarness(t)
	conn := h.connect("A", "B", syncengine.LevelDetails)
	h.w.put("A", timed("e1", "Planning", 1))

	res := h.pass(conn)
	if res.Created != 1 {
		t.Errorf("first pass = %+v, want one create", res)
	}
	copies := h.w.copies("B")
	if len(copies) != 1 {
		t.Fatalf("B holds %d copies, want 1", len(copies))
	}
	rows := h.store.rowsOf(conn)
	if len(rows) != 1 || rows[0].Key != "e1" || rows[0].TargetEventID != copies[0].ID || copies[0].Marker != rows[0].ID.String() {
		t.Fatalf("rows = %+v, copies = %+v", rows, copies)
	}
	if copies[0].Title != "Planning" || !copies[0].Start.Equal(h.w.events("A")[0].Start) {
		t.Errorf("copy = %+v", copies[0])
	}

	t.Run("an unchanged second pass writes nothing", func(t *testing.T) {
		before := h.w.writes()
		if res := h.pass(conn); res != (syncengine.Result{}) {
			t.Errorf("result = %+v", res)
		}
		if h.w.writes() != before {
			t.Errorf("writes grew from %d to %d", before, h.w.writes())
		}
	})

	t.Run("a source change updates the copy", func(t *testing.T) {
		ev := timed("e1", "Planning, moved", 1)
		ev.Start, ev.End = ev.Start.Add(2*time.Hour), ev.End.Add(3*time.Hour)
		h.w.put("A", ev)
		if res := h.pass(conn); res.Updated != 1 {
			t.Errorf("result = %+v", res)
		}
		got := h.w.copies("B")[0]
		if got.Title != "Planning, moved" || !got.Start.Equal(ev.Start) || !got.End.Equal(ev.End) {
			t.Errorf("copy = %+v", got)
		}
	})

	t.Run("a hand edit in the target is overwritten", func(t *testing.T) {
		edited := h.w.copies("B")[0]
		edited.Title = "Edited by hand"
		edited.Description = "Added by hand"
		h.w.put("B", edited)
		if res := h.pass(conn); res.Updated != 1 {
			t.Errorf("result = %+v", res)
		}
		got := h.w.copies("B")[0]
		if got.Title != "Planning, moved" || got.Description != "Agenda of Planning, moved" {
			t.Errorf("copy = %+v", got)
		}
	})

	t.Run("a copy that was deleted by hand is created again", func(t *testing.T) {
		h.w.remove("B", h.w.copies("B")[0].ID)
		if res := h.pass(conn); res.Created != 1 {
			t.Errorf("result = %+v", res)
		}
		if len(h.w.copies("B")) != 1 || h.store.rowsOf(conn)[0].TargetEventID != h.w.copies("B")[0].ID {
			t.Errorf("copies = %+v, rows = %+v", h.w.copies("B"), h.store.rowsOf(conn))
		}
	})

	t.Run("a deleted source event removes its copy", func(t *testing.T) {
		h.w.remove("A", "e1")
		if res := h.pass(conn); res.Deleted != 1 {
			t.Errorf("result = %+v", res)
		}
		if len(h.w.events("B")) != 0 || len(h.store.rowsOf(conn)) != 0 {
			t.Errorf("B = %+v, rows = %+v", h.w.events("B"), h.store.rowsOf(conn))
		}
	})
}

func TestBidirectional(t *testing.T) {
	t.Parallel()

	h := newHarness(t)
	atoB := h.connect("A", "B", syncengine.LevelTitle)
	btoA := h.connect("B", "A", syncengine.LevelTitle)
	h.w.put("A", timed("a1", "Alpha one", 1))
	h.w.put("A", timed("a2", "Alpha two", 2))
	h.w.put("B", timed("b1", "Beta one", 3))

	for range 4 {
		h.pass(atoB)
		h.pass(btoA)
	}

	// Each calendar holds its own events plus exactly one copy of each event of the other.
	// The counts are logged with -v.
	for _, cal := range []struct {
		name         string
		own, foreign int
	}{{"A", 2, 1}, {"B", 1, 2}} {
		var own, copies int
		for _, ev := range h.w.events(cal.name) {
			if ev.Marker == "" {
				own++
			} else {
				copies++
			}
		}
		t.Logf("calendar %s: %d own events, %d copies", cal.name, own, copies)
		if own != cal.own || copies != cal.foreign {
			t.Errorf("calendar %s: %d own events and %d copies, want %d and %d", cal.name, own, copies, cal.own, cal.foreign)
		}
	}
	// No copy of a copy: every copy has a title of an own event of the other calendar.
	titles := map[string]bool{"Alpha one": true, "Alpha two": true, "Beta one": true}
	if len(h.store.rowsOf(atoB)) != 2 || len(h.store.rowsOf(btoA)) != 1 {
		t.Errorf("rows: A to B %d, B to A %d", len(h.store.rowsOf(atoB)), len(h.store.rowsOf(btoA)))
	}
	for _, cal := range []string{"A", "B"} {
		seen := map[string]int{}
		for _, ev := range h.w.copies(cal) {
			seen[ev.Title]++
			if !titles[ev.Title] {
				t.Errorf("calendar %s holds a copy %q that is no event of the other calendar", cal, ev.Title)
			}
		}
		for title, n := range seen {
			if n != 1 {
				t.Errorf("calendar %s holds %d copies of %q", cal, n, title)
			}
		}
	}
}

func TestRecurringSeries(t *testing.T) {
	t.Parallel()

	h := newHarness(t)
	conn := h.connect("A", "B", syncengine.LevelTitle)
	occurrence := func(series string, day int) connector.Event {
		ev := timed(fmt.Sprintf("%s_%d", series, day), "Standup", day)
		ev.SeriesID = series
		return ev
	}
	for day := 1; day <= 3; day++ {
		h.w.put("A", occurrence("s1", day))
	}
	h.pass(conn)
	if got := len(h.w.copies("B")); got != 3 {
		t.Fatalf("B holds %d copies, want one for each occurrence", got)
	}

	// The series moves: the provider gives new occurrences with new IDs.
	for day := 1; day <= 3; day++ {
		h.w.remove("A", fmt.Sprintf("s1_%d", day))
		h.w.put("A", occurrence("s2", day+1))
	}
	res := h.pass(conn)
	if res.Created != 3 || res.Deleted != 3 {
		t.Errorf("result = %+v, want three deletes and three creates", res)
	}
	if got := len(h.w.copies("B")); got != 3 {
		t.Errorf("B holds %d copies, want 3", got)
	}
	for _, row := range h.store.rowsOf(conn) {
		if !strings.HasPrefix(row.Key, "s2_") {
			t.Errorf("row %q of the old series is left", row.Key)
		}
	}

	t.Run("an occurrence that leaves the window is removed", func(t *testing.T) {
		h.advance(40 * 24 * time.Hour)
		res := h.pass(conn)
		if res.Deleted != 3 || len(h.w.events("B")) != 0 {
			t.Errorf("result = %+v, B = %+v", res, h.w.events("B"))
		}
	})

	t.Run("an occurrence beyond the window has no copy", func(t *testing.T) {
		h.w.put("A", timed("far", "Far away", 500))
		h.pass(conn)
		if got := len(h.w.events("B")); got != 0 {
			t.Errorf("B holds %d events", got)
		}
	})
}

func TestTimeZoneAndAllDay(t *testing.T) {
	t.Parallel()

	h := newHarness(t)
	h.mu.Lock()
	h.now = time.Date(2026, 3, 20, 10, 0, 0, 0, time.UTC)
	h.mu.Unlock()
	conn := h.connect("A", "B", syncengine.LevelDetails)

	// Berlin changes to summer time on 2026-03-29 at 02:00 local time, 01:00 UTC.
	dst := connector.Event{
		ID: "dst", Start: time.Date(2026, 3, 29, 0, 30, 0, 0, time.UTC), End: time.Date(2026, 3, 29, 1, 30, 0, 0, time.UTC),
		TimeZone: "Europe/Berlin", Busy: connector.BusyBusy, Title: "Night shift",
	}
	holiday := connector.Event{
		ID: "holiday", AllDay: true, Start: time.Date(2026, 3, 30, 0, 0, 0, 0, time.UTC), End: time.Date(2026, 4, 2, 0, 0, 0, 0, time.UTC),
		Busy: connector.BusyFree, Title: "Holiday",
	}
	h.w.put("A", dst)
	h.w.put("A", holiday)
	h.pass(conn)
	h.pass(conn)

	got := map[string]connector.Event{}
	for _, ev := range h.w.copies("B") {
		got[ev.Title] = ev
	}
	night := got["Night shift"]
	if !night.Start.Equal(dst.Start) || !night.End.Equal(dst.End) || night.TimeZone != "Europe/Berlin" || night.AllDay {
		t.Errorf("night shift = %+v: the instant and the zone stay", night)
	}
	hol := got["Holiday"]
	if !hol.AllDay || !hol.Start.Equal(holiday.Start) || !hol.End.Equal(holiday.End) || hol.TimeZone != "" || hol.Busy != connector.BusyFree {
		t.Errorf("holiday = %+v: dates stay, the end is exclusive", hol)
	}
	if h.w.count("update") != 0 {
		t.Errorf("a stable copy was updated %d times", h.w.count("update"))
	}
}

func TestRecoveredOrphan(t *testing.T) {
	t.Parallel()

	h := newHarness(t)
	conn := h.connect("A", "B", syncengine.LevelTitle)
	h.w.put("A", timed("e1", "Planning", 1))

	// The create works and saving its ID fails.
	h.store.failSave = 1
	if _, err := h.e.Pass(context.Background(), conn); err == nil {
		t.Fatal("Pass succeeded although the target ID was not saved")
	}
	rows := h.store.rowsOf(conn)
	if len(h.w.copies("B")) != 1 || len(rows) != 1 || rows[0].TargetEventID != "" {
		t.Fatalf("copies = %d, rows = %+v", len(h.w.copies("B")), rows)
	}

	h.pass(conn)
	if got := len(h.w.copies("B")); got != 1 || h.w.count("create") != 1 {
		t.Errorf("B holds %d copies after %d creates, want 1 and 1", got, h.w.count("create"))
	}
	if rows := h.store.rowsOf(conn); rows[0].TargetEventID != h.w.copies("B")[0].ID {
		t.Errorf("rows = %+v", rows)
	}
}

func TestOrphanWithoutTargetIsRemovedWithItsRow(t *testing.T) {
	t.Parallel()

	h := newHarness(t)
	conn := h.connect("A", "B", syncengine.LevelTitle)
	h.w.put("A", timed("e1", "Planning", 1))
	h.store.failSave = 1
	_, _ = h.e.Pass(context.Background(), conn)

	remaining, err := h.e.End(context.Background(), conn)
	if err != nil || remaining {
		t.Fatalf("End = %t, %v", remaining, err)
	}
	if len(h.w.events("B")) != 0 || len(h.store.rowsOf(conn)) != 0 {
		t.Errorf("B = %+v, rows = %+v", h.w.events("B"), h.store.rowsOf(conn))
	}
}

func TestNeedsAttention(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name string
		// fail injects the failure after the first pass.
		fail     func(h *harness)
		wantCode connector.Code
	}{
		{"source calendar gone", func(h *harness) { h.w.fail("list", "A", &connector.Error{Code: connector.CodeNotFound}, -1) }, connector.CodeNotFound},
		{"source credential revoked", func(h *harness) { h.w.fail("list", "A", &connector.Error{Code: connector.CodeReauthorize}, -1) }, connector.CodeReauthorize},
		{"target credential revoked", func(h *harness) { h.w.fail("list", "B", &connector.Error{Code: connector.CodeReauthorize}, -1) }, connector.CodeReauthorize},
		{"source not readable", func(h *harness) { h.w.fail("list", "A", &connector.Error{Code: connector.CodeForbidden}, -1) }, connector.CodeForbidden},
		{"target calendar gone", func(h *harness) { h.w.fail("list", "B", &connector.Error{Code: connector.CodeNotFound}, -1) }, connector.CodeNotFound},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			h := newHarness(t)
			conn := h.connect("A", "B", syncengine.LevelTitle)
			h.w.put("A", timed("e1", "One", 1))
			h.w.put("A", timed("e2", "Two", 2))
			h.pass(conn)
			targetBefore := h.w.events("B")

			tt.fail(h)
			_, err := h.e.Pass(context.Background(), conn)
			if got := syncengine.CodeOf(err); got != tt.wantCode {
				t.Fatalf("code = %q, want %q (%v)", got, tt.wantCode, err)
			}
			if diff := cmp.Diff(map[syncengine.State]int{syncengine.StateNeedsAttention: 2}, h.store.states(conn)); diff != "" {
				t.Errorf("states (-want +got):\n%s", diff)
			}
			if diff := cmp.Diff(targetBefore, h.w.events("B")); diff != "" {
				t.Errorf("a copy was deleted (-want +got):\n%s", diff)
			}

			// Day 13: the copies stay.
			if err := h.e.Sweep(context.Background(), epoch.Add(13*24*time.Hour)); err != nil {
				t.Fatalf("Sweep at day 13: %v", err)
			}
			if len(h.w.events("B")) != 2 || len(h.store.rowsOf(conn)) != 2 {
				t.Fatalf("day 13: B = %d events, rows = %d", len(h.w.events("B")), len(h.store.rowsOf(conn)))
			}
			// Day 15: they are removed. The calendar must work again for the delete.
			h.w.clearFailures()
			h.advance(15 * 24 * time.Hour)
			if err := h.e.Sweep(context.Background(), epoch.Add(15*24*time.Hour)); err != nil {
				t.Fatalf("Sweep at day 15: %v", err)
			}
			if len(h.w.events("B")) != 0 || len(h.store.rowsOf(conn)) != 0 {
				t.Errorf("day 15: B = %d events, rows = %d", len(h.w.events("B")), len(h.store.rowsOf(conn)))
			}
		})
	}
}

func TestSuccessfulPassSetsCopiesBackToSynced(t *testing.T) {
	t.Parallel()

	h := newHarness(t)
	conn := h.connect("A", "B", syncengine.LevelTitle)
	h.w.put("A", timed("e1", "One", 1))
	h.pass(conn)

	h.w.fail("list", "A", &connector.Error{Code: connector.CodeNotFound}, 1)
	if _, err := h.e.Pass(context.Background(), conn); err == nil {
		t.Fatal("Pass succeeded")
	}
	h.advance(10 * 24 * time.Hour)
	h.pass(conn)
	if diff := cmp.Diff(map[syncengine.State]int{syncengine.StateSynced: 1}, h.store.states(conn)); diff != "" {
		t.Errorf("states (-want +got):\n%s", diff)
	}
	// The sweep of day 15 after the first failure finds nothing.
	if err := h.e.Sweep(context.Background(), epoch.Add(15*24*time.Hour)); err != nil {
		t.Fatal(err)
	}
	if len(h.w.copies("B")) != 1 {
		t.Errorf("B holds %d copies", len(h.w.copies("B")))
	}
}

func TestForbiddenTargetIsNotOwned(t *testing.T) {
	t.Parallel()

	h := newHarness(t)
	conn := h.connect("A", "B", syncengine.LevelTitle)
	h.w.put("A", timed("e1", "One", 1))
	h.pass(conn)
	h.w.put("A", timed("e2", "Two", 2))
	h.w.fail("create", "B", &connector.Error{Code: connector.CodeForbidden}, -1)

	_, err := h.e.Pass(context.Background(), conn)
	if got := syncengine.CodeOf(err); got != syncengine.CodeTargetNotOwned {
		t.Fatalf("code = %q (%v)", got, err)
	}
	if h.store.states(conn)[syncengine.StateNeedsAttention] != 2 {
		t.Errorf("states = %v", h.store.states(conn))
	}
}

func TestReadOnlyTargetNeedsAttention(t *testing.T) {
	t.Parallel()

	h := newHarness(t)
	conn := h.connect("A", "B", syncengine.LevelTitle)
	h.w.put("A", timed("e1", "One", 1))
	h.pass(conn)
	h.w.put("A", timed("e2", "Two", 2))
	// A grant without the write scope: its provider answers every write like this.
	h.w.fail("create", "B", &connector.Error{Code: syncengine.CodeWriteNotGranted}, -1)

	_, err := h.e.Pass(context.Background(), conn)
	if got := syncengine.CodeOf(err); got != syncengine.CodeWriteNotGranted {
		t.Fatalf("code = %q (%v), not %q", got, err, syncengine.CodeWriteNotGranted)
	}
	if h.store.states(conn)[syncengine.StateNeedsAttention] != 2 {
		t.Errorf("states = %v", h.store.states(conn))
	}
	if n := len(h.w.copies("B")); n != 1 {
		t.Errorf("B holds %d copies, want 1: nothing is deleted", n)
	}
}

func TestEndAndRemoveCopies(t *testing.T) {
	t.Parallel()

	for name, remove := range map[string]func(*harness, context.Context, uuid.UUID) (bool, error){
		"End":          func(h *harness, ctx context.Context, id uuid.UUID) (bool, error) { return h.e.End(ctx, id) },
		"RemoveCopies": func(h *harness, ctx context.Context, id uuid.UUID) (bool, error) { return h.e.RemoveCopies(ctx, id) },
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			h := newHarness(t)
			conn := h.connect("A", "B", syncengine.LevelBusy)
			for i, id := range []string{"e1", "e2", "e3"} {
				h.w.put("A", timed(id, id, i+1))
			}
			h.pass(conn)
			if len(h.w.copies("B")) != 3 {
				t.Fatal("no copies to remove")
			}

			// One delete fails once.
			h.w.fail("delete", "B", &connector.Error{Code: connector.CodeUnavailable}, 1)
			remaining, err := remove(h, context.Background(), conn)
			if err == nil || !remaining {
				t.Fatalf("first call = %t, %v, want copies remaining and an error", remaining, err)
			}
			if got := h.store.states(conn); got[syncengine.StateRemoving] != 1 || len(h.store.rowsOf(conn)) != 1 {
				t.Errorf("states = %v: the failed delete stays in removing", got)
			}
			if len(h.w.copies("B")) != 1 {
				t.Errorf("B holds %d copies, want the one whose delete failed", len(h.w.copies("B")))
			}

			remaining, err = remove(h, context.Background(), conn)
			if err != nil || remaining {
				t.Fatalf("second call = %t, %v", remaining, err)
			}
			if len(h.w.events("B")) != 0 || len(h.store.rowsOf(conn)) != 0 {
				t.Errorf("B = %d events, rows = %d", len(h.w.events("B")), len(h.store.rowsOf(conn)))
			}
			if len(h.w.events("A")) != 3 {
				t.Errorf("A lost events: %d", len(h.w.events("A")))
			}
		})
	}
}

func TestAPassRetriesRemovingCopies(t *testing.T) {
	t.Parallel()

	h := newHarness(t)
	conn := h.connect("A", "B", syncengine.LevelBusy)
	h.w.put("A", timed("e1", "One", 1))
	h.pass(conn)
	h.w.fail("delete", "B", &connector.Error{Code: connector.CodeUnavailable}, 1)
	if _, err := h.e.RemoveCopies(context.Background(), conn); err == nil {
		t.Fatal("RemoveCopies succeeded")
	}
	// The connection stays active and its source still has the event: the pass finishes the
	// delete, and the next pass makes a new copy.
	h.pass(conn)
	h.pass(conn)
	if len(h.w.copies("B")) != 1 || h.store.states(conn)[syncengine.StateSynced] != 1 {
		t.Errorf("copies = %d, states = %v", len(h.w.copies("B")), h.store.states(conn))
	}
}

func TestDeleteOfAGoneEventIsDone(t *testing.T) {
	t.Parallel()

	h := newHarness(t)
	conn := h.connect("A", "B", syncengine.LevelBusy)
	h.w.put("A", timed("e1", "One", 1))
	h.pass(conn)
	h.w.remove("B", h.w.copies("B")[0].ID)
	// The target calendar answers not found for the delete of an event that is gone already.
	h.w.remove("A", "e1")
	h.pass(conn)
	if len(h.store.rowsOf(conn)) != 0 {
		t.Errorf("rows = %+v", h.store.rowsOf(conn))
	}
}

func TestPausedAndEndingConnections(t *testing.T) {
	t.Parallel()

	h := newHarness(t)
	conn := h.connect("A", "B", syncengine.LevelBusy)
	h.w.put("A", timed("e1", "One", 1))
	h.conns.setState(conn, syncengine.ConnectionPaused)
	h.pass(conn)
	if len(h.w.calls) != 0 {
		t.Errorf("a paused connection made calls: %v", h.w.calls)
	}
	h.conns.setState(conn, syncengine.ConnectionActive)
	h.pass(conn)
	h.conns.setState(conn, syncengine.ConnectionEnding)
	h.pass(conn)
	if len(h.w.events("B")) != 0 || len(h.store.rowsOf(conn)) != 0 {
		t.Errorf("an ending connection keeps copies: B = %d, rows = %d", len(h.w.events("B")), len(h.store.rowsOf(conn)))
	}
}

func TestInvalidLevelRemovesTheCopies(t *testing.T) {
	t.Parallel()

	h := newHarness(t)
	conn := h.connect("A", "B", syncengine.LevelTitle)
	h.w.put("A", timed("e1", "One", 1))
	if res := h.pass(conn); res.Created != 1 {
		t.Fatalf("first pass = %+v, want one create", res)
	}

	c := h.conns.m[conn]
	c.Level = syncengine.Level("x")
	h.conns.m[conn] = c
	writes := h.w.writes()
	res := h.pass(conn)
	if res.Deleted != 1 || res.Created != 0 || res.Updated != 0 {
		t.Errorf("result = %+v, want one delete only", res)
	}
	if len(h.w.copies("B")) != 0 {
		t.Errorf("B = %+v", h.w.copies("B"))
	}
	if rows := h.store.rowsOf(conn); len(rows) != 0 {
		t.Errorf("rows = %+v", rows)
	}
	if h.w.writes() != writes+1 {
		t.Errorf("writes = %d, want only the delete after %d", h.w.writes(), writes)
	}
}

func TestCanceledSourceEventHasNoCopy(t *testing.T) {
	t.Parallel()

	h := newHarness(t)
	conn := h.connect("A", "B", syncengine.LevelBusy)
	ev := timed("e1", "One", 1)
	h.w.put("A", ev)
	h.pass(conn)
	ev.Canceled = true
	h.w.put("A", ev)
	h.pass(conn)
	if len(h.w.events("B")) != 0 {
		t.Errorf("B = %+v", h.w.events("B"))
	}
}

func TestSweepWithoutAConnectionKeepsTheRows(t *testing.T) {
	t.Parallel()

	h := newHarness(t)
	conn := h.connect("A", "B", syncengine.LevelBusy)
	h.w.put("A", timed("e1", "One", 1))
	h.pass(conn)
	h.w.fail("list", "A", &connector.Error{Code: connector.CodeNotFound}, -1)
	_, _ = h.e.Pass(context.Background(), conn)
	delete(h.conns.m, conn)

	err := h.e.Sweep(context.Background(), epoch.Add(15*24*time.Hour))
	if got := syncengine.CodeOf(err); got != syncengine.CodeConnectionMissing {
		t.Errorf("code = %q", got)
	}
	if len(h.store.rowsOf(conn)) != 1 {
		t.Errorf("rows = %d: with no connection the engine cannot delete the target", len(h.store.rowsOf(conn)))
	}
}

func TestRateLimit(t *testing.T) {
	t.Parallel()

	throttled := func(after time.Duration) error {
		return &connector.Error{Code: connector.CodeThrottled, RetryAfter: after}
	}
	tests := []struct {
		name       string
		err        error
		times      int
		wantErr    connector.Code
		wantSleeps []time.Duration
		wantCreate int
	}{
		{"Retry-After is honored", throttled(2 * time.Second), 2, "", []time.Duration{2 * time.Second, 2 * time.Second}, 3},
		{
			"backoff with jitter without Retry-After", throttled(0), 3, "",
			[]time.Duration{750 * time.Millisecond, 1500 * time.Millisecond, 3 * time.Second},
			4,
		},
		{
			"the pass stops after five attempts", throttled(time.Second), -1, syncengine.CodeRateLimited,
			[]time.Duration{time.Second, time.Second, time.Second, time.Second},
			5,
		},
		{"a longer pause than a minute ends the pass at once", throttled(time.Hour), -1, syncengine.CodeRateLimited, nil, 1},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			h := newHarness(t)
			conn := h.connect("A", "B", syncengine.LevelBusy)
			h.w.put("A", timed("e1", "One", 1))
			h.w.fail("create", "B", tt.err, tt.times)

			_, err := h.e.Pass(context.Background(), conn)
			if got := syncengine.CodeOf(err); got != tt.wantErr {
				t.Fatalf("code = %q, want %q (%v)", got, tt.wantErr, err)
			}
			if diff := cmp.Diff(tt.wantSleeps, h.slept()); diff != "" {
				t.Errorf("sleeps (-want +got):\n%s", diff)
			}
			if got := h.w.count("create"); got != tt.wantCreate {
				t.Errorf("create calls = %d, want %d", got, tt.wantCreate)
			}
			if tt.wantErr != "" && h.store.states(conn)[syncengine.StateNeedsAttention] != 0 {
				t.Error("a rate limit must not need attention")
			}
			if tt.wantErr == "" && len(h.w.copies("B")) != 1 {
				t.Errorf("B holds %d copies", len(h.w.copies("B")))
			}
		})
	}
}

func TestLogsAndErrorsCarryNoContent(t *testing.T) {
	t.Parallel()

	h := newHarness(t)
	conn := h.connect("A", "B", syncengine.LevelDetails)
	h.w.put("A", timed("e1", "Secret merger talks", 1))
	h.pass(conn)
	h.w.fail("list", "A", &connector.Error{Code: connector.CodeNotFound}, 1)
	_, err := h.e.Pass(context.Background(), conn)
	h.advance(15 * 24 * time.Hour)
	_ = h.e.Sweep(context.Background(), h.now)
	for _, text := range []string{h.logs.String(), err.Error()} {
		for _, secret := range []string{"Secret merger", "Agenda of", "Room of"} {
			if strings.Contains(text, secret) {
				t.Errorf("%q leaks content: %s", secret, text)
			}
		}
	}
	if h.logs.Len() == 0 {
		t.Error("the engine logged nothing")
	}
}

func TestSweepDeleteIsRetriedWhileTheSourceStaysGone(t *testing.T) {
	t.Parallel()

	h := newHarness(t)
	conn := h.connect("A", "B", syncengine.LevelBusy)
	h.w.put("A", timed("e1", "One", 1))
	h.pass(conn)

	h.w.fail("list", "A", &connector.Error{Code: connector.CodeNotFound}, -1)
	if _, err := h.e.Pass(context.Background(), conn); err == nil {
		t.Fatal("Pass succeeded")
	}
	// The first sweep after the grace period fails to delete once.
	h.w.fail("delete", "B", &connector.Error{Code: connector.CodeUnavailable}, 1)
	h.advance(15 * 24 * time.Hour)
	if err := h.e.Sweep(context.Background(), h.now); err == nil {
		t.Fatal("Sweep succeeded although a delete failed")
	}
	if h.store.states(conn)[syncengine.StateRemoving] != 1 || len(h.w.copies("B")) != 1 {
		t.Fatalf("states = %v, copies = %d", h.store.states(conn), len(h.w.copies("B")))
	}

	// The source stays gone. A later pass still finishes the delete.
	h.advance(24 * time.Hour)
	_, _ = h.e.Pass(context.Background(), conn)
	_ = h.e.Sweep(context.Background(), h.now)
	if len(h.w.events("B")) != 0 || len(h.store.rowsOf(conn)) != 0 {
		t.Errorf("B = %d events, rows = %d: the copy stays for as long as the source is gone", len(h.w.events("B")), len(h.store.rowsOf(conn)))
	}
}

func TestTargetThatRefusesWritesReachesTheGracePeriod(t *testing.T) {
	t.Parallel()

	h := newHarness(t)
	conn := h.connect("A", "B", syncengine.LevelTitle)
	h.w.put("A", timed("e1", "One", 1))
	h.pass(conn)

	// The target can be read but not written: every update is forbidden.
	h.w.fail("update", "B", &connector.Error{Code: connector.CodeForbidden}, -1)
	for day := range 20 {
		h.w.put("A", timed("e1", fmt.Sprintf("One, change %d", day), 1))
		_, err := h.e.Pass(context.Background(), conn)
		if got := syncengine.CodeOf(err); got != syncengine.CodeTargetNotOwned {
			t.Fatalf("day %d: code = %q (%v)", day, got, err)
		}
		if day == 5 {
			if err := h.e.Sweep(context.Background(), h.now); err != nil || len(h.w.copies("B")) != 1 {
				t.Fatalf("day 5: the copy must stay: %v", err)
			}
		}
		h.advance(24 * time.Hour)
	}
	if err := h.e.Sweep(context.Background(), h.now); err != nil {
		t.Fatalf("Sweep: %v", err)
	}
	if len(h.w.events("B")) != 0 || len(h.store.rowsOf(conn)) != 0 {
		t.Errorf("B = %d events, rows = %d: the grace period must run out", len(h.w.events("B")), len(h.store.rowsOf(conn)))
	}
}

func TestRulesAndHighestLevelReachTheCopy(t *testing.T) {
	t.Parallel()

	h := newHarness(t)
	conn := h.connect("A", "B", syncengine.LevelBusy)
	c := h.conns.m[conn]
	c.MaxLevel = syncengine.LevelTitle
	c.Rules = []projection.Rule{
		{Match: projection.Match{TitleWord: "secret"}, Action: projection.ActionSkip},
		{Match: projection.Match{TitleWord: "team"}, Action: projection.ActionTitle},
	}
	h.conns.m[conn] = c
	h.w.put("A", timed("e1", "Team meeting", 1))
	h.w.put("A", timed("e2", "secret plan", 2))
	h.w.put("A", timed("e3", "Dentist", 3))
	h.pass(conn)

	var titles []string
	for _, ev := range h.w.events("B") {
		titles = append(titles, ev.Title)
	}
	slices.Sort(titles)
	if diff := cmp.Diff([]string{"Busy", "Team meeting"}, titles); diff != "" {
		t.Errorf("titles (-want +got):\n%s", diff)
	}
}

func TestSweepLeavesAPausedConnectionAndKeptCopies(t *testing.T) {
	t.Parallel()

	for name, set := range map[string]func(*syncengine.Connection){
		"gone source": func(c *syncengine.Connection) { c.Source.Gone = true },
		"gone target": func(c *syncengine.Connection) { c.Target.Gone = true },
		"paused":      func(c *syncengine.Connection) { c.State = syncengine.ConnectionPaused },
		"kept":        func(c *syncengine.Connection) { c.State, c.KeepCopies = syncengine.ConnectionEnding, true },
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			h := newHarness(t)
			conn := h.connect("A", "B", syncengine.LevelBusy)
			h.w.put("A", timed("e1", "One", 1))
			h.pass(conn)
			h.w.fail("list", "A", &connector.Error{Code: connector.CodeNotFound}, -1)
			_, _ = h.e.Pass(context.Background(), conn)
			h.w.clearFailures()
			c := h.conns.m[conn]
			set(&c)
			h.conns.m[conn] = c

			if err := h.e.Sweep(context.Background(), epoch.Add(15*24*time.Hour)); err != nil {
				t.Fatalf("Sweep: %v", err)
			}
			if res := h.pass(conn); !res.Skipped {
				t.Errorf("result = %+v, want skipped", res)
			}
			if len(h.w.events("B")) != 1 || h.store.states(conn)[syncengine.StateNeedsAttention] != 1 {
				t.Errorf("B = %d events, states = %v", len(h.w.events("B")), h.store.states(conn))
			}
		})
	}
}

func TestErrorsNameTheCalendar(t *testing.T) {
	t.Parallel()

	for _, tt := range []struct {
		name, op, cal string
		code          connector.Code
		wantCode      connector.Code
		wantSide      syncengine.Side
	}{
		{"list of the source", "list", "A", connector.CodeUnavailable, connector.CodeUnavailable, syncengine.SideSource},
		{"list of the target", "list", "B", connector.CodeUnavailable, connector.CodeUnavailable, syncengine.SideTarget},
		{"a refused write", "create", "B", connector.CodeForbidden, syncengine.CodeTargetNotOwned, syncengine.SideTarget},
	} {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			h := newHarness(t)
			conn := h.connect("A", "B", syncengine.LevelBusy)
			h.w.put("A", timed("e1", "One", 1))
			h.w.fail(tt.op, tt.cal, &connector.Error{Code: tt.code}, -1)
			_, err := h.e.Pass(context.Background(), conn)
			if syncengine.CodeOf(err) != tt.wantCode || syncengine.SideOf(err) != tt.wantSide {
				t.Errorf("code = %q, side = %q, want %q and %q", syncengine.CodeOf(err), syncengine.SideOf(err), tt.wantCode, tt.wantSide)
			}
		})
	}
}

func TestSharedPassRechecksLevelOnRetry(t *testing.T) {
	t.Parallel()
	h := newHarness(t)
	id := h.connect("A", "B", syncengine.LevelDetails)
	c := h.conns.m[id]
	share := uuid.New()
	c.ShareID = &share
	c.SourceOrganizationID = uuid.New()
	h.conns.m[id] = c
	h.w.put("A", timed("e", "Meeting", 1))
	h.w.fail("create", "B", &connector.Error{Code: connector.CodeThrottled, RetryAfter: time.Second}, 1)
	h.e.Sleep = func(context.Context, time.Duration) error {
		c.Level = syncengine.LevelBusy
		h.conns.m[id] = c
		return nil
	}
	if res, err := h.e.Pass(t.Context(), id); err != nil || !res.Skipped || len(h.w.copies("B")) != 0 {
		t.Fatalf("stale pass = %+v, error = %v", res, err)
	}
	h.pass(id)
	if rows := h.w.copies("B"); len(rows) != 1 || rows[0].Title != "Busy" || rows[0].Description != "" {
		t.Fatalf("copies = %+v", rows)
	}
}

type sharedProviders struct {
	*world
	source, receiver, grant uuid.UUID
	unavailable             bool
}

func (p *sharedProviders) Provider(_ context.Context, org, grant uuid.UUID) (syncengine.Provider, error) {
	if grant == p.grant {
		if org != p.source {
			return nil, fmt.Errorf("wrong source organization %s", org)
		}
		if p.unavailable {
			return nil, &connector.Error{Code: connector.CodeReauthorize}
		}
	} else if org != p.receiver {
		return nil, fmt.Errorf("wrong target organization %s", org)
	}
	return p.world, nil
}

func TestSharedDowngradeDrainsBeforeOpeningSource(t *testing.T) {
	t.Parallel()
	h := newHarness(t)
	id := h.connect("A", "B", syncengine.LevelDetails)
	c := h.conns.m[id]
	share := uuid.New()
	c.ShareID = &share
	c.SourceOrganizationID = uuid.New()
	h.conns.m[id] = c
	providers := &sharedProviders{world: h.w, source: c.SourceOrganizationID, receiver: c.OrganizationID, grant: c.Source.GrantID}
	h.e.Providers = providers
	h.w.put("A", timed("e1", "Meeting", 1))
	h.pass(id)
	providers.unavailable = true
	c.Level = syncengine.LevelBusy
	h.conns.m[id] = c
	if n, err := h.store.SetState(t.Context(), c.OrganizationID, id, []syncengine.State{syncengine.StateSynced}, syncengine.StateRemoving, h.now); err != nil || n != 1 {
		t.Fatalf("queue = %d, %v", n, err)
	}
	h.w.fail("delete", "B", &connector.Error{Code: connector.CodeUnavailable}, 1)
	if _, err := h.e.Pass(t.Context(), id); syncengine.SideOf(err) != syncengine.SideTarget || len(h.store.rowsOf(id)) != 1 {
		t.Fatalf("failed removal: %v", err)
	}
	c.Source.Gone = true
	h.conns.m[id] = c
	if !h.pass(id).Skipped || len(h.w.copies("B")) != 0 {
		t.Fatal("gone source prevented downgrade")
	}
	c.Source.Gone = false
	h.conns.m[id] = c
	if _, err := h.e.Pass(t.Context(), id); syncengine.SideOf(err) != syncengine.SideSource || len(h.w.copies("B")) != 0 {
		t.Fatalf("retry: %v", err)
	}
	providers.unavailable = false
	h.pass(id)
	if rows := h.w.copies("B"); len(rows) != 1 || rows[0].Description != "" || rows[0].Title != "Busy" {
		t.Fatalf("rebuilt copies = %+v", rows)
	}
	providers.unavailable = true
	h.conns.setState(id, syncengine.ConnectionEnding)
	h.pass(id)
	if len(h.w.copies("B")) != 0 {
		t.Fatal("cleanup needed the source")
	}
}

func TestGoneEndpoint(t *testing.T) {
	t.Parallel()
	for _, source := range []bool{false, true} {
		h := newHarness(t)
		id := h.connect("A", "B", syncengine.LevelBusy)
		h.w.put("A", timed("e1", "One", 1))
		h.pass(id)
		c := h.conns.m[id]
		c.Source.Gone, c.Target.Gone = source, !source
		h.conns.m[id] = c
		before := len(h.w.calls)
		if !h.pass(id).Skipped || len(h.w.calls) != before || len(h.w.copies("B")) != 1 {
			t.Fatal("pass touched a gone calendar")
		}
		c.Source.Gone, c.Target.Gone = false, false
		h.conns.m[id] = c
		if h.pass(id).Skipped || len(h.w.copies("B")) != 1 {
			t.Fatal("calendar did not resume")
		}
	}
}
