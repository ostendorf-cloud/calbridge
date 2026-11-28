// Copyright 2026 Simon Ostendorf
// SPDX-License-Identifier: Elastic-2.0

package microsoft_test

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/ostendorf-cloud/calbridge/internal/provider"
	"github.com/ostendorf-cloud/calbridge/internal/provider/microsoft"
)

func readFixture(t *testing.T, name string) []byte {
	t.Helper()

	raw, err := os.ReadFile(filepath.Join("testdata", name))
	if err != nil {
		t.Fatalf("read fixture %s: %v", name, err)
	}

	return raw
}

// wall returns a civil time on the first of a month of 2026, which is the
// day every fixture lives on.
func wall(m time.Month, h, min int) time.Time {
	return time.Date(2026, m, 1, h, min, 0, 0, time.UTC)
}

func TestReadEvent_timed(t *testing.T) {
	t.Parallel()

	got, err := microsoft.ReadEvent(readFixture(t, "event_timed.json"))
	if err != nil {
		t.Fatalf("read event: %v", err)
	}

	want := provider.Event{
		ID:           provider.EventIDOf("AAMkAGI2THVSAAA="),
		UID:          "040000008200E00074C5B7101A82E00800000000A1B2C3D4E5F6",
		ETag:         `W/"DwAAABYAAAAqLpsn"`,
		Summary:      "Planning review",
		Description:  "Agenda:\n1. Roadmap\n2. Budget",
		Location:     "Room 4.12",
		Start:        provider.Zoned(wall(time.December, 9, 30), "Europe/Berlin"),
		End:          provider.Zoned(wall(time.December, 10, 30), "Europe/Berlin"),
		Status:       provider.StatusTentative,
		Transparency: provider.TransparencyOpaque,
		Visibility:   provider.VisibilityPrivate,
		Attendees: []provider.Attendee{
			{Email: "jonas.weber@contoso.example", Name: "Jonas Weber", Response: provider.ResponseAccepted},
			{Email: "lea.koch@contoso.example", Name: "Lea Koch", Optional: true, Response: provider.ResponseTentative},
		},
		Organizer: &provider.Attendee{Email: "mara.voss@contoso.example", Name: "Mara Voss"},
		Marker:    provider.Marker{Edge: "edge-1", Source: "source-1"},
		Created:   time.Date(2026, time.November, 2, 8, 15, 30, 123456700, time.UTC),
		Updated:   time.Date(2026, time.November, 3, 9, 0, 0, 0, time.UTC),
	}

	if !got.Start.Equal(want.Start) || !got.End.Equal(want.End) {
		t.Errorf("times = %s to %s, want %s to %s", got.Start, got.End, want.Start, want.End)
	}
	got.Start, got.End, want.Start, want.End = provider.EventTime{}, provider.EventTime{}, provider.EventTime{}, provider.EventTime{}

	if gotJSON, wantJSON := mustJSON(t, got), mustJSON(t, want); gotJSON != wantJSON {
		t.Errorf("event =\n%s\nwant\n%s", gotJSON, wantJSON)
	}
}

func TestReadEvent_allDay(t *testing.T) {
	t.Parallel()

	got, err := microsoft.ReadEvent(readFixture(t, "event_allday.json"))
	if err != nil {
		t.Fatalf("read event: %v", err)
	}

	if want := provider.Date(2026, time.December, 24); !got.Start.Equal(want) {
		t.Errorf("start = %s, want %s", got.Start, want)
	}
	if want := provider.Date(2026, time.December, 25); !got.End.Equal(want) {
		t.Errorf("end = %s, want %s", got.End, want)
	}
	if got.Transparency != provider.TransparencyTransparent {
		t.Errorf("transparency = %s, want transparent", got.Transparency)
	}
	if want := "Office closed.\nBack on Monday\nEnjoy & rest"; got.Description != want {
		t.Errorf("description = %q, want %q", got.Description, want)
	}
	if !got.Marker.IsZero() {
		t.Errorf("marker = %+v, want zero", got.Marker)
	}
}

