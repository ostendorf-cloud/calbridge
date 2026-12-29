// SPDX-License-Identifier: Elastic-2.0

package icloud

import (
	"errors"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/emersion/go-ical"
	"github.com/google/go-cmp/cmp"
	"github.com/teambition/rrule-go"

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
		name string
		data string
		want []connector.Event // ID, Start, End, AllDay, Title, Marker, Canceled, TimeZone are compared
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
			want: []connector.Event{
				{ID: href + "#2027-03-20T09:00:00Z", Start: at("2027-03-20T09:00:00Z"), End: at("2027-03-20T10:00:00Z"), Title: "Z", TimeZone: "Europe/Berlin"},
				{ID: href + "#2027-04-03T08:00:00Z", Start: at("2027-04-03T08:00:00Z"), End: at("2027-04-03T09:00:00Z"), Title: "Z", TimeZone: "Europe/Berlin"},
			},
		},
		{
			name: "daily all-day series with a count",
			data: object("BEGIN:VEVENT", "UID:s", "DTSTART;VALUE=DATE:20261224", "RRULE:FREQ=DAILY;COUNT=3", "SUMMARY:D", "END:VEVENT"),
			want: []connector.Event{
				{ID: href + "#2026-12-24T00:00:00Z", Start: at("2026-12-24T00:00:00Z"), End: at("2026-12-25T00:00:00Z"), AllDay: true, Title: "D"},
				{ID: href + "#2026-12-25T00:00:00Z", Start: at("2026-12-25T00:00:00Z"), End: at("2026-12-26T00:00:00Z"), AllDay: true, Title: "D"},
				{ID: href + "#2026-12-26T00:00:00Z", Start: at("2026-12-26T00:00:00Z"), End: at("2026-12-27T00:00:00Z"), AllDay: true, Title: "D"},
			},
		},
		{
			name: "endless series is cut at the window",
			data: object("BEGIN:VEVENT", "UID:s", "DTSTART:20200101T100000Z", "DTEND:20200101T110000Z", "RRULE:FREQ=MONTHLY", "SUMMARY:M", "END:VEVENT"),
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
			name: "RDATE adds an occurrence",
			data: object("BEGIN:VEVENT", "UID:s", "DTSTART:20261222T100000Z", "DTEND:20261222T110000Z", "RDATE:20261230T100000Z", "SUMMARY:R", "END:VEVENT"),
			want: []connector.Event{
				{ID: href + "#2026-12-22T10:00:00Z", Start: at("2026-12-22T10:00:00Z"), End: at("2026-12-22T11:00:00Z"), Title: "R"},
				{ID: href + "#2026-12-30T10:00:00Z", Start: at("2026-12-30T10:00:00Z"), End: at("2026-12-30T11:00:00Z"), Title: "R"},
			},
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			got, err := parseCalendar(href, tc.data, win)
			if err != nil {
				t.Fatal(err)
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
	got, err := parseCalendar("/h/e.ics", object("BEGIN:VEVENT", "UID:1", "DTSTART:20261222T100000Z", "DTEND:20261222T113000Z",
		"SUMMARY:Plan", "LOCATION:Room 1", "DESCRIPTION:Line one\\nLine two", "END:VEVENT"), win)
	if err != nil || len(got) != 1 {
		t.Fatalf("%v, %d", err, len(got))
	}
	if got[0].Location != "Room 1" || got[0].Description != "Line one\nLine two" {
		t.Errorf("event = %+v", got[0])
	}
}

func TestParseCalendarBadInput(t *testing.T) {
	if _, err := parseCalendar("/h/e.ics", "not an object", win); err == nil {
		t.Error("garbage was accepted")
	}
	// An event with a date that cannot be read is left out, the next one stays.
	got, err := parseCalendar("/h/e.ics", object(
		"BEGIN:VEVENT", "UID:1", "DTSTART:garbage", "SUMMARY:Bad", "END:VEVENT",
		"BEGIN:VEVENT", "UID:2", "DTSTART:20261222T100000Z", "DTEND:20261222T110000Z", "SUMMARY:Good", "END:VEVENT"), win)
	if err != nil || len(got) != 1 || got[0].Title != "Good" {
		t.Errorf("got %+v, %v", got, err)
	}
}

func TestBuildCopy(t *testing.T) {
	c := connector.Copy{
		Start: at("2026-12-22T10:00:00Z"), End: at("2026-12-22T11:00:00Z"), TimeZone: "Europe/Berlin", Busy: connector.BusyBusy,
		Title: "Planning", Location: "Room 7", Description: "Bring the numbers",
	}
	out, err := buildCopy("copy-9", c, now)
	if err != nil {
		t.Fatal(err)
	}
	s := string(out)
	for _, h := range []string{
		"BEGIN:VEVENT", "UID:copy-9", "X-CALBRIDGE-COPY-ID:copy-9", "DTSTART:20261222T100000Z", "DTEND:20261222T110000Z",
		"TRANSP:OPAQUE", "SUMMARY:Planning", "LOCATION:Room 7", "DESCRIPTION:Bring the numbers",
	} {
		if !strings.Contains(s, h) {
			t.Errorf("the copy lacks %q:\n%s", h, s)
		}
	}
	for _, forbidden := range []string{"ATTENDEE", "ORGANIZER", "VALARM", "URL", "RRULE", "CLASS", "TZID"} {
		if strings.Contains(s, forbidden) {
			t.Errorf("the copy holds %s", forbidden)
		}
	}
	// What the connector writes, it reads back as a copy.
	evs, err := parseCalendar("/h/copy-9.ics", s, win)
	if err != nil || len(evs) != 1 || evs[0].Marker != "copy-9" || evs[0].Title != "Planning" {
		t.Errorf("read back: %+v, %v", evs, err)
	}

	// A Copy with no title, location or description writes none of them.
	out, err = buildCopy("c2", connector.Copy{Start: c.Start, End: c.End, Busy: connector.BusyFree}, now)
	if err != nil {
		t.Fatal(err)
	}
	for _, none := range []string{"SUMMARY", "LOCATION", "DESCRIPTION"} {
		if strings.Contains(string(out), none) {
			t.Errorf("the copy holds %s:\n%s", none, out)
		}
	}
	if !strings.Contains(string(out), "TRANSP:TRANSPARENT") {
		t.Errorf("a free copy is transparent:\n%s", out)
	}
}

func TestBuildCopyShapes(t *testing.T) {
	out, err := buildCopy("c1", connector.Copy{AllDay: true, Start: at("2026-12-24T00:00:00Z"), End: at("2026-12-25T00:00:00Z"), Busy: connector.BusyFree, Title: "Busy"}, now)
	if err != nil {
		t.Fatal(err)
	}
	s := string(out)
	for _, h := range []string{"DTSTART;VALUE=DATE:20261224", "DTEND;VALUE=DATE:20261225", "TRANSP:TRANSPARENT", "SUMMARY:Busy"} {
		if !strings.Contains(s, h) {
			t.Errorf("the copy lacks %q:\n%s", h, s)
		}
	}
	if _, err := buildCopy("bad id", connector.Copy{}, now); err == nil {
		t.Error("a bad copy ID was accepted")
	}
}

func TestParseCalendarSubdailyUnreachable(t *testing.T) {
	w := connector.Window{Start: at("2026-01-01T00:00:00Z"), End: at("2026-01-03T00:00:00Z")}
	for _, rule := range []string{
		"FREQ=HOURLY;INTERVAL=24;BYHOUR=5",
		"FREQ=MINUTELY;INTERVAL=1440;BYHOUR=5",
		"FREQ=SECONDLY;INTERVAL=60;BYSECOND=5",
		"FREQ=HOURLY;INTERVAL=9223372036854775807;BYHOUR=5",
		"FREQ=MINUTELY;INTERVAL=9223372036854775807;BYHOUR=5",
		"FREQ=MINUTELY;INTERVAL=576460752303423487;BYHOUR=1",
		"FREQ=MINUTELY;INTERVAL=9223372036854689407;BYHOUR=5",
		"FREQ=SECONDLY;INTERVAL=4503599627370497;COUNT=1",
		"FREQ=HOURLY;BYMINUTE=0,0;BYSETPOS=2;COUNT=1",
		"FREQ=MINUTELY;BYSECOND=0,0;BYSETPOS=-2;COUNT=1",
		"FREQ=HOURLY;BYSECOND=0,0,60;COUNT=1",
		"FREQ=HOURLY;BYSETPOS=2",
		"FREQ=MINUTELY;BYSETPOS=2",
		"FREQ=SECONDLY;BYSETPOS=2",
	} {
		t.Run(rule, func(t *testing.T) {
			data := object(
				"BEGIN:VEVENT", "UID:bad", "DTSTART:20260101T040000Z", "DTEND:20260101T040001Z", "RRULE:"+rule, "END:VEVENT",
				"BEGIN:VEVENT", "UID:normal", "DTSTART:20260102T100000Z", "DTEND:20260102T110000Z", "SUMMARY:Normal", "END:VEVENT",
			)
			got, err := parseCalendar("/h/e.ics", data, w)
			if err != nil {
				t.Fatal(err)
			}
			if len(got) != 1 || got[0].Title != "Normal" {
				t.Errorf("want only Normal, got %+v", got)
			}
		})
	}
}

func TestNormalizeDates(t *testing.T) {
	t.Parallel()
	positions := []int{-1, 1, -366, 366}
	days := []rrule.Weekday{rrule.MO, rrule.MO.Nth(1), rrule.MO.Nth(-1), rrule.TU}
	o := rrule.ROption{
		Bymonth: []int{2, 1, 2}, Bymonthday: []int{-1, 1, -1},
		Byyearday: []int{1, -1, 1}, Byweekno: []int{-2, 2, -2},
		Byweekday: slices.Repeat(days, 2), Byeaster: []int{0, -1, 0},
		Bysetpos: slices.Repeat(positions, 2500),
	}
	normalizeDates(&o)
	if !slices.Equal(o.Bysetpos, positions) {
		t.Errorf("got %d set positions starting with %v, want %v", len(o.Bysetpos), o.Bysetpos[:min(len(o.Bysetpos), len(positions))], positions)
	}
	if !slices.Equal(o.Bymonth, []int{2, 1}) || !slices.Equal(o.Bymonthday, []int{-1, 1}) ||
		!slices.Equal(o.Byyearday, []int{1, -1}) || !slices.Equal(o.Byweekno, []int{-2, 2}) ||
		!slices.Equal(o.Byweekday, days) || !slices.Equal(o.Byeaster, []int{0, -1}) {
		t.Errorf("wrong date filters after normalization: %+v", o)
	}
}

func TestParseCalendarSubdailyDates(t *testing.T) {
	t.Parallel()
	t.Run("repeated month", func(t *testing.T) {
		t.Parallel()
		rule := "FREQ=SECONDLY;BYHOUR=3;BYMONTH=" + strings.Repeat("2,", 200000) + "2;BYMONTHDAY=30"
		checkImpossibleDate(t, rule)
	})

	for _, rule := range []string{
		"FREQ=SECONDLY;BYHOUR=3;BYMONTH=2;BYMONTHDAY=30",
		"FREQ=SECONDLY;BYHOUR=22;BYMONTH=2;BYMONTHDAY=30",
		"FREQ=HOURLY;BYMONTH=2;BYMONTHDAY=-30",
		"FREQ=MINUTELY;BYMONTH=2;BYYEARDAY=1",
		"FREQ=HOURLY;BYMONTH=2;BYWEEKNO=1",
	} {
		t.Run(rule, func(t *testing.T) {
			t.Parallel()
			o, err := rrule.StrToROption(rule)
			if err != nil {
				t.Fatal(err)
			}
			o.Dtstart = at("2026-01-01T04:00:00Z")
			if subdailyDatePossible(*o) {
				t.Fatal("date filters cannot match")
			}

			checkImpossibleDate(t, rule)
		})
	}

	for _, tc := range []struct {
		rule, start, want string
	}{
		{"FREQ=SECONDLY;BYHOUR=3;BYMONTH=2;BYMONTHDAY=29;COUNT=1", ":20260101T040000Z", "2028-02-29T03:00:00Z"},
		{"FREQ=HOURLY;BYMONTH=2;BYMONTHDAY=30,-1;BYDAY=SA;COUNT=1", ":20260101T040000Z", "2026-02-28T00:00:00Z"},
		// The last Easter in range is already Monday in UTC.
		{"FREQ=MINUTELY;BYEASTER=0;COUNT=1", ";TZID=America/New_York:99990328T230000", "9999-03-29T03:00:00Z"},
	} {
		t.Run(tc.rule, func(t *testing.T) {
			t.Parallel()
			want := at(tc.want)
			w := connector.Window{Start: want.Add(-time.Hour), End: want.Add(time.Hour)}
			data := object("BEGIN:VEVENT", "UID:series", "DTSTART"+tc.start, "DURATION:PT1S", "RRULE:"+tc.rule, "END:VEVENT")
			got, err := parseCalendar("/h/e.ics", data, w)
			if err != nil {
				t.Fatal(err)
			}
			if len(got) != 1 || !got[0].Start.Equal(want) {
				t.Errorf("want one start at %s, got %+v", want, got)
			}
		})
	}
}

func TestParseCalendarSubdailyWindow(t *testing.T) {
	t.Parallel()
	const march = ";BYHOUR=22;BYEASTER=0;BYMONTH=3;BYMONTHDAY=22"
	for _, rule := range []string{
		"SECONDLY" + march,
		"SECONDLY;BYHOUR=22;BYEASTER=0;BYMONTH=4;BYMONTHDAY=25;BYYEARDAY=116",
		"MINUTELY" + march,
		"HOURLY;INTERVAL=168;BYDAY=FR",
	} {
		t.Run(rule, func(t *testing.T) {
			t.Parallel()
			data := object("BEGIN:VEVENT", "UID:series", "DTSTART:20260101T040000Z", "DURATION:PT1H", "RRULE:FREQ="+rule,
				"RDATE:20260102T040000Z,20260103T040000Z", "EXDATE:20260103T040000Z", "END:VEVENT",
				"BEGIN:VEVENT", "UID:series", "RECURRENCE-ID:20260425T220000Z", "DTSTART:20260104T050000Z", "DURATION:PT1H", "END:VEVENT",
				"BEGIN:VEVENT", "UID:other", "DTSTART:20260105T060000Z", "DURATION:PT1H", "END:VEVENT")
			checkStarts(t, data, "2026-01-01T00:00:00Z", "2026-03-01T00:00:00Z", []string{
				"/e#2026-01-02T04:00:00Z 2026-01-02T04:00:00Z",
				"/e#2026-04-25T22:00:00Z 2026-01-04T05:00:00Z",
				"/e 2026-01-05T06:00:00Z",
			})
		})
	}
}

func checkStarts(t *testing.T, data, from, to string, want []string) {
	t.Helper()
	events, err := parseCalendar("/e", data, connector.Window{Start: at(from), End: at(to)})
	if err != nil {
		t.Fatal(err)
	}
	var got []string
	for _, ev := range events {
		got = append(got, ev.ID+" "+ev.Start.UTC().Format(time.RFC3339))
	}
	slices.Sort(got)
	slices.Sort(want)
	if diff := cmp.Diff(want, got); diff != "" {
		t.Errorf("starts (-want +got):\n%s", diff)
	}
}

func TestParseCalendarSubdailyStarts(t *testing.T) {
	t.Parallel()
	const leap = "HOURLY;BYMONTH=2;BYMONTHDAY=29"
	berlinStarts := []string{
		"/e#2026-03-29T01:00:00Z 2026-03-29T01:00:00Z",
		"/e#2026-03-29T01:05:00Z 2026-03-29T01:05:00Z",
		"/e#2026-03-29T01:10:00Z 2026-03-29T01:10:00Z",
		"/e#2026-03-29T01:15:00Z 2026-03-29T01:15:00Z",
	}
	for _, tc := range []struct {
		name, start, rule, from, to string
		extra, want                 []string
	}{
		{
			"lookahead", ":22850322T225959Z", "SECONDLY;BYHOUR=22;BYEASTER=0;BYMONTH=3;BYMONTHDAY=22",
			"2285-03-22T00:00:00Z", "2285-03-23T00:00:00Z", nil,
			[]string{"/e#2285-03-22T22:59:59Z 2285-03-22T22:59:59Z"},
		},
		{
			"midnight and exclusive end", ":20260101T235830Z", "MINUTELY;INTERVAL=7;BYDAY=FR",
			"2026-01-01T00:00:00Z", "2026-01-02T00:12:30Z", nil,
			[]string{"/e#2026-01-02T00:05:30Z 2026-01-02T00:05:30Z"},
		},
		{
			"civil hours across DST", ";TZID=America/New_York:20260307T230000", "HOURLY;INTERVAL=5;BYDAY=SU;BYMINUTE=45,15;BYSECOND=30,0;BYSETPOS=-1,1",
			"2026-03-08T00:00:00Z", "2026-03-08T09:00:00Z", nil,
			[]string{"/e#2026-03-08T08:15:00Z 2026-03-08T08:15:00Z", "/e#2026-03-08T08:45:30Z 2026-03-08T08:45:30Z"},
		},
		{
			"Berlin spring gap before inclusive until", ";TZID=Europe/Berlin:20260322T030000", "MINUTELY;INTERVAL=5;BYDAY=SU;BYHOUR=3;UNTIL=20260329T011500Z",
			"2026-03-28T00:00:00Z", "2026-05-01T00:00:00Z", nil, berlinStarts,
		},
		{
			"Berlin spring gap before exclusive end", ";TZID=Europe/Berlin:20260322T030000", "SECONDLY;INTERVAL=300;BYDAY=SU;BYHOUR=3",
			"2026-03-28T00:00:00Z", "2026-03-29T01:20:00Z", nil, berlinStarts,
		},
		{
			"until includes last second", ":20280229T015959Z", "SECONDLY;BYMONTHDAY=29;UNTIL=20280229T020000Z",
			"2028-02-29T00:00:00Z", "2028-03-01T00:00:00Z", nil,
			[]string{"/e#2028-02-29T01:59:59Z 2028-02-29T01:59:59Z", "/e#2028-02-29T02:00:00Z 2028-02-29T02:00:00Z"},
		},
		{"count spent", ":20240229T220000Z", leap + ";COUNT=2", "2028-02-29T00:00:00Z", "2028-03-01T00:00:00Z", nil, nil},
		{
			"exclusion and duplicate", ":20280229T010000Z", leap + ";COUNT=2", "2028-02-29T00:00:00Z", "2028-03-01T00:00:00Z",
			[]string{"EXDATE:20280229T010000Z", "RDATE:20280229T020000Z,20280229T020000Z"},
			[]string{"/e#2028-02-29T02:00:00Z 2028-02-29T02:00:00Z"},
		},
		{
			"overlap and inclusive until", ":20280229T010000Z", leap + ";UNTIL=20280229T020000Z", "2028-02-29T01:30:00Z", "2028-03-01T00:00:00Z",
			[]string{"END:VEVENT", "BEGIN:VEVENT", "UID:series", "RECURRENCE-ID:20280229T020000Z", "DTSTART:20280229T070000Z", "DURATION:PT1H"},
			[]string{"/e#2028-02-29T01:00:00Z 2028-02-29T01:00:00Z", "/e#2028-02-29T02:00:00Z 2028-02-29T07:00:00Z"},
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			lines := []string{"BEGIN:VEVENT", "UID:series", "DTSTART" + tc.start, "DURATION:PT1H", "RRULE:FREQ=" + tc.rule}
			lines = append(lines, tc.extra...)
			checkStarts(t, object(append(lines, "END:VEVENT")...), tc.from, tc.to, tc.want)
		})
	}
}

