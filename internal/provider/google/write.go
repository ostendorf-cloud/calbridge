// Copyright 2026 Simon Ostendorf
// SPDX-License-Identifier: Elastic-2.0

package google

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/url"

	"github.com/ostendorf-cloud/calbridge/internal/provider"
)

// writeQuery is the query every event write carries. sendUpdates=none
// asks Google not to mail guests: calbridge copies events, it does not
// invite anybody. Google may still send some mail, so a write carries no
// attendee list either.
func writeQuery() url.Values {
	q := url.Values{}
	q.Set("sendUpdates", "none")

	return q
}

// eventsPath returns the collection path of one calendar's events.
func eventsPath(calendarID string) string {
	return "/calendars/" + segment(calendarID) + "/events"
}

// CreateEvent writes event into the calendar. Google picks the id. The
// returned event is what Google stored, so its description is the
// normalised one.
func (c *Connector) CreateEvent(ctx context.Context, cred provider.Credential, calendarID string, event provider.Event) (provider.Event, error) {
	gc, err := asCredential(cred)
	if err != nil {
		return provider.Event{}, err
	}
	body, err := fromEvent(event)
	if err != nil {
		return provider.Event{}, fmt.Errorf("create google event: %w", err)
	}

	var stored gEvent
	err = c.do(ctx, gc, request{method: http.MethodPost, path: eventsPath(calendarID), query: writeQuery(), body: body}, &stored)
	if err != nil {
		return provider.Event{}, writeError("create google event", provider.ErrUnknownCalendar, err)
	}

	out, err := stored.toEvent()
	if err != nil {
		return provider.Event{}, fmt.Errorf("read google event after creating it: %w", err)
	}
	// The write just happened, so the event was last changed when it was
	// created, whatever sub second difference Google's two stamps carry.
	out.Updated = out.Created

	return out, nil
}

// UpdateEvent overwrites the event event.ID names. A non empty Event.ETag
// makes the write conditional, and a change underneath answers
// ErrConflict.
func (c *Connector) UpdateEvent(ctx context.Context, cred provider.Credential, calendarID string, event provider.Event) (provider.Event, error) {
	gc, err := asCredential(cred)
	if err != nil {
		return provider.Event{}, err
	}
	native, err := nativeWriteID(event.ID)
	if err != nil {
		return provider.Event{}, err
	}
	body, err := fromEvent(event)
	if err != nil {
		return provider.Event{}, fmt.Errorf("update google event: %w", err)
	}

	var stored gEvent
	err = c.do(ctx, gc, request{
		method:  http.MethodPut,
		path:    eventsPath(calendarID) + "/" + segment(native),
		query:   writeQuery(),
		ifMatch: event.ETag,
		body:    body,
	}, &stored)
	if err != nil {
		return provider.Event{}, writeError("update google event", provider.ErrUnknownEvent, err)
	}

	out, err := stored.toEvent()
	if err != nil {
		return provider.Event{}, fmt.Errorf("read google event after updating it: %w", err)
	}

	return out, nil
}

// DeleteEvent removes the event. One that is already gone, which Google
// answers with 404 or 410, counts as deleted.
func (c *Connector) DeleteEvent(ctx context.Context, cred provider.Credential, calendarID, eventID string) error {
	gc, err := asCredential(cred)
	if err != nil {
		return err
	}
	native, err := nativeWriteID(eventID)
	if err != nil {
		return err
	}

	err = c.do(ctx, gc, request{
		method: http.MethodDelete,
		path:   eventsPath(calendarID) + "/" + segment(native),
		query:  writeQuery(),
	}, nil)
	if err != nil && !errors.Is(err, ErrNotFound) && !errors.Is(err, ErrGone) {
		return fmt.Errorf("delete google event: %w", err)
	}

	return nil
}

// nativeWriteID returns Google's own id for an Event.ID about to be
// written or deleted. An id InstanceIDOf derived names no object of its
// own, and the capabilities declare no instance writes, so it is refused
// as the contract says.
func nativeWriteID(eventID string) (string, error) {
	if _, _, derived := provider.CutInstanceID(eventID); derived {
		return "", fmt.Errorf("google connector declares no instance writes and %q names one: %w",
			eventID, provider.ErrUnsupported)
	}
	native, err := provider.NativeIDOf(eventID)
	if err != nil {
		return "", err
	}
	if native == "" {
		return "", fmt.Errorf("google event id is empty: %w", provider.ErrUnknownEvent)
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
