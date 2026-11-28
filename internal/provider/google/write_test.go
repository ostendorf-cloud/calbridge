// Copyright 2026 Simon Ostendorf
// SPDX-License-Identifier: Elastic-2.0

package google_test

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/ostendorf-cloud/calbridge/internal/provider"
	"github.com/ostendorf-cloud/calbridge/internal/provider/google"
)

func writableEvent() provider.Event {
	return provider.Event{
		Summary:     "Planning",
		Description: "Agenda:\r\n1. Budget & <hiring>\r\n",
		Location:    "Room 4",
		Start:       provider.Zoned(time.Date(2026, 12, 1, 10, 0, 0, 0, time.UTC), "Europe/Berlin"),
		End:         provider.Zoned(time.Date(2026, 12, 1, 11, 30, 0, 0, time.UTC), "Europe/Berlin"),
		Attendees:   []provider.Attendee{{Email: "sam@example.com", Name: "Sam", Optional: true, Response: provider.ResponseAccepted}},
		Marker:      provider.Marker{Edge: "edge-1", Source: "src-9"},
	}
}

const storedEvent = `{"id":"newevt","etag":"\"1\"","status":"confirmed","summary":"Planning",` +
	`"description":"Agenda:<br>1. Budget &amp; &lt;hiring&gt;","location":"Room 4",` +
	`"created":"2026-11-28T10:00:00.000Z","updated":"2026-11-28T10:00:00.456Z",` +
	`"start":{"dateTime":"2026-12-01T10:00:00+01:00","timeZone":"Europe/Berlin"},` +
	`"end":{"dateTime":"2026-12-01T11:30:00+01:00","timeZone":"Europe/Berlin"}}`

func sentBody(t *testing.T, c call) map[string]any {
	t.Helper()

	var body map[string]any
	if err := json.Unmarshal([]byte(c.body), &body); err != nil {
		t.Fatalf("request body: %v", err)
	}

	return body
}

func TestConnector_CreateEvent(t *testing.T) {
	t.Parallel()

	s := newFakeServer()
	c, cred := newConnector(t, s)
	s.on(http.MethodPost, eventsURL, reply(http.StatusOK, storedEvent))

	got, err := c.CreateEvent(context.Background(), cred, "alex@example.com", writableEvent())
	if err != nil {
		t.Fatalf("create: %v", err)
	}
	if got.ID != "newevt" || got.ETag != `"1"` {
		t.Errorf("id %q etag %q", got.ID, got.ETag)
	}
	if got.Description != "Agenda:\n1. Budget & <hiring>" {
		t.Errorf("description %q", got.Description)
	}
	if !got.Updated.Equal(got.Created) {
		t.Errorf("updated %v is not created %v", got.Updated, got.Created)
	}

	req := s.last(t, http.MethodPost, eventsURL)
	if req.query.Get("sendUpdates") != "none" {
		t.Errorf("sendUpdates = %q: a mirrored event must not mail its attendees", req.query.Get("sendUpdates"))
	}
	body := sentBody(t, req)
	if body["description"] != "Agenda:<br>1. Budget &amp; &lt;hiring&gt;" {
		t.Errorf("description sent %q", body["description"])
	}
	start, _ := body["start"].(map[string]any)
	if start["dateTime"] != "2026-12-01T10:00:00" || start["timeZone"] != "Europe/Berlin" {
		t.Errorf("start sent %v", start)
	}
	extended, _ := body["extendedProperties"].(map[string]any)
	priv, _ := extended["private"].(map[string]any)
	if priv["calbridge_edge"] != "edge-1" || priv["calbridge_source"] != "src-9" {
		t.Errorf("marker sent %v", priv)
	}
}

