// Copyright 2026 Simon Ostendorf
// SPDX-License-Identifier: Elastic-2.0

package microsoft_test

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"reflect"
	"strings"
	"testing"

	"github.com/ostendorf-cloud/calbridge/internal/provider"
	"github.com/ostendorf-cloud/calbridge/internal/provider/microsoft"
)

const (
	primaryID  = "AQMkADAwATM3ZmYAZS0wYzBhLTBiYWQtMDACLTAwCgBGAAADwQ1-primary="
	holidaysID = "AQMkADAwATM3ZmYAZS0wYzBhLTBiYWQtMDACLTAwCgBGAAADwQ1-team="
	mirrorID   = "AQMkADAwATM3ZmYAZS0wYzBhLTBiYWQtMDACLTAwCgBGAAADwQ1-mirror="
	lookalike  = "AQMkADAwATM3ZmYAZS0wYzBhLTBiYWQtMDACLTAwCgBGAAADwQ1-lookalike="
)

// pagedList answers the two recorded calendar pages by $skip.
func pagedList(t *testing.T) func(call) answer {
	t.Helper()

	first, second := fixture(t, "calendars_page1.json"), fixture(t, "calendars_page2.json")

	return func(c call) answer {
		if c.query.Get("$skip") == "2" {
			return second(c)
		}

		return first(c)
	}
}

func TestConnector_Calendars(t *testing.T) {
	t.Parallel()

	s := newFakeServer()
	c, cred := newConnector(t, s)
	s.on(http.MethodGet, calendarsURL, pagedList(t))

	got, err := c.Calendars(context.Background(), cred)
	if err != nil {
		t.Fatalf("calendars: %v", err)
	}

	want := []provider.Calendar{
		{ID: primaryID, Name: "Calendar", Primary: true},
		{ID: holidaysID, Name: "Team holidays", ReadOnly: true},
		{ID: mirrorID, Name: "Work mirror (calbridge)", Managed: true},
		{ID: lookalike, Name: "Shared (calbridge)", ReadOnly: true},
	}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("calendars\n got %+v\nwant %+v", got, want)
	}
	if n := s.count(http.MethodGet, calendarsURL); n != 2 {
		t.Errorf("%d list requests, want 2", n)
	}
	if auth := s.last(t, http.MethodGet, calendarsURL).header.Get("Authorization"); auth != "Bearer "+testAccessToken {
		t.Errorf("authorization %q", auth)
	}
}

func TestConnector_Calendars_RefusesAForeignNextLink(t *testing.T) {
	t.Parallel()

	cases := []struct {
		name string
		link string
	}{
		{name: "other host", link: "https://evil.example/v1.0/me/calendars?$skip=2"},
		{name: "lookalike host", link: "https://graph.microsoft.com.evil.example/v1.0/me/calendars?$skip=2"},
		{name: "host with userinfo", link: "https://graph.microsoft.com@evil.example/v1.0/me/calendars"},
		{name: "plain http", link: "http://graph.microsoft.com/v1.0/me/calendars?$skip=2"},
		{name: "other port", link: "https://graph.microsoft.com:8443/v1.0/me/calendars?$skip=2"},
		{name: "other api version", link: "https://graph.microsoft.com/beta/me/calendars?$skip=2"},
		{name: "encoded version character", link: "https://graph.microsoft.com/v%31.0/me/calendars?$skip=2"},
		{name: "path that climbs out", link: "https://graph.microsoft.com/v1.0evil/me/calendars"},
		{name: "dot dot segment into another version", link: "https://graph.microsoft.com/v1.0/../beta/me/calendars?$skip=2"},
		{name: "dot dot segment later in the path", link: "https://graph.microsoft.com/v1.0/me/../../beta/me/calendars"},
		{name: "dot segment", link: "https://graph.microsoft.com/v1.0/./me/calendars"},
		{name: "encoded dot dot segment", link: "https://graph.microsoft.com/v1.0/%2e%2e/beta/me/calendars"},
		{name: "upper case encoded dot dot segment", link: "https://graph.microsoft.com/v1.0/%2E%2E/beta/me/calendars"},
		{name: "half encoded dot dot segment", link: "https://graph.microsoft.com/v1.0/.%2e/beta/me/calendars"},
		{name: "encoded dot segment", link: "https://graph.microsoft.com/v1.0/%2e/me/calendars"},
		{name: "encoded slash hiding a dot dot", link: "https://graph.microsoft.com/v1.0/..%2fbeta/me/calendars"},
		{name: "encoded backslash", link: "https://graph.microsoft.com/v1.0/me%5c..%5cbeta/calendars"},
		{name: "double slash", link: "https://graph.microsoft.com/v1.0//me/calendars"},
		{name: "double slash later in the path", link: "https://graph.microsoft.com/v1.0/me//calendars"},
		{name: "bad escape", link: "https://graph.microsoft.com/v1.0/me%zz/calendars"},
		{name: "not a url", link: "://"},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			s := newFakeServer()
			c, cred := newConnector(t, s)
			body, err := json.Marshal(map[string]any{"value": []any{}, "@odata.nextLink": tc.link})
			if err != nil {
				t.Fatalf("marshal: %v", err)
			}
			s.on(http.MethodGet, calendarsURL, reply(http.StatusOK, string(body)))

			_, err = c.Calendars(context.Background(), cred)
			if !errors.Is(err, microsoft.ErrServer) {
				t.Fatalf("got %v, want ErrServer", err)
			}
			for _, rec := range s.recorded() {
				if rec.host != "login.microsoftonline.com" && rec.host != "graph.microsoft.com" {
					t.Errorf("a request went to %s", rec.host)
				}
				if rec.method == http.MethodGet && rec.path != "/v1.0/me/calendars" {
					t.Errorf("a request went to %s%s", rec.host, rec.path)
				}
			}
			if n := s.count(http.MethodGet, calendarsURL); n != 1 {
				t.Errorf("%d list requests, want 1: the link must not be followed", n)
			}
		})
	}
}

