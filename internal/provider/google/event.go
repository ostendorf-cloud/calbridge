// Copyright 2026 Simon Ostendorf
// SPDX-License-Identifier: Elastic-2.0

package google

import (
	"fmt"
	"time"

	"github.com/ostendorf-cloud/calbridge/internal/provider"
)

// The extended property keys the connector stores the marker under. They
// live in the private map, which Google keeps per calendar copy of the
// event and shows to no other attendee.
const (
	markerEdgeKey   = "calbridge_edge"
	markerSourceKey = "calbridge_source"
)

const dateLayout = "2006-01-02"

// wallLayout is a civil date and time with no offset. Google accepts it
// where the same value carries an explicit timeZone.
const wallLayout = "2006-01-02T15:04:05"

// Google's own status, transparency and visibility words.
const (
	statusConfirmed = "confirmed"
	statusTentative = "tentative"
	statusCancelled = "cancelled"

	transparent = "transparent"
	opaque      = "opaque"

	visibilityDefault      = "default"
	visibilityPublic       = "public"
	visibilityPrivate      = "private"
	visibilityConfidential = "confidential"
)

// gTime is one endpoint in Google's shape: a date, or a dateTime with an
// optional zone.
type gTime struct {
	Date     string `json:"date,omitempty"`
	DateTime string `json:"dateTime,omitempty"`
	TimeZone string `json:"timeZone,omitempty"`
}

type gAttendee struct {
	Email          string `json:"email"`
	DisplayName    string `json:"displayName,omitempty"`
	Optional       bool   `json:"optional,omitempty"`
	ResponseStatus string `json:"responseStatus,omitempty"`
	// Resource marks a room or piece of equipment. It is read, never
	// written: copying a room's address onto another calendar's event would
	// book it there.
	Resource bool `json:"resource,omitempty"`
}

type gPerson struct {
	Email       string `json:"email"`
	DisplayName string `json:"displayName"`
}

type gExtended struct {
	Private map[string]string `json:"private,omitempty"`
}

// gEvent is an events resource, in the fields the connector reads and
// writes. Summary, description and location carry no omitempty, so an
// update that clears one clears it at Google as well.
type gEvent struct {
	ID                 string      `json:"id,omitempty"`
	ETag               string      `json:"etag,omitempty"`
	ICalUID            string      `json:"iCalUID,omitempty"`
	Status             string      `json:"status,omitempty"`
	Summary            string      `json:"summary"`
	Description        string      `json:"description"`
	Location           string      `json:"location"`
	Start              *gTime      `json:"start,omitempty"`
	End                *gTime      `json:"end,omitempty"`
	Recurrence         []string    `json:"recurrence,omitempty"`
	RecurringEventID   string      `json:"recurringEventId,omitempty"`
	OriginalStartTime  *gTime      `json:"originalStartTime,omitempty"`
	Transparency       string      `json:"transparency,omitempty"`
	Visibility         string      `json:"visibility,omitempty"`
	Attendees          []gAttendee `json:"attendees,omitempty"`
	Organizer          *gPerson    `json:"organizer,omitempty"`
	ExtendedProperties *gExtended  `json:"extendedProperties,omitempty"`
	Created            string      `json:"created,omitempty"`
	Updated            string      `json:"updated,omitempty"`
}

// parseTime maps one Google endpoint onto the normalised form.
//
// A dateTime carries an offset, so it names an instant. With a timeZone
// that resolves, the instant is read as the wall clock of that zone, which
// is what the user sees. Without one, or with a zone name this process
// cannot resolve, it is read as UTC, because an absolute instant is a
// zoned time in UTC.
func parseTime(t *gTime) (provider.EventTime, error) {
	switch {
	case t == nil:
		return provider.EventTime{}, fmt.Errorf("google event has no time: %w", provider.ErrInvalidEvent)
	case t.Date != "":
		day, err := time.Parse(dateLayout, t.Date)
		if err != nil {
			return provider.EventTime{}, fmt.Errorf("google date %q: %w", t.Date, provider.ErrInvalidEvent)
		}

		return provider.Date(day.Year(), day.Month(), day.Day()), nil
	case t.DateTime == "":
		return provider.EventTime{}, fmt.Errorf("google time carries neither date nor dateTime: %w", provider.ErrInvalidEvent)
	}

	loc := time.UTC
	zone := "UTC"
	if t.TimeZone != "" {
		if l, err := time.LoadLocation(t.TimeZone); err == nil {
			loc, zone = l, t.TimeZone
		}
	}

	instant, err := time.Parse(time.RFC3339, t.DateTime)
	if err != nil {
		// A wall time with no offset is only valid next to a zone.
		wall, wallErr := time.ParseInLocation(wallLayout, t.DateTime, loc)
		if wallErr != nil {
			return provider.EventTime{}, fmt.Errorf("google dateTime %q: %w", t.DateTime, provider.ErrInvalidEvent)
		}

		return provider.Zoned(wall, zone), nil
	}

	return provider.Zoned(instant.In(loc), zone), nil
}

