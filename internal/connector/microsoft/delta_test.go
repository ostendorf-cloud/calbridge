// SPDX-License-Identifier: Elastic-2.0

package microsoft

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/google/go-cmp/cmp"

	"github.com/ostendorf-cloud/calbridge/internal/connector"
)

const canceledKey = "isCancelled" // spelling-ok: the name of the Graph field

func evJSON(id, start, end string, extra string) string {
	return fmt.Sprintf(`{"id":%q,"seriesMasterId":"series-1","subject":"Title %s","isAllDay":false,"%s":false,
		"sensitivity":"normal","showAs":"busy","originalStartTimeZone":"W. Europe Standard Time",
		"start":{"dateTime":%q,"timeZone":"UTC"},"end":{"dateTime":%q,"timeZone":"UTC"},
		"location":{"displayName":"Room 1"},"body":{"contentType":"text","content":"Notes"}%s}`, id, id, canceledKey, start, end, extra)
}

// graphState is a fake Graph that records its requests.
type graphState struct {
	mu       sync.Mutex
	requests []*http.Request
	batches  [][]string // event IDs of each batch request
	markers  map[string]string
	handle   func(w http.ResponseWriter, r *http.Request, base string) bool
}

func (g *graphState) serve(base func() string) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		g.mu.Lock()
		g.requests = append(g.requests, r)
		g.mu.Unlock()
		if r.URL.Path == "/v1.0/$batch" {
			g.serveBatch(w, r)
			return
		}
		if g.handle != nil && g.handle(w, r, base()) {
			return
		}
		http.NotFound(w, r)
	}
}

func (g *graphState) serveBatch(w http.ResponseWriter, r *http.Request) {
	raw, _ := io.ReadAll(r.Body)
	var in struct {
		Requests []batchRequest `json:"requests"`
	}
	if err := json.Unmarshal(raw, &in); err != nil {
		http.Error(w, "bad", 400)
		return
	}
	var ids []string
	var out []string
	for _, req := range in.Requests {
		id, _ := url.PathUnescape(strings.TrimPrefix(strings.SplitN(req.URL, "?", 2)[0], "/me/calendars/cal-1/events/"))
		ids = append(ids, id)
		body := fmt.Sprintf(`{"id":%q}`, id)
		if m, ok := g.markers[id]; ok {
			body = fmt.Sprintf(`{"id":%q,"singleValueExtendedProperties":[{"id":%q,"value":%q}]}`, id, MarkerPropertyID, m)
		}
		out = append(out, fmt.Sprintf(`{"id":%q,"status":200,"body":%s}`, req.ID, body))
	}
	g.mu.Lock()
	g.batches = append(g.batches, ids)
	g.mu.Unlock()
	_, _ = fmt.Fprintf(w, `{"responses":[%s]}`, strings.Join(out, ","))
}

func newGraph(t *testing.T, g *graphState) *fake {
	t.Helper()
	var f *fake
	f = newFake(t, g.serve(func() string { return f.srv.URL + "/v1.0" }))
	return f
}

func deltaPath(id string) string { return "/v1.0/me/calendars/" + id + "/calendarView/delta" }