// Whether Graph shifts an all-day event to the UTC instant of local midnight
// under outlook.timezone="UTC" is not verified, so both shapes must read as
// the same date.
func TestReadEvent_allDayZoneWestOfUTC(t *testing.T) {
	t.Parallel()

	const (
		pacific = `"originalStartTimeZone":"Pacific Standard Time","originalEndTimeZone":"Pacific Standard Time"`
		berlin  = `"originalStartTimeZone":"W. Europe Standard Time","originalEndTimeZone":"W. Europe Standard Time"`
	)

	tests := []struct {
		name  string
		start string
		end   string
		zones string
	}{
		{name: "shifted midnight west of utc", start: "2026-12-24T08:00:00.0000000", end: "2026-12-25T08:00:00.0000000", zones: pacific},
		{name: "unshifted midnight west of utc", start: "2026-12-24T00:00:00.0000000", end: "2026-12-25T00:00:00.0000000", zones: pacific},
		{name: "shifted midnight east of utc", start: "2026-12-23T23:00:00.0000000", end: "2026-12-24T23:00:00.0000000", zones: berlin},
		{name: "unshifted midnight east of utc", start: "2026-12-24T00:00:00.0000000", end: "2026-12-25T00:00:00.0000000", zones: berlin},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			body := `{"isAllDay":true,"start":{"dateTime":"` + tt.start + `","timeZone":"UTC"},"end":{"dateTime":"` + tt.end + `","timeZone":"UTC"},` + tt.zones + `}`

			got, err := microsoft.ReadEvent([]byte(body))
			if err != nil {
				t.Fatalf("read event: %v", err)
			}
			if want := provider.Date(2026, time.December, 24); !got.Start.Equal(want) {
				t.Errorf("start = %s, want %s", got.Start, want)
			}
			if want := provider.Date(2026, time.December, 25); !got.End.Equal(want) {
				t.Errorf("end = %s, want %s", got.End, want)
			}
		})
	}
}

func TestReadEvent_zones(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name    string
		body    string
		want    provider.EventTime
		wantErr error
	}{
		{
			name: "created zone known",
			body: `{"start":{"dateTime":"2026-07-01T10:00:00.0000000","timeZone":"UTC"},"end":{"dateTime":"2026-07-01T11:00:00.0000000","timeZone":"UTC"},"originalStartTimeZone":"Pacific Standard Time","originalEndTimeZone":"Pacific Standard Time"}`,
			want: provider.Zoned(wall(time.July, 3, 0), "America/Los_Angeles"),
		},
		{
			name: "created zone unknown reads as the same instant in utc",
			body: `{"start":{"dateTime":"2026-07-01T10:00:00.0000000","timeZone":"UTC"},"end":{"dateTime":"2026-07-01T11:00:00.0000000","timeZone":"UTC"},"originalStartTimeZone":"tzone://Microsoft/Custom","originalEndTimeZone":"tzone://Microsoft/Custom"}`,
			want: provider.Zoned(wall(time.July, 10, 0), "UTC"),
		},
		{
			name: "response in a windows zone with no created zone reads as the instant in utc",
			body: `{"start":{"dateTime":"2026-07-01T10:00:00.0000000","timeZone":"W. Europe Standard Time"},"end":{"dateTime":"2026-07-01T11:00:00.0000000","timeZone":"W. Europe Standard Time"}}`,
			want: provider.Zoned(wall(time.July, 8, 0), "UTC"),
		},
		{
			name:    "response in an unknown windows zone",
			body:    `{"start":{"dateTime":"2026-07-01T10:00:00.0000000","timeZone":"Mars Standard Time"},"end":{"dateTime":"2026-07-01T11:00:00.0000000","timeZone":"Mars Standard Time"}}`,
			wantErr: microsoft.ErrUnknownZone,
		},
		{
			name:    "all-day event of an unknown zone at no utc midnight",
			body:    `{"isAllDay":true,"start":{"dateTime":"2026-07-01T10:00:00.0000000","timeZone":"UTC"},"end":{"dateTime":"2026-07-02T10:00:00.0000000","timeZone":"UTC"},"originalStartTimeZone":"tzone://Microsoft/Custom","originalEndTimeZone":"tzone://Microsoft/Custom"}`,
			wantErr: microsoft.ErrUnknownZone,
		},
		{
			name:    "missing start",
			body:    `{"end":{"dateTime":"2026-07-01T11:00:00.0000000","timeZone":"UTC"}}`,
			wantErr: provider.ErrInvalidEvent,
		},
		{
			name:    "malformed time",
			body:    `{"start":{"dateTime":"yesterday","timeZone":"UTC"},"end":{"dateTime":"2026-07-01T11:00:00.0000000","timeZone":"UTC"}}`,
			wantErr: provider.ErrInvalidEvent,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			got, err := microsoft.ReadEvent([]byte(tt.body))
			if !errors.Is(err, tt.wantErr) {
				t.Fatalf("error = %v, want %v", err, tt.wantErr)
			}
			if tt.wantErr == nil && !got.Start.Equal(tt.want) {
				t.Fatalf("start = %s, want %s", got.Start, tt.want)
			}
		})
	}
}