// formatTime maps a normalised endpoint onto Google's shape. A floating
// time has no Google form, and the engine anchors it before it writes.
func formatTime(t provider.EventTime) (*gTime, error) {
	switch t.Kind {
	case provider.TimeKindDate:
		return &gTime{Date: t.Wall.Format(dateLayout)}, nil
	case provider.TimeKindZoned:
		return &gTime{DateTime: t.Wall.Format(wallLayout), TimeZone: t.Zone}, nil
	case provider.TimeKindFloating:
		return nil, fmt.Errorf("google stores no floating time: %w", provider.ErrUnsupported)
	case provider.TimeKindUnset:
		return nil, fmt.Errorf("event time is unset: %w", provider.ErrInvalidEvent)
	default:
		return nil, fmt.Errorf("event time kind %s: %w", t.Kind, provider.ErrInvalidEvent)
	}
}

// toEvent maps a Google event that still exists onto the normalised one.
// A cancelled event is a deletion and never reaches here.
func (g gEvent) toEvent() (provider.Event, error) {
	start, err := parseTime(g.Start)
	if err != nil {
		return provider.Event{}, fmt.Errorf("start: %w", err)
	}
	end, err := parseTime(g.End)
	if err != nil {
		return provider.Event{}, fmt.Errorf("end: %w", err)
	}

	event := provider.Event{
		ID:           provider.EventIDOf(g.ID),
		UID:          g.ICalUID,
		ETag:         g.ETag,
		Summary:      g.Summary,
		Description:  htmlToText(g.Description),
		Location:     g.Location,
		Start:        start,
		End:          end,
		Status:       readStatus(g.Status),
		Transparency: readTransparency(g.Transparency),
		Visibility:   readVisibility(g.Visibility),
		Created:      parseStamp(g.Created),
		Updated:      parseStamp(g.Updated),
	}

	if len(g.Recurrence) > 0 {
		event.Recurrence.Rule = append([]string(nil), g.Recurrence...)
	}
	if g.RecurringEventID != "" {
		original, err := parseTime(g.OriginalStartTime)
		if err != nil {
			return provider.Event{}, fmt.Errorf("original start of an overridden occurrence: %w", err)
		}
		event.Recurrence.MasterID = provider.EventIDOf(g.RecurringEventID)
		event.Recurrence.OriginalStart = original
	}

	for _, a := range g.Attendees {
		if a.Email == "" || a.Resource {
			continue
		}
		event.Attendees = append(event.Attendees, provider.Attendee{
			Email:    a.Email,
			Name:     a.DisplayName,
			Optional: a.Optional,
			Response: readResponse(a.ResponseStatus),
		})
	}
	if g.Organizer != nil && g.Organizer.Email != "" {
		event.Organizer = &provider.Attendee{Email: g.Organizer.Email, Name: g.Organizer.DisplayName}
	}
	if g.ExtendedProperties != nil {
		event.Marker = provider.Marker{
			Edge:   g.ExtendedProperties.Private[markerEdgeKey],
			Source: g.ExtendedProperties.Private[markerSourceKey],
		}
	}

	if err := event.Validate(); err != nil {
		return provider.Event{}, err
	}

	return event, nil
}

