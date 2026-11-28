// Copyright 2026 Simon Ostendorf
// SPDX-License-Identifier: Elastic-2.0

package microsoft

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"time"

	"github.com/ostendorf-cloud/calbridge/internal/provider"
)

// The connector implements the three interfaces a registered connector is
// read through.
var (
	_ provider.Connector         = (*Connector)(nil)
	_ provider.CredentialDecoder = (*Connector)(nil)
	_ provider.ContentNormaliser = (*Connector)(nil)
)

// Capabilities declares what Microsoft 365 does through this connector.
//
//   - PushNotifications: a Graph subscription delivers to a webhook, see
//     watch.go.
//   - NativeRecurrence false: a calendar view lists every occurrence of a
//     series as an event of its own, and the connector writes single events
//     only. The engine expands a series before it writes it here.
//   - CalendarCreation: a calendar is created and deleted by its id.
//   - Attendees false: a read keeps the attendee list, a write drops it.
//     A Graph write that names an attendee mails the invitation, and
//     calbridge copies events without inviting anybody.
//   - FloatingTimes false: every Graph time carries a zone.
//   - InstanceWrites false: the connector never addresses one overridden
//     occurrence, so it refuses one with ErrUnsupported.
//   - NormalisesContent: the zone catalogue is translated both ways and a
//     body is stored as text.
func (c *Connector) Capabilities() provider.Capabilities {
	return provider.Capabilities{
		PushNotifications: true,
		NativeRecurrence:  false,
		CalendarCreation:  true,
		Attendees:         false,
		FloatingTimes:     false,
		InstanceWrites:    false,
		NormalisesContent: true,
	}
}

// eventsPath returns the collection path of one calendar's events.
func eventsPath(calendarID string) string {
	return "/me/calendars/" + segment(calendarID) + "/events"
}

// CreateEvent writes event into the calendar. Graph picks the id. The
// returned event is what Graph stored, so its zone and description are the
// normalised ones.
func (c *Connector) CreateEvent(ctx context.Context, cred provider.Credential, calendarID string, event provider.Event) (provider.Event, error) {
	mc, err := asCredential(cred)
	if err != nil {
		return provider.Event{}, err
	}
	if calendarID == "" {
		return provider.Event{}, fmt.Errorf("microsoft calendar id is empty: %w", provider.ErrUnknownCalendar)
	}
	body, err := fromEvent(event)
	if err != nil {
		return provider.Event{}, fmt.Errorf("create microsoft event: %w", err)
	}

	var stored gEvent
	err = c.do(ctx, mc, request{method: http.MethodPost, path: eventsPath(calendarID), prefer: preferRead, body: body}, &stored)
	if err != nil {
		return provider.Event{}, writeError("create microsoft event", provider.ErrUnknownCalendar, err)
	}

	out, err := c.settled(stored, event)
	if err != nil {
		return provider.Event{}, fmt.Errorf("read microsoft event after creating it: %w", err)
	}
	// The write just happened, so the event was last changed when it was
	// created, whatever sub second difference Graph's two stamps carry.
	out.Updated = out.Created

	return out, nil
}

// UpdateEvent overwrites the event event.ID names. A non empty Event.ETag
// makes the write conditional, and a change underneath answers ErrConflict.
func (c *Connector) UpdateEvent(ctx context.Context, cred provider.Credential, calendarID string, event provider.Event) (provider.Event, error) {
	mc, err := asCredential(cred)
	if err != nil {
		return provider.Event{}, err
	}
	if calendarID == "" {
		return provider.Event{}, fmt.Errorf("microsoft calendar id is empty: %w", provider.ErrUnknownCalendar)
	}
	native, err := nativeWriteID(event.ID)
	if err != nil {
		return provider.Event{}, err
	}
	body, err := fromEvent(event)
	if err != nil {
		return provider.Event{}, fmt.Errorf("update microsoft event: %w", err)
	}

	var stored gEvent
	err = c.do(ctx, mc, request{
		method:  http.MethodPatch,
		path:    eventsPath(calendarID) + "/" + segment(native),
		prefer:  preferRead,
		ifMatch: event.ETag,
		body:    body,
	}, &stored)
	if err != nil {
		return provider.Event{}, writeError("update microsoft event", provider.ErrUnknownEvent, err)
	}

	out, err := c.settled(stored, event)
	if err != nil {
		return provider.Event{}, fmt.Errorf("read microsoft event after updating it: %w", err)
	}

	return out, nil
}

