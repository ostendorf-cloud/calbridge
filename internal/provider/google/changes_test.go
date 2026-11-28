// Copyright 2026 Simon Ostendorf
// SPDX-License-Identifier: Elastic-2.0

package google_test

import (
	"context"
	"errors"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/ostendorf-cloud/calbridge/internal/provider"
	"github.com/ostendorf-cloud/calbridge/internal/provider/google"
)

const eventsURL = apiHost + "/calendars/alex@example.com/events"

// readAll follows a run to its last page and returns every change and the
// final page.
func readAll(t *testing.T, c *google.Connector, cred google.Credential, token provider.SyncToken) ([]provider.Change, provider.ChangePage) {
	t.Helper()

	var changes []provider.Change
	for range 10 {
		page, err := c.Changes(context.Background(), cred, "alex@example.com", token)
		if err != nil {
			t.Fatalf("changes: %v", err)
		}
		if err := page.Validate(); err != nil {
			t.Fatalf("page does not validate: %v", err)
		}
		changes = append(changes, page.Changes...)
		if !page.State.More() {
			return changes, page
		}
		token = page.Token
	}
	t.Fatal("the run did not end")

	return nil, provider.ChangePage{}
}

// tokenFor returns the stored position the connector issues once Google
// answers a run with the given nextSyncToken. The token's encoding is the
// connector's own, so the test obtains one the way the engine does.
func tokenFor(t *testing.T, nextSync string) provider.SyncToken {
	t.Helper()

	s := newFakeServer()
	c, cred := newConnector(t, s)
	s.on(http.MethodGet, eventsURL, reply(http.StatusOK, `{"items":[],"nextSyncToken":"`+nextSync+`"}`))

	page, err := c.Changes(context.Background(), cred, "alex@example.com", provider.SyncToken{})
	if err != nil {
		t.Fatalf("changes: %v", err)
	}

	return page.Token
}

const masterURL = eventsURL + "/evt4series"

// seriesAware answers the read of one series' occurrences, the request
// that names an iCalUID, from the series fixture, and every other request
// with next.
func seriesAware(t *testing.T, next func(call) answer) func(call) answer {
	t.Helper()

	series := fixture(t, "events_series.json")

	return func(call call) answer {
		if call.query.Get("iCalUID") == "evt4series@google.com" {
			return series(call)
		}

		return next(call)
	}
}

func initialSync(t *testing.T) (*fakeServer, *google.Connector, google.Credential) {
	t.Helper()

	s := newFakeServer()
	c, cred := newConnector(t, s)
	page1, page2 := fixture(t, "events_initial_page1.json"), fixture(t, "events_initial_page2.json")
	s.on(http.MethodGet, eventsURL, seriesAware(t, func(call call) answer {
		if call.query.Get("pageToken") == "events-page-2" {
			return page2(call)
		}

		return page1(call)
	}))
	s.on(http.MethodGet, masterURL, fixture(t, "event_master.json"))

	return s, c, cred
}

// lastPage returns the query of the most recent page request, which is
// the one request to the events collection that names no iCalUID.
func lastPage(t *testing.T, s *fakeServer) url.Values {
	t.Helper()

	calls := s.recorded()
	for i := len(calls) - 1; i >= 0; i-- {
		c := calls[i]
		if c.method == http.MethodGet && c.host+c.path == eventsURL && c.query.Get("iCalUID") == "" {
			return c.query
		}
	}
	t.Fatal("no page request was made")

	return nil
}

// exdates returns the EXDATE lines of a rule.
func exdates(rule []string) []string {
	var out []string
	for _, line := range rule {
		if strings.HasPrefix(line, "EXDATE") {
			out = append(out, line)
		}
	}

	return out
}

