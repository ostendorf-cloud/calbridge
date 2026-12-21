// SPDX-License-Identifier: Elastic-2.0

package google

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/ostendorf-cloud/calbridge/internal/connector"
)

// eventsServer answers the events endpoint with the handler and records every query.
type eventsServer struct {
	mu      sync.Mutex
	queries []url.Values
}

func (s *eventsServer) record(r *http.Request) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.queries = append(s.queries, r.URL.Query())
}

func (s *eventsServer) calls() []url.Values {
	s.mu.Lock()
	defer s.mu.Unlock()
	return append([]url.Values(nil), s.queries...)
}

func eventsPath(t *testing.T, r *http.Request, id string) {
	t.Helper()
	if want := "/calendar/v3/calendars/" + id + "/events"; r.URL.EscapedPath() != want {
		t.Errorf("path = %q, want %q", r.URL.EscapedPath(), want)
	}
	if r.Header.Get("Authorization") != "Bearer access" {
		t.Errorf("Authorization = %q", r.Header.Get("Authorization"))
	}
}

const fullPageOne = `{"timeZone":"Europe/Berlin","nextPageToken":"page-2","items":[
	{"id":"e1","status":"confirmed","summary":"Planning","location":"Room 4","description":"Agenda",
	 "start":{"dateTime":"2026-12-21T09:00:00+01:00","timeZone":"Europe/Berlin"},"end":{"dateTime":"2026-12-21T10:00:00+01:00"},
	 "extendedProperties":{"private":{"calbridgeCopyId":"copy-1","other":"x"}}},
	{"id":"e2","status":"confirmed","summary":"Holiday","start":{"date":"2026-12-24"},"end":{"date":"2026-12-26"},"transparency":"transparent"},
	{"id":"e3","status":"` + statusCanceled + `"}]}`

const fullPageTwo = `{"timeZone":"Europe/Berlin","nextSyncToken":"sync-1","items":[
	{"id":"r_20261222T100000Z","recurringEventId":"r","status":"confirmed","summary":"Standup","visibility":"private",
	 "start":{"dateTime":"2026-12-22T10:00:00Z"},"end":{"dateTime":"2026-12-22T10:15:00Z"}},
	{"id":"old","status":"confirmed","summary":"Last year","start":{"dateTime":"2025-01-01T10:00:00Z"},"end":{"dateTime":"2025-01-01T11:00:00Z"}}]}`