// DeleteEvent removes the event. One that is already gone, which Graph
// answers with 404 or 410, counts as deleted.
func (c *Connector) DeleteEvent(ctx context.Context, cred provider.Credential, calendarID, eventID string) error {
	mc, err := asCredential(cred)
	if err != nil {
		return err
	}
	if calendarID == "" {
		return fmt.Errorf("microsoft calendar id is empty: %w", provider.ErrUnknownCalendar)
	}
	native, err := nativeWriteID(eventID)
	if err != nil {
		return err
	}

	err = c.do(ctx, mc, request{method: http.MethodDelete, path: eventsPath(calendarID) + "/" + segment(native)}, nil)
	if err != nil && !errors.Is(err, ErrNotFound) && !errors.Is(err, ErrGone) {
		return fmt.Errorf("delete microsoft event: %w", err)
	}

	return nil
}

// nativeWriteID returns Graph's own id for an Event.ID about to be written
// or deleted. An id InstanceIDOf derived names no object of its own, and the
// capabilities declare no instance writes, so it is refused as the contract
// says.
func nativeWriteID(eventID string) (string, error) {
	if _, _, derived := provider.CutInstanceID(eventID); derived {
		return "", fmt.Errorf("microsoft connector declares no instance writes and %q names one: %w",
			eventID, provider.ErrUnsupported)
	}
	native, err := provider.NativeIDOf(eventID)
	if err != nil {
		return "", err
	}
	if native == "" {
		return "", fmt.Errorf("microsoft event id is empty: %w", provider.ErrUnknownEvent)
	}

	return native, nil
}

// writeError names what a refused write means. A 404 is the missing thing
// the operation addresses: the calendar for a create, the event for an
// update. A 410 on an update is a deleted event.
func writeError(what string, missing error, err error) error {
	switch {
	case errors.Is(err, ErrNotFound), errors.Is(err, ErrGone):
		return fmt.Errorf("%s: %w", what, errors.Join(missing, err))
	default:
		return fmt.Errorf("%s: %w", what, err)
	}
}

// settled maps the answer to a write onto an event and fills in what the
// answer leaves out.
//
// A write answers without the extended properties, so the marker is the
// one the caller sent, which is what a later read returns. The zone is the
// one the written wall time maps to: where the answer names the same
// instant, the connector reports the zone it wrote instead of the zone the
// answer's own fields reconstruct, so the returned event equals what
// NormaliseEvent predicts.
func (c *Connector) settled(stored gEvent, wrote provider.Event) (provider.Event, error) {
	out, err := stored.toEvent()
	if err != nil {
		return provider.Event{}, err
	}
	out.Marker = wrote.Marker

	want, err := c.NormaliseEvent(wrote)
	if err != nil {
		return provider.Event{}, err
	}
	out.Start = keepWritten(out.Start, want.Start)
	out.End = keepWritten(out.End, want.End)

	return out, nil
}

// keepWritten returns the written endpoint where the answer holds the same
// instant, and the answer's endpoint otherwise.
func keepWritten(got, wrote provider.EventTime) provider.EventTime {
	if got.Kind != wrote.Kind || got.Kind != provider.TimeKindZoned {
		return got
	}
	a, aErr := instantOf(got)
	b, bErr := instantOf(wrote)
	if aErr != nil || bErr != nil || !a.Equal(b) {
		return got
	}

	return wrote
}

// instantOf returns the moment a zoned endpoint names.
func instantOf(t provider.EventTime) (time.Time, error) {
	loc, err := time.LoadLocation(t.Zone)
	if err != nil {
		return time.Time{}, fmt.Errorf("zone %q: %w", t.Zone, ErrUnknownZone)
	}
	w := t.Wall

	return time.Date(w.Year(), w.Month(), w.Day(), w.Hour(), w.Minute(), w.Second(), 0, loc), nil
}
