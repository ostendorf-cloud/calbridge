// Copyright 2026 Simon Ostendorf
// SPDX-License-Identifier: Elastic-2.0

package microsoft

import (
	"fmt"
	"strings"
	"time"

	"github.com/ostendorf-cloud/calbridge/internal/provider"
)

// The extended properties the connector stores the marker under. Graph has
// no free form property bag on an event, so the marker lives in two single
// value extended properties. The GUID is calbridge's own namespace, chosen
// once and never reused for anything else. Outlook shows these properties to
// nobody.
const (
	markerNamespace = "5d2f6b3a-9c41-4e7d-8a15-3b7c0e9f2a64"
	markerEdgeID    = "String {" + markerNamespace + "} Name calbridge_edge"
	markerSourceID  = "String {" + markerNamespace + "} Name calbridge_source"
)

// wallLayout is a civil date and time with no offset. Graph writes seven
// fractional digits, which time.Parse accepts after the seconds field.
const wallLayout = "2006-01-02T15:04:05"

// Graph's own words for what the normalised event has enums for.
const (
	showFree      = "free"
	showTentative = "tentative"
	showBusy      = "busy"

	sensitivityNormal       = "normal"
	sensitivityPersonal     = "personal"
	sensitivityPrivate      = "private"
	sensitivityConfidential = "confidential"

	attendeeOptional = "optional"
	attendeeResource = "resource"

	bodyText = "text"
	bodyHTML = "html"
)

// gDateTime is one endpoint in Graph's shape: a wall time and the zone it is
// written in.
type gDateTime struct {
	DateTime string `json:"dateTime"`
	TimeZone string `json:"timeZone"`
}

type gBody struct {
	ContentType string `json:"contentType"`
	Content     string `json:"content"`
}

type gLocation struct {
	DisplayName string `json:"displayName"`
}

type gAddress struct {
	Name    string `json:"name,omitempty"`
	Address string `json:"address"`
}

type gPerson struct {
	EmailAddress gAddress `json:"emailAddress"`
}

type gAttendee struct {
	Type   string `json:"type,omitempty"`
	Status struct {
		Response string `json:"response,omitempty"`
	} `json:"status"`
	EmailAddress gAddress `json:"emailAddress"`
}

type gProperty struct {
	ID    string `json:"id"`
	Value string `json:"value"`
}

// gEvent is an event resource, in the fields the connector reads and
// writes. Subject, body and location carry no omitempty, so an update that
// clears one clears it at Graph as well. The read only fields are omitted
// from a write by omitempty, and the connector never sets them there.
type gEvent struct {
	ID                    string      `json:"id,omitempty"`
	ETag                  string      `json:"@odata.etag,omitempty"`
	ICalUID               string      `json:"iCalUId,omitempty"`
	Subject               string      `json:"subject"`
	Body                  *gBody      `json:"body,omitempty"`
	Location              *gLocation  `json:"location,omitempty"`
	Start                 *gDateTime  `json:"start,omitempty"`
	End                   *gDateTime  `json:"end,omitempty"`
	OriginalStartTimeZone string      `json:"originalStartTimeZone,omitempty"`
	OriginalEndTimeZone   string      `json:"originalEndTimeZone,omitempty"`
	IsAllDay              bool        `json:"isAllDay"`
	IsCancelled           bool        `json:"isCancelled,omitempty"`
	Type                  string      `json:"type,omitempty"`
	ShowAs                string      `json:"showAs,omitempty"`
	Sensitivity           string      `json:"sensitivity,omitempty"`
	Attendees             []gAttendee `json:"attendees,omitempty"`
	Organizer             *gPerson    `json:"organizer,omitempty"`
	CreatedDateTime       string      `json:"createdDateTime,omitempty"`
	LastModifiedDateTime  string      `json:"lastModifiedDateTime,omitempty"`
	Extended              []gProperty `json:"singleValueExtendedProperties,omitempty"`
}

// inSeries reports whether the event belongs to a recurring series: an
// occurrence, an exception or the series master. Only singleInstance is a
// plain event. An absent type reads as one, as a write body carries none.
func (g gEvent) inSeries() bool {
	switch g.Type {
	case "occurrence", "exception", "seriesMaster":
		return true
	default:
		return false
	}
}

