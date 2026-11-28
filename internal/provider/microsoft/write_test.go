// Copyright 2026 Simon Ostendorf
// SPDX-License-Identifier: Elastic-2.0

package microsoft_test

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"testing"
	"time"

	"github.com/ostendorf-cloud/calbridge/internal/provider"
	"github.com/ostendorf-cloud/calbridge/internal/provider/microsoft"
)

const (
	eventsURL = apiHost + "/me/calendars/" + primaryID + "/events"
	eventURL  = eventsURL + "/AAMkAGI2THVSAAA="
)

// writtenEvent is a timed event a mirror writes, with the marker the
// engine stamps on it.
func writtenEvent() provider.Event {
	return provider.Event{
		Summary:     "Planning review",
		Description: "Agenda:\n1. Roadmap",
		Location:    "Room 4.12",
		Start:       provider.Zoned(wall(time.December, 9, 30), "Europe/Berlin"),
		End:         provider.Zoned(wall(time.December, 10, 30), "Europe/Berlin"),
		Status:      provider.StatusConfirmed,
		Marker:      provider.Marker{Edge: "edge-1", Source: "source-1"},
	}
}

func TestConnector_Capabilities(t *testing.T) {
	t.Parallel()

	got := microsoft.New().Capabilities()
	want := provider.Capabilities{
		PushNotifications: true,
		CalendarCreation:  true,
		NormalisesContent: true,
	}
	if got != want {
		t.Errorf("capabilities = %+v, want %+v", got, want)
	}
}

func TestConnector_CreateEvent(t *testing.T) {
	t.Parallel()

	s := newFakeServer()
	c, cred := newConnector(t, s)
	s.on(http.MethodPost, eventsURL, fixture(t, "event_timed.json"))

	in := writtenEvent()
	got, err := c.CreateEvent(context.Background(), cred, primaryID, in)
	if err != nil {
		t.Fatalf("create event: %v", err)
	}

	req := s.last(t, http.MethodPost, eventsURL)
	var body map[string]any
	if err := json.Unmarshal([]byte(req.body), &body); err != nil {
		t.Fatalf("decode request body: %v", err)
	}
	if body["subject"] != "Planning review" {
		t.Errorf("subject = %v, want the summary", body["subject"])
	}
	start, _ := body["start"].(map[string]any)
	if start["timeZone"] != "W. Europe Standard Time" || start["dateTime"] != "2026-12-01T09:30:00" {
		t.Errorf("start = %v, want the wall time under the Windows zone name", start)
	}
	if _, ok := body["attendees"]; ok {
		t.Error("the request names attendees, which would mail an invitation")
	}
	if _, ok := body["singleValueExtendedProperties"]; !ok {
		t.Error("the request carries no marker")
	}
	if req.header.Get("If-Match") != "" {
		t.Errorf("a create sent If-Match %q", req.header.Get("If-Match"))
	}

	if got.ID != provider.EventIDOf("AAMkAGI2THVSAAA=") {
		t.Errorf("id = %q, want the one Graph picked", got.ID)
	}
	if got.Marker != in.Marker {
		t.Errorf("marker = %+v, want the one that was written", got.Marker)
	}
	if !got.Updated.Equal(got.Created) {
		t.Errorf("updated = %s, want it equal to created %s", got.Updated, got.Created)
	}
	if want := provider.Zoned(wall(time.December, 9, 30), "Europe/Berlin"); !got.Start.Equal(want) {
		t.Errorf("start = %s, want %s", got.Start, want)
	}
}

func TestConnector_CreateEvent_marksTheEventWhenGraphOmitsTheMarker(t *testing.T) {
	t.Parallel()

	s := newFakeServer()
	c, cred := newConnector(t, s)
	s.on(http.MethodPost, eventsURL, fixture(t, "event_allday.json"))

	in := writtenEvent()
	in.Start, in.End = provider.Date(2026, time.December, 24), provider.Date(2026, time.December, 25)

	got, err := c.CreateEvent(context.Background(), cred, primaryID, in)
	if err != nil {
		t.Fatalf("create event: %v", err)
	}
	if got.Marker != in.Marker {
		t.Errorf("marker = %+v, want %+v from the input", got.Marker, in.Marker)
	}
}

