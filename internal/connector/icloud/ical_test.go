// SPDX-License-Identifier: Elastic-2.0

package icloud

import (
	"strings"
	"testing"
	"time"

	"github.com/ostendorf-cloud/calbridge/internal/connector"
)

var (
	now = time.Date(2026, 12, 21, 12, 0, 0, 0, time.UTC)
	win = connector.WindowAt(now) // 2026-11-21 to 2027-12-21
)

func object(lines ...string) string {
	return "BEGIN:VCALENDAR\r\nVERSION:2.0\r\nPRODID:-//test//EN\r\n" + strings.Join(lines, "\r\n") + "\r\nEND:VCALENDAR\r\n"
}

func at(s string) time.Time {
	t, err := time.Parse(time.RFC3339, s)
	if err != nil {
		panic(err)
	}
	return t
}

func TestParseCalendar(t *testing.T) {
	const href = "/1/calendars/home/e.ics"
	berlin := []string{
		"BEGIN:VTIMEZONE", "TZID:Europe/Berlin",
		"BEGIN:STANDARD", "DTSTART:19701025T030000", "TZOFFSETFROM:+0200", "TZOFFSETTO:+0100", "END:STANDARD",
		"BEGIN:DAYLIGHT", "DTSTART:19700329T020000", "TZOFFSETFROM:+0100", "TZOFFSETTO:+0200", "END:DAYLIGHT",
		"END:VTIMEZONE",
	}
	tests := []struct {
		name      string
		data      string
		want      []connector.Event // ID, Start, End, AllDay, Title, Marker, Canceled, TimeZone are compared
		recurring bool
	}{
		{
			name: "single event",
			data: object("BEGIN:VEVENT", "UID:1", "DTSTART:20261222T100000Z", "DTEND:20261222T113000Z", "SUMMARY:Plan\\, review", "LOCATION:Room 1", "DESCRIPTION:Line one\\nLine two", "END:VEVENT"),
			want: []connector.Event{{ID: href, Start: at("2026-12-22T10:00:00Z"), End: at("2026-12-22T11:30:00Z"), Title: "Plan, review"}},
		},
		{
			name: "all-day event",
			data: object("BEGIN:VEVENT", "UID:1", "DTSTART;VALUE=DATE:20261224", "DTEND;VALUE=DATE:20261226", "SUMMARY:Holiday", "END:VEVENT"),
			want: []connector.Event{{ID: href, Start: at("2026-12-24T00:00:00Z"), End: at("2026-12-26T00:00:00Z"), AllDay: true, Title: "Holiday"}},
		},
		{
			name: "all-day event without an end lasts a day",
			data: object("BEGIN:VEVENT", "UID:1", "DTSTART;VALUE=DATE:20261224", "SUMMARY:Day", "END:VEVENT"),
			want: []connector.Event{{ID: href, Start: at("2026-12-24T00:00:00Z"), End: at("2026-12-25T00:00:00Z"), AllDay: true, Title: "Day"}},
		},
		{
			name: "IANA TZID with a VTIMEZONE in winter and in summer",
			data: object(append(append([]string{}, berlin...),
				"BEGIN:VEVENT", "UID:1", "DTSTART;TZID=Europe/Berlin:20261222T100000", "DTEND;TZID=Europe/Berlin:20261222T110000", "SUMMARY:W", "END:VEVENT",
				"BEGIN:VEVENT", "UID:2", "DTSTART;TZID=Europe/Berlin:20270622T100000", "DTEND;TZID=Europe/Berlin:20270622T110000", "SUMMARY:S", "END:VEVENT")...),
			want: []connector.Event{
				{ID: href, Start: at("2026-12-22T09:00:00Z"), End: at("2026-12-22T10:00:00Z"), Title: "W", TimeZone: "Europe/Berlin"},
				{ID: href, Start: at("2027-06-22T08:00:00Z"), End: at("2027-06-22T09:00:00Z"), Title: "S", TimeZone: "Europe/Berlin"},
			},
		},
		{
			name: "TZID that is no IANA name uses X-LIC-LOCATION",
			data: object("BEGIN:VTIMEZONE", "TZID:Custom Zone", "X-LIC-LOCATION:America/New_York",
				"BEGIN:STANDARD", "DTSTART:19701101T020000", "TZOFFSETFROM:-0400", "TZOFFSETTO:-0500", "END:STANDARD", "END:VTIMEZONE",
				"BEGIN:VEVENT", "UID:1", "DTSTART;TZID=Custom Zone:20261222T100000", "DTEND;TZID=Custom Zone:20261222T110000", "SUMMARY:NY", "END:VEVENT"),
			want: []connector.Event{{ID: href, Start: at("2026-12-22T15:00:00Z"), End: at("2026-12-22T16:00:00Z"), Title: "NY", TimeZone: "America/New_York"}},
		},
		{
			name: "TZID that is no IANA name falls back to the offset",
			data: object("BEGIN:VTIMEZONE", "TZID:Offset Zone",
				"BEGIN:STANDARD", "DTSTART:19700101T000000", "TZOFFSETFROM:+0530", "TZOFFSETTO:+0530", "END:STANDARD", "END:VTIMEZONE",
				"BEGIN:VEVENT", "UID:1", "DTSTART;TZID=Offset Zone:20261222T100000", "DTEND;TZID=Offset Zone:20261222T110000", "SUMMARY:Z", "END:VEVENT"),
			want: []connector.Event{{ID: href, Start: at("2026-12-22T04:30:00Z"), End: at("2026-12-22T05:30:00Z"), Title: "Z"}},
		},
		{
			name: "event before the window",
			data: object("BEGIN:VEVENT", "UID:1", "DTSTART:20260101T100000Z", "DTEND:20260101T110000Z", "SUMMARY:Old", "END:VEVENT"),
		},
		{
			name: "event after the window",
			data: object("BEGIN:VEVENT", "UID:1", "DTSTART:20280101T100000Z", "DTEND:20280101T110000Z", "SUMMARY:Far", "END:VEVENT"),
		},
		{
			name: "event that began before the window and runs into it",
			data: object("BEGIN:VEVENT", "UID:1", "DTSTART:20261120T100000Z", "DTEND:20261122T100000Z", "SUMMARY:Long", "END:VEVENT"),
			want: []connector.Event{{ID: href, Start: at("2026-11-20T10:00:00Z"), End: at("2026-11-22T10:00:00Z"), Title: "Long"}},
		},
		{
			name: "copy carries the marker",
			data: object("BEGIN:VEVENT", "UID:copy-1", "DTSTART:20261222T100000Z", "DTEND:20261222T110000Z", "SUMMARY:Busy", "X-CALBRIDGE-COPY-ID:copy-1", "END:VEVENT"),
			want: []connector.Event{{ID: href, Start: at("2026-12-22T10:00:00Z"), End: at("2026-12-22T11:00:00Z"), Title: "Busy", Marker: "copy-1"}},
		},
		{
			name: "canceled, free and private",
			data: object("BEGIN:VEVENT", "UID:1", "DTSTART:20261222T100000Z", "DTEND:20261222T110000Z", "STATUS:CANCELLED", "TRANSP:TRANSPARENT", "CLASS:PRIVATE", "END:VEVENT"), // spelling-ok: the value of the STATUS property
			want: []connector.Event{{ID: href, Start: at("2026-12-22T10:00:00Z"), End: at("2026-12-22T11:00:00Z"), Canceled: true, Busy: connector.BusyFree, Private: true}},
		},
		{
			name: "weekly series with an exception date and an override",
			data: object("BEGIN:VEVENT", "UID:s", "DTSTART:20261222T100000Z", "DTEND:20261222T110000Z", "RRULE:FREQ=WEEKLY;COUNT=5",
				"EXDATE:20261229T100000Z", "SUMMARY:Weekly", "END:VEVENT",
				"BEGIN:VEVENT", "UID:s", "RECURRENCE-ID:20270105T100000Z", "DTSTART:20270105T140000Z", "DTEND:20270105T150000Z", "SUMMARY:Moved", "END:VEVENT"),
			recurring: true,
			want: []connector.Event{
				{ID: href + "#2026-12-22T10:00:00Z", Start: at("2026-12-22T10:00:00Z"), End: at("2026-12-22T11:00:00Z"), Title: "Weekly"},
				{ID: href + "#2027-01-05T10:00:00Z", Start: at("2027-01-05T14:00:00Z"), End: at("2027-01-05T15:00:00Z"), Title: "Moved"},
				{ID: href + "#2027-01-12T10:00:00Z", Start: at("2027-01-12T10:00:00Z"), End: at("2027-01-12T11:00:00Z"), Title: "Weekly"},
				{ID: href + "#2027-01-19T10:00:00Z", Start: at("2027-01-19T10:00:00Z"), End: at("2027-01-19T11:00:00Z"), Title: "Weekly"},
			},
		},
		{
			name: "series in a zone keeps the wall clock over the change of the clocks",
			data: object(append(append([]string{}, berlin...),
				"BEGIN:VEVENT", "UID:s", "DTSTART;TZID=Europe/Berlin:20270320T100000", "DTEND;TZID=Europe/Berlin:20270320T110000", "RRULE:FREQ=WEEKLY;COUNT=2;INTERVAL=2", "SUMMARY:Z", "END:VEVENT")...),
			recurring: true,
			want: []connector.Event{
				{ID: href + "#2027-03-20T09:00:00Z", Start: at("2027-03-20T09:00:00Z"), End: at("2027-03-20T10:00:00Z"), Title: "Z", TimeZone: "Europe/Berlin"},
				{ID: href + "#2027-04-03T08:00:00Z", Start: at("2027-04-03T08:00:00Z"), End: at("2027-04-03T09:00:00Z"), Title: "Z", TimeZone: "Europe/Berlin"},
			},
		},
		{
			name:      "daily all-day series with a count",
			data:      object("BEGIN:VEVENT", "UID:s", "DTSTART;VALUE=DATE:20261224", "RRULE:FREQ=DAILY;COUNT=3", "SUMMARY:D", "END:VEVENT"),
			recurring: true,
			want: []connector.Event{
				{ID: href + "#2026-12-24T00:00:00Z", Start: at("2026-12-24T00:00:00Z"), End: at("2026-12-25T00:00:00Z"), AllDay: true, Title: "D"},
				{ID: href + "#2026-12-25T00:00:00Z", Start: at("2026-12-25T00:00:00Z"), End: at("2026-12-26T00:00:00Z"), AllDay: true, Title: "D"},
				{ID: href + "#2026-12-26T00:00:00Z", Start: at("2026-12-26T00:00:00Z"), End: at("2026-12-27T00:00:00Z"), AllDay: true, Title: "D"},
			},
		},
		{
			name:      "endless series is cut at the window",
			data:      object("BEGIN:VEVENT", "UID:s", "DTSTART:20200101T100000Z", "DTEND:20200101T110000Z", "RRULE:FREQ=MONTHLY", "SUMMARY:M", "END:VEVENT"),
			recurring: true,
			want: func() []connector.Event {
				var out []connector.Event
				for y, mo := 2026, 12; ; {
					s := time.Date(y, time.Month(mo), 1, 10, 0, 0, 0, time.UTC)
					if !s.Before(win.End) {
						break
					}
					if s.Add(time.Hour).After(win.Start) {
						out = append(out, connector.Event{ID: href + "#" + s.Format(time.RFC3339), Start: s, End: s.Add(time.Hour), Title: "M"})
					}
					if mo++; mo > 12 {
						mo, y = 1, y+1
					}
				}
				return out
			}(),
		},
		{
			name:      "RDATE adds an occurrence",
			data:      object("BEGIN:VEVENT", "UID:s", "DTSTART:20261222T100000Z", "DTEND:20261222T110000Z", "RDATE:20261230T100000Z", "SUMMARY:R", "END:VEVENT"),
			recurring: true,
			want: []connector.Event{
				{ID: href + "#2026-12-22T10:00:00Z", Start: at("2026-12-22T10:00:00Z"), End: at("2026-12-22T11:00:00Z"), Title: "R"},
				{ID: href + "#2026-12-30T10:00:00Z", Start: at("2026-12-30T10:00:00Z"), End: at("2026-12-30T11:00:00Z"), Title: "R"},
			},
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			got, recurring, err := parseCalendar(href, tc.data, win)
			if err != nil {
				t.Fatal(err)
			}
			if recurring != tc.recurring {
				t.Errorf("recurring = %v, want %v", recurring, tc.recurring)
			}
			if len(got) != len(tc.want) {
				t.Fatalf("got %d events, want %d: %+v", len(got), len(tc.want), got)
			}
			byID := map[string][]connector.Event{}
			for _, g := range got {
				byID[g.ID] = append(byID[g.ID], g)
			}
			for i, w := range tc.want {
				var g connector.Event
				found := false
				for _, c := range byID[w.ID] {
					if c.Start.Equal(w.Start) {
						g, found = c, true
					}
				}
				if !found {
					t.Errorf("event %d (%s at %s) is missing: %+v", i, w.ID, w.Start, got)
					continue
				}
				if !g.End.Equal(w.End) || g.AllDay != w.AllDay || g.Title != w.Title || g.Marker != w.Marker ||
					g.Canceled != w.Canceled || g.TimeZone != w.TimeZone || g.Private != w.Private || g.SeriesID != href {
					t.Errorf("event %d = %+v, want %+v", i, g, w)
				}
				wantBusy := w.Busy
				if wantBusy == "" {
					wantBusy = connector.BusyBusy
				}
				if g.Busy != wantBusy {
					t.Errorf("event %d busy = %q, want %q", i, g.Busy, wantBusy)
				}
			}
		})
	}
}