func checkImpossibleDate(t *testing.T, rule string) {
	t.Helper()
	w := connector.Window{Start: at("2026-01-01T00:00:00Z"), End: at("2026-01-03T00:00:00Z")}
	data := object(
		"BEGIN:VEVENT", "UID:bad", "DTSTART:20260101T040000Z", "DTEND:20260101T040001Z", "RRULE:"+rule, "END:VEVENT",
		"BEGIN:VEVENT", "UID:normal", "DTSTART:20260102T100000Z", "DTEND:20260102T110000Z", "SUMMARY:Normal", "END:VEVENT",
	)
	got, err := parseCalendar("/h/e.ics", data, w)
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 1 || got[0].Title != "Normal" || !got[0].Start.Equal(at("2026-01-02T10:00:00Z")) {
		t.Errorf("want only Normal on January 2, got %+v", got)
	}
}

func TestParseCalendarSubdailyReachable(t *testing.T) {
	w := connector.Window{Start: at("2026-01-01T00:00:00Z"), End: at("2026-01-03T00:00:00Z")}
	for _, tc := range []struct {
		rule, first, second string
	}{
		{"FREQ=HOURLY;BYHOUR=5,6;BYMINUTE=10,20;BYSECOND=0,30;BYSETPOS=4;COUNT=2", "05:20:30", "06:20:30"},
		{"FREQ=MINUTELY;BYHOUR=4;BYMINUTE=1,2;BYSECOND=10,20;BYSETPOS=3,-1;COUNT=2", "04:01:20", "04:02:20"},
		{"FREQ=SECONDLY;INTERVAL=5;BYHOUR=4;BYMINUTE=0;BYSECOND=5,10;BYSETPOS=1;COUNT=2", "04:00:05", "04:00:10"},
	} {
		t.Run(tc.rule, func(t *testing.T) {
			data := object("BEGIN:VEVENT", "UID:series", "DTSTART:20260101T040000Z", "DTEND:20260101T040001Z", "RRULE:"+tc.rule, "END:VEVENT")
			got, err := parseCalendar("/h/e.ics", data, w)
			if err != nil {
				t.Fatal(err)
			}
			if len(got) != 2 || !got[0].Start.Equal(at("2026-01-01T"+tc.first+"Z")) || !got[1].Start.Equal(at("2026-01-01T"+tc.second+"Z")) {
				t.Errorf("want starts %s and %s on January 1 UTC, got %+v", tc.first, tc.second, got)
			}
		})
	}
}