func TestConnector_Changes_InitialSync(t *testing.T) {
	t.Parallel()

	s, c, cred := initialSync(t)

	first, err := c.Changes(context.Background(), cred, "alex@example.com", provider.SyncToken{})
	if err != nil {
		t.Fatalf("changes: %v", err)
	}
	if first.State != provider.PageStateContinued {
		t.Errorf("first page is %s, want a continuation: a Google page token is no stored position", first.State)
	}
	if got := lastPage(t, s); got.Get("syncToken") != "" || got.Get("pageToken") != "" {
		t.Errorf("the first request carries %v", got)
	}

	changes, last := readAll(t, c, cred, provider.SyncToken{})
	if last.State != provider.PageStateComplete || last.Token.IsZero() {
		t.Fatalf("last page %+v", last)
	}

	ids := make([]string, 0, len(changes))
	for _, ch := range changes {
		// An initial sync reports no deletion. A cancelled occurrence of a
		// series is an EXDATE line on the master instead.
		if ch.Kind != provider.ChangeKindUpsert {
			t.Errorf("%s: an initial sync reports %s, want upsert", ch.EventID, ch.Kind)
		}
		ids = append(ids, ch.EventID)
	}
	want := []string{
		"evt1plain", "evt2allday", "evt4series", "evt4series_20261209T080000Z", "evt5utc",
	}
	if len(ids) != len(want) {
		t.Fatalf("ids %v, want %v (a cancelled event is not reported)", ids, want)
	}
	for i := range want {
		if ids[i] != want[i] {
			t.Errorf("ids %v, want %v", ids, want)

			break
		}
	}

	// The second request repeats the first one's parameters and adds the
	// page token.
	if got := lastPage(t, s); got.Get("pageToken") != "events-page-2" || got.Get("syncToken") != "" {
		t.Errorf("the second request carries %v", got)
	}
}

func TestConnector_Changes_MapsEvents(t *testing.T) {
	t.Parallel()

	_, c, cred := initialSync(t)
	changes, _ := readAll(t, c, cred, provider.SyncToken{})

	byID := map[string]provider.Event{}
	for _, ch := range changes {
		byID[ch.EventID] = ch.Event
	}

	t.Run("a zoned event with attendees and a marker", func(t *testing.T) {
		t.Parallel()

		e := byID["evt1plain"]
		if want := provider.Zoned(time.Date(2026, 12, 1, 10, 0, 0, 0, time.UTC), "Europe/Berlin"); !e.Start.Equal(want) {
			t.Errorf("start %v, want %v", e.Start, want)
		}
		if want := provider.Zoned(time.Date(2026, 12, 1, 11, 30, 0, 0, time.UTC), "Europe/Berlin"); !e.End.Equal(want) {
			t.Errorf("end %v, want %v", e.End, want)
		}
		if e.Description != "Agenda:\n1. Budget\n2. Hiring & onboarding\nnotes" {
			t.Errorf("description %q", e.Description)
		}
		if e.Marker != (provider.Marker{Edge: "edge-1", Source: "src-9"}) {
			t.Errorf("marker %+v", e.Marker)
		}
		if e.UID != "evt1plain@google.com" || e.ETag != `"3181161784712000"` {
			t.Errorf("uid %q etag %q", e.UID, e.ETag)
		}
		if e.Organizer == nil || e.Organizer.Email != "alex@example.com" {
			t.Errorf("organizer %+v", e.Organizer)
		}
		if len(e.Attendees) != 2 {
			t.Fatalf("attendees %+v, want the room left out", e.Attendees)
		}
		if a := e.Attendees[1]; a.Email != "sam@example.com" || !a.Optional || a.Response != provider.ResponseTentative {
			t.Errorf("attendee %+v", a)
		}
		if !e.Created.Equal(time.Date(2026, 11, 1, 8, 0, 0, 0, time.UTC)) {
			t.Errorf("created %v", e.Created)
		}
	})

	t.Run("an all-day event", func(t *testing.T) {
		t.Parallel()

		e := byID["evt2allday"]
		if !e.Start.Equal(provider.Date(2026, 12, 24)) || !e.End.Equal(provider.Date(2026, 12, 27)) {
			t.Errorf("times %v to %v", e.Start, e.End)
		}
		if e.Transparency != provider.TransparencyTransparent || e.Visibility != provider.VisibilityPublic {
			t.Errorf("transparency %v visibility %v", e.Transparency, e.Visibility)
		}
	})

	t.Run("a series master keeps its rule lines", func(t *testing.T) {
		t.Parallel()

		e := byID["evt4series"]
		if !e.Recurrence.IsMaster() || len(e.Recurrence.Rule) != 4 || e.Recurrence.Rule[0] != "RRULE:FREQ=WEEKLY;BYDAY=WE" {
			t.Errorf("recurrence %+v", e.Recurrence)
		}
	})

	t.Run("a series master carries every cancelled occurrence as an EXDATE", func(t *testing.T) {
		t.Parallel()

		// Google's own line stays. The two cancelled occurrences are the
		// UTC instants of 09:00 in Berlin, which the engine reads back into
		// the series' own clock.
		want := []string{
			"EXDATE;TZID=Europe/Berlin:20261223T090000",
			"EXDATE:20261216T080000Z",
			"EXDATE:20261230T080000Z",
		}
		if got := exdates(byID["evt4series"].Recurrence.Rule); !slices.Equal(got, want) {
			t.Errorf("exclusions %v, want %v", got, want)
		}
	})

	t.Run("an overridden occurrence names its master", func(t *testing.T) {
		t.Parallel()

		e := byID["evt4series_20261209T080000Z"]
		if e.Recurrence.MasterID != "evt4series" {
			t.Errorf("master %q", e.Recurrence.MasterID)
		}
		if want := provider.Zoned(time.Date(2026, 12, 9, 9, 0, 0, 0, time.UTC), "Europe/Berlin"); !e.Recurrence.OriginalStart.Equal(want) {
			t.Errorf("original start %v, want %v", e.Recurrence.OriginalStart, want)
		}
	})

	t.Run("an offset with no zone is an instant in UTC", func(t *testing.T) {
		t.Parallel()

		e := byID["evt5utc"]
		if want := provider.Zoned(time.Date(2026, 12, 3, 20, 0, 0, 0, time.UTC), "UTC"); !e.Start.Equal(want) {
			t.Errorf("start %v, want %v", e.Start, want)
		}
		if e.Status != provider.StatusTentative {
			t.Errorf("status %v", e.Status)
		}
	})
}