func TestConnector_CreateEvent_refusals(t *testing.T) {
	t.Parallel()

	recurring := writtenEvent()
	recurring.Recurrence = provider.Recurrence{Rule: []string{"RRULE:FREQ=DAILY"}}
	cancelled := writtenEvent()
	cancelled.Status = provider.StatusCancelled
	floating := writtenEvent()
	floating.Start = provider.Floating(wall(time.December, 9, 30))
	floating.End = provider.Floating(wall(time.December, 10, 30))
	backwards := writtenEvent()
	backwards.End = provider.Zoned(wall(time.December, 8, 0), "Europe/Berlin")

	tests := []struct {
		name     string
		calendar string
		event    provider.Event
		answer   func(call) answer
		wantErr  error
	}{
		{name: "series", calendar: primaryID, event: recurring, wantErr: provider.ErrUnsupported},
		{name: "cancelled", calendar: primaryID, event: cancelled, wantErr: provider.ErrUnsupported},
		{name: "floating time", calendar: primaryID, event: floating, wantErr: provider.ErrUnsupported},
		{name: "end before start", calendar: primaryID, event: backwards, wantErr: provider.ErrInvalidEvent},
		{name: "no calendar id", event: writtenEvent(), wantErr: provider.ErrUnknownCalendar},
		{name: "calendar not found", calendar: primaryID, event: writtenEvent(), answer: reply(http.StatusNotFound, `{"error":{"code":"ErrorItemNotFound"}}`), wantErr: provider.ErrUnknownCalendar},
		{name: "read only calendar", calendar: primaryID, event: writtenEvent(), answer: reply(http.StatusForbidden, `{"error":{"code":"ErrorAccessDenied"}}`), wantErr: microsoft.ErrForbidden},
		{name: "server error", calendar: primaryID, event: writtenEvent(), answer: reply(http.StatusBadGateway, `{}`), wantErr: microsoft.ErrServer},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			s := newFakeServer()
			c, cred := newConnector(t, s)
			if tt.answer != nil {
				s.on(http.MethodPost, eventsURL, tt.answer)
			}

			_, err := c.CreateEvent(context.Background(), cred, tt.calendar, tt.event)
			if !errors.Is(err, tt.wantErr) {
				t.Fatalf("error = %v, want %v", err, tt.wantErr)
			}
			if tt.answer == nil && s.count(http.MethodPost, eventsURL) != 0 {
				t.Error("a refused event reached Graph")
			}
		})
	}
}

func TestConnector_UpdateEvent(t *testing.T) {
	t.Parallel()

	s := newFakeServer()
	c, cred := newConnector(t, s)
	s.on(http.MethodPatch, eventURL, fixture(t, "event_timed.json"))

	in := writtenEvent()
	in.ID = provider.EventIDOf("AAMkAGI2THVSAAA=")
	in.ETag = `W/"DwAAABYAAAAqLpsn"`

	got, err := c.UpdateEvent(context.Background(), cred, primaryID, in)
	if err != nil {
		t.Fatalf("update event: %v", err)
	}

	req := s.last(t, http.MethodPatch, eventURL)
	if req.header.Get("If-Match") != in.ETag {
		t.Errorf("If-Match = %q, want %q", req.header.Get("If-Match"), in.ETag)
	}
	if got.ID != in.ID {
		t.Errorf("id = %q, want %q", got.ID, in.ID)
	}
	if got.Marker != in.Marker {
		t.Errorf("marker = %+v, want %+v", got.Marker, in.Marker)
	}
	if got.ETag == "" {
		t.Error("the returned event carries no etag, so the next write cannot be conditional")
	}
}