func TestParseCalendarDetails(t *testing.T) {
	got, _, err := parseCalendar("/h/e.ics", object("BEGIN:VEVENT", "UID:1", "DTSTART:20261222T100000Z", "DTEND:20261222T113000Z",
		"SUMMARY:Plan", "LOCATION:Room 1", "DESCRIPTION:Line one\\nLine two", "END:VEVENT"), win)
	if err != nil || len(got) != 1 {
		t.Fatalf("%v, %d", err, len(got))
	}
	if got[0].Location != "Room 1" || got[0].Description != "Line one\nLine two" {
		t.Errorf("event = %+v", got[0])
	}
}

func TestParseCalendarBadInput(t *testing.T) {
	if _, _, err := parseCalendar("/h/e.ics", "not an object", win); err == nil {
		t.Error("garbage was accepted")
	}
	// An event with a date that cannot be read is left out, the next one stays.
	got, _, err := parseCalendar("/h/e.ics", object(
		"BEGIN:VEVENT", "UID:1", "DTSTART:garbage", "SUMMARY:Bad", "END:VEVENT",
		"BEGIN:VEVENT", "UID:2", "DTSTART:20261222T100000Z", "DTEND:20261222T110000Z", "SUMMARY:Good", "END:VEVENT"), win)
	if err != nil || len(got) != 1 || got[0].Title != "Good" {
		t.Errorf("got %+v, %v", got, err)
	}
}

