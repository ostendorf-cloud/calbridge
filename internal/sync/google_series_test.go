// Copyright 2026 Simon Ostendorf
// SPDX-License-Identifier: Elastic-2.0

package sync_test

import (
	"context"
	"io"
	"net/http"
	"slices"
	"strings"
	stdsync "sync"
	"testing"
	"time"

	"github.com/ostendorf-cloud/calbridge/internal/provider"
	"github.com/ostendorf-cloud/calbridge/internal/provider/google"
	"github.com/ostendorf-cloud/calbridge/internal/sync"
)

// The tests below read a Google calendar through the real connector, over
// a replayed API, and hand what it reports to the engine. A cancelled
// occurrence of a Google series is the case they exist for: Google lists
// it as an event of its own, the engine's id space has no such event, and
// the engine can only act on it as an exclusion on the master.

const (
	googleCalendar = "alex@example.com"

	// googleMaster is a weekly series, Wednesdays at 09:00 in Berlin from
	// 2 December 2026.
	googleMaster = `{"id":"series1","status":"confirmed","summary":"Weekly sync","iCalUID":"series1@google.com",
		"start":{"dateTime":"2026-12-02T09:00:00+01:00","timeZone":"Europe/Berlin"},
		"end":{"dateTime":"2026-12-02T10:00:00+01:00","timeZone":"Europe/Berlin"},
		"recurrence":["RRULE:FREQ=WEEKLY;BYDAY=WE"]}`

	// googleCancelled is the occurrence of 16 December, which the user
	// deleted. Google keeps no EXDATE for it in the master.
	googleCancelled = `{"id":"series1_20261216T080000Z","status":"cancelled","recurringEventId":"series1",
		"originalStartTime":{"dateTime":"2026-12-16T09:00:00+01:00","timeZone":"Europe/Berlin"}}`
)

// googleNow is a day before the series starts, so the four weeks the
// rolling window covers hold 2, 9, 16 and 23 December.
var googleNow = time.Date(2026, time.December, 1, 8, 0, 0, 0, time.UTC)

// googleAPI replays the Calendar API for one calendar. What a page, the
// series master and the series' occurrences answer is set per test.
type googleAPI struct {
	mu         stdsync.Mutex
	page       string
	occurrence string
}

func (g *googleAPI) set(page, occurrences string) {
	g.mu.Lock()
	defer g.mu.Unlock()

	g.page, g.occurrence = page, occurrences
}

// Do implements google.Doer.
func (g *googleAPI) Do(req *http.Request) (*http.Response, error) {
	g.mu.Lock()
	defer g.mu.Unlock()

	var body string
	switch {
	case req.URL.Path == "/token":
		body = `{"access_token":"test-access-token-not-a-secret","expires_in":3599,"token_type":"Bearer"}`
	case strings.HasSuffix(req.URL.Path, "/events/series1"):
		body = googleMaster
	case req.URL.Query().Get("iCalUID") != "":
		body = g.occurrence
	case strings.HasSuffix(req.URL.Path, "/events"):
		body = g.page
	default:
		return &http.Response{StatusCode: http.StatusNotFound, Body: io.NopCloser(strings.NewReader(`{}`)), Request: req}, nil
	}

	return &http.Response{
		StatusCode: http.StatusOK,
		Header:     http.Header{"Content-Type": []string{"application/json"}},
		Body:       io.NopCloser(strings.NewReader(body)),
		Request:    req,
	}, nil
}

// googleEdge points the harness' edge at a Google source calendar.
func googleEdge(t *testing.T, cfg setup) (*harness, *googleAPI, *google.Connector) {
	t.Helper()

	cfg.window = shortWindow
	cfg.now = googleNow
	h := newHarness(t, cfg)

	api := &googleAPI{}
	connector := google.New(
		google.WithClient(api),
		google.WithOAuth(google.OAuthConfig{ClientID: "test-client-id.example", ClientSecret: "test-client-secret-not-a-secret", RedirectURL: "https://calbridge.example/cb"}),
	)
	cred, err := google.NewCredential(testConnection, "test-refresh-token-not-a-secret")
	if err != nil {
		t.Fatalf("new credential: %v", err)
	}

	h.binding.Source = sync.Endpoint{Connector: connector, Credential: cred, CalendarID: googleCalendar, TimeZone: "Europe/Berlin"}
	h.binder.add(h.binding)

	return h, api, connector
}

