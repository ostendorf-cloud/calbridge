// SPDX-License-Identifier: Elastic-2.0

package google

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/url"
	"time"

	"github.com/ostendorf-cloud/calbridge/internal/connector"
)

// WriteScope is the scope that lets calbridge create, change and delete the events it made. It
// limits the writes to calendars the person owns: a target calendar with the role writer
// answers 403, which the Writer reports as CodeForbidden. The connect flow asks for it with
// the read scope, see Scopes. A grant that lacks it is a reader, see CanWrite.
const WriteScope = "https://www.googleapis.com/auth/calendar.events.owned"

var _ connector.Writer = (*Provider)(nil)

type gWriteTime struct {
	Date     string `json:"date,omitempty"`
	DateTime string `json:"dateTime,omitempty"`
	TimeZone string `json:"timeZone,omitempty"`
}

type gWriteEvent struct {
	Summary            string     `json:"summary"`
	Description        string     `json:"description"`
	Location           string     `json:"location"`
	Start              gWriteTime `json:"start"`
	End                gWriteTime `json:"end"`
	Transparency       string     `json:"transparency"`
	Reminders          gReminders `json:"reminders"`
	ExtendedProperties gExtended  `json:"extendedProperties"`
}

type gReminders struct {
	UseDefault bool `json:"useDefault"`
}

type gExtended struct {
	Private map[string]string `json:"private"`
}

// writeBody is the JSON of a copy. It has no attendees, and no reminder: the copy does not
// ring where the source rings.
func writeBody(copyID string, c connector.Copy) ([]byte, error) {
	ev := gWriteEvent{
		Summary:            c.Title,
		Description:        c.Description,
		Location:           c.Location,
		Transparency:       "opaque",
		ExtendedProperties: gExtended{Private: map[string]string{MarkerKey: copyID}},
	}
	if c.Busy == connector.BusyFree {
		ev.Transparency = "transparent"
	}
	if c.AllDay {
		ev.Start = gWriteTime{Date: c.Start.UTC().Format(time.DateOnly)}
		ev.End = gWriteTime{Date: c.End.UTC().Format(time.DateOnly)}
	} else {
		ev.Start = gWriteTime{DateTime: c.Start.UTC().Format(time.RFC3339), TimeZone: c.TimeZone}
		ev.End = gWriteTime{DateTime: c.End.UTC().Format(time.RFC3339), TimeZone: c.TimeZone}
	}
	return json.Marshal(ev)
}

func (p *Provider) eventURL(calendarID, eventID string) string {
	u := p.calendar("/calendars/" + url.PathEscape(calendarID) + "/events")
	if eventID != "" {
		u += "/" + url.PathEscape(eventID)
	}
	return u + "?sendUpdates=none"
}

var jsonHeader = http.Header{"Content-Type": {"application/json"}}

// Create adds the copy to the calendar and returns the ID of the event.
func (p *Provider) Create(ctx context.Context, cred connector.Credential, calendarID, copyID string, c connector.Copy) (string, error) {
	body, err := writeBody(copyID, c)
	if err != nil {
		return "", &connector.Error{Code: connector.CodeInvalidResponse}
	}
	answer, err := p.do(ctx, request{
		method: http.MethodPost, url: p.eventURL(calendarID, ""), token: cred.AccessToken.Reveal(),
		header: jsonHeader, body: body,
	})
	if err != nil {
		return "", toWriteError(err)
	}
	var created struct {
		ID string `json:"id"`
	}
	if json.Unmarshal(answer, &created) != nil || created.ID == "" {
		return "", &connector.Error{Code: connector.CodeInvalidResponse}
	}
	return created.ID, nil
}

// Update replaces the event with the copy.
func (p *Provider) Update(ctx context.Context, cred connector.Credential, calendarID, eventID, copyID string, c connector.Copy) error {
	body, err := writeBody(copyID, c)
	if err != nil {
		return &connector.Error{Code: connector.CodeInvalidResponse}
	}
	_, err = p.do(ctx, request{
		method: http.MethodPut, url: p.eventURL(calendarID, eventID), token: cred.AccessToken.Reveal(),
		header: jsonHeader, body: body,
	})
	return toWriteError(err)
}

// Delete removes the event. An event that is gone answers CodeNotFound.
func (p *Provider) Delete(ctx context.Context, cred connector.Credential, calendarID, eventID string) error {
	_, err := p.do(ctx, request{
		method: http.MethodDelete, url: p.eventURL(calendarID, eventID), token: cred.AccessToken.Reveal(),
	})
	return toWriteError(err)
}

// toWriteError is toError for a write: 410 says the event is already deleted, so it is not found.
func toWriteError(err error) error {
	var ae *apiError
	if errors.As(err, &ae) && ae.status == http.StatusGone {
		return &connector.Error{Code: connector.CodeNotFound}
	}
	return toError(err)
}