func TestParseCalendarBoundsTheExpansion(t *testing.T) {
	// A rule that would produce an occurrence every second since 2010 is left out, and so fast.
	start := time.Now()
	got, err := parseCalendar("/h/e.ics", object(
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
	got, err = parseCalendar("/h/e.ics", object("BEGIN:VEVENT", "UID:1", "DTSTART:20261222T100000Z", "DTEND:20261222T100500Z", "RRULE:FREQ=HOURLY", "SUMMARY:H", "END:VEVENT"), win)
	if err != nil || len(got) != maxOccurrences {
		t.Errorf("got %d events, %v, want %d", len(got), err, maxOccurrences)
	}
}

func TestParseCalendarLeavesOutARuleThatPanics(t *testing.T) {
	cases := []struct {
		name, start, rule string
	}{
		{"weekly in year 0", "00000101T000000", "FREQ=WEEKLY;UNTIL=00000101"},
		{"monthly in year 0", "00000101T000000", "FREQ=MONTHLY"},
		{"weekday outside the month", "20260101T040000", "FREQ=MONTHLY;BYDAY=53MO"},
		{"Easter offset outside the year", "20260101T000000", "FREQ=YEARLY;BYEASTER=400"},
		{"interval that overflows", "20260101T040000", "FREQ=MONTHLY;INTERVAL=9223372036854775807"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			data := object(
				"BEGIN:VEVENT", "UID:bad", "DTSTART:"+tc.start, "RRULE:"+tc.rule, "END:VEVENT",
				"BEGIN:VEVENT", "UID:normal", "DTSTART:20261222T100000Z", "DTEND:20261222T110000Z", "SUMMARY:Normal", "END:VEVENT",
			)
			events, err := parseCalendar("/cal/a.ics", data, win)
			if err != nil {
				t.Fatal(err)
			}
			if len(events) != 1 || events[0].Title != "Normal" {
				t.Fatalf("got %+v, want only the event Normal", events)
			}
		})
	}
}

func TestPeriodLimitLeavesOutOnlyTheOversizedSeries(t *testing.T) {
	t.Parallel()
	// 366 days with 5 minutes and 55 seconds each. UNTIL leaves one start.
	data := object(
		"BEGIN:VEVENT", "UID:dense", "DTSTART:20261222T090000Z", "DTEND:20261222T090100Z",
		"RRULE:FREQ=YEARLY;BYDAY=MO,TU,WE,TH,FR,SA,SU;BYMINUTE=0,1,2,3,4;BYSECOND="+clockList(55)+";UNTIL=20261222T090000Z", "END:VEVENT",
		"BEGIN:VEVENT", "UID:normal", "DTSTART:20261222T100000Z", "DTEND:20261222T110000Z", "SUMMARY:Normal", "END:VEVENT",
	)
	cal, err := ical.NewDecoder(strings.NewReader(data)).Decode()
	if err != nil {
		t.Fatal(err)
	}
	if _, err := expand("/cal/a.ics", cal.Children[0], nil, newZones(cal), win); !errors.Is(err, errExpansion) {
		t.Errorf("expand error = %v, want errExpansion", err)
	}
	events, err := parseCalendar("/cal/a.ics", data, win)
	if err != nil {
		t.Fatal(err)
	}
	if len(events) != 1 || events[0].Title != "Normal" || !events[0].Start.Equal(at("2026-12-22T10:00:00Z")) {
		t.Errorf("got %+v, want only Normal at 10:00 UTC", events)
	}
}

func clockList(n int) string {
	values := make([]string, n)
	for i := range values {
		values[i] = strconv.Itoa(i)
	}
	return strings.Join(values, ",")
}

func TestPeriodFits(t *testing.T) {
	t.Parallel()
	clocks := func(h, m, s int) string {
		return ";BYHOUR=" + clockList(h) + ";BYMINUTE=" + clockList(m) + ";BYSECOND=" + clockList(s)
	}
	full := clocks(24, 60, 60)
	five := "MONTHLY;BYMONTHDAY=1,2,3,4,5"
	over := five + clocks(20, 25, 41)
	const weekdays = ";BYDAY=MO,TU,WE,TH,FR,SA,SU"
	for _, tc := range []struct {
		name, rule string
		want       bool
	}{
		{"at limit", five + clocks(20, 25, 40), true},
		{"over limit", over, false},
		{"limited count", over + ";COUNT=100000", true},
		{"large count", over + ";COUNT=100001", false},
		{"unlimited", over + ";COUNT=0", false},
		{"positions", over + ";BYSETPOS=1,-1", true},
		{"366 days fit", "YEARLY" + weekdays + clocks(1, 7, 39), true},
		{"all days", "YEARLY" + weekdays + clocks(1, 5, 55), false},
		{"full month", "MONTHLY" + weekdays + clocks(1, 55, 60), false},
		{"full week", "WEEKLY" + weekdays + clocks(4, 60, 60), false},
		{"one weekday", "WEEKLY;BYDAY=MO" + full, true},
		{"default date", "YEARLY" + full, true},
		{"one year day", "YEARLY;BYYEARDAY=-1" + full, true},
		{"one month", "YEARLY;BYMONTH=3;BYMONTHDAY=2" + full, true},
		{"two months", "YEARLY;BYMONTH=3,4;BYMONTHDAY=2" + full, false},
		{"omitted clocks", "YEARLY" + weekdays, true},
		{"omitted hour", "MONTHLY" + weekdays + ";BYMINUTE=" + clockList(60) + ";BYSECOND=" + clockList(60), false},
		{"repeated seconds", five + clocks(20, 25, 40) + ",0,1", true},
		{"daily", "DAILY" + full, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			o, err := rrule.StrToROption("FREQ=" + tc.rule)
			if err != nil {
				t.Fatal(err)
			}
			o.Dtstart = at("2024-01-01T00:00:00Z")
			if !normalizeClock(o) {
				t.Fatal("invalid clock")
			}
			rule, err := newRule(*o)
			if err != nil {
				t.Fatal(err)
			}
			if got := periodFits(rule.Options); got != tc.want {
				t.Errorf("periodFits = %t, want %t", got, tc.want)
			}
		})
	}
}