func TestConnector_Calendars_StopsAtAnEndlessList(t *testing.T) {
	t.Parallel()

	s := newFakeServer()
	c, cred := newConnector(t, s)
	s.on(http.MethodGet, calendarsURL, reply(http.StatusOK,
		`{"value":[],"@odata.nextLink":"https://graph.microsoft.com/v1.0/me/calendars?$skip=1"}`))

	_, err := c.Calendars(context.Background(), cred)
	if !errors.Is(err, microsoft.ErrServer) {
		t.Fatalf("got %v, want ErrServer", err)
	}
}

func TestConnector_CreateCalendar(t *testing.T) {
	t.Parallel()

	cases := []struct {
		name     string
		given    string
		wantName string
	}{
		{name: "adds the mark", given: "Work mirror", wantName: "Work mirror (calbridge)"},
		{name: "keeps a mark that is there", given: "Work mirror (calbridge)", wantName: "Work mirror (calbridge)"},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			s := newFakeServer()
			c, cred := newConnector(t, s)
			s.on(http.MethodPost, calendarsURL, func(call) answer {
				return answer{status: http.StatusCreated, body: `{"id":"` + mirrorID + `","name":"` + tc.wantName + `","canEdit":true,"isDefaultCalendar":false}`}
			})

			got, err := c.CreateCalendar(context.Background(), cred, tc.given)
			if err != nil {
				t.Fatalf("create: %v", err)
			}
			if got.ID != mirrorID || got.Name != tc.wantName || !got.Managed {
				t.Errorf("created %+v", got)
			}

			var sent map[string]any
			rec := s.last(t, http.MethodPost, calendarsURL)
			if err := json.Unmarshal([]byte(rec.body), &sent); err != nil {
				t.Fatalf("request body %q: %v", rec.body, err)
			}
			if sent["name"] != tc.wantName {
				t.Errorf("sent name %v, want %q", sent["name"], tc.wantName)
			}
			if rec.header.Get("Content-Type") != "application/json" {
				t.Errorf("content type %q", rec.header.Get("Content-Type"))
			}
		})
	}
}

func TestConnector_CreateCalendar_Refusals(t *testing.T) {
	t.Parallel()

	cases := []struct {
		name   string
		answer func(call) answer
		want   error
	}{
		{name: "no id in the answer", answer: reply(http.StatusCreated, `{"name":"x"}`), want: microsoft.ErrServer},
		{name: "account may not create", answer: reply(http.StatusForbidden, `{"error":{"code":"ErrorAccessDenied"}}`), want: microsoft.ErrForbidden},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			s := newFakeServer()
			c, cred := newConnector(t, s)
			s.on(http.MethodPost, calendarsURL, tc.answer)

			_, err := c.CreateCalendar(context.Background(), cred, "Work mirror")
			if !errors.Is(err, tc.want) {
				t.Fatalf("got %v, want %v", err, tc.want)
			}
		})
	}
}

// calendarPath is the escaped path of one calendar resource.
func calendarPath(id string) string { return calendarsURL + "/" + id }