func TestChangesFullPass(t *testing.T) {
	t.Parallel()

	var srv eventsServer
	f := newFake(t, func(w http.ResponseWriter, r *http.Request) {
		srv.record(r)
		eventsPath(t, r, "anna@example.org")
		switch r.URL.Query().Get("pageToken") {
		case "":
			_, _ = w.Write([]byte(fullPageOne))
		case "page-2":
			_, _ = w.Write([]byte(fullPageTwo))
		default:
			t.Errorf("pageToken = %q", r.URL.Query().Get("pageToken"))
		}
	})
	got, err := f.p.Changes(t.Context(), cred(), "anna@example.org", nil, testNow)
	if err != nil {
		t.Fatalf("Changes: %v", err)
	}
	window := connector.WindowAt(testNow)
	if !got.Full || got.Next.Token != "sync-1" || got.Next.Window != window {
		t.Errorf("Full = %t, Next = %+v", got.Full, got.Next)
	}
	if len(got.Removed) != 0 {
		t.Errorf("Removed = %v: a full pass replaces everything", got.Removed)
	}
	if len(got.Events) != 3 {
		t.Fatalf("events = %d, want 3 (canceled and out of window left out): %+v", len(got.Events), got.Events)
	}

	planning := got.Events[0]
	wantStart := time.Date(2026, 12, 21, 8, 0, 0, 0, time.UTC)
	if planning.ID != "e1" || !planning.Start.Equal(wantStart) || !planning.End.Equal(wantStart.Add(time.Hour)) || planning.Start.Location() != time.UTC {
		t.Errorf("planning = %+v", planning)
	}
	if planning.Title != "Planning" || planning.Location != "Room 4" || planning.Description != "Agenda" ||
		planning.TimeZone != "Europe/Berlin" || planning.Busy != connector.BusyBusy || planning.Private || planning.AllDay {
		t.Errorf("planning = %+v", planning)
	}
	if planning.Marker != "copy-1" {
		t.Errorf("marker = %q", planning.Marker)
	}

	holiday := got.Events[1]
	if !holiday.AllDay || !holiday.Start.Equal(time.Date(2026, 12, 24, 0, 0, 0, 0, time.UTC)) ||
		!holiday.End.Equal(time.Date(2026, 12, 26, 0, 0, 0, 0, time.UTC)) || holiday.Busy != connector.BusyFree || holiday.TimeZone != "" {
		t.Errorf("holiday = %+v", holiday)
	}

	standup := got.Events[2]
	if standup.ID != "r_20261222T100000Z" || standup.SeriesID != "r" || !standup.Private || standup.TimeZone != "Europe/Berlin" || standup.Marker != "" {
		t.Errorf("standup = %+v", standup)
	}

	calls := srv.calls()
	if len(calls) != 2 {
		t.Fatalf("calls = %d, want 2", len(calls))
	}
	for i, q := range calls {
		if q.Get("singleEvents") != "true" || q.Get("maxResults") != "250" {
			t.Errorf("call %d: singleEvents = %q, maxResults = %q", i, q.Get("singleEvents"), q.Get("maxResults"))
		}
		if q.Get("timeMin") != window.Start.Format(time.RFC3339) || q.Get("timeMax") != window.End.Format(time.RFC3339) {
			t.Errorf("call %d: timeMin = %q, timeMax = %q", i, q.Get("timeMin"), q.Get("timeMax"))
		}
		if q.Get("syncToken") != "" {
			t.Errorf("call %d sends a syncToken", i)
		}
	}
}

func TestChangesIncrementalPass(t *testing.T) {
	t.Parallel()

	var srv eventsServer
	f := newFake(t, func(w http.ResponseWriter, r *http.Request) {
		srv.record(r)
		eventsPath(t, r, "cal")
		_, _ = w.Write([]byte(`{"timeZone":"UTC","nextSyncToken":"sync-2","items":[
			{"id":"changed","status":"confirmed","summary":"Moved","start":{"dateTime":"2026-12-23T10:00:00Z"},"end":{"dateTime":"2026-12-23T11:00:00Z"}},
			{"id":"gone","status":"` + statusCanceled + `"},
			{"id":"moved-out","status":"confirmed","summary":"Far away","start":{"dateTime":"2030-01-01T10:00:00Z"},"end":{"dateTime":"2030-01-01T11:00:00Z"}},
			{"id":"moved-back","status":"confirmed","summary":"Past","start":{"dateTime":"2020-01-01T10:00:00Z"},"end":{"dateTime":"2020-01-01T11:00:00Z"}}]}`))
	})
	window := connector.WindowAt(testNow)
	got, err := f.p.Changes(t.Context(), cred(), "cal", &connector.Cursor{Window: window, Token: "sync-1"}, testNow)
	if err != nil {
		t.Fatalf("Changes: %v", err)
	}
	if got.Full || got.Next.Token != "sync-2" || got.Next.Window != window {
		t.Errorf("Full = %t, Next = %+v", got.Full, got.Next)
	}
	if len(got.Events) != 1 || got.Events[0].ID != "changed" {
		t.Errorf("events = %+v", got.Events)
	}
	if strings.Join(got.Removed, ",") != "gone,moved-out,moved-back" {
		t.Errorf("Removed = %v", got.Removed)
	}
	calls := srv.calls()
	if len(calls) != 1 {
		t.Fatalf("calls = %d", len(calls))
	}
	q := calls[0]
	if q.Get("syncToken") != "sync-1" || q.Get("singleEvents") != "true" {
		t.Errorf("syncToken = %q, singleEvents = %q", q.Get("syncToken"), q.Get("singleEvents"))
	}
	// Google refuses these together with a syncToken.
	for _, forbidden := range []string{"timeMin", "timeMax", "updatedMin", "q", "orderBy", "showDeleted", "iCalUID"} {
		if _, ok := q[forbidden]; ok {
			t.Errorf("an incremental pass sends %s", forbidden)
		}
	}
}