func TestParseCalendarPeriodStarts(t *testing.T) {
	t.Parallel()
	start := at("2026-12-01T09:00:00Z")
	for _, tc := range []struct {
		name, rule string
		next       time.Time
	}{
		{"yearly", "YEARLY;COUNT=2", start.AddDate(1, 0, 0)},
		{"monthly", "MONTHLY;COUNT=2", start.AddDate(0, 1, 0)},
		{"weekly", "WEEKLY;COUNT=2", start.AddDate(0, 0, 7)},
		{"restricted year", "YEARLY;BYMONTH=12;BYMONTHDAY=1;BYMINUTE=" + clockList(60) + ";BYSECOND=" + clockList(60) + ";UNTIL=20261201T090001Z", start.Add(time.Second)},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			data := object("BEGIN:VEVENT", "UID:series", "DTSTART:20261201T090000Z", "DTEND:20261201T090100Z", "RRULE:FREQ="+tc.rule, "END:VEVENT")
			events, err := parseCalendar("/cal/a.ics", data, win)
			if err != nil {
				t.Fatal(err)
			}
			var got []time.Time
			for _, event := range events {
				got = append(got, event.Start.UTC())
			}
			if diff := cmp.Diff([]time.Time{start, tc.next}, got); diff != "" {
				t.Errorf("starts (-want +got)\n%s", diff)
			}
		})
	}
}

