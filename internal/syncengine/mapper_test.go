// SPDX-License-Identifier: Elastic-2.0

package syncengine_test

import (
	"bytes"
	"testing"
	"time"

	"github.com/google/go-cmp/cmp"
	"github.com/google/uuid"

	"github.com/ostendorf-cloud/calbridge/internal/connector"
	"github.com/ostendorf-cloud/calbridge/internal/projection"
	"github.com/ostendorf-cloud/calbridge/internal/syncengine"
)

func TestMapByLevel(t *testing.T) {
	t.Parallel()

	src := connector.Event{
		ID: "e1", Start: epoch, End: epoch.Add(time.Hour), TimeZone: "Europe/Berlin", Busy: connector.BusyTentative,
		Title: "Planning", Description: "Agenda", Location: "Room 4",
	}
	base := connector.Copy{Start: epoch, End: epoch.Add(time.Hour), TimeZone: "Europe/Berlin", Busy: connector.BusyBusy}
	with := func(title, description, location string) connector.Copy {
		c := base
		c.Title, c.Description, c.Location = title, description, location
		return c
	}
	private := src
	private.Private = true
	free := src
	free.Busy = connector.BusyFree
	untitled := src
	untitled.Title = "  "
	allDay := src
	allDay.AllDay = true

	tests := []struct {
		name  string
		level syncengine.Level
		event connector.Event
		want  connector.Copy
	}{
		{"busy has no title", syncengine.LevelBusy, src, with("Busy", "", "")},
		{"title adds the title", syncengine.LevelTitle, src, with("Planning", "", "")},
		{"details adds description and location", syncengine.LevelDetails, src, with("Planning", "Agenda", "Room 4")},
		{"a private event is busy at every level", syncengine.LevelDetails, private, with("Busy", "", "")},
		{"free stays free", syncengine.LevelBusy, free, func() connector.Copy { c := with("Busy", "", ""); c.Busy = connector.BusyFree; return c }()},
		{"an empty title is busy", syncengine.LevelTitle, untitled, with("Busy", "", "")},
		{"a blank title at details level is busy", syncengine.LevelDetails, untitled, with("Busy", "Agenda", "Room 4")},
		{"an all-day event has no zone", syncengine.LevelBusy, allDay, func() connector.Copy {
			c := with("Busy", "", "")
			c.AllDay, c.TimeZone = true, ""
			return c
		}()},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			got, ok := syncengine.Map(projection.Connection{Level: projection.Level(tt.level)}, tt.event)
			if !ok {
				t.Fatal("no copy")
			}
			if diff := cmp.Diff(tt.want, got); diff != "" {
				t.Errorf("copy (-want +got):\n%s", diff)
			}
		})
	}
}

func TestMapInvalidLevel(t *testing.T) {
	t.Parallel()

	ev := connector.Event{ID: "e1", Start: epoch, End: epoch.Add(time.Hour), Title: "Planning"}
	if c, ok := syncengine.Map(projection.Connection{Level: projection.Level("x")}, ev); ok || c != (connector.Copy{}) {
		t.Errorf("copy = %+v, %t, want no copy", c, ok)
	}
}

func TestMapIgnoresFieldsThatAreNeverCopied(t *testing.T) {
	t.Parallel()

	plain := connector.Event{
		Start: epoch, End: epoch.Add(time.Hour), Busy: connector.BusyBusy,
		Title: "Planning", Description: "Agenda", Location: "Room 4",
	}
	noisy := plain
	noisy.ID, noisy.SeriesID, noisy.Marker = "e1", "series", "marker"
	c := projection.Connection{Level: projection.Level(syncengine.LevelDetails)}
	want, _ := syncengine.Map(c, plain)
	got, _ := syncengine.Map(c, noisy)
	if diff := cmp.Diff(want, got); diff != "" {
		t.Errorf("copy (-plain +noisy):\n%s", diff)
	}
}

func TestContentHash(t *testing.T) {
	t.Parallel()

	id := uuid.MustParse("00000000-0000-7000-8000-000000000001")
	base := connector.Copy{
		Start: epoch, End: epoch.Add(time.Hour), TimeZone: "Europe/Berlin", Busy: connector.BusyBusy,
		Title: "Secret merger talks", Description: "Agenda", Location: "Room 4",
	}
	hash := syncengine.ContentHash(id, base)

	same := base
	same.TimeZone = "UTC"
	same.Title = "  Secret merger talks\r\n"
	if !bytes.Equal(hash, syncengine.ContentHash(id, same)) {
		t.Error("the zone and the space around a text must not change the hash")
	}
	changes := map[string]func(c *connector.Copy){
		"start":       func(c *connector.Copy) { c.Start = c.Start.Add(time.Minute) },
		"end":         func(c *connector.Copy) { c.End = c.End.Add(time.Minute) },
		"all day":     func(c *connector.Copy) { c.AllDay = true },
		"busy":        func(c *connector.Copy) { c.Busy = connector.BusyFree },
		"title":       func(c *connector.Copy) { c.Title = "Other" },
		"description": func(c *connector.Copy) { c.Description = "Other" },
		"location":    func(c *connector.Copy) { c.Location = "Other" },
		"a field moved to its neighbor": func(c *connector.Copy) {
			c.Description, c.Location = c.Description+c.Location, ""
		},
	}
	for name, change := range changes {
		c := base
		change(&c)
		if bytes.Equal(hash, syncengine.ContentHash(id, c)) {
			t.Errorf("the hash does not change with the %s", name)
		}
	}
	other := uuid.MustParse("00000000-0000-7000-8000-000000000002")
	if bytes.Equal(hash, syncengine.ContentHash(other, base)) {
		t.Error("the copy ID is a salt: another copy must have another hash")
	}
	if len(hash) != 32 || bytes.Contains(hash, []byte("Secret")) {
		t.Errorf("hash = %x", hash)
	}
}

func TestKey(t *testing.T) {
	t.Parallel()

	if got := syncengine.Key(connector.Event{ID: "series_20261222T100000Z", SeriesID: "series"}); got != "series_20261222T100000Z" {
		t.Errorf("key = %q", got)
	}
}
