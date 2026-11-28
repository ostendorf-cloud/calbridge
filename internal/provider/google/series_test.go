// Copyright 2026 Simon Ostendorf
// SPDX-License-Identifier: Elastic-2.0

package google_test

import (
	"net/http"
	"slices"
	"testing"

	"github.com/ostendorf-cloud/calbridge/internal/provider"
)

const (
	// seriesMasterJSON is the weekly master evt4series as events.list
	// returns it.
	seriesMasterJSON = `{"id":"evt4series","status":"confirmed","summary":"Weekly sync",
		"start":{"dateTime":"2026-12-02T09:00:00+01:00","timeZone":"Europe/Berlin"},
		"end":{"dateTime":"2026-12-02T09:30:00+01:00","timeZone":"Europe/Berlin"},
		"recurrence":["RRULE:FREQ=WEEKLY;BYDAY=WE"],"iCalUID":"evt4series@google.com"}`

	// cancelledJSON is the occurrence of 16 December, cancelled.
	cancelledJSON = `{"id":"evt4series_20261216T080000Z","status":"cancelled","recurringEventId":"evt4series",
		"originalStartTime":{"dateTime":"2026-12-16T09:00:00+01:00","timeZone":"Europe/Berlin"}}`
)

// wantExclusions is what the series fixture holds: the occurrences of 16
// and 30 December, as the UTC instants of 09:00 in Berlin.
var wantExclusions = []string{"EXDATE:20261216T080000Z", "EXDATE:20261230T080000Z"}

// noDeletes fails where a change is a deletion.
func noDeletes(t *testing.T, changes []provider.Change) {
	t.Helper()

	for _, ch := range changes {
		if ch.Kind == provider.ChangeKindDelete {
			t.Errorf("a deletion of %q: a cancelled occurrence is an exclusion on its master, and its own id names no copy", ch.EventID)
		}
	}
}

// ownExclusions returns the EXDATE lines of a rule that this connector
// added, which are the ones with no parameter.
func ownExclusions(rule []string) []string {
	var out []string
	for _, line := range exdates(rule) {
		if len(line) > len("EXDATE:") && line[len("EXDATE")] == ':' {
			out = append(out, line)
		}
	}

	return out
}

func TestConnector_Changes_ACancelledOccurrenceReachesItsMasterAcrossPages(t *testing.T) {
	t.Parallel()

	cases := []struct {
		name  string
		page1 string
		page2 string
	}{
		{
			name:  "the occurrence is on the first page",
			page1: `{"items":[` + cancelledJSON + `],"nextPageToken":"p2"}`,
			page2: `{"items":[` + seriesMasterJSON + `],"nextSyncToken":"sync-new"}`,
		},
		{
			name:  "the master is on the first page",
			page1: `{"items":[` + seriesMasterJSON + `],"nextPageToken":"p2"}`,
			page2: `{"items":[` + cancelledJSON + `],"nextSyncToken":"sync-new"}`,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			s := newFakeServer()
			c, cred := newConnector(t, s)
			s.on(http.MethodGet, eventsURL, seriesAware(t, func(call call) answer {
				if call.query.Get("pageToken") == "p2" {
					return reply(http.StatusOK, tc.page2)(call)
				}

				return reply(http.StatusOK, tc.page1)(call)
			}))
			s.on(http.MethodGet, masterURL, fixture(t, "event_master.json"))

			changes, _ := readAll(t, c, cred, provider.SyncToken{})
			noDeletes(t, changes)

			// The master may be reported once per page that names its
			// series. The last report is the one the engine keeps, and
			// every report carries the whole set, so none of them can undo
			// another.
			reports := 0
			for _, ch := range changes {
				if ch.EventID != "evt4series" {
					t.Errorf("change for %q, want the master only", ch.EventID)

					continue
				}
				reports++
				if got := ownExclusions(ch.Event.Recurrence.Rule); !slices.Equal(got, wantExclusions) {
					t.Errorf("a report of the master carries %v, want %v", got, wantExclusions)
				}
			}
			if reports == 0 {
				t.Fatal("the master is not reported")
			}

			list := s.last(t, http.MethodGet, eventsURL).query
			if list.Get("iCalUID") != "evt4series@google.com" || list.Get("showDeleted") != "true" || list.Get("singleEvents") != "" {
				t.Errorf("the series was read with %v", list)
			}
		})
	}
}