func TestNormalizeClock(t *testing.T) {
	t.Parallel()
	var omitted rrule.ROption
	if !normalizeClock(&omitted) || omitted.Byhour != nil || omitted.Byminute != nil || omitted.Bysecond != nil {
		t.Fatal("omitted lists must stay nil")
	}
	minutes := make([]int, 60)
	for i := range minutes {
		minutes[i] = i
	}
	hours := minutes[:24]
	o := rrule.ROption{Byhour: slices.Repeat(hours, 1000), Byminute: slices.Repeat(minutes, 1000), Bysecond: slices.Repeat(minutes, 1000)}
	if !normalizeClock(&o) {
		t.Fatal("valid values rejected")
	}
	if !slices.Equal(o.Byhour, hours) || !slices.Equal(o.Byminute, minutes) || !slices.Equal(o.Bysecond, minutes) {
		t.Errorf("wrong clock values after normalization (lengths %d, %d, %d)", len(o.Byhour), len(o.Byminute), len(o.Bysecond))
	}
	for _, tc := range []struct {
		name    string
		options rrule.ROption
	}{
		{"negative hour", rrule.ROption{Byhour: []int{1, 1, -1}}},
		{"hour 24", rrule.ROption{Byhour: []int{1, 1, 24}}},
		{"negative minute", rrule.ROption{Byminute: []int{1, 1, -1}}},
		{"minute 60", rrule.ROption{Byminute: []int{1, 1, 60}}},
		{"negative second", rrule.ROption{Bysecond: []int{1, 1, -1}}},
		{"second 60", rrule.ROption{Bysecond: []int{1, 1, 60}}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			if normalizeClock(&tc.options) {
				t.Fatal("accepted out-of-range value")
			}
		})
	}
}