func TestFirstPassAndSecondPass(t *testing.T) {
	t.Parallel()

	g := &graphState{markers: map[string]string{"e2": "copy-42"}}
	g.handle = func(w http.ResponseWriter, r *http.Request, base string) bool {
		if r.URL.Path != deltaPath("cal-1") {
			return false
		}
		if got := r.Header.Get("Prefer"); got != deltaPreferences {
			t.Errorf("Prefer = %q", got)
		}
		if r.Header.Get("Authorization") != "Bearer access" {
			t.Errorf("Authorization = %q", r.Header.Get("Authorization"))
		}
		q := r.URL.Query()
		switch {
		case q.Get("startDateTime") != "" && q.Get("page") == "":
			if q.Get("startDateTime") != "2026-11-20T00:00:00Z" || q.Get("endDateTime") != "2027-12-20T00:00:00Z" {
				t.Errorf("window = %s to %s", q.Get("startDateTime"), q.Get("endDateTime"))
			}
			_, _ = fmt.Fprintf(w, `{"value":[%s],"@odata.nextLink":"%s%s?page=2"}`,
				evJSON("e1", "2026-12-21T09:00:00.0000000", "2026-12-21T10:00:00.0000000", ""), base, "/me/calendars/cal-1/calendarView/delta")
		case q.Get("page") == "2":
			_, _ = fmt.Fprintf(w, `{"value":[%s,%s],"@odata.deltaLink":"%s%s?$deltatoken=T1"}`,
				evJSON("e2", "2026-12-22T00:00:00.0000000", "2026-12-23T00:00:00.0000000", `,"isAllDay":false`),
				evJSON("old", "2020-01-01T09:00:00.0000000", "2020-01-01T10:00:00.0000000", ""),
				base, "/me/calendars/cal-1/calendarView/delta")
		case q.Get("$deltatoken") == "T1":
			_, _ = fmt.Fprintf(w, `{"value":[%s,{"id":"e1","@removed":{"reason":"deleted"}},%s],"@odata.deltaLink":"%s%s?$deltatoken=T2"}`,
				evJSON("e2", "2026-12-22T00:00:00.0000000", "2026-12-23T00:00:00.0000000", ""),
				evJSON("far", "2030-01-01T09:00:00.0000000", "2030-01-01T10:00:00.0000000", ""),
				base, "/me/calendars/cal-1/calendarView/delta")
		default:
			t.Errorf("unexpected %s", r.URL)
		}
		return true
	}
	f := newGraph(t, g)

	first, err := f.p.Changes(context.Background(), cred(), "cal-1", nil, testNow)
	if err != nil {
		t.Fatalf("first pass: %v", err)
	}
	if !first.Full || len(first.Events) != 2 || len(first.Removed) != 0 {
		t.Fatalf("first = full %v, %d events, removed %v", first.Full, len(first.Events), first.Removed)
	}
	e1 := first.Events[0]
	want := connector.Event{
		ID: "e1", SeriesID: "series-1",
		Start: time.Date(2026, 12, 21, 9, 0, 0, 0, time.UTC), End: time.Date(2026, 12, 21, 10, 0, 0, 0, time.UTC),
		TimeZone: "Europe/Berlin", Busy: connector.BusyBusy, Title: "Title e1", Location: "Room 1", Description: "Notes",
	}
	if diff := cmp.Diff(want, e1); diff != "" {
		t.Errorf("event (-want +got):\n%s", diff)
	}
	if first.Events[1].Marker != "copy-42" || first.Events[0].Marker != "" {
		t.Errorf("markers = %q, %q", first.Events[0].Marker, first.Events[1].Marker)
	}
	wantWindow := connector.WindowAt(testNow)
	if first.Next.Window != wantWindow || !strings.HasSuffix(first.Next.Token, "$deltatoken=T1") {
		t.Errorf("cursor = %+v", first.Next)
	}

	second, err := f.p.Changes(context.Background(), cred(), "cal-1", &first.Next, testNow.Add(time.Hour))
	if err != nil {
		t.Fatalf("second pass: %v", err)
	}
	if second.Full {
		t.Error("second pass is full")
	}
	if len(second.Events) != 1 || second.Events[0].ID != "e2" {
		t.Errorf("events = %+v", second.Events)
	}
	if diff := cmp.Diff([]string{"e1", "far"}, second.Removed); diff != "" {
		t.Errorf("removed (-want +got):\n%s", diff)
	}
	if second.Next.Window != wantWindow || !strings.HasSuffix(second.Next.Token, "$deltatoken=T2") {
		t.Errorf("cursor = %+v", second.Next)
	}
}

func TestGoneStartsAFullPass(t *testing.T) {
	t.Parallel()

	for _, tt := range []struct {
		name   string
		status int
		body   string
	}{
		{"410", 410, `{"error":{"code":"Gone","message":"x"}}`},
		{"syncStateNotFound", 400, `{"error":{"code":"syncStateNotFound","message":"x"}}`},
		{"resyncRequired", 400, `{"error":{"code":"resyncRequired","message":"x"}}`},
	} {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			g := &graphState{}
			g.handle = func(w http.ResponseWriter, r *http.Request, base string) bool {
				if r.URL.Query().Get("$deltatoken") == "OLD" {
					w.WriteHeader(tt.status)
					_, _ = w.Write([]byte(tt.body))
					return true
				}
				if r.URL.Query().Get("startDateTime") == "" {
					t.Errorf("full pass without a window: %s", r.URL)
				}
				_, _ = fmt.Fprintf(w, `{"value":[%s],"@odata.deltaLink":"%s/me/calendars/cal-1/calendarView/delta?$deltatoken=NEW"}`,
					evJSON("e1", "2026-12-21T09:00:00.0000000", "2026-12-21T10:00:00.0000000", ""), base)
				return true
			}
			f := newGraph(t, g)
			window := connector.WindowAt(testNow)
			cur := &connector.Cursor{Window: window, Token: f.srv.URL + "/v1.0/me/calendars/cal-1/calendarView/delta?$deltatoken=OLD"}
			got, err := f.p.Changes(context.Background(), cred(), "cal-1", cur, testNow)
			if err != nil {
				t.Fatalf("Changes: %v", err)
			}
			if !got.Full || len(got.Events) != 1 || got.Next.Window != window {
				t.Errorf("got = full %v, %d events, window %+v", got.Full, len(got.Events), got.Next.Window)
			}
		})
	}
}