func TestConnector_Changes_AnIncrementalCancellationReportsTheMasterWithAllExclusions(t *testing.T) {
	t.Parallel()

	s := newFakeServer()
	c, cred := newConnector(t, s)
	s.on(http.MethodGet, eventsURL, seriesAware(t, reply(http.StatusOK, `{"items":[`+cancelledJSON+`],"nextSyncToken":"sync-new"}`)))
	s.on(http.MethodGet, masterURL, fixture(t, "event_master.json"))

	changes, _ := readAll(t, c, cred, tokenFor(t, "sync-before-cancel"))
	noDeletes(t, changes)

	// The master did not change at Google, so only the read of it can
	// carry the cancellation. It carries the occurrence cancelled in an
	// earlier run too, or that one would come back.
	if len(changes) != 1 || changes[0].EventID != "evt4series" || changes[0].Kind != provider.ChangeKindUpsert {
		t.Fatalf("changes %+v, want an upsert of the master", changes)
	}
	if got := ownExclusions(changes[0].Event.Recurrence.Rule); !slices.Equal(got, wantExclusions) {
		t.Errorf("exclusions %v, want %v", got, wantExclusions)
	}
}

func TestConnector_Changes_ARestoredOccurrenceDropsItsExclusion(t *testing.T) {
	t.Parallel()

	const restored = `{"id":"evt4series_20261216T080000Z","status":"confirmed","summary":"Weekly sync","recurringEventId":"evt4series",
		"originalStartTime":{"dateTime":"2026-12-16T09:00:00+01:00","timeZone":"Europe/Berlin"},
		"start":{"dateTime":"2026-12-16T09:00:00+01:00","timeZone":"Europe/Berlin"},
		"end":{"dateTime":"2026-12-16T09:30:00+01:00","timeZone":"Europe/Berlin"}}`

	s := newFakeServer()
	c, cred := newConnector(t, s)
	s.on(http.MethodGet, eventsURL, func(call call) answer {
		if call.query.Get("iCalUID") != "" {
			return answer{status: http.StatusOK, body: `{"items":[` + seriesMasterJSON + `,` + restored + `]}`}
		}

		return answer{status: http.StatusOK, body: `{"items":[` + restored + `],"nextSyncToken":"sync-new"}`}
	})
	s.on(http.MethodGet, masterURL, fixture(t, "event_master.json"))

	changes, _ := readAll(t, c, cred, tokenFor(t, "sync-before-restore"))

	// The occurrence arrives alone, and the master the engine holds still
	// excludes it, so the master is reported again without the line.
	if len(changes) != 2 || changes[0].Event.Recurrence.MasterID != "evt4series" || changes[1].EventID != "evt4series" {
		t.Fatalf("changes %+v, want the occurrence and then its master", changes)
	}
	if got := ownExclusions(changes[1].Event.Recurrence.Rule); len(got) != 0 {
		t.Errorf("the master still excludes %v", got)
	}
}

func TestConnector_Changes_ACancelledOccurrenceOfAGoneSeriesReportsNothing(t *testing.T) {
	t.Parallel()

	for name, status := range map[string]int{"deleted": http.StatusGone, "unknown": http.StatusNotFound} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			s := newFakeServer()
			c, cred := newConnector(t, s)
			s.on(http.MethodGet, eventsURL, reply(http.StatusOK, `{"items":[`+cancelledJSON+`],"nextSyncToken":"sync-new"}`))
			s.on(http.MethodGet, masterURL, reply(status, `{}`))

			changes, _ := readAll(t, c, cred, tokenFor(t, "sync-old"))
			if len(changes) != 0 {
				t.Errorf("changes %+v, want none: the series' own deletion arrives as a change of its own", changes)
			}
		})
	}
}

func TestConnector_Changes_AnAllDayOccurrenceIsExcludedAsADate(t *testing.T) {
	t.Parallel()

	const (
		master = `{"id":"evt6days","status":"confirmed","summary":"Day off","iCalUID":"evt6days@google.com",
			"start":{"date":"2026-12-02"},"end":{"date":"2026-12-03"},"recurrence":["RRULE:FREQ=WEEKLY"]}`
		gone = `{"id":"evt6days_20261216","status":"cancelled","recurringEventId":"evt6days",
			"originalStartTime":{"date":"2026-12-16"}}`
	)

	s := newFakeServer()
	c, cred := newConnector(t, s)
	s.on(http.MethodGet, eventsURL, func(call call) answer {
		if call.query.Get("iCalUID") != "" {
			return answer{status: http.StatusOK, body: `{"items":[` + master + `,` + gone + `]}`}
		}

		return answer{status: http.StatusOK, body: `{"items":[` + master + `,` + gone + `],"nextSyncToken":"sync-new"}`}
	})

	changes, _ := readAll(t, c, cred, provider.SyncToken{})
	noDeletes(t, changes)
	if len(changes) != 1 {
		t.Fatalf("changes %+v, want the master only", changes)
	}
	if got := ownExclusions(changes[0].Event.Recurrence.Rule); !slices.Equal(got, []string{"EXDATE:20261216"}) {
		t.Errorf("exclusions %v", got)
	}
}