func TestParseCalendarDistinctClockValues(t *testing.T) {
	t.Parallel()
	early := at("2026-12-22T09:00:00Z")
	daily := early.Add(time.Hour)
	hourly := early.Add(10 * time.Minute)
	for _, tc := range []struct {
		name, repeated, distinct, suffix string
		want                             []time.Time
	}{
		{"daily second", "DAILY;BYHOUR=10,9,9", "DAILY;BYHOUR=9,10", ";BYSETPOS=2;COUNT=1", []time.Time{daily}},
		{"daily penultimate", "DAILY;BYHOUR=10,9,10", "DAILY;BYHOUR=9,10", ";BYSETPOS=-2;COUNT=1", []time.Time{early}},
		{"daily count", "DAILY;BYHOUR=10,9,9", "DAILY;BYHOUR=9,10", ";COUNT=2", []time.Time{early, daily}},
		{"hourly second", "HOURLY;BYMINUTE=10,0,0", "HOURLY;BYMINUTE=0,10", ";BYSETPOS=2;COUNT=1", []time.Time{hourly}},
		{"hourly penultimate", "HOURLY;BYMINUTE=10,0,10", "HOURLY;BYMINUTE=0,10", ";BYSETPOS=-2;COUNT=1", []time.Time{early}},
		{"hourly count", "HOURLY;BYMINUTE=10,0,0;BYSECOND=0,0", "HOURLY;BYMINUTE=0,10;BYSECOND=0", ";COUNT=2", []time.Time{early, hourly}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			want := map[string][]time.Time{"Series": tc.want, "Normal": {at("2026-12-23T12:00:00Z")}}
			for _, rule := range []string{tc.repeated, tc.distinct} {
				data := object(
					"BEGIN:VEVENT", "UID:series", "SUMMARY:Series", "DTSTART:20261222T090000Z", "DTEND:20261222T090100Z", "RRULE:FREQ="+rule+tc.suffix, "END:VEVENT",
					"BEGIN:VEVENT", "UID:normal", "SUMMARY:Normal", "DTSTART:20261223T120000Z", "DTEND:20261223T130000Z", "END:VEVENT",
				)
				events, err := parseCalendar("/cal/a.ics", data, win)
				if err != nil {
					t.Fatal(err)
				}
				got := map[string][]time.Time{}
				for _, event := range events {
					got[event.Title] = append(got[event.Title], event.Start.UTC())
				}
				if diff := cmp.Diff(want, got); diff != "" {
					t.Errorf("%s starts (-want +got)\n%s", rule, diff)
				}
			}
		})
	}
}

