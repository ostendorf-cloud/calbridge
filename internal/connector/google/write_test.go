// SPDX-License-Identifier: Elastic-2.0

package google

import (
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"testing"
	"time"

	"github.com/ostendorf-cloud/calbridge/internal/connector"
)

func timedCopy() connector.Copy {
	return connector.Copy{
		Start:       time.Date(2026, 12, 21, 8, 0, 0, 0, time.UTC),
		End:         time.Date(2026, 12, 21, 9, 0, 0, 0, time.UTC),
		TimeZone:    "Europe/Berlin",
		Busy:        connector.BusyBusy,
		Title:       "Planning",
		Description: "Agenda",
		Location:    "Room 4",
	}
}

func readBody(t *testing.T, r *http.Request) map[string]any {
	t.Helper()
	raw, err := io.ReadAll(r.Body)
	if err != nil {
		t.Fatal(err)
	}
	var doc map[string]any
	if err := json.Unmarshal(raw, &doc); err != nil {
		t.Fatalf("body %q: %v", raw, err)
	}
	return doc
}

func TestCreateSendsTheCopyWithItsMarker(t *testing.T) {
	t.Parallel()

	f := newFake(t, func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost || r.URL.EscapedPath() != "/calendar/v3/calendars/target@example.org/events" {
			t.Errorf("request = %s %s", r.Method, r.URL.EscapedPath())
		}
		if r.URL.Query().Get("sendUpdates") != "none" {
			t.Errorf("sendUpdates = %q", r.URL.Query().Get("sendUpdates"))
		}
		if r.Header.Get("Authorization") != "Bearer access" || r.Header.Get("Content-Type") != "application/json" {
			t.Errorf("headers = %v", r.Header)
		}
		doc := readBody(t, r)
		props := doc["extendedProperties"].(map[string]any)["private"].(map[string]any)
		if props[MarkerKey] != "copy-1" {
			t.Errorf("private properties = %v", props)
		}
		if doc["summary"] != "Planning" || doc["location"] != "Room 4" || doc["transparency"] != "opaque" {
			t.Errorf("body = %v", doc)
		}
		if _, ok := doc["attendees"]; ok {
			t.Error("a copy has no attendees")
		}
		if doc["reminders"].(map[string]any)["useDefault"] != false {
			t.Errorf("reminders = %v", doc["reminders"])
		}
		start := doc["start"].(map[string]any)
		if start["dateTime"] != "2026-12-21T08:00:00Z" || start["timeZone"] != "Europe/Berlin" {
			t.Errorf("start = %v", start)
		}
		_, _ = w.Write([]byte(`{"id":"new-event"}`))
	})
	id, err := f.p.Create(t.Context(), cred(), "target@example.org", "copy-1", timedCopy())
	if err != nil || id != "new-event" {
		t.Fatalf("Create = %q, %v", id, err)
	}
}

func TestCreateAllDayFreeUsesDates(t *testing.T) {
	t.Parallel()

	f := newFake(t, func(w http.ResponseWriter, r *http.Request) {
		doc := readBody(t, r)
		start, end := doc["start"].(map[string]any), doc["end"].(map[string]any)
		if start["date"] != "2026-12-24" || end["date"] != "2026-12-26" {
			t.Errorf("start = %v, end = %v", start, end)
		}
		if _, ok := start["dateTime"]; ok {
			t.Errorf("an all-day event has no dateTime: %v", start)
		}
		if doc["transparency"] != "transparent" {
			t.Errorf("transparency = %v", doc["transparency"])
		}
		_, _ = w.Write([]byte(`{"id":"x"}`))
	})
	c := connector.Copy{
		Start: time.Date(2026, 12, 24, 0, 0, 0, 0, time.UTC), End: time.Date(2026, 12, 26, 0, 0, 0, 0, time.UTC),
		AllDay: true, Busy: connector.BusyFree, Title: "Busy",
	}
	if _, err := f.p.Create(t.Context(), cred(), "t", "copy-1", c); err != nil {
		t.Fatal(err)
	}
}

