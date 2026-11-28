// Copyright 2026 Simon Ostendorf
// SPDX-License-Identifier: Elastic-2.0

package google_test

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"reflect"
	"strings"
	"testing"

	"github.com/ostendorf-cloud/calbridge/internal/provider"
	"github.com/ostendorf-cloud/calbridge/internal/provider/google"
)

const listURL = apiHost + "/users/me/calendarList"

// pagedList answers the two recorded calendarList pages by pageToken.
func pagedList(t *testing.T) func(call) answer {
	t.Helper()

	first, second := fixture(t, "calendarlist_page1.json"), fixture(t, "calendarlist_page2.json")

	return func(c call) answer {
		if c.query.Get("pageToken") == "page-2-token" {
			return second(c)
		}

		return first(c)
	}
}

func TestConnector_Calendars(t *testing.T) {
	t.Parallel()

	s := newFakeServer()
	c, cred := newConnector(t, s)
	s.on(http.MethodGet, listURL, pagedList(t))

	got, err := c.Calendars(context.Background(), cred)
	if err != nil {
		t.Fatalf("calendars: %v", err)
	}

	want := []provider.Calendar{
		{ID: "alex@example.com", Name: "alex@example.com", TimeZone: "Europe/Berlin", Primary: true},
		{
			ID: "family123@group.calendar.google.com", Name: "Family (shared)", Description: "Birthdays and holidays",
			TimeZone: "Europe/Berlin", ReadOnly: true,
		},
		{
			ID: "mirror456@group.calendar.google.com", Name: "Work mirror", TimeZone: "UTC", Managed: true,
			Description: "Managed by calbridge. Do not edit or delete this calendar by hand.",
		},
		{
			// An account that can only write a calendar does not own it,
			// whatever its description says.
			ID: "lookalike789@group.calendar.google.com", Name: "Looks managed",
			Description: "Managed by calbridge. Do not edit or delete this calendar by hand.",
		},
		{ID: "busy321@example.org", Name: "Busy only", ReadOnly: true},
	}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("calendars\n got %+v\nwant %+v", got, want)
	}
	if n := s.count(http.MethodGet, listURL); n != 2 {
		t.Errorf("%d list requests, want 2", n)
	}
}

func TestConnector_Calendars_Failures(t *testing.T) {
	t.Parallel()

	cases := []struct {
		name   string
		answer func(call) answer
		want   error
	}{
		{name: "quota", answer: reply(http.StatusForbidden, `{"error":{"code":403,"errors":[{"reason":"rateLimitExceeded"}]}}`), want: google.ErrRateLimited},
		{name: "too many requests", answer: reply(http.StatusTooManyRequests, `{}`), want: google.ErrRateLimited},
		{name: "forbidden", answer: reply(http.StatusForbidden, `{"error":{"code":403,"errors":[{"reason":"forbidden"}]}}`), want: google.ErrForbidden},
		{name: "server error", answer: reply(http.StatusBadGateway, `<html>`), want: google.ErrServer},
		{name: "unreadable body", answer: reply(http.StatusOK, `{"items": 4`), want: google.ErrServer},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			s := newFakeServer()
			c, cred := newConnector(t, s)
			s.on(http.MethodGet, listURL, tc.answer)

			if _, err := c.Calendars(context.Background(), cred); !errors.Is(err, tc.want) {
				t.Fatalf("got %v, want %v", err, tc.want)
			}
		})
	}
}

func TestConnector_CreateCalendar(t *testing.T) {
	t.Parallel()

	s := newFakeServer()
	c, cred := newConnector(t, s)
	s.on(http.MethodPost, apiHost+"/calendars", reply(http.StatusOK,
		`{"kind":"calendar#calendar","id":"new123@group.calendar.google.com","summary":"Work mirror","timeZone":"UTC",`+
			`"description":"Managed by calbridge. Do not edit or delete this calendar by hand."}`))

	got, err := c.CreateCalendar(context.Background(), cred, "Work mirror")
	if err != nil {
		t.Fatalf("create: %v", err)
	}

	want := provider.Calendar{
		ID: "new123@group.calendar.google.com", Name: "Work mirror", TimeZone: "UTC", Managed: true,
		Description: "Managed by calbridge. Do not edit or delete this calendar by hand.",
	}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("calendar\n got %+v\nwant %+v", got, want)
	}

	var sent map[string]any
	if err := json.Unmarshal([]byte(s.last(t, http.MethodPost, apiHost+"/calendars").body), &sent); err != nil {
		t.Fatalf("request body: %v", err)
	}
	description, _ := sent["description"].(string)
	if sent["summary"] != "Work mirror" || !strings.HasPrefix(description, "Managed by calbridge") {
		t.Errorf("request body %v", sent)
	}
}