func TestConnector_Changes_Incremental(t *testing.T) {
	t.Parallel()

	s, c, cred := initialSync(t)
	_, last := readAll(t, c, cred, provider.SyncToken{})

	s.on(http.MethodGet, eventsURL, seriesAware(t, fixture(t, "events_incremental.json")))
	changes, next := readAll(t, c, cred, last.Token)

	if got := lastPage(t, s).Get("syncToken"); got != "sync-token-after-initial" {
		t.Errorf("sync token sent %q", got)
	}
	if next.State != provider.PageStateComplete {
		t.Errorf("state %s", next.State)
	}

	want := []struct {
		id   string
		kind provider.ChangeKind
	}{
		{"evt1plain", provider.ChangeKindUpsert},
		{"evt2allday", provider.ChangeKindDelete},
		// The cancelled occurrence is no deletion. The master comes back
		// with the exclusion instead.
		{"evt4series", provider.ChangeKindUpsert},
	}
	if len(changes) != len(want) {
		t.Fatalf("%d changes, want %d", len(changes), len(want))
	}
	for i, w := range want {
		if changes[i].EventID != w.id || changes[i].Kind != w.kind {
			t.Errorf("change %d is %s %s, want %s %s", i, changes[i].Kind, changes[i].EventID, w.kind, w.id)
		}
	}
	if got := exdates(changes[2].Event.Recurrence.Rule); !slices.Equal(got, []string{"EXDATE:20261216T080000Z", "EXDATE:20261230T080000Z"}) {
		t.Errorf("master exclusions %v", got)
	}

	// The next run starts from the new position.
	s.on(http.MethodGet, eventsURL, reply(http.StatusOK, `{"items":[],"nextSyncToken":"sync-token-3"}`))
	if _, _ = readAll(t, c, cred, next.Token); lastPage(t, s).Get("syncToken") != "sync-token-after-incremental" {
		t.Errorf("the next run does not start from the stored position")
	}
}