func TestEventBody(t *testing.T) {
	t.Parallel()

	timed := provider.Event{
		Summary:      "Standup",
		Description:  "Daily",
		Location:     "Room 1",
		Start:        provider.Zoned(wall(time.December, 9, 30), "Europe/Berlin"),
		End:          provider.Zoned(wall(time.December, 10, 0), "Europe/Berlin"),
		Transparency: provider.TransparencyTransparent,
		Visibility:   provider.VisibilityConfidential,
		Marker:       provider.Marker{Edge: "edge-1", Source: "source-1"},
	}

	t.Run("timed event", func(t *testing.T) {
		t.Parallel()

		body := decodeBody(t, timed)
		if got := body["subject"]; got != "Standup" {
			t.Errorf("subject = %v", got)
		}
		if got := body["showAs"]; got != "free" {
			t.Errorf("showAs = %v, want free", got)
		}
		if got := body["sensitivity"]; got != "confidential" {
			t.Errorf("sensitivity = %v, want confidential", got)
		}
		if got := body["isAllDay"]; got != false {
			t.Errorf("isAllDay = %v, want false", got)
		}
		start, _ := body["start"].(map[string]any)
		if start["dateTime"] != "2026-12-01T09:30:00" || start["timeZone"] != "W. Europe Standard Time" {
			t.Errorf("start = %v", start)
		}
		props, _ := body["singleValueExtendedProperties"].([]any)
		if len(props) != 2 {
			t.Errorf("extended properties = %v, want the two marker properties", props)
		}
		if _, ok := body["attendees"]; ok {
			t.Error("a write names attendees, which would mail an invitation")
		}
	})

	t.Run("all-day event", func(t *testing.T) {
		t.Parallel()

		event := provider.Event{
			Summary: "Holiday",
			Start:   provider.Date(2026, time.December, 24),
			End:     provider.Date(2026, time.December, 25),
		}
		body := decodeBody(t, event)
		if body["isAllDay"] != true {
			t.Errorf("isAllDay = %v, want true", body["isAllDay"])
		}
		end, _ := body["end"].(map[string]any)
		if end["dateTime"] != "2026-12-25T00:00:00" || end["timeZone"] != "UTC" {
			t.Errorf("end = %v", end)
		}
		if _, ok := body["singleValueExtendedProperties"]; ok {
			t.Error("an event with no marker writes marker properties")
		}
	})

	t.Run("zone without a windows name is written as utc", func(t *testing.T) {
		t.Parallel()

		event := provider.Event{
			Start: provider.Zoned(wall(time.December, 9, 0), "Europe/Tiraspol"),
			End:   provider.Zoned(wall(time.December, 10, 0), "Europe/Tiraspol"),
		}
		body := decodeBody(t, event)
		start, _ := body["start"].(map[string]any)
		if start["timeZone"] != "UTC" || start["dateTime"] != "2026-12-01T07:00:00" {
			t.Errorf("start = %v, want 07:00 in UTC", start)
		}
	})

	refused := []struct {
		name    string
		mutate  func(e *provider.Event)
		wantErr error
	}{
		{"floating time", func(e *provider.Event) {
			e.Start = provider.Floating(wall(time.December, 9, 0))
			e.End = provider.Floating(wall(time.December, 10, 0))
		}, provider.ErrUnsupported},
		{"repeating master", func(e *provider.Event) { e.Recurrence.Rule = []string{"RRULE:FREQ=DAILY"} }, provider.ErrUnsupported},
		{"cancelled status", func(e *provider.Event) { e.Status = provider.StatusCancelled }, provider.ErrUnsupported},
		{"end before start", func(e *provider.Event) { e.End = provider.Zoned(wall(time.December, 8, 0), "Europe/Berlin") }, provider.ErrInvalidEvent},
		{"unknown zone name", func(e *provider.Event) {
			e.Start = provider.Zoned(wall(time.December, 9, 0), "Nowhere/Atlantis")
			e.End = provider.Zoned(wall(time.December, 10, 0), "Nowhere/Atlantis")
		}, provider.ErrInvalidEvent},
	}
	for _, tt := range refused {
		t.Run("refuses "+tt.name, func(t *testing.T) {
			t.Parallel()

			event := timed
			tt.mutate(&event)
			if _, err := microsoft.EventBody(event); !errors.Is(err, tt.wantErr) {
				t.Fatalf("error = %v, want %v", err, tt.wantErr)
			}
		})
	}
}