func TestUnreachableSetPositions(t *testing.T) {
	t.Parallel()
	for _, rule := range []string{
		"DAILY;BYHOUR=9,9;BYSETPOS=2,-2;COUNT=1",
		"WEEKLY;BYDAY=MO,WE;BYMINUTE=0,30;BYSETPOS=-5,6",
		"MONTHLY;BYDAY=MO;BYSETPOS=6",
		"MONTHLY;INTERVAL=12;BYMONTHDAY=1,2;BYMONTH=2;BYSETPOS=-2",
		"YEARLY;BYSETPOS=2",
		"YEARLY;BYMONTH=2;BYDAY=MO;BYSETPOS=-6",
	} {
		t.Run(rule, func(t *testing.T) {
			t.Parallel()
			o, err := rrule.StrToROption("FREQ=" + rule)
			if err != nil {
				t.Fatal(err)
			}
			o.Dtstart = at("2026-01-01T09:00:00Z")
			if !normalizeClock(o) {
				t.Fatal("invalid clock")
			}
			normalizeDates(o)
			if _, err := newRule(*o); !errors.Is(err, errExpansion) {
				t.Errorf("newRule error = %v, want errExpansion", err)
			}
		})
	}
}

func TestKeepOnlyReachableSetPositions(t *testing.T) {
	t.Parallel()
	o := rrule.ROption{
		Freq: rrule.YEARLY, Dtstart: at("2026-01-01T09:00:00Z"),
		Bymonth: []int{2}, Byweekday: []rrule.Weekday{rrule.MO},
	}
	for i := 366; i >= 5; i-- {
		o.Bysetpos = append(o.Bysetpos, -i, i)
	}
	rule, err := newRule(o)
	if err != nil {
		t.Fatal(err)
	}
	if diff := cmp.Diff([]int{-5, 5}, rule.Options.Bysetpos); diff != "" {
		t.Errorf("positions (-want +got)\n%s", diff)
	}
}