func TestConnector_WritesCarryNoAttendees(t *testing.T) {
	t.Parallel()

	s := newFakeServer()
	c, cred := newConnector(t, s)
	s.on(http.MethodPost, eventsURL, reply(http.StatusOK, storedEvent))
	s.on(http.MethodPut, eventsURL+"/evt1plain", reply(http.StatusOK, storedEvent))

	if _, err := c.CreateEvent(context.Background(), cred, "alex@example.com", writableEvent()); err != nil {
		t.Fatalf("create: %v", err)
	}
	if body := sentBody(t, s.last(t, http.MethodPost, eventsURL)); body["attendees"] != nil {
		t.Errorf("create sent attendees %v", body["attendees"])
	}

	event := writableEvent()
	event.ID = "evt1plain"
	if _, err := c.UpdateEvent(context.Background(), cred, "alex@example.com", event); err != nil {
		t.Fatalf("update: %v", err)
	}
	if body := sentBody(t, s.last(t, http.MethodPut, eventsURL+"/evt1plain")); body["attendees"] != nil {
		t.Errorf("update sent attendees %v", body["attendees"])
	}

	normal, err := c.NormaliseEvent(writableEvent())
	if err != nil {
		t.Fatalf("normalise: %v", err)
	}
	if len(normal.Attendees) != 0 {
		t.Errorf("NormaliseEvent kept %d attendees a write drops", len(normal.Attendees))
	}
}

func TestConnector_CreateEvent_Refusals(t *testing.T) {
	t.Parallel()

	instance := writableEvent()
	instance.Recurrence = provider.Recurrence{MasterID: "series", OriginalStart: instance.Start}

	floating := writableEvent()
	floating.Start = provider.Floating(time.Date(2026, 12, 1, 10, 0, 0, 0, time.UTC))
	floating.End = provider.Floating(time.Date(2026, 12, 1, 11, 0, 0, 0, time.UTC))

	cases := []struct {
		name   string
		event  provider.Event
		answer func(call) answer
		want   error
	}{
		{name: "an overridden occurrence", event: instance, want: provider.ErrUnsupported},
		{name: "a floating time", event: floating, want: provider.ErrUnsupported},
		{name: "an invalid event", event: provider.Event{}, want: provider.ErrInvalidEvent},
		{name: "an unknown calendar", event: writableEvent(), answer: reply(http.StatusNotFound, `{}`), want: provider.ErrUnknownCalendar},
		{name: "a read only calendar", event: writableEvent(), answer: reply(http.StatusForbidden, `{"error":{"errors":[{"reason":"forbiddenForNonOrganizer"}]}}`), want: google.ErrForbidden},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			s := newFakeServer()
			c, cred := newConnector(t, s)
			if tc.answer != nil {
				s.on(http.MethodPost, eventsURL, tc.answer)
			}

			_, err := c.CreateEvent(context.Background(), cred, "alex@example.com", tc.event)
			if !errors.Is(err, tc.want) {
				t.Fatalf("got %v, want %v", err, tc.want)
			}
			if tc.answer == nil && s.count(http.MethodPost, eventsURL) != 0 {
				t.Error("a refused event reached Google")
			}
		})
	}
}

func TestConnector_UpdateEvent(t *testing.T) {
	t.Parallel()

	cases := []struct {
		name        string
		etag        string
		wantIfMatch string
	}{
		{name: "with an etag", etag: `"3181161784712000"`, wantIfMatch: `"3181161784712000"`},
		{name: "without an etag"},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			s := newFakeServer()
			c, cred := newConnector(t, s)
			s.on(http.MethodPut, eventsURL+"/evt1plain", reply(http.StatusOK, storedEvent))

			event := writableEvent()
			event.ID, event.ETag = "evt1plain", tc.etag

			if _, err := c.UpdateEvent(context.Background(), cred, "alex@example.com", event); err != nil {
				t.Fatalf("update: %v", err)
			}
			req := s.last(t, http.MethodPut, eventsURL+"/evt1plain")
			if got := req.header.Get("If-Match"); got != tc.wantIfMatch {
				t.Errorf("If-Match %q, want %q", got, tc.wantIfMatch)
			}
			if req.query.Get("sendUpdates") != "none" {
				t.Errorf("sendUpdates = %q", req.query.Get("sendUpdates"))
			}
		})
	}
}