func TestChangesIncrementalPaging(t *testing.T) {
	t.Parallel()

	var srv eventsServer
	f := newFake(t, func(w http.ResponseWriter, r *http.Request) {
		srv.record(r)
		if r.URL.Query().Get("pageToken") == "" {
			_, _ = w.Write([]byte(`{"nextPageToken":"p2","items":[]}`))
			return
		}
		_, _ = w.Write([]byte(`{"nextSyncToken":"sync-3","items":[]}`))
	})
	got, err := f.p.Changes(t.Context(), cred(), "cal", &connector.Cursor{Window: connector.WindowAt(testNow), Token: "sync-1"}, testNow)
	if err != nil || got.Next.Token != "sync-3" {
		t.Fatalf("Changes = %+v, %v", got, err)
	}
	calls := srv.calls()
	if len(calls) != 2 || calls[1].Get("syncToken") != "sync-1" || calls[1].Get("pageToken") != "p2" {
		t.Errorf("calls = %v", calls)
	}
}

func TestChangesGoneStartsAFullPass(t *testing.T) {
	t.Parallel()

	var srv eventsServer
	f := newFake(t, func(w http.ResponseWriter, r *http.Request) {
		srv.record(r)
		if r.URL.Query().Get("syncToken") != "" {
			w.WriteHeader(http.StatusGone)
			_, _ = w.Write([]byte(`{"error":{"code":410,"message":"Sync token is no longer valid, a full sync is required.","errors":[{"reason":"fullSyncRequired"}]}}`))
			return
		}
		_, _ = w.Write([]byte(`{"nextSyncToken":"sync-new","items":[
			{"id":"e","status":"confirmed","summary":"x","start":{"dateTime":"2026-12-23T10:00:00Z"},"end":{"dateTime":"2026-12-23T11:00:00Z"}}]}`))
	})
	got, err := f.p.Changes(t.Context(), cred(), "cal", &connector.Cursor{Window: connector.WindowAt(testNow), Token: "sync-old"}, testNow)
	if err != nil {
		t.Fatalf("Changes: %v", err)
	}
	if !got.Full || got.Next.Token != "sync-new" || len(got.Events) != 1 {
		t.Errorf("Changes = %+v", got)
	}
	calls := srv.calls()
	if len(calls) != 2 || calls[1].Get("timeMin") == "" || calls[1].Get("syncToken") != "" {
		t.Errorf("calls = %v", calls)
	}
}

func TestChangesRolledWindowStartsAFullPass(t *testing.T) {
	t.Parallel()

	var srv eventsServer
	f := newFake(t, func(w http.ResponseWriter, r *http.Request) {
		srv.record(r)
		_, _ = w.Write([]byte(`{"nextSyncToken":"sync-new","items":[]}`))
	})
	old := connector.WindowAt(testNow.Add(-8 * 24 * time.Hour))
	got, err := f.p.Changes(t.Context(), cred(), "cal", &connector.Cursor{Window: old, Token: "sync-old"}, testNow)
	if err != nil {
		t.Fatalf("Changes: %v", err)
	}
	if !got.Full || got.Next.Window != connector.WindowAt(testNow) {
		t.Errorf("Changes = %+v", got)
	}
	if calls := srv.calls(); len(calls) != 1 || calls[0].Get("syncToken") != "" {
		t.Errorf("calls = %v: the old token must not be sent", calls)
	}

	// Seven days behind is still the same window.
	srv.queries = nil
	near := connector.WindowAt(testNow.Add(-7 * 24 * time.Hour))
	got, err = f.p.Changes(t.Context(), cred(), "cal", &connector.Cursor{Window: near, Token: "sync-old"}, testNow)
	if err != nil || got.Full || got.Next.Window != near {
		t.Errorf("Changes = %+v, %v", got, err)
	}
}