// zoneNameOf returns the IANA zone a zone name in a Graph response stands
// for. Graph speaks Windows names, so that is what the table holds. A name
// that is an IANA zone already is accepted too, in case an API version echoes
// the name an event was created with, but only where this process resolves
// it.
func zoneNameOf(name string) (string, error) {
	zone, err := ianaZoneOf(name)
	if err == nil {
		return zone, nil
	}
	if strings.Contains(name, "/") {
		if _, loadErr := time.LoadLocation(name); loadErr == nil {
			return name, nil
		}
	}

	return "", err
}

// readTime maps one Graph endpoint onto the normalised form.
//
// The dateTime names an instant once its zone is read. A timed event is
// returned as the wall clock of the zone it was created in when that zone is
// known, and as the same instant in UTC when it is not, which is exact and
// only loses the zone's name. An all-day event is a date in the zone it was
// created in. A UTC midnight is that date as it stands: Graph may return an
// all-day event unshifted, and a shifted midnight is 00:00 UTC only in a
// zone at offset zero, where both readings agree. Any other instant is moved
// into the zone it was created in, and with an unknown zone it is refused,
// because a date cannot be read from an instant without that zone.
func readTime(t *gDateTime, original string, allDay bool) (provider.EventTime, error) {
	if t == nil || t.DateTime == "" {
		return provider.EventTime{}, fmt.Errorf("microsoft event has no time: %w", provider.ErrInvalidEvent)
	}

	loc := time.UTC
	given := t.TimeZone != "" && t.TimeZone != utcZone
	if given {
		zone, err := zoneNameOf(t.TimeZone)
		if err != nil {
			return provider.EventTime{}, err
		}
		if loc, err = time.LoadLocation(zone); err != nil {
			return provider.EventTime{}, fmt.Errorf("zone %q: %w", zone, ErrUnknownZone)
		}
	}

	at, err := time.ParseInLocation(wallLayout, t.DateTime, loc)
	if err != nil {
		return provider.EventTime{}, fmt.Errorf("microsoft dateTime %q: %w", t.DateTime, provider.ErrInvalidEvent)
	}

	zone, zoneErr := zoneNameOf(original)
	var zoneLoc *time.Location
	if zoneErr == nil {
		if zoneLoc, err = time.LoadLocation(zone); err != nil {
			zoneErr = ErrUnknownZone
		}
	}

	if allDay {
		switch {
		case given:
			// The response is in a zone of its own, so the wall time is the
			// day the event spans.
		case at.Hour() == 0 && at.Minute() == 0 && at.Second() == 0:
			// A UTC midnight is the date itself.
		case zoneErr == nil:
			at = at.In(zoneLoc)
		default:
			return provider.EventTime{}, fmt.Errorf("all-day event created in zone %q: %w", original, ErrUnknownZone)
		}

		return provider.Date(at.Year(), at.Month(), at.Day()), nil
	}

	if zoneErr != nil {
		return provider.Zoned(at.UTC(), utcZone), nil
	}

	return provider.Zoned(at.In(zoneLoc), zone), nil
}

// writeTime maps one normalised endpoint onto Graph's shape. A zone with no
// Windows name is written as the same instant in UTC, which is exact. A
// floating time has no Graph form, and the engine anchors it before it
// writes.
func writeTime(t provider.EventTime) (*gDateTime, error) {
	switch t.Kind {
	case provider.TimeKindDate:
		return &gDateTime{DateTime: t.Wall.Format(wallLayout), TimeZone: utcZone}, nil
	case provider.TimeKindZoned:
		wall, zone, err := writtenZone(t)
		if err != nil {
			return nil, err
		}

		return &gDateTime{DateTime: wall.Format(wallLayout), TimeZone: zone}, nil
	case provider.TimeKindFloating:
		return nil, fmt.Errorf("microsoft stores no floating time: %w", provider.ErrUnsupported)
	case provider.TimeKindUnset:
		return nil, fmt.Errorf("event time is unset: %w", provider.ErrInvalidEvent)
	default:
		return nil, fmt.Errorf("event time kind %s: %w", t.Kind, provider.ErrInvalidEvent)
	}
}