func TestConnector_UpdateEvent_Refusals(t *testing.T) {
	t.Parallel()

	cases := []struct {
		name   string
		id     string
		answer func(call) answer
		want   error
	}{
		{name: "a change underneath", id: "evt1plain", answer: reply(http.StatusPreconditionFailed, `{"error":{"code":412}}`), want: google.ErrConflict},
		{name: "a missing event", id: "evt1plain", answer: reply(http.StatusNotFound, `{}`), want: provider.ErrUnknownEvent},
		{name: "a derived instance id", id: provider.InstanceIDOf("evt4series", "20261209"), want: provider.ErrUnsupported},
		{name: "an id that cannot be one", id: "100%zz", want: provider.ErrInvalidEvent},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			s := newFakeServer()
			c, cred := newConnector(t, s)
			if tc.answer != nil {
				s.on(http.MethodPut, eventsURL+"/evt1plain", tc.answer)
			}

			event := writableEvent()
			event.ID = tc.id

			_, err := c.UpdateEvent(context.Background(), cred, "alex@example.com", event)
			if !errors.Is(err, tc.want) {
				t.Fatalf("got %v, want %v", err, tc.want)
			}
			if tc.answer == nil && len(s.recorded()) != 0 && s.count(http.MethodPut, eventsURL+"/"+tc.id) != 0 {
				t.Error("a refused id reached Google")
			}
		})
	}
}

func TestConnector_DeleteEvent(t *testing.T) {
	t.Parallel()

	cases := []struct {
		name    string
		answer  func(call) answer
		wantErr error
	}{
		{name: "deleted", answer: reply(http.StatusNoContent, ``)},
		{name: "already gone", answer: reply(http.StatusGone, `{}`)},
		{name: "never existed", answer: reply(http.StatusNotFound, `{}`)},
		{name: "refused", answer: reply(http.StatusForbidden, `{"error":{"errors":[{"reason":"forbidden"}]}}`), wantErr: google.ErrForbidden},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			s := newFakeServer()
			c, cred := newConnector(t, s)
			s.on(http.MethodDelete, eventsURL+"/evt1plain", tc.answer)

			err := c.DeleteEvent(context.Background(), cred, "alex@example.com", "evt1plain")
			if !errors.Is(err, tc.wantErr) {
				t.Fatalf("got %v, want %v", err, tc.wantErr)
			}
			if got := s.last(t, http.MethodDelete, eventsURL+"/evt1plain").query.Get("sendUpdates"); got != "none" {
				t.Errorf("sendUpdates = %q", got)
			}
		})
	}
}

func TestConnector_DeleteEvent_RefusesAnInstanceID(t *testing.T) {
	t.Parallel()

	s := newFakeServer()
	c, cred := newConnector(t, s)

	err := c.DeleteEvent(context.Background(), cred, "alex@example.com", provider.InstanceIDOf("evt4series", "20261209"))
	if !errors.Is(err, provider.ErrUnsupported) {
		t.Fatalf("got %v, want ErrUnsupported", err)
	}
	if len(s.recorded()) != 0 {
		t.Error("a request left the process")
	}
}

// TestConnector_EventIDsRoundTrip follows caldav's round trip: a native id
// of any shape goes out as an Event.ID and comes back as the same path
// segment.
func TestConnector_EventIDsRoundTrip(t *testing.T) {
	t.Parallel()

	cases := []struct {
		name     string
		native   string
		wantPath string
	}{
		{name: "plain", native: "evt1plain", wantPath: "/evt1plain"},
		{name: "a hash", native: "a#b", wantPath: "/a%23b"},
		{name: "a percent", native: "100%", wantPath: "/100%25"},
		{name: "a hash and a percent", native: "a#b%23", wantPath: "/a%23b%2523"},
		{name: "a slash", native: "a/b", wantPath: "/a%2Fb"},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			s := newFakeServer()
			c, cred := newConnector(t, s)
			s.on(http.MethodGet, eventsURL, reply(http.StatusOK,
				`{"items":[{"id":"`+tc.native+`","status":"confirmed","summary":"x",`+
					`"start":{"date":"2026-12-01"},"end":{"date":"2026-12-02"}}],"nextSyncToken":"t"}`))

			page, err := c.Changes(context.Background(), cred, "alex@example.com", provider.SyncToken{})
			if err != nil {
				t.Fatalf("changes: %v", err)
			}
			if len(page.Changes) != 1 {
				t.Fatalf("%d changes", len(page.Changes))
			}
			id := page.Changes[0].EventID
			if _, _, derived := provider.CutInstanceID(id); derived {
				t.Fatalf("the id %q reads as a derived instance id", id)
			}
			if back, err := provider.NativeIDOf(id); err != nil || back != tc.native {
				t.Fatalf("NativeIDOf(%q) = %q, %v", id, back, err)
			}

			s.on(http.MethodDelete, apiHost+"/calendars/alex@example.com/events"+tc.wantPath, reply(http.StatusNoContent, ``))
			if err := c.DeleteEvent(context.Background(), cred, "alex@example.com", id); err != nil {
				t.Fatalf("delete: %v", err)
			}
			got := s.recorded()[len(s.recorded())-1]
			if !strings.HasSuffix(got.path, tc.wantPath) {
				t.Errorf("path %q, want suffix %q", got.path, tc.wantPath)
			}
		})
	}
}