func decodeBody(t *testing.T, event provider.Event) map[string]any {
	t.Helper()

	raw, err := microsoft.EventBody(event)
	if err != nil {
		t.Fatalf("event body: %v", err)
	}
	var body map[string]any
	if err := json.Unmarshal(raw, &body); err != nil {
		t.Fatalf("decode body: %v", err)
	}

	return body
}

func mustJSON(t *testing.T, v any) string {
	t.Helper()

	raw, err := json.MarshalIndent(v, "", " ")
	if err != nil {
		t.Fatalf("marshal: %v", err)
	}

	return string(raw)
}

func TestHTMLToText(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name  string
		input string
		want  string
	}{
		{name: "plain text", input: "just text", want: "just text"},
		{name: "paragraphs", input: "<p>one</p><p>two</p>", want: "one\ntwo"},
		{name: "line break", input: "one<br/>two<BR>three", want: "one\ntwo\nthree"},
		{name: "drops style and head", input: "<head><title>t</title></head><style>a{}</style><div>kept</div>", want: "kept"},
		{name: "entities", input: "a &lt; b &amp;&amp; c", want: "a < b && c"},
		{name: "source line ends are white space", input: "one\r\ntwo\tthree", want: "one two three"},
		{name: "unclosed tag", input: "text <b", want: "text <b"},
		{name: "empty", input: "", want: ""},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			if got := microsoft.HTMLToText(tt.input); got != tt.want {
				t.Fatalf("text = %q, want %q", got, tt.want)
			}
		})
	}
}

func TestNormaliseEvent(t *testing.T) {
	t.Parallel()

	c := microsoft.New()
	event := provider.Event{
		Description:  "line\r\nline\r\n\r\n",
		Start:        provider.Zoned(wall(time.December, 9, 0), "Europe/Vienna"),
		End:          provider.Zoned(wall(time.December, 10, 0), "Europe/Vienna"),
		Status:       provider.StatusTentative,
		Transparency: provider.TransparencyTransparent,
		Visibility:   provider.VisibilityPublic,
		Attendees:    []provider.Attendee{{Email: "a@contoso.example"}},
	}

	got, err := c.NormaliseEvent(event)
	if err != nil {
		t.Fatalf("normalise: %v", err)
	}

	if got.Description != "line\nline" {
		t.Errorf("description = %q", got.Description)
	}
	if got.Start.Zone != "Europe/Berlin" || got.End.Zone != "Europe/Berlin" {
		t.Errorf("zones = %q and %q, want Europe/Berlin", got.Start.Zone, got.End.Zone)
	}
	if got.Status != provider.StatusConfirmed {
		t.Errorf("status = %s, want confirmed", got.Status)
	}
	if got.Visibility != provider.VisibilityDefault {
		t.Errorf("visibility = %s, want default", got.Visibility)
	}
	if len(got.Attendees) != 0 {
		t.Errorf("attendees = %v, want none", got.Attendees)
	}

	again, err := c.NormaliseEvent(got)
	if err != nil {
		t.Fatalf("normalise again: %v", err)
	}
	if mustJSON(t, again) != mustJSON(t, got) {
		t.Errorf("normalising twice changed the event:\n%s\n%s", mustJSON(t, again), mustJSON(t, got))
	}

	bad := event
	bad.Start = provider.Zoned(wall(time.December, 9, 0), "Nowhere/Atlantis")
	if _, err := c.NormaliseEvent(bad); !errors.Is(err, provider.ErrInvalidEvent) {
		t.Errorf("unknown zone error = %v, want ErrInvalidEvent", err)
	}
}
