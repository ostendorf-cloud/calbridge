// SPDX-License-Identifier: Elastic-2.0

package google

import (
	"net/http"
	"strings"
	"testing"

	"github.com/ostendorf-cloud/calbridge/internal/connector"
)

func TestCalendars(t *testing.T) {
	t.Parallel()

	var pages int
	f := newFake(t, func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/calendar/v3/users/me/calendarList" {
			t.Errorf("path = %q", r.URL.Path)
		}
		if r.Header.Get("Authorization") != "Bearer access" {
			t.Errorf("Authorization = %q", r.Header.Get("Authorization"))
		}
		if r.URL.Query().Get("minAccessRole") != "reader" {
			t.Errorf("minAccessRole = %q", r.URL.Query().Get("minAccessRole"))
		}
		if q := r.URL.Query(); q.Get("showHidden") != "true" || !strings.Contains(q.Get("fields"), "hidden") {
			t.Error("missing hidden calendars")
		}
		pages++
		switch r.URL.Query().Get("pageToken") {
		case "":
			_, _ = w.Write([]byte(`{"nextPageToken":"p2","items":[
				{"id":"team@group.calendar.google.com","hidden":true,"summary":"Team","backgroundColor":"#0b8043","accessRole":"writer"},
				{"id":"busy@example.org","summary":"Busy times only","accessRole":"freeBusyReader"},
				{"id":"holidays#holiday@group.v.calendar.google.com","summary":"Holidays","backgroundColor":"#16a765","accessRole":"reader"}]}`))
		case "p2":
			_, _ = w.Write([]byte(`{"items":[
				{"id":"anna@example.org","summary":"anna@example.org","summaryOverride":"Anna","backgroundColor":"#9fe1e7","accessRole":"owner","primary":true},
				{"id":"unknown@example.org","summary":"Unknown","accessRole":"somethingNew"}]}`))
		default:
			t.Errorf("pageToken = %q", r.URL.Query().Get("pageToken"))
		}
	})
	got, err := f.p.Calendars(t.Context(), cred())
	if err != nil {
		t.Fatalf("Calendars: %v", err)
	}
	want := []connector.Calendar{
		{ID: "anna@example.org", Name: "Anna", Color: "#9fe1e7", Role: connector.RoleOwner},
		{ID: "team@group.calendar.google.com", Hidden: true, Name: "Team", Color: "#0b8043", Role: connector.RoleWriter},
		{ID: "holidays#holiday@group.v.calendar.google.com", Name: "Holidays", Color: "#16a765", Role: connector.RoleReader},
	}
	if len(got) != len(want) {
		t.Fatalf("calendars = %+v", got)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Errorf("calendar %d = %+v, want %+v", i, got[i], want[i])
		}
	}
	if pages != 2 {
		t.Errorf("pages = %d, want 2", pages)
	}
}

func TestCalendarsErrors(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name   string
		status int
		body   string
		want   connector.Code
	}{
		{"expired access token", 401, `{"error":{"code":401,"message":"Invalid Credentials","status":"UNAUTHENTICATED"}}`, connector.CodeReauthorize},
		{"calendar API off", 403, `{"error":{"code":403,"message":"Google Calendar API has not been used in project","errors":[{"reason":"accessNotConfigured"}]}}`, connector.CodeForbidden},
		{"server error", 500, `{"error":{"code":500,"message":"Dinner with Anna"}}`, connector.CodeUnavailable},
		{"bad request", 400, `{"error":{"code":400}}`, connector.CodeInvalidResponse},
		{"no id", 200, `{"items":[{"summary":"x","accessRole":"owner"}]}`, connector.CodeInvalidResponse},
		{"not json", 200, `[`, connector.CodeInvalidResponse},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			f := newFake(t, func(w http.ResponseWriter, _ *http.Request) {
				w.WriteHeader(tt.status)
				_, _ = w.Write([]byte(tt.body))
			})
			_, err := f.p.Calendars(t.Context(), cred())
			if got := code(t, err); got != tt.want {
				t.Errorf("code = %q, want %q", got, tt.want)
			}
			if strings.Contains(err.Error(), "Dinner") || strings.Contains(err.Error(), "Invalid Credentials") {
				t.Errorf("the error holds provider text: %v", err)
			}
		})
	}
}

func TestIncompleteList(t *testing.T) {
	t.Parallel()
	for _, second := range []bool{false, true} {

		f := newFake(t, func(w http.ResponseWriter, r *http.Request) {
			if second && r.URL.Query().Get("pageToken") == "" {
				_, _ = w.Write([]byte(`{"items":[{"id":"a","accessRole":"reader"}],"nextPageToken":"next"}`))
				return
			}
			_, _ = w.Write([]byte(`[`))
		})
		got, err := f.p.Calendars(t.Context(), cred())
		if len(got) != 0 || code(t, err) != connector.CodeInvalidResponse {
			t.Fatalf("second=%v: %v, %v", second, got, err)
		}
	}
}