func TestBuildCopy(t *testing.T) {
	src := connector.Event{
		ID: "/h/secret.ics", SeriesID: "/h/secret.ics", Start: at("2026-12-22T10:00:00Z"), End: at("2026-12-22T11:00:00Z"),
		Busy: connector.BusyBusy, Title: "Salary review", Location: "Room 7", Description: "Bring the numbers", Private: true,
	}
	secrets := map[string]string{"title": "Salary review", "location": "Room 7", "description": "Bring the numbers", "series": "secret.ics"}
	tests := []struct {
		level   Level
		holds   []string
		without []string
	}{
		{LevelBusy, []string{"SUMMARY:Busy"}, []string{"title", "location", "description", "series", "CLASS"}},
		{LevelTitle, []string{"SUMMARY:Salary review"}, []string{"location", "description", "series", "CLASS"}},
		{LevelDetails, []string{"SUMMARY:Salary review", "LOCATION:Room 7", "DESCRIPTION:Bring the numbers", "CLASS:PRIVATE"}, []string{"series"}},
	}
	for _, tc := range tests {
		t.Run(string(tc.level), func(t *testing.T) {
			out, err := BuildCopy("copy-9", src, tc.level, now)
			if err != nil {
				t.Fatal(err)
			}
			s := string(out)
			for _, h := range append(tc.holds, "UID:copy-9", "X-CALBRIDGE-COPY-ID:copy-9", "DTSTART:20261222T100000Z", "DTEND:20261222T110000Z", "TRANSP:OPAQUE", "BEGIN:VEVENT") {
				if !strings.Contains(s, h) {
					t.Errorf("the copy lacks %q:\n%s", h, s)
				}
			}
			for _, w := range tc.without {
				needle := secrets[w]
				if needle == "" {
					needle = w
				}
				if strings.Contains(s, needle) {
					t.Errorf("the copy at the level %s holds %q:\n%s", tc.level, needle, s)
				}
			}
			for _, forbidden := range []string{"ATTENDEE", "ORGANIZER", "VALARM", "URL", "RRULE"} {
				if strings.Contains(s, forbidden) {
					t.Errorf("the copy holds %s", forbidden)
				}
			}
			// What the connector writes, it reads back as a copy.
			evs, _, err := parseCalendar("/h/copy-9.ics", s, win)
			if err != nil || len(evs) != 1 || evs[0].Marker != "copy-9" {
				t.Errorf("read back: %+v, %v", evs, err)
			}
		})
	}
}