// writtenZone returns the wall time and the Windows zone name a zoned
// endpoint is written under.
func writtenZone(t provider.EventTime) (wall time.Time, zone string, err error) {
	if name, nameErr := windowsZoneOf(t.Zone); nameErr == nil {
		return t.Wall, name, nil
	}

	loc, err := time.LoadLocation(t.Zone)
	if err != nil {
		return time.Time{}, "", fmt.Errorf("zone %q: %w", t.Zone, provider.ErrInvalidEvent)
	}
	w := t.Wall
	instant := time.Date(w.Year(), w.Month(), w.Day(), w.Hour(), w.Minute(), w.Second(), 0, loc)

	return instant.UTC(), utcZone, nil
}

// normaliseTime is what an endpoint becomes after a write and a read: the
// zone is the default zone of the Windows zone it was written under, or UTC
// where no Windows zone exists.
func normaliseTime(t provider.EventTime) (provider.EventTime, error) {
	if t.Kind != provider.TimeKindZoned {
		return t, nil
	}

	wall, name, err := writtenZone(t)
	if err != nil {
		return provider.EventTime{}, err
	}
	zone, err := ianaZoneOf(name)
	if err != nil {
		return provider.EventTime{}, err
	}

	return provider.Zoned(wall, zone), nil
}

// toEvent maps a Graph event onto the normalised one. A cancelled event is
// a deletion for the caller, which decides that before it gets here.
func (g gEvent) toEvent() (provider.Event, error) {
	start, err := readTime(g.Start, g.OriginalStartTimeZone, g.IsAllDay)
	if err != nil {
		return provider.Event{}, fmt.Errorf("start: %w", err)
	}
	end, err := readTime(g.End, g.OriginalEndTimeZone, g.IsAllDay)
	if err != nil {
		return provider.Event{}, fmt.Errorf("end: %w", err)
	}

	event := provider.Event{
		ID:           provider.EventIDOf(g.ID),
		UID:          g.ICalUID,
		ETag:         g.ETag,
		Summary:      g.Subject,
		Description:  g.description(),
		Start:        start,
		End:          end,
		Status:       g.status(),
		Transparency: g.transparency(),
		Visibility:   readSensitivity(g.Sensitivity),
		Created:      parseStamp(g.CreatedDateTime),
		Updated:      parseStamp(g.LastModifiedDateTime),
	}
	if g.Location != nil {
		event.Location = g.Location.DisplayName
	}

	for _, a := range g.Attendees {
		if a.EmailAddress.Address == "" || a.Type == attendeeResource {
			continue
		}
		event.Attendees = append(event.Attendees, provider.Attendee{
			Email:    a.EmailAddress.Address,
			Name:     a.EmailAddress.Name,
			Optional: a.Type == attendeeOptional,
			Response: readResponse(a.Status.Response),
		})
	}
	if g.Organizer != nil && g.Organizer.EmailAddress.Address != "" {
		event.Organizer = &provider.Attendee{Email: g.Organizer.EmailAddress.Address, Name: g.Organizer.EmailAddress.Name}
	}
	for _, p := range g.Extended {
		switch {
		case strings.EqualFold(p.ID, markerEdgeID):
			event.Marker.Edge = p.Value
		case strings.EqualFold(p.ID, markerSourceID):
			event.Marker.Source = p.Value
		}
	}

	if err := event.Validate(); err != nil {
		return provider.Event{}, err
	}

	return event, nil
}

// description returns the body as plain text.
func (g gEvent) description() string {
	if g.Body == nil {
		return ""
	}
	if strings.EqualFold(g.Body.ContentType, bodyHTML) {
		return htmlToText(g.Body.Content)
	}

	return normaliseText(g.Body.Content)
}

// status reads whether the event is happening. showAs carries both the
// status and the transparency, so tentative is read from it.
func (g gEvent) status() provider.Status {
	switch {
	case g.IsCancelled:
		return provider.StatusCancelled
	case g.ShowAs == showTentative:
		return provider.StatusTentative
	default:
		return provider.StatusConfirmed
	}
}

func (g gEvent) transparency() provider.Transparency {
	if g.ShowAs == showFree {
		return provider.TransparencyTransparent
	}

	return provider.TransparencyOpaque
}