// applyChanges reads what changed at Google since token and hands each
// change to the engine, the way a notification does. It returns the
// position to read from next.
func applyChanges(t *testing.T, h *harness, connector *google.Connector, token provider.SyncToken) (provider.SyncToken, []sync.Report) {
	t.Helper()

	var reports []sync.Report
	for range 10 {
		page, err := connector.Changes(context.Background(), h.binding.Source.Credential, googleCalendar, token)
		if err != nil {
			t.Fatalf("read google changes: %v", err)
		}
		for _, change := range page.Changes {
			report, err := h.engine.Apply(context.Background(), h.binding, change)
			if err != nil {
				t.Fatalf("apply %s of %q: %v", change.Kind, change.EventID, err)
			}
			reports = append(reports, report)
		}
		token = page.Token
		if !page.State.More() {
			return token, reports
		}
	}
	t.Fatal("the run did not end")

	return token, reports
}

// starts returns the start of every copy the edge wrote, as wall clock
// readings, in order.
func starts(copies []provider.Event) []string {
	out := make([]string, 0, len(copies))
	for _, c := range copies {
		out = append(out, c.Start.Wall.Format("2006-01-02T15:04"))
	}
	slices.Sort(out)

	return out
}

func TestEngine_Google_ReconcileDropsACancelledOccurrenceAndKeepsItDropped(t *testing.T) {
	t.Parallel()

	h, api, _ := googleEdge(t, setup{})
	api.set(
		`{"items":[`+googleMaster+`,`+googleCancelled+`],"nextSyncToken":"sync-1"}`,
		`{"items":[`+googleMaster+`,`+googleCancelled+`]}`,
	)

	wantActions(t, h.reconcile(), "create/none", "create/none", "create/none")

	want := []string{"2026-12-02T09:00", "2026-12-09T09:00", "2026-12-23T09:00"}
	if got := starts(h.copies()); !slices.Equal(got, want) {
		t.Fatalf("copies start %v, want %v: the cancelled occurrence of 16 December is mirrored", got, want)
	}

	// A pass that mirrors it again would show here, as a create.
	wantActions(t, h.reconcile(), "none/unchanged", "none/unchanged", "none/unchanged")
}

func TestEngine_Google_ApplyRemovesACancelledOccurrenceFromAnExpandedSeries(t *testing.T) {
	t.Parallel()

	h, api, connector := googleEdge(t, setup{})

	// The series is mirrored first, in all four of its occurrences.
	api.set(`{"items":[`+googleMaster+`],"nextSyncToken":"sync-1"}`, `{"items":[`+googleMaster+`]}`)
	token, _ := applyChanges(t, h, connector, provider.SyncToken{})
	if got := len(h.copies()); got != 4 {
		t.Fatalf("copies before the cancellation: got %d, want 4", got)
	}

	// Then the user deletes one occurrence at Google. The incremental sync
	// lists that occurrence and nothing else.
	api.set(`{"items":[`+googleCancelled+`],"nextSyncToken":"sync-2"}`, `{"items":[`+googleMaster+`,`+googleCancelled+`]}`)
	_, reports := applyChanges(t, h, connector, token)

	var got []string
	for _, report := range reports {
		got = append(got, actions(report)...)
	}
	if !slices.Contains(got, "delete/source gone") {
		t.Errorf("operations %v: no copy was deleted", got)
	}
	if slices.Contains(got, "none/unmapped") {
		t.Errorf("operations %v: the cancellation matched no mapping", got)
	}

	want := []string{"2026-12-02T09:00", "2026-12-09T09:00", "2026-12-23T09:00"}
	if now := starts(h.copies()); !slices.Equal(now, want) {
		t.Fatalf("copies start %v, want %v", now, want)
	}
}

func TestEngine_Google_ApplyExcludesACancelledOccurrenceFromACopiedSeries(t *testing.T) {
	t.Parallel()

	// The target holds the rule, so the series is one event and the
	// cancellation reaches it as the master's own change.
	h, api, connector := googleEdge(t, setup{
		targetCaps: provider.Capabilities{CalendarCreation: true, Attendees: true, NativeRecurrence: true},
	})

	api.set(`{"items":[`+googleMaster+`],"nextSyncToken":"sync-1"}`, `{"items":[`+googleMaster+`]}`)
	token, _ := applyChanges(t, h, connector, provider.SyncToken{})
	if rule := h.onlyCopy().Recurrence.Rule; len(rule) != 1 {
		t.Fatalf("rule before the cancellation: %v", rule)
	}

	api.set(`{"items":[`+googleCancelled+`],"nextSyncToken":"sync-2"}`, `{"items":[`+googleMaster+`,`+googleCancelled+`]}`)
	_, reports := applyChanges(t, h, connector, token)

	for _, report := range reports {
		if slices.Contains(actions(report), "none/unmapped") {
			t.Errorf("operations %v: the cancellation matched no mapping", actions(report))
		}
	}
	if rule := h.onlyCopy().Recurrence.Rule; !slices.Contains(rule, "EXDATE:20261216T080000Z") {
		t.Errorf("rule after the cancellation: %v, want the occurrence of 16 December excluded", rule)
	}
}