func TestConnector_NormaliseEvent(t *testing.T) {
	t.Parallel()

	n := google.New()

	cases := []struct {
		name string
		in   string
		want string
	}{
		{name: "plain", in: "a\nb", want: "a\nb"},
		{name: "windows line endings", in: "a\r\nb", want: "a\nb"},
		{name: "trailing line breaks", in: "a\n\n", want: "a"},
		{name: "markup stays text", in: "<b>x</b> & y", want: "<b>x</b> & y"},
		{name: "empty", in: "", want: ""},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			event := writableEvent()
			event.Description = tc.in

			once, err := n.NormaliseEvent(event)
			if err != nil {
				t.Fatalf("normalise: %v", err)
			}
			if once.Description != tc.want {
				t.Errorf("got %q, want %q", once.Description, tc.want)
			}
			twice, _ := n.NormaliseEvent(once)
			if twice.Description != once.Description {
				t.Errorf("not idempotent: %q then %q", once.Description, twice.Description)
			}
		})
	}
}

// TestConnector_NormaliseEvent_MatchesWhatAWriteReturns ties the
// NormalisesContent claim to behaviour: what the connector says a write
// turns a description into is what a read of the stored HTML gives.
func TestConnector_NormaliseEvent_MatchesWhatAWriteReturns(t *testing.T) {
	t.Parallel()

	s := newFakeServer()
	c, cred := newConnector(t, s)
	s.on(http.MethodPost, eventsURL, func(call call) answer {
		var echoed map[string]any
		if err := json.Unmarshal([]byte(call.body), &echoed); err != nil {
			return answer{status: http.StatusBadRequest}
		}
		echoed["id"] = "echo"
		raw, _ := json.Marshal(echoed)

		return answer{status: http.StatusOK, body: string(raw)}
	})

	event := writableEvent()
	stored, err := c.CreateEvent(context.Background(), cred, "alex@example.com", event)
	if err != nil {
		t.Fatalf("create: %v", err)
	}
	normal, err := c.NormaliseEvent(event)
	if err != nil {
		t.Fatalf("normalise: %v", err)
	}
	if stored.Description != normal.Description {
		t.Errorf("a write stores %q, NormaliseEvent says %q", stored.Description, normal.Description)
	}
}

func TestConnector_Capabilities(t *testing.T) {
	t.Parallel()

	want := provider.Capabilities{
		PushNotifications: true,
		NativeRecurrence:  true,
		CalendarCreation:  true,
		NormalisesContent: true,
	}
	if got := google.New().Capabilities(); got != want {
		t.Errorf("capabilities %+v, want %+v", got, want)
	}
	if google.New().ID() != "google" {
		t.Errorf("id %q", google.New().ID())
	}
}

func TestConnector_IsFoundThroughTheOptionalInterfaces(t *testing.T) {
	t.Parallel()

	var c provider.Connector = google.New()

	if _, err := provider.NormaliserOf(c); err != nil {
		t.Errorf("normaliser: %v", err)
	}
	if _, err := provider.DecoderOf(c); err != nil {
		t.Errorf("decoder: %v", err)
	}
}