func TestChangesCursorWithoutTokenIsAFullPass(t *testing.T) {
	t.Parallel()

	f := newFake(t, func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write([]byte(`{"nextSyncToken":"s","items":[]}`))
	})
	got, err := f.p.Changes(t.Context(), cred(), "cal", &connector.Cursor{Window: connector.WindowAt(testNow)}, testNow)
	if err != nil || !got.Full {
		t.Errorf("Changes = %+v, %v", got, err)
	}
}

func TestChangesEscapesTheCalendarID(t *testing.T) {
	t.Parallel()

	f := newFake(t, func(w http.ResponseWriter, r *http.Request) {
		eventsPath(t, r, "en.german%23holiday@group.v.calendar.google.com")
		_, _ = w.Write([]byte(`{"nextSyncToken":"s","items":[]}`))
	})
	if _, err := f.p.Changes(t.Context(), cred(), "en.german#holiday@group.v.calendar.google.com", nil, testNow); err != nil {
		t.Fatalf("Changes: %v", err)
	}
}

func TestChangesRetriesThrottling(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name   string
		status int
		body   string
		header string
	}{
		{"429", 429, `{"error":{"code":429}}`, "7"},
		{"rate limit 403", 403, `{"error":{"code":403,"errors":[{"reason":"rateLimitExceeded"}],"status":"PERMISSION_DENIED"}}`, "7"},
		{"user rate limit 403", 403, `{"error":{"code":403,"errors":[{"reason":"userRateLimitExceeded"}]}}`, "7"},
		{"503", 503, `{"error":{"code":503}}`, "7"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			var mu sync.Mutex
			calls := 0
			f := newFake(t, func(w http.ResponseWriter, _ *http.Request) {
				mu.Lock()
				calls++
				n := calls
				mu.Unlock()
				if n < 3 {
					w.Header().Set("Retry-After", tt.header)
					w.WriteHeader(tt.status)
					_, _ = w.Write([]byte(tt.body))
					return
				}
				_, _ = w.Write([]byte(`{"nextSyncToken":"s","items":[]}`))
			})
			if _, err := f.p.Changes(t.Context(), cred(), "cal", nil, testNow); err != nil {
				t.Fatalf("Changes: %v", err)
			}
			if got := f.slept(); len(got) != 2 || got[0] != 7*time.Second || got[1] != 7*time.Second {
				t.Errorf("sleeps = %v, want two of 7s", got)
			}
		})
	}
}

func TestChangesThrottledForGood(t *testing.T) {
	t.Parallel()

	for _, tt := range []struct {
		name   string
		status int
		body   string
	}{
		{"429", 429, `{"error":{"code":429,"message":"Dinner with Anna"}}`},
		{"rate limit 403", 403, `{"error":{"code":403,"message":"Dinner with Anna","errors":[{"reason":"rateLimitExceeded"}]}}`},
	} {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			var mu sync.Mutex
			calls := 0
			f := newFake(t, func(w http.ResponseWriter, _ *http.Request) {
				mu.Lock()
				calls++
				mu.Unlock()
				w.Header().Set("Retry-After", "30")
				w.WriteHeader(tt.status)
				_, _ = w.Write([]byte(tt.body))
			})
			_, err := f.p.Changes(t.Context(), cred(), "cal", nil, testNow)
			if got := code(t, err); got != connector.CodeThrottled {
				t.Errorf("code = %q", got)
			}
			var ce *connector.Error
			if !errors.As(err, &ce) || ce.RetryAfter != 30*time.Second {
				t.Errorf("error = %#v, want RetryAfter 30s", err)
			}
			if calls != maxRetries+1 {
				t.Errorf("calls = %d, want %d", calls, maxRetries+1)
			}
			if strings.Contains(err.Error(), "Dinner") {
				t.Errorf("the error holds provider text: %v", err)
			}
		})
	}
}