func TestUpdateAndDelete(t *testing.T) {
	t.Parallel()

	var methods []string
	f := newFake(t, func(w http.ResponseWriter, r *http.Request) {
		methods = append(methods, r.Method)
		if r.URL.EscapedPath() != "/calendar/v3/calendars/t/events/ev%2F1" || r.URL.Query().Get("sendUpdates") != "none" {
			t.Errorf("request = %s %s", r.Method, r.URL.String())
		}
		if r.Method == http.MethodPut {
			props := readBody(t, r)["extendedProperties"].(map[string]any)["private"].(map[string]any)
			if props[MarkerKey] != "copy-1" {
				t.Errorf("a PUT replaces the event, so it carries the marker again: %v", props)
			}
			_, _ = w.Write([]byte(`{"id":"ev/1"}`))
			return
		}
		w.WriteHeader(http.StatusNoContent)
	})
	if err := f.p.Update(t.Context(), cred(), "t", "ev/1", "copy-1", timedCopy()); err != nil {
		t.Fatalf("Update: %v", err)
	}
	if err := f.p.Delete(t.Context(), cred(), "t", "ev/1"); err != nil {
		t.Fatalf("Delete: %v", err)
	}
	if len(methods) != 2 || methods[0] != http.MethodPut || methods[1] != http.MethodDelete {
		t.Errorf("methods = %v", methods)
	}
}

func TestWriteErrors(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name       string
		status     int
		body       string
		header     http.Header
		want       connector.Code
		retryAfter time.Duration
	}{
		{name: "unauthorized", status: 401, want: connector.CodeReauthorize},
		{name: "not found", status: 404, want: connector.CodeNotFound},
		{name: "gone", status: 410, want: connector.CodeNotFound},
		{name: "not the owner", status: 403, body: `{"error":{"status":"PERMISSION_DENIED","errors":[{"reason":"forbidden"}]}}`, want: connector.CodeForbidden},
		{name: "rate limit 403", status: 403, body: `{"error":{"errors":[{"reason":"rateLimitExceeded"}]}}`, header: http.Header{"Retry-After": {"7"}}, want: connector.CodeThrottled, retryAfter: 7 * time.Second},
		{name: "user rate limit 403", status: 403, body: `{"error":{"errors":[{"reason":"userRateLimitExceeded"}]}}`, want: connector.CodeThrottled},
		{name: "too many requests", status: 429, header: http.Header{"Retry-After": {"3"}}, want: connector.CodeThrottled, retryAfter: 3 * time.Second},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			f := newFake(t, func(w http.ResponseWriter, _ *http.Request) {
				for k, v := range tt.header {
					w.Header()[k] = v
				}
				w.WriteHeader(tt.status)
				_, _ = w.Write([]byte(tt.body))
			})
			for name, call := range map[string]func() error{
				"create": func() error { _, err := f.p.Create(t.Context(), cred(), "t", "c", timedCopy()); return err },
				"update": func() error { return f.p.Update(t.Context(), cred(), "t", "e", "c", timedCopy()) },
				"delete": func() error { return f.p.Delete(t.Context(), cred(), "t", "e") },
			} {
				err := call()
				if got := connector.CodeOf(err); got != tt.want {
					t.Errorf("%s: code = %q, want %q (%v)", name, got, tt.want, err)
				}
				var ce *connector.Error
				if tt.retryAfter > 0 && (!errors.As(err, &ce) || ce.RetryAfter != tt.retryAfter) {
					t.Errorf("%s: error = %+v, want RetryAfter %s", name, ce, tt.retryAfter)
				}
			}
		})
	}
}

func TestWriteRetriesAThrottledCallBeforeItGivesUp(t *testing.T) {
	t.Parallel()

	calls := 0
	f := newFake(t, func(w http.ResponseWriter, _ *http.Request) {
		calls++
		if calls < 3 {
			w.WriteHeader(http.StatusTooManyRequests)
			return
		}
		_, _ = w.Write([]byte(`{"id":"ok"}`))
	})
	id, err := f.p.Create(t.Context(), cred(), "t", "c", timedCopy())
	if err != nil || id != "ok" || calls != 3 {
		t.Fatalf("Create = %q, %v after %d calls", id, err, calls)
	}
}

func TestWriteErrorsCarryNoContent(t *testing.T) {
	t.Parallel()

	f := newFake(t, func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusForbidden)
		_, _ = w.Write([]byte(`{"error":{"message":"Planning with Anna is secret"}}`))
	})
	_, err := f.p.Create(t.Context(), cred(), "t", "c", timedCopy())
	if err == nil || err.Error() != "connector: forbidden" {
		t.Errorf("error = %v", err)
	}
}