func TestConnector_Changes_APagedIncrementalRunKeepsItsSyncToken(t *testing.T) {
	t.Parallel()

	s := newFakeServer()
	c, cred := newConnector(t, s)
	s.on(http.MethodGet, eventsURL, func(call call) answer {
		if call.query.Get("pageToken") == "p2" {
			return answer{status: http.StatusOK, body: `{"items":[],"nextSyncToken":"sync-new"}`}
		}

		return answer{status: http.StatusOK, body: `{"items":[],"nextPageToken":"p2"}`}
	})

	_, _ = readAll(t, c, cred, tokenFor(t, "sync-old"))

	for _, rec := range s.recorded() {
		if rec.path == "/calendars/alex@example.com/events" && rec.query.Get("syncToken") != "sync-old" {
			t.Errorf("a page of the run carries syncToken %q", rec.query.Get("syncToken"))
		}
	}
}

func TestConnector_Changes_Refusals(t *testing.T) {
	t.Parallel()

	valid := tokenFor(t, "sync-old")
	cases := []struct {
		name   string
		token  provider.SyncToken
		answer func(call) answer
		want   error
	}{
		{name: "google forgot the sync token", token: valid, answer: reply(http.StatusGone, `{"error":{"code":410,"errors":[{"reason":"fullSyncRequired"}]}}`), want: provider.ErrSyncTokenInvalid},
		{name: "a token another connector issued", token: provider.SyncToken{Value: "https://caldav.example/sync/1"}, answer: reply(http.StatusOK, `{}`), want: provider.ErrSyncTokenInvalid},
		{name: "a token that is not base64", token: provider.SyncToken{Value: "%%%"}, answer: reply(http.StatusOK, `{}`), want: provider.ErrSyncTokenInvalid},
		{name: "an unknown calendar", token: provider.SyncToken{}, answer: reply(http.StatusNotFound, `{"error":{"code":404}}`), want: provider.ErrUnknownCalendar},
		{name: "an answer with no position", token: provider.SyncToken{}, answer: reply(http.StatusOK, `{"items":[]}`), want: google.ErrServer},
		{name: "an event with no id", token: provider.SyncToken{}, answer: reply(http.StatusOK, `{"items":[{"status":"confirmed"}],"nextSyncToken":"x"}`), want: google.ErrServer},
		{name: "an event with no start", token: provider.SyncToken{}, answer: reply(http.StatusOK, `{"items":[{"id":"a","status":"confirmed"}],"nextSyncToken":"x"}`), want: provider.ErrInvalidEvent},
		{name: "a quota refusal", token: provider.SyncToken{}, answer: reply(http.StatusTooManyRequests, `{}`), want: google.ErrRateLimited},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			s := newFakeServer()
			c, cred := newConnector(t, s)
			s.on(http.MethodGet, eventsURL, tc.answer)

			_, err := c.Changes(context.Background(), cred, "alex@example.com", tc.token)
			if !errors.Is(err, tc.want) {
				t.Fatalf("got %v, want %v", err, tc.want)
			}
		})
	}
}

func TestConnector_Changes_A410OnAnInitialSyncIsNotATokenRefusal(t *testing.T) {
	t.Parallel()

	s := newFakeServer()
	c, cred := newConnector(t, s)
	s.on(http.MethodGet, eventsURL, reply(http.StatusGone, `{}`))

	_, err := c.Changes(context.Background(), cred, "alex@example.com", provider.SyncToken{})
	if errors.Is(err, provider.ErrSyncTokenInvalid) {
		t.Fatalf("an initial sync has no token to refuse: %v", err)
	}
	if !errors.Is(err, google.ErrGone) {
		t.Fatalf("got %v, want ErrGone", err)
	}
}