func TestOldWindowStartsANewWindow(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name     string
		age      time.Duration
		wantFull bool
	}{
		{"7 days: keep following", 7 * 24 * time.Hour, false},
		{"8 days: new window", 8 * 24 * time.Hour, true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			var sawWindow bool
			g := &graphState{}
			g.handle = func(w http.ResponseWriter, r *http.Request, base string) bool {
				sawWindow = r.URL.Query().Get("startDateTime") != ""
				_, _ = fmt.Fprintf(w, `{"value":[],"@odata.deltaLink":"%s/me/calendars/cal-1/calendarView/delta?$deltatoken=N"}`, base)
				return true
			}
			f := newGraph(t, g)
			old := connector.WindowAt(testNow.Add(-tt.age))
			cur := &connector.Cursor{Window: old, Token: f.srv.URL + "/v1.0/me/calendars/cal-1/calendarView/delta?$deltatoken=OLD"}
			got, err := f.p.Changes(context.Background(), cred(), "cal-1", cur, testNow)
			if err != nil {
				t.Fatalf("Changes: %v", err)
			}
			if got.Full != tt.wantFull || sawWindow != tt.wantFull {
				t.Errorf("full = %v, window in URL = %v, want %v", got.Full, sawWindow, tt.wantFull)
			}
			wantWindow := old
			if tt.wantFull {
				wantWindow = connector.WindowAt(testNow)
			}
			if got.Next.Window != wantWindow {
				t.Errorf("window = %+v, want %+v", got.Next.Window, wantWindow)
			}
		})
	}
}

func TestChangesErrors(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name   string
		answer func(w http.ResponseWriter)
		want   connector.Code
	}{
		{"404", func(w http.ResponseWriter) { w.WriteHeader(404) }, connector.CodeNotFound},
		{"403", func(w http.ResponseWriter) { w.WriteHeader(403) }, connector.CodeForbidden},
		{"not json", func(w http.ResponseWriter) { _, _ = w.Write([]byte("<html>")) }, connector.CodeInvalidResponse},
		{"no delta link", func(w http.ResponseWriter) { _, _ = w.Write([]byte(`{"value":[]}`)) }, connector.CodeInvalidResponse},
		{"foreign delta link", func(w http.ResponseWriter) {
			_, _ = w.Write([]byte(`{"value":[],"@odata.deltaLink":"https://evil.example/x"}`))
		}, connector.CodeInvalidResponse},
		{"bad time", func(w http.ResponseWriter) {
			_, _ = fmt.Fprintf(w, `{"value":[%s],"@odata.deltaLink":"x"}`, evJSON("e", "soon", "later", ""))
		}, connector.CodeInvalidResponse},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			f := newFake(t, func(w http.ResponseWriter, _ *http.Request) { tt.answer(w) })
			_, err := f.p.Changes(context.Background(), cred(), "cal-1", nil, testNow)
			if got := code(t, err); got != tt.want {
				t.Errorf("code = %q, want %q", got, tt.want)
			}
		})
	}
}

func TestEventMapping(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name  string
		extra string
		check func(connector.Event) bool
	}{
		{"free", `,"showAs":"free"`, func(e connector.Event) bool { return e.Busy == connector.BusyFree }},
		{"oof", `,"showAs":"oof"`, func(e connector.Event) bool { return e.Busy == connector.BusyOOF }},
		{"tentative", `,"showAs":"tentative"`, func(e connector.Event) bool { return e.Busy == connector.BusyTentative }},
		{"working elsewhere is busy", `,"showAs":"workingElsewhere"`, func(e connector.Event) bool { return e.Busy == connector.BusyBusy }},
		{"private", `,"sensitivity":"private"`, func(e connector.Event) bool { return e.Private }},
		{"cancelled", `,"isCancelled":true`, func(e connector.Event) bool { return e.Canceled }}, // spelling-ok: the name of the Graph field
		{"all day", `,"isAllDay":true`, func(e connector.Event) bool { return e.AllDay }},
		{"custom zone is empty", `,"originalStartTimeZone":"tzone://Microsoft/Custom"`, func(e connector.Event) bool { return e.TimeZone == "" }},
		{"IANA zone", `,"originalStartTimeZone":"Asia/Tokyo"`, func(e connector.Event) bool { return e.TimeZone == "Asia/Tokyo" }},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			g := &graphState{}
			g.handle = func(w http.ResponseWriter, _ *http.Request, base string) bool {
				// The later key wins in encoding/json, so extra overrides the defaults.
				_, _ = fmt.Fprintf(w, `{"value":[%s],"@odata.deltaLink":"%s/x"}`,
					evJSON("e1", "2026-12-21T00:00:00", "2026-12-22T00:00:00", tt.extra), base)
				return true
			}
			f := newGraph(t, g)
			got, err := f.p.Changes(context.Background(), cred(), "cal-1", nil, testNow)
			if err != nil || len(got.Events) != 1 {
				t.Fatalf("Changes: %v, %d events", err, len(got.Events))
			}
			if !tt.check(got.Events[0]) {
				t.Errorf("event = %+v", got.Events[0])
			}
		})
	}
}