func TestRareSetPositions(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		rule, want string
	}{
		{"YEARLY;BYMONTH=2;BYDAY=MO;BYSETPOS=6,5,-6", "2044-02-29T09:00:00Z"},
		{"MONTHLY;BYMONTHDAY=1,31;BYSETPOS=-3,2", "2026-01-31T09:00:00Z"},
		{"WEEKLY;WKST=SU;BYDAY=SU,MO;BYHOUR=9,10;BYSETPOS=-4,5", "2026-01-04T09:00:00Z"},
	} {
		t.Run(tc.rule, func(t *testing.T) {
			t.Parallel()
			want := at(tc.want)
			w := connector.Window{Start: want.Add(-time.Hour), End: want.Add(time.Hour)}
			data := object("BEGIN:VEVENT", "UID:series", "DTSTART:20260102T090000Z", "DTEND:20260102T100000Z",
				"RRULE:FREQ="+tc.rule+";COUNT=1", "END:VEVENT")
			got, err := parseCalendar("/cal/a.ics", data, w)
			if err != nil {
				t.Fatal(err)
			}
			if len(got) != 1 || !got[0].Start.Equal(want) {
				t.Errorf("got %+v, want one start at %v", got, want)
			}
		})
	}
}

func TestParseCalendarDistinctSetPositions(t *testing.T) {
	t.Parallel()
	want := []time.Time{at("2026-12-22T09:00:00Z"), at("2026-12-22T11:00:00Z"), at("2026-12-23T09:00:00Z")}
	for _, positions := range []string{"1,-1,1,-1", "1,-1"} {
		t.Run(positions, func(t *testing.T) {
			t.Parallel()
			data := object(
				"BEGIN:VEVENT", "UID:series", "DTSTART:20261222T090000Z", "DTEND:20261222T090100Z",
				"RRULE:FREQ=DAILY;BYHOUR=9,10,11;COUNT=3;BYSETPOS="+positions, "END:VEVENT",
			)
			events, err := parseCalendar("/cal/a.ics", data, win)
			if err != nil {
				t.Fatal(err)
			}
			var got []time.Time
			for _, event := range events {
				got = append(got, event.Start.UTC())
			}
			if diff := cmp.Diff(want, got); diff != "" {
				t.Errorf("starts (-want +got)\n%s", diff)
			}
		})
	}
}

func FuzzParseCalendar(f *testing.F) {
	f.Add(object("BEGIN:VEVENT", "UID:1", "DTSTART:20261222T100000Z", "DTEND:20261222T110000Z", "SUMMARY:A", "END:VEVENT"))
	f.Add(object("BEGIN:VEVENT", "UID:s", "DTSTART;VALUE=DATE:20261224", "RRULE:FREQ=DAILY;COUNT=3", "EXDATE;VALUE=DATE:20261225", "END:VEVENT"))
	f.Add(object("BEGIN:VEVENT", "UID:s", "DTSTART;TZID=Europe/Berlin:20261222T100000", "RRULE:FREQ=WEEKLY;UNTIL=20270101T000000Z", "END:VEVENT",
		"BEGIN:VEVENT", "UID:s", "RECURRENCE-ID;TZID=Europe/Berlin:20261229T100000", "DTSTART:20261229T120000Z", "END:VEVENT"))
	// Found by fuzzing: rrule-go panics on a weekly rule in year 0.
	f.Add(object("BEGIN:VEVENT", "UID:1", "DTSTART:00000101T000000", "RRULE:FREQ=WEEKLY;UNTIL=00000101", "END:VEVENT"))
	f.Fuzz(func(t *testing.T, data string) {
		// Any input is an error or a list of events. It never panics and never takes long.
		events, err := parseCalendar("/h/e.ics", data, win)
		if err != nil && len(events) != 0 {
			t.Errorf("an error with %d events", len(events))
		}
	})
}