// fromEvent maps a normalised event onto the body of a write.
//
// It ignores what Google owns: the id, the ETag, the organiser and the
// timestamps. A floating time and an instance are refused, because the
// capabilities already say Google takes neither.
func fromEvent(event provider.Event) (gEvent, error) {
	if err := event.Validate(); err != nil {
		return gEvent{}, err
	}
	if event.Recurrence.IsInstance() {
		return gEvent{}, fmt.Errorf("google connector declares no instance writes: %w", provider.ErrUnsupported)
	}

	start, err := formatTime(event.Start)
	if err != nil {
		return gEvent{}, fmt.Errorf("start: %w", err)
	}
	end, err := formatTime(event.End)
	if err != nil {
		return gEvent{}, fmt.Errorf("end: %w", err)
	}

	g := gEvent{
		Status:       writeStatus(event.Status),
		Summary:      event.Summary,
		Description:  textToHTML(event.Description),
		Location:     event.Location,
		Start:        start,
		End:          end,
		Transparency: writeTransparency(event.Transparency),
		Visibility:   writeVisibility(event.Visibility),
	}

	if len(event.Recurrence.Rule) > 0 {
		g.Recurrence = append([]string(nil), event.Recurrence.Rule...)
	}
	for _, a := range event.Attendees {
		g.Attendees = append(g.Attendees, gAttendee{
			Email:          a.Email,
			DisplayName:    a.Name,
			Optional:       a.Optional,
			ResponseStatus: writeResponse(a.Response),
		})
	}
	if !event.Marker.IsZero() {
		g.ExtendedProperties = &gExtended{Private: map[string]string{
			markerEdgeKey:   event.Marker.Edge,
			markerSourceKey: event.Marker.Source,
		}}
	}

	return g, nil
}

// NormaliseEvent implements provider.ContentNormaliser. A write turns a
// description into HTML and a read turns it back into text, which fixes
// its line endings and drops trailing line breaks. Nothing else in an
// event changes in that round trip.
func (c *Connector) NormaliseEvent(event provider.Event) (provider.Event, error) {
	event.Description = normaliseText(event.Description)

	return event, nil
}

func parseStamp(s string) time.Time {
	t, err := time.Parse(time.RFC3339, s)
	if err != nil {
		return time.Time{}
	}

	return t.UTC()
}

func readStatus(s string) provider.Status {
	if s == statusTentative {
		return provider.StatusTentative
	}

	return provider.StatusConfirmed
}

func writeStatus(s provider.Status) string {
	switch s {
	case provider.StatusTentative:
		return statusTentative
	case provider.StatusCancelled:
		return statusCancelled
	case provider.StatusConfirmed:
		return statusConfirmed
	default:
		return statusConfirmed
	}
}

func readTransparency(s string) provider.Transparency {
	if s == transparent {
		return provider.TransparencyTransparent
	}

	return provider.TransparencyOpaque
}

func writeTransparency(t provider.Transparency) string {
	if t == provider.TransparencyTransparent {
		return transparent
	}

	return opaque
}

func readVisibility(s string) provider.Visibility {
	switch s {
	case visibilityPublic:
		return provider.VisibilityPublic
	case visibilityPrivate:
		return provider.VisibilityPrivate
	case visibilityConfidential:
		return provider.VisibilityConfidential
	default:
		return provider.VisibilityDefault
	}
}

func writeVisibility(v provider.Visibility) string {
	switch v {
	case provider.VisibilityPublic:
		return visibilityPublic
	case provider.VisibilityPrivate:
		return visibilityPrivate
	case provider.VisibilityConfidential:
		return visibilityConfidential
	case provider.VisibilityDefault:
		return visibilityDefault
	default:
		return visibilityDefault
	}
}

func readResponse(s string) provider.Response {
	switch s {
	case "accepted":
		return provider.ResponseAccepted
	case "declined":
		return provider.ResponseDeclined
	case "tentative":
		return provider.ResponseTentative
	default:
		return provider.ResponseNeedsAction
	}
}

func writeResponse(r provider.Response) string {
	switch r {
	case provider.ResponseAccepted:
		return "accepted"
	case provider.ResponseDeclined:
		return "declined"
	case provider.ResponseTentative:
		return "tentative"
	case provider.ResponseNeedsAction:
		return "needsAction"
	default:
		return "needsAction"
	}
}