func TestConnector_UpdateEvent_errors(t *testing.T) {
	t.Parallel()

	derived := provider.InstanceIDOf(provider.EventIDOf("AAMkAGI2THVSAAA="), "2026-12-01T09:30:00Z")

	tests := []struct {
		name    string
		id      string
		answer  func(call) answer
		wantErr error
	}{
		{name: "changed underneath", id: provider.EventIDOf("AAMkAGI2THVSAAA="), answer: reply(http.StatusPreconditionFailed, `{"error":{"code":"ErrorIrresolvableConflict"}}`), wantErr: microsoft.ErrConflict},
		{name: "event not found", id: provider.EventIDOf("AAMkAGI2THVSAAA="), answer: reply(http.StatusNotFound, `{"error":{"code":"ErrorItemNotFound"}}`), wantErr: provider.ErrUnknownEvent},
		{name: "event deleted", id: provider.EventIDOf("AAMkAGI2THVSAAA="), answer: reply(http.StatusGone, `{}`), wantErr: provider.ErrUnknownEvent},
		{name: "no id", id: "", wantErr: provider.ErrUnknownEvent},
		{name: "derived occurrence id", id: derived, wantErr: provider.ErrUnsupported},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			s := newFakeServer()
			c, cred := newConnector(t, s)
			if tt.answer != nil {
				s.on(http.MethodPatch, eventURL, tt.answer)
			}

			in := writtenEvent()
			in.ID = tt.id
			_, err := c.UpdateEvent(context.Background(), cred, primaryID, in)
			if !errors.Is(err, tt.wantErr) {
				t.Fatalf("error = %v, want %v", err, tt.wantErr)
			}
			if tt.answer == nil && len(s.recorded()) > 0 {
				for _, r := range s.recorded() {
					if r.method == http.MethodPatch {
						t.Error("a refused update reached Graph")
					}
				}
			}
		})
	}
}

func TestConnector_DeleteEvent(t *testing.T) {
	t.Parallel()

	derived := provider.InstanceIDOf(provider.EventIDOf("AAMkAGI2THVSAAA="), "2026-12-01T09:30:00Z")

	tests := []struct {
		name    string
		id      string
		answer  func(call) answer
		wantErr error
	}{
		{name: "deleted", id: provider.EventIDOf("AAMkAGI2THVSAAA="), answer: reply(http.StatusNoContent, ``)},
		{name: "already gone, not found", id: provider.EventIDOf("AAMkAGI2THVSAAA="), answer: reply(http.StatusNotFound, `{"error":{"code":"ErrorItemNotFound"}}`)},
		{name: "already gone, gone", id: provider.EventIDOf("AAMkAGI2THVSAAA="), answer: reply(http.StatusGone, `{}`)},
		{name: "forbidden", id: provider.EventIDOf("AAMkAGI2THVSAAA="), answer: reply(http.StatusForbidden, `{}`), wantErr: microsoft.ErrForbidden},
		{name: "server error", id: provider.EventIDOf("AAMkAGI2THVSAAA="), answer: reply(http.StatusInternalServerError, `{}`), wantErr: microsoft.ErrServer},
		{name: "no id", id: "", wantErr: provider.ErrUnknownEvent},
		{name: "derived occurrence id", id: derived, wantErr: provider.ErrUnsupported},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			s := newFakeServer()
			c, cred := newConnector(t, s)
			if tt.answer != nil {
				s.on(http.MethodDelete, eventURL, tt.answer)
			}

			err := c.DeleteEvent(context.Background(), cred, primaryID, tt.id)
			if tt.wantErr == nil && err != nil {
				t.Fatalf("delete event: %v", err)
			}
			if tt.wantErr != nil && !errors.Is(err, tt.wantErr) {
				t.Fatalf("error = %v, want %v", err, tt.wantErr)
			}
		})
	}
}

func TestConnector_EventWritesCheckTheirInput(t *testing.T) {
	t.Parallel()

	s := newFakeServer()
	c, _ := newConnector(t, s)
	ctx := context.Background()
	id := provider.EventIDOf("AAMkAGI2THVSAAA=")

	event := writtenEvent()
	event.ID = id
	if _, err := c.CreateEvent(ctx, nil, primaryID, event); !errors.Is(err, provider.ErrCredentialMissing) {
		t.Errorf("create without credential: error = %v, want ErrCredentialMissing", err)
	}
	if _, err := c.UpdateEvent(ctx, nil, primaryID, event); !errors.Is(err, provider.ErrCredentialMissing) {
		t.Errorf("update without credential: error = %v, want ErrCredentialMissing", err)
	}
	if err := c.DeleteEvent(ctx, nil, primaryID, id); !errors.Is(err, provider.ErrCredentialMissing) {
		t.Errorf("delete without credential: error = %v, want ErrCredentialMissing", err)
	}
	if n := len(s.recorded()); n != 0 {
		t.Errorf("%d requests were made", n)
	}
}