func TestConnector_DeleteCalendar(t *testing.T) {
	t.Parallel()

	s := newFakeServer()
	c, cred := newConnector(t, s)
	s.on(http.MethodGet, calendarPath(mirrorID), reply(http.StatusOK,
		`{"id":"`+mirrorID+`","name":"Work mirror (calbridge)","canEdit":true,"isDefaultCalendar":false}`))
	s.on(http.MethodDelete, calendarPath(mirrorID), reply(http.StatusNoContent, ``))

	if err := c.DeleteCalendar(context.Background(), cred, mirrorID); err != nil {
		t.Fatalf("delete: %v", err)
	}
	if n := s.count(http.MethodDelete, calendarPath(mirrorID)); n != 1 {
		t.Errorf("%d delete requests, want 1", n)
	}
}

func TestConnector_DeleteCalendar_RefusesACalendarItDidNotCreate(t *testing.T) {
	t.Parallel()

	cases := []struct {
		name string
		id   string
		body string
	}{
		{name: "default calendar", id: primaryID, body: `{"name":"Calendar","canEdit":true,"isDefaultCalendar":true}`},
		{name: "no mark in the name", id: holidaysID, body: `{"name":"Team holidays","canEdit":true,"isDefaultCalendar":false}`},
		{name: "mark but not editable", id: lookalike, body: `{"name":"Shared (calbridge)","canEdit":false,"isDefaultCalendar":false}`},
		{name: "mark on the default calendar", id: primaryID, body: `{"name":"Calendar (calbridge)","canEdit":true,"isDefaultCalendar":true}`},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			s := newFakeServer()
			c, cred := newConnector(t, s)
			s.on(http.MethodGet, calendarPath(tc.id), reply(http.StatusOK, tc.body))
			s.on(http.MethodDelete, calendarPath(tc.id), reply(http.StatusNoContent, ``))

			err := c.DeleteCalendar(context.Background(), cred, tc.id)
			if !errors.Is(err, provider.ErrUnsupported) {
				t.Fatalf("got %v, want ErrUnsupported", err)
			}
			if n := s.count(http.MethodDelete, calendarPath(tc.id)); n != 0 {
				t.Errorf("%d delete requests, want 0", n)
			}
		})
	}
}

func TestConnector_DeleteCalendar_TreatsAGoneCalendarAsDeleted(t *testing.T) {
	t.Parallel()

	cases := []struct {
		name       string
		readStatus int
		deleteCode int
	}{
		{name: "gone on read", readStatus: http.StatusNotFound},
		{name: "deleted on read", readStatus: http.StatusGone},
		{name: "gone on delete", readStatus: http.StatusOK, deleteCode: http.StatusNotFound},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			s := newFakeServer()
			c, cred := newConnector(t, s)
			body := `{"error":{"code":"ErrorItemNotFound"}}`
			if tc.readStatus == http.StatusOK {
				body = `{"name":"Work mirror (calbridge)","canEdit":true}`
			}
			s.on(http.MethodGet, calendarPath(mirrorID), reply(tc.readStatus, body))
			s.on(http.MethodDelete, calendarPath(mirrorID), reply(tc.deleteCode, `{"error":{"code":"ErrorItemNotFound"}}`))

			if err := c.DeleteCalendar(context.Background(), cred, mirrorID); err != nil {
				t.Fatalf("delete: %v", err)
			}
		})
	}
}

func TestConnector_DeleteCalendar_Refusals(t *testing.T) {
	t.Parallel()

	s := newFakeServer()
	c, cred := newConnector(t, s)
	s.on(http.MethodGet, calendarPath(mirrorID), reply(http.StatusForbidden, `{"error":{"code":"ErrorAccessDenied"}}`))

	if err := c.DeleteCalendar(context.Background(), cred, ""); !errors.Is(err, provider.ErrUnknownCalendar) {
		t.Errorf("empty id: got %v, want ErrUnknownCalendar", err)
	}

	err := c.DeleteCalendar(context.Background(), cred, mirrorID)
	if !errors.Is(err, microsoft.ErrForbidden) {
		t.Fatalf("got %v, want ErrForbidden", err)
	}
	if strings.Contains(err.Error(), mirrorID) {
		t.Errorf("the error names the calendar id: %v", err)
	}
}

func TestConnector_CalendarMethodsCheckTheCredential(t *testing.T) {
	t.Parallel()

	c := microsoft.New()
	ctx := context.Background()

	if _, err := c.Calendars(ctx, foreignCredential{}); !errors.Is(err, provider.ErrCredentialMismatch) {
		t.Errorf("Calendars: got %v", err)
	}
	if _, err := c.CreateCalendar(ctx, nil, "x"); !errors.Is(err, provider.ErrCredentialMissing) {
		t.Errorf("CreateCalendar: got %v", err)
	}
	if err := c.DeleteCalendar(ctx, foreignCredential{}, "x"); !errors.Is(err, provider.ErrCredentialMismatch) {
		t.Errorf("DeleteCalendar: got %v", err)
	}
}