func TestBuildCopyShapes(t *testing.T) {
	out, err := BuildCopy("c1", connector.Event{AllDay: true, Start: at("2026-12-24T00:00:00Z"), End: at("2026-12-25T00:00:00Z"), Busy: connector.BusyFree}, LevelTitle, now)
	if err != nil {
		t.Fatal(err)
	}
	s := string(out)
	for _, h := range []string{"DTSTART;VALUE=DATE:20261224", "DTEND;VALUE=DATE:20261225", "TRANSP:TRANSPARENT", "SUMMARY:Busy"} {
		if !strings.Contains(s, h) {
			t.Errorf("the copy lacks %q:\n%s", h, s)
		}
	}
	if _, err := BuildCopy("bad id", connector.Event{}, LevelBusy, now); err == nil {
		t.Error("a bad copy ID was accepted")
	}
	if _, err := BuildCopy("c1", connector.Event{}, Level("all"), now); err == nil {
		t.Error("a bad level was accepted")
	}
}

func TestParseCalendarBoundsTheExpansion(t *testing.T) {
	// A rule that would produce an occurrence every second since 2010 is left out, and so fast.
	start := time.Now()
	got, _, err := parseCalendar("/h/e.ics", object(
		"BEGIN:VEVENT", "UID:1", "DTSTART:20100101T100000Z", "DTEND:20100101T100001Z", "RRULE:FREQ=SECONDLY", "SUMMARY:Flood", "END:VEVENT",
		"BEGIN:VEVENT", "UID:2", "DTSTART:20261222T100000Z", "DTEND:20261222T110000Z", "SUMMARY:Normal", "END:VEVENT"), win)
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 1 || got[0].Title != "Normal" {
		t.Errorf("got %d events: %+v", len(got), got)
	}
	if d := time.Since(start); d > 5*time.Second {
		t.Errorf("took %v", d)
	}

	// An endless daily series is cut at maxOccurrences.
	got, _, err = parseCalendar("/h/e.ics", object("BEGIN:VEVENT", "UID:1", "DTSTART:20261222T100000Z", "DTEND:20261222T100500Z", "RRULE:FREQ=HOURLY", "SUMMARY:H", "END:VEVENT"), win)
	if err != nil || len(got) != maxOccurrences {
		t.Errorf("got %d events, %v, want %d", len(got), err, maxOccurrences)
	}
}

func FuzzParseCalendar(f *testing.F) {
	f.Add(object("BEGIN:VEVENT", "UID:1", "DTSTART:20261222T100000Z", "DTEND:20261222T110000Z", "SUMMARY:A", "END:VEVENT"))
	f.Add(object("BEGIN:VEVENT", "UID:s", "DTSTART;VALUE=DATE:20261224", "RRULE:FREQ=DAILY;COUNT=3", "EXDATE;VALUE=DATE:20261225", "END:VEVENT"))
	f.Add(object("BEGIN:VEVENT", "UID:s", "DTSTART;TZID=Europe/Berlin:20261222T100000", "RRULE:FREQ=WEEKLY;UNTIL=20270101T000000Z", "END:VEVENT",
		"BEGIN:VEVENT", "UID:s", "RECURRENCE-ID;TZID=Europe/Berlin:20261229T100000", "DTSTART:20261229T120000Z", "END:VEVENT"))
	f.Fuzz(func(t *testing.T, data string) {
		// Any input is an error or a list of events. It never panics and never takes long.
		events, _, err := parseCalendar("/h/e.ics", data, win)
		if err != nil && len(events) != 0 {
			t.Errorf("an error with %d events", len(events))
		}
	})
}
