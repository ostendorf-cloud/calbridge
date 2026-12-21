// SPDX-License-Identifier: Elastic-2.0

package microsoft

import (
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"testing"
	"time"

	"github.com/ostendorf-cloud/calbridge/internal/connector"
)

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

func berlinCopy() connector.Copy {
	return connector.Copy{
		// 2026-03-29 is the day Berlin changes to summer time: 01:30 UTC is 03:30 local.
		Start:       time.Date(2026, 3, 29, 1, 30, 0, 0, time.UTC),
		End:         time.Date(2026, 3, 29, 2, 30, 0, 0, time.UTC),
		TimeZone:    "Europe/Berlin",
		Busy:        connector.BusyBusy,
		Title:       "Planning",
		Description: "Agenda",
		Location:    "Room 4",
	}
}

func TestCreateSendsTheCopyWithItsMarker(t *testing.T) {
	t.Parallel()

	f := newFake(t, func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost || r.URL.EscapedPath() != "/v1.0/me/calendars/cal%2F1/events" {
			t.Errorf("request = %s %s", r.Method, r.URL.EscapedPath())
		}
		if r.Header.Get("Authorization") != "Bearer access" || r.Header.Get("Content-Type") != "application/json" {
			t.Errorf("headers = %v", r.Header)
		}
		doc := readBody(t, r)
		props := doc["singleValueExtendedProperties"].([]any)
		if len(props) != 1 || props[0].(map[string]any)["id"] != MarkerPropertyID || props[0].(map[string]any)["value"] != "copy-1" {
			t.Errorf("properties = %v", props)
		}
		if doc["subject"] != "Planning" || doc["showAs"] != "busy" || doc["isReminderOn"] != false || doc["isAllDay"] != false {
			t.Errorf("body = %v", doc)
		}
		if _, ok := doc["attendees"]; ok {
			t.Error("a copy has no attendees")
		}
		start := doc["start"].(map[string]any)
		if start["dateTime"] != "2026-03-29T03:30:00.0000000" || start["timeZone"] != "Europe/Berlin" {
			t.Errorf("start = %v: the IANA zone goes in with the local time", start)
		}
		_, _ = w.Write([]byte(`{"id":"new-event"}`))
	})
	id, err := f.p.Create(t.Context(), cred(), "cal/1", "copy-1", berlinCopy())
	if err != nil || id != "new-event" {
		t.Fatalf("Create = %q, %v", id, err)
	}
}

func TestCreateWithAnUnknownZoneKeepsTheInstantInUTC(t *testing.T) {
	t.Parallel()

	f := newFake(t, func(w http.ResponseWriter, r *http.Request) {
		start := readBody(t, r)["start"].(map[string]any)
		if start["dateTime"] != "2026-03-29T01:30:00.0000000" || start["timeZone"] != "UTC" {
			t.Errorf("start = %v", start)
		}
		_, _ = w.Write([]byte(`{"id":"x"}`))
	})
	c := berlinCopy()
	c.TimeZone = "Customized Time Zone"
	if _, err := f.p.Create(t.Context(), cred(), "c", "copy-1", c); err != nil {
		t.Fatal(err)
	}
}

func TestCreateAllDayFree(t *testing.T) {
	t.Parallel()

	f := newFake(t, func(w http.ResponseWriter, r *http.Request) {
		doc := readBody(t, r)
		start, end := doc["start"].(map[string]any), doc["end"].(map[string]any)
		if doc["isAllDay"] != true || doc["showAs"] != "free" ||
			start["dateTime"] != "2026-12-24T00:00:00.0000000" || end["dateTime"] != "2026-12-26T00:00:00.0000000" || start["timeZone"] != "UTC" {
			t.Errorf("body = %v", doc)
		}
		_, _ = w.Write([]byte(`{"id":"x"}`))
	})
	c := connector.Copy{
		Start: time.Date(2026, 12, 24, 0, 0, 0, 0, time.UTC), End: time.Date(2026, 12, 26, 0, 0, 0, 0, time.UTC),
		AllDay: true, Busy: connector.BusyFree, Title: "Busy",
	}
	if _, err := f.p.Create(t.Context(), cred(), "c", "copy-1", c); err != nil {
		t.Fatal(err)
	}
}

func TestUpdateAndDelete(t *testing.T) {
	t.Parallel()

	var methods []string
	f := newFake(t, func(w http.ResponseWriter, r *http.Request) {
		methods = append(methods, r.Method)
		if r.URL.EscapedPath() != "/v1.0/me/calendars/c/events/ev=1" {
			t.Errorf("path = %s", r.URL.EscapedPath())
		}
		if r.Method == http.MethodPatch {
			if _, ok := readBody(t, r)["singleValueExtendedProperties"]; ok {
				t.Error("an update leaves the marker alone")
			}
			_, _ = w.Write([]byte(`{}`))
			return
		}
		w.WriteHeader(http.StatusNoContent)
	})
	if err := f.p.Update(t.Context(), cred(), "c", "ev=1", "copy-1", berlinCopy()); err != nil {
		t.Fatalf("Update: %v", err)
	}
	if err := f.p.Delete(t.Context(), cred(), "c", "ev=1"); err != nil {
		t.Fatalf("Delete: %v", err)
	}
	if len(methods) != 2 || methods[0] != http.MethodPatch || methods[1] != http.MethodDelete {
		t.Errorf("methods = %v", methods)
	}
}

func TestWriteErrors(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name       string
		status     int
		header     http.Header
		want       connector.Code
		retryAfter time.Duration
	}{
		{name: "unauthorized", status: 401, want: connector.CodeReauthorize},
		{name: "not found", status: 404, want: connector.CodeNotFound},
		{name: "forbidden", status: 403, want: connector.CodeForbidden},
		{name: "too many requests", status: 429, header: http.Header{"Retry-After": {"4"}}, want: connector.CodeThrottled, retryAfter: 4 * time.Second},
		{name: "unavailable with Retry-After", status: 503, header: http.Header{"Retry-After": {"9"}}, want: connector.CodeThrottled, retryAfter: 9 * time.Second},
		{name: "unavailable", status: 503, want: connector.CodeUnavailable},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			f := newFake(t, func(w http.ResponseWriter, _ *http.Request) {
				for k, v := range tt.header {
					w.Header()[k] = v
				}
				w.WriteHeader(tt.status)
				_, _ = w.Write([]byte(`{"error":{"code":"x","message":"Planning with Anna is secret"}}`))
			})
			for name, call := range map[string]func() error{
				"create": func() error { _, err := f.p.Create(t.Context(), cred(), "c", "copy", berlinCopy()); return err },
				"update": func() error { return f.p.Update(t.Context(), cred(), "c", "e", "copy", berlinCopy()) },
				"delete": func() error { return f.p.Delete(t.Context(), cred(), "c", "e") },
			} {
				err := call()
				if got := code(t, err); got != tt.want {
					t.Errorf("%s: code = %q, want %q", name, got, tt.want)
				}
				var ce *connector.Error
				if tt.retryAfter > 0 && (!errors.As(err, &ce) || ce.RetryAfter != tt.retryAfter) {
					t.Errorf("%s: error = %+v, want RetryAfter %s", name, ce, tt.retryAfter)
				}
				if err.Error() != "connector: "+string(tt.want) {
					t.Errorf("%s: error text = %q", name, err.Error())
				}
			}
		})
	}
}