// fromEvent maps a normalised event onto the body of a write.
//
// It ignores what Graph owns: the id, the ETag, the organiser, the attendee
// list and the timestamps. The attendee list stays out because a Graph
// write that names attendees mails them an invitation. A floating time, a
// cancelled status, an instance and a repeating rule are refused, because
// the capabilities say Graph takes none of them.
func fromEvent(event provider.Event) (gEvent, error) {
	if err := event.Validate(); err != nil {
		return gEvent{}, err
	}
	if event.Recurrence.IsInstance() || event.Recurrence.IsMaster() {
		return gEvent{}, fmt.Errorf("microsoft connector declares no recurrence and no instance writes: %w", provider.ErrUnsupported)
	}
	if event.Status == provider.StatusCancelled {
		return gEvent{}, fmt.Errorf("microsoft cannot store a cancelled event: %w", provider.ErrUnsupported)
	}

	start, err := writeTime(event.Start)
	if err != nil {
		return gEvent{}, fmt.Errorf("start: %w", err)
	}
	end, err := writeTime(event.End)
	if err != nil {
		return gEvent{}, fmt.Errorf("end: %w", err)
	}

	g := gEvent{
		Subject:     event.Summary,
		Body:        &gBody{ContentType: bodyText, Content: event.Description},
		Location:    &gLocation{DisplayName: event.Location},
		Start:       start,
		End:         end,
		IsAllDay:    event.Start.Kind == provider.TimeKindDate,
		ShowAs:      writeShowAs(event),
		Sensitivity: writeSensitivity(event.Visibility),
	}
	if !event.Marker.IsZero() {
		g.Extended = []gProperty{
			{ID: markerEdgeID, Value: event.Marker.Edge},
			{ID: markerSourceID, Value: event.Marker.Source},
		}
	}

	return g, nil
}

// NormaliseEvent implements provider.ContentNormaliser. A write and a read
// change an event in four ways, and this applies all of them: a zone becomes
// the default zone of its Windows counterpart, a description gets one form
// of line ending and no trailing line breaks, a public visibility becomes the
// default one and a tentative event that is also free becomes confirmed,
// because showAs holds only one of the two. The attendee list is dropped,
// which the capabilities declare.
func (c *Connector) NormaliseEvent(event provider.Event) (provider.Event, error) {
	var err error
	if event.Start, err = normaliseTime(event.Start); err != nil {
		return provider.Event{}, fmt.Errorf("start: %w", err)
	}
	if event.End, err = normaliseTime(event.End); err != nil {
		return provider.Event{}, fmt.Errorf("end: %w", err)
	}

	event.Description = normaliseText(event.Description)
	event.Attendees = nil
	if event.Visibility == provider.VisibilityPublic {
		event.Visibility = provider.VisibilityDefault
	}
	if event.Transparency == provider.TransparencyTransparent && event.Status == provider.StatusTentative {
		event.Status = provider.StatusConfirmed
	}

	return event, nil
}

func parseStamp(s string) time.Time {
	if s == "" {
		return time.Time{}
	}
	t, err := time.Parse(time.RFC3339, s)
	if err != nil {
		return time.Time{}
	}

	return t.UTC()
}

func writeShowAs(event provider.Event) string {
	switch {
	case event.Transparency == provider.TransparencyTransparent:
		return showFree
	case event.Status == provider.StatusTentative:
		return showTentative
	default:
		return showBusy
	}
}

func readSensitivity(s string) provider.Visibility {
	switch s {
	case sensitivityPersonal, sensitivityPrivate:
		return provider.VisibilityPrivate
	case sensitivityConfidential:
		return provider.VisibilityConfidential
	default:
		return provider.VisibilityDefault
	}
}

func writeSensitivity(v provider.Visibility) string {
	switch v {
	case provider.VisibilityPrivate:
		return sensitivityPrivate
	case provider.VisibilityConfidential:
		return sensitivityConfidential
	case provider.VisibilityDefault, provider.VisibilityPublic:
		return sensitivityNormal
	default:
		return sensitivityNormal
	}
}

func readResponse(s string) provider.Response {
	switch s {
	case "accepted", "organizer":
		return provider.ResponseAccepted
	case "declined":
		return provider.ResponseDeclined
	case "tentativelyAccepted":
		return provider.ResponseTentative
	default:
		return provider.ResponseNeedsAction
	}
}