func TestConnector_CreateCalendar_RefusesAnAnswerWithNoID(t *testing.T) {
	t.Parallel()

	s := newFakeServer()
	c, cred := newConnector(t, s)
	s.on(http.MethodPost, apiHost+"/calendars", reply(http.StatusOK, `{}`))

	if _, err := c.CreateCalendar(context.Background(), cred, "x"); !errors.Is(err, google.ErrServer) {
		t.Fatalf("got %v, want ErrServer", err)
	}
}

func TestConnector_DeleteCalendar(t *testing.T) {
	t.Parallel()

	const (
		managedID = "en.german#holiday@group.v.calendar.google.com"
		// The id as it reaches the path: "#" is escaped, "@" is not.
		managedPath = "en.german%23holiday@group.v.calendar.google.com"
	)
	managed := `{"id":"` + managedID + `","accessRole":"owner",` +
		`"description":"Managed by calbridge. Do not edit or delete this calendar by hand."}`

	cases := []struct {
		name       string
		entry      func(call) answer
		del        func(call) answer
		wantErr    error
		wantDelete bool
	}{
		{
			name: "a calendar calbridge created", entry: reply(http.StatusOK, managed),
			del: reply(http.StatusNoContent, ``), wantDelete: true,
		},
		{
			name: "already gone before the read", entry: reply(http.StatusNotFound, `{}`),
			del: reply(http.StatusNoContent, ``),
		},
		{
			name: "gone between the read and the delete", entry: reply(http.StatusOK, managed),
			del: reply(http.StatusGone, `{}`), wantDelete: true,
		},
		{
			name:  "a calendar the user picked",
			entry: reply(http.StatusOK, `{"id":"x","accessRole":"owner","description":"mine"}`),
			del:   reply(http.StatusNoContent, ``), wantErr: provider.ErrUnsupported,
		},
		{
			name:  "a calendar the account does not own",
			entry: reply(http.StatusOK, `{"id":"x","accessRole":"writer","description":"Managed by calbridge. Do not edit or delete this calendar by hand."}`),
			del:   reply(http.StatusNoContent, ``), wantErr: provider.ErrUnsupported,
		},
		{
			name: "google refuses the delete", entry: reply(http.StatusOK, managed),
			del: reply(http.StatusForbidden, `{"error":{"errors":[{"reason":"forbidden"}]}}`), wantErr: google.ErrForbidden, wantDelete: true,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			s := newFakeServer()
			c, cred := newConnector(t, s)
			s.on(http.MethodGet, listURL+"/"+managedPath, tc.entry)
			s.on(http.MethodDelete, apiHost+"/calendars/"+managedPath, tc.del)

			err := c.DeleteCalendar(context.Background(), cred, managedID)
			if !errors.Is(err, tc.wantErr) {
				t.Fatalf("got %v, want %v", err, tc.wantErr)
			}
			if deleted := s.count(http.MethodDelete, apiHost+"/calendars/"+managedPath) > 0; deleted != tc.wantDelete {
				t.Errorf("delete request made: %v, want %v", deleted, tc.wantDelete)
			}
		})
	}
}

func TestConnector_DeleteCalendar_NeverDeletesWhatItCannotProveItCreated(t *testing.T) {
	t.Parallel()

	s := newFakeServer()
	c, cred := newConnector(t, s)
	// The read fails, so there is no proof.
	s.on(http.MethodGet, listURL+"/primary@x", reply(http.StatusInternalServerError, ``))

	if err := c.DeleteCalendar(context.Background(), cred, "primary@x"); err == nil {
		t.Fatal("no error")
	}
	if n := s.count(http.MethodDelete, apiHost+"/calendars/primary@x"); n != 0 {
		t.Errorf("%d delete requests", n)
	}
}
