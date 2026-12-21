// SPDX-License-Identifier: Elastic-2.0

package microsoft

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/url"
	"time"

	"github.com/ostendorf-cloud/calbridge/internal/connector"
)

// WriteScope is the delegated permission that lets calbridge create, change and delete the
// events it made. The scope of the connect flow is Scopes and stays read-only until the flow
// asks for this one as well.
const WriteScope = "Calendars.ReadWrite"

var _ connector.Writer = (*Provider)(nil)

// graphLocalLayout is a date time of Graph without a zone suffix.
const graphLocalLayout = "2006-01-02T15:04:05.0000000"

type writeTime struct {
	DateTime string `json:"dateTime"`
	TimeZone string `json:"timeZone"`
}

type writeProperty struct {
	ID    string `json:"id"`
	Value string `json:"value"`
}

type writeBody struct {
	Subject  string `json:"subject"`
	Body     bodyOf `json:"body"`
	Location struct {
		DisplayName string `json:"displayName"`
	} `json:"location"`
	Start          writeTime       `json:"start"`
	End            writeTime       `json:"end"`
	IsAllDay       bool            `json:"isAllDay"`
	ShowAs         string          `json:"showAs"`
	IsReminderOn   bool            `json:"isReminderOn"`
	ExtendedFields []writeProperty `json:"singleValueExtendedProperties,omitempty"`
}

type bodyOf struct {
	ContentType string `json:"contentType"`
	Content     string `json:"content"`
}

// graphBody is the JSON of a copy. It has no attendees and no reminder. The marker goes only
// into a new event: it stays on an update.
func graphBody(copyID string, c connector.Copy) ([]byte, error) {
	b := writeBody{
		Subject:      c.Title,
		Body:         bodyOf{ContentType: "text", Content: c.Description},
		IsAllDay:     c.AllDay,
		ShowAs:       "busy",
		IsReminderOn: false,
	}
	b.Location.DisplayName = c.Location
	if c.Busy == connector.BusyFree {
		b.ShowAs = "free"
	}
	if c.AllDay {
		b.Start = writeTime{DateTime: c.Start.UTC().Format(graphLocalLayout), TimeZone: "UTC"}
		b.End = writeTime{DateTime: c.End.UTC().Format(graphLocalLayout), TimeZone: "UTC"}
	} else {
		// The IANA zone goes in as it is, with the local time of the instant in that zone. A
		// zone Go does not know is written as UTC: the instant stays right.
		zone, loc := "UTC", time.UTC
		if c.TimeZone != "" {
			if l, err := time.LoadLocation(c.TimeZone); err == nil {
				zone, loc = c.TimeZone, l
			}
		}
		b.Start = writeTime{DateTime: c.Start.In(loc).Format(graphLocalLayout), TimeZone: zone}
		b.End = writeTime{DateTime: c.End.In(loc).Format(graphLocalLayout), TimeZone: zone}
	}
	if copyID != "" {
		b.ExtendedFields = []writeProperty{{ID: MarkerPropertyID, Value: copyID}}
	}
	return json.Marshal(b)
}

func (p *Provider) eventURL(calendarID, eventID string) string {
	u := p.graph("/me/calendars/" + url.PathEscape(calendarID) + "/events")
	if eventID != "" {
		u += "/" + url.PathEscape(eventID)
	}
	return u
}

var jsonHeader = http.Header{"Content-Type": {"application/json"}}

// Create adds the copy to the calendar and returns the ID of the event.
func (p *Provider) Create(ctx context.Context, cred connector.Credential, calendarID, copyID string, c connector.Copy) (string, error) {
	body, err := graphBody(copyID, c)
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

// Update changes the fields of the event. The marker stays as it is.
func (p *Provider) Update(ctx context.Context, cred connector.Credential, calendarID, eventID, _ string, c connector.Copy) error {
	body, err := graphBody("", c)
	if err != nil {
		return &connector.Error{Code: connector.CodeInvalidResponse}
	}
	_, err = p.do(ctx, request{
		method: http.MethodPatch, url: p.eventURL(calendarID, eventID), token: cred.AccessToken.Reveal(),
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

// toWriteError is toError for a write: a 503 with Retry-After is a pause, like a 429.
func toWriteError(err error) error {
	var ae *apiError
	if errors.As(err, &ae) && ae.status == http.StatusServiceUnavailable && ae.retryAfter > 0 {
		return &connector.Error{Code: connector.CodeThrottled, RetryAfter: ae.retryAfter}
	}
	return toError(err)
}