func TestChangesErrorCodes(t *testing.T) {
	t.Parallel()

	tests := []struct {
		status int
		body   string
		want   connector.Code
	}{
		{401, `{"error":{"code":401,"message":"Invalid Credentials"}}`, connector.CodeReauthorize},
		{403, `{"error":{"code":403,"message":"Forbidden","errors":[{"reason":"forbidden"}]}}`, connector.CodeForbidden},
		{404, `{"error":{"code":404,"message":"Not Found"}}`, connector.CodeNotFound},
		{410, `{"error":{"code":410}}`, connector.CodeInvalidResponse}, // on a full pass
		{400, `{"error":{"code":400,"message":"Dinner with Anna"}}`, connector.CodeInvalidResponse},
		{500, `{"error":{"code":500}}`, connector.CodeUnavailable},
		{502, `bad gateway`, connector.CodeUnavailable},
		{200, `not json`, connector.CodeInvalidResponse},
		{200, `{"items":[]}`, connector.CodeInvalidResponse},                                           // no sync token
		{200, `{"nextSyncToken":"s","items":[{"status":"confirmed"}]}`, connector.CodeInvalidResponse}, // no ID
		{200, `{"nextSyncToken":"s","items":[{"id":"e","status":"confirmed"}]}`, connector.CodeInvalidResponse},
		{200, `{"nextSyncToken":"s","items":[{"id":"e","start":{"dateTime":"yesterday"},"end":{"dateTime":"today"}}]}`, connector.CodeInvalidResponse},
		{200, `{"nextSyncToken":"s","items":[{"id":"e","start":{"date":"2026-13-45"},"end":{"date":"2026-12-26"}}]}`, connector.CodeInvalidResponse},
	}
	for i, tt := range tests {
		t.Run(fmt.Sprintf("%d-%d", tt.status, i), func(t *testing.T) {
			t.Parallel()
			f := newFake(t, func(w http.ResponseWriter, _ *http.Request) {
				w.WriteHeader(tt.status)
				_, _ = w.Write([]byte(tt.body))
			})
			_, err := f.p.Changes(t.Context(), cred(), "cal", nil, testNow)
			got := code(t, err)
			if got != tt.want {
				t.Errorf("code = %q, want %q", got, tt.want)
			}
			// The text of every error is the code and nothing else.
			if err.Error() != "connector: "+string(got) {
				t.Errorf("error text = %q", err.Error())
			}
		})
	}
}

func TestChangesNetworkErrorHoldsNoURL(t *testing.T) {
	t.Parallel()

	f := newFake(t, func(http.ResponseWriter, *http.Request) {})
	f.srv.Close()
	_, err := f.p.Changes(t.Context(), cred(), "cal", &connector.Cursor{Window: connector.WindowAt(testNow), Token: "secret-sync-token"}, testNow)
	if got := code(t, err); got != connector.CodeUnavailable {
		t.Errorf("code = %q", got)
	}
	if strings.Contains(err.Error(), "secret-sync-token") || strings.Contains(err.Error(), "127.0.0.1") {
		t.Errorf("the error holds the URL: %v", err)
	}
}

func TestChangesStopsWithTheContext(t *testing.T) {
	t.Parallel()

	f := newFake(t, func(http.ResponseWriter, *http.Request) {})
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	_, err := f.p.Changes(ctx, cred(), "cal", nil, testNow)
	if !errors.Is(err, context.Canceled) || connector.CodeOf(err) != "" {
		t.Errorf("error = %v, want the error of the context", err)
	}
}
