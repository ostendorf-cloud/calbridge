// Copyright 2026 Simon Ostendorf
// SPDX-License-Identifier: Elastic-2.0

package sync

import (
	"errors"
	"testing"
	"time"

	"github.com/ostendorf-cloud/calbridge/internal/provider"
)

func TestParseRule(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name    string
		lines   []string
		wantErr error
	}{
		{
			name:  "a weekly rule on two days",
			lines: []string{"RRULE:FREQ=WEEKLY;INTERVAL=2;BYDAY=MO,TH;COUNT=8"},
		},
		{
			name:  "a daily rule with an end date",
			lines: []string{"RRULE:FREQ=DAILY;UNTIL=20260401T000000Z"},
		},
		{
			name:  "a rule with an excluded date",
			lines: []string{"RRULE:FREQ=WEEKLY", "EXDATE:20260311T090000"},
		},
		{
			name:  "an excluded date in a zone",
			lines: []string{"RRULE:FREQ=WEEKLY", "EXDATE;TZID=Europe/Berlin:20260311T090000"},
		},
		{
			name:  "several excluded dates in a zone",
			lines: []string{"RRULE:FREQ=WEEKLY", "EXDATE;TZID=Europe/Berlin:20260311T090000,20260318T090000"},
		},
		{
			name:  "an excluded date in a quoted zone",
			lines: []string{"RRULE:FREQ=WEEKLY", `EXDATE;TZID="Europe/Berlin":20260311T090000`},
		},
		{
			name:  "an excluded date with a lower case parameter name",
			lines: []string{"RRULE:FREQ=WEEKLY", "exdate;tzid=Europe/Berlin:20260311T090000"},
		},
		{
			name:    "an excluded date in a zone nobody knows",
			lines:   []string{"RRULE:FREQ=WEEKLY", "EXDATE;TZID=Mars/Olympus_Mons:20260311T090000"},
			wantErr: ErrUnsupportedRecurrence,
		},
		{
			name:    "an excluded date with an empty zone",
			lines:   []string{"RRULE:FREQ=WEEKLY", "EXDATE;TZID=:20260311T090000"},
			wantErr: ErrUnsupportedRecurrence,
		},
		{
			name:    "an excluded date in the zone of the machine",
			lines:   []string{"RRULE:FREQ=WEEKLY", "EXDATE;TZID=Local:20260311T090000"},
			wantErr: ErrUnsupportedRecurrence,
		},
		{
			name:    "an excluded date that names two zones",
			lines:   []string{"RRULE:FREQ=WEEKLY", "EXDATE;TZID=Europe/Berlin;TZID=Europe/Paris:20260311T090000"},
			wantErr: ErrUnsupportedRecurrence,
		},
		{
			name:    "an excluded date in UTC that also names a zone",
			lines:   []string{"RRULE:FREQ=WEEKLY", "EXDATE;TZID=Europe/Berlin:20260311T080000Z"},
			wantErr: ErrUnsupportedRecurrence,
		},
		{
			name:    "an excluded day that names a zone",
			lines:   []string{"RRULE:FREQ=WEEKLY", "EXDATE;TZID=Europe/Berlin:20260311"},
			wantErr: ErrUnsupportedRecurrence,
		},
		{
			name:    "an excluded date with a parameter the expander does not implement",
			lines:   []string{"RRULE:FREQ=WEEKLY", "EXDATE;VALUE=DATE:20260311"},
			wantErr: ErrUnsupportedRecurrence,
		},
		{
			name:    "an excluded date with a zone and a second parameter",
			lines:   []string{"RRULE:FREQ=WEEKLY", "EXDATE;TZID=Europe/Berlin;VALUE=DATE-TIME:20260311T090000"},
			wantErr: ErrUnsupportedRecurrence,
		},
		{
			name:    "a rule with a parameter",
			lines:   []string{"RRULE;TZID=Europe/Berlin:FREQ=WEEKLY"},
			wantErr: ErrUnsupportedRecurrence,
		},
		{
			name:    "a rule with an empty parameter list",
			lines:   []string{"RRULE;:FREQ=WEEKLY"},
			wantErr: ErrUnsupportedRecurrence,
		},
		{
			name:    "an excluded date with an empty parameter list",
			lines:   []string{"RRULE:FREQ=WEEKLY", "EXDATE;:20260311T090000"},
			wantErr: ErrUnsupportedRecurrence,
		},
		{
			name:    "an added date in a zone",
			lines:   []string{"RRULE:FREQ=WEEKLY", "RDATE;TZID=Europe/Berlin:20260311T090000"},
			wantErr: ErrUnsupportedRecurrence,
		},
		{
			name:    "no rule at all",
			lines:   []string{"EXDATE:20260311T090000"},
			wantErr: ErrUnsupportedRecurrence,
		},
		{
			name:    "no rule but a zoned excluded date",
			lines:   []string{"EXDATE;TZID=Europe/Berlin:20260311T090000"},
			wantErr: ErrUnsupportedRecurrence,
		},
		{
			name:    "two rules",
			lines:   []string{"RRULE:FREQ=DAILY", "RRULE:FREQ=WEEKLY"},
			wantErr: ErrUnsupportedRecurrence,
		},
		{
			name:    "a monthly day of the week",
			lines:   []string{"RRULE:FREQ=MONTHLY;BYDAY=2TH"},
			wantErr: ErrUnsupportedRecurrence,
		},
		{
			name:    "a part the expander does not implement",
			lines:   []string{"RRULE:FREQ=MONTHLY;BYSETPOS=-1"},
			wantErr: ErrUnsupportedRecurrence,
		},
		{
			name:    "an added date",
			lines:   []string{"RRULE:FREQ=WEEKLY", "RDATE:20260311T090000"},
			wantErr: ErrUnsupportedRecurrence,
		},
		{
			name:    "a week starting on Sunday",
			lines:   []string{"RRULE:FREQ=WEEKLY;INTERVAL=2;WKST=SU"},
			wantErr: ErrUnsupportedRecurrence,
		},
		{
			name:    "an interval of zero",
			lines:   []string{"RRULE:FREQ=DAILY;INTERVAL=0"},
			wantErr: ErrUnsupportedRecurrence,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			_, err := parseRule(tt.lines)
			if !errors.Is(err, tt.wantErr) {
				t.Fatalf("got %v, want %v", err, tt.wantErr)
			}
		})
	}
}

func TestRule_occurrences(t *testing.T) {
	t.Parallel()

	start := provider.Zoned(time.Date(2026, time.March, 4, 9, 0, 0, 0, time.UTC), "Europe/Berlin")
	from := time.Date(2026, time.January, 1, 0, 0, 0, 0, time.UTC)
	to := time.Date(2026, time.December, 31, 0, 0, 0, 0, time.UTC)

	tests := []struct {
		name  string
		lines []string
		start provider.EventTime
		from  time.Time
		to    time.Time
		want  []string
	}{
		{
			name:  "a daily rule counted three times",
			lines: []string{"RRULE:FREQ=DAILY;COUNT=3"},
			want:  []string{"20260304T090000", "20260305T090000", "20260306T090000"},
		},
		{
			name:  "every second day",
			lines: []string{"RRULE:FREQ=DAILY;INTERVAL=2;COUNT=3"},
			want:  []string{"20260304T090000", "20260306T090000", "20260308T090000"},
		},
		{
			// RFC 5545 writes UNTIL in UTC for a series that names a zone,
			// and 09:00 in Berlin is 08:00 UTC in March before the clocks
			// change. Reading the Z and dropping it compares a Berlin
			// reading against a UTC one and loses the last occurrence.
			name:  "a weekly rule up to a moment in UTC",
			lines: []string{"RRULE:FREQ=WEEKLY;UNTIL=20260325T080000Z"},
			want:  []string{"20260304T090000", "20260311T090000", "20260318T090000", "20260325T090000"},
		},
		{
			// 1 April is already summer time in Berlin, so the same wall
			// clock reading is an hour earlier in UTC than in March. The
			// conversion has to use the offset in force at the occurrence.
			name:  "a weekly rule up to a moment after the clocks change",
			lines: []string{"RRULE:FREQ=WEEKLY;UNTIL=20260401T070000Z"},
			want: []string{
				"20260304T090000", "20260311T090000", "20260318T090000",
				"20260325T090000", "20260401T090000",
			},
		},
		{
			name:  "a weekly rule up to a wall clock reading",
			lines: []string{"RRULE:FREQ=WEEKLY;UNTIL=20260325T090000"},
			want:  []string{"20260304T090000", "20260311T090000", "20260318T090000", "20260325T090000"},
		},
		{
			name:  "an excluded date written in UTC",
			lines: []string{"RRULE:FREQ=WEEKLY;COUNT=3", "EXDATE:20260311T080000Z"},
			want:  []string{"20260304T090000", "20260318T090000"},
		},
		{
			name:  "an excluded date in the series' own zone",
			lines: []string{"RRULE:FREQ=WEEKLY;COUNT=3", "EXDATE;TZID=Europe/Berlin:20260311T090000"},
			want:  []string{"20260304T090000", "20260318T090000"},
		},
		{
			// 1 April is summer time in Berlin. The wall clock reading is
			// the same one the series repeats, so it matches as written.
			name:  "an excluded date in the series' own zone after the clocks change",
			lines: []string{"RRULE:FREQ=WEEKLY;COUNT=5", "EXDATE;TZID=Europe/Berlin:20260401T090000"},
			want:  []string{"20260304T090000", "20260311T090000", "20260318T090000", "20260325T090000"},
		},
		{
			name:  "several excluded dates in the series' own zone",
			lines: []string{"RRULE:FREQ=WEEKLY;COUNT=4", "EXDATE;TZID=Europe/Berlin:20260311T090000,20260325T090000"},
			want:  []string{"20260304T090000", "20260318T090000"},
		},
		{
			name:  "a zoned and a UTC excluded date in one series",
			lines: []string{"RRULE:FREQ=WEEKLY;COUNT=4", "EXDATE;TZID=Europe/Berlin:20260311T090000", "EXDATE:20260325T080000Z"},
			want:  []string{"20260304T090000", "20260318T090000"},
		},
		{
			// The United States changed its clocks on 8 March, three weeks
			// before Berlin. In between the two zones are five hours apart,
			// not six, so 04:00 in New York is 09:00 in Berlin.
			name:  "an excluded date in another zone while only that zone has changed its clocks",
			lines: []string{"RRULE:FREQ=WEEKLY;COUNT=3", "EXDATE;TZID=America/New_York:20260311T040000"},
			want:  []string{"20260304T090000", "20260318T090000"},
		},
		{
			// 03:00 in New York would be 09:00 in Berlin on a day the zones
			// are six hours apart, which 11 March is not.
			name:  "an excluded date in another zone that misses by the usual offset",
			lines: []string{"RRULE:FREQ=WEEKLY;COUNT=3", "EXDATE;TZID=America/New_York:20260311T030000"},
			want:  []string{"20260304T090000", "20260311T090000", "20260318T090000"},
		},
		{
			name:  "an excluded date in another zone after both zones have changed their clocks",
			lines: []string{"RRULE:FREQ=WEEKLY;COUNT=5", "EXDATE;TZID=America/New_York:20260401T030000"},
			want:  []string{"20260304T090000", "20260311T090000", "20260318T090000", "20260325T090000"},
		},
		{
			// Before the first change both zones are on standard time and
			// six hours apart, so 03:00 in New York is 09:00 in Berlin.
			name:  "an excluded date in another zone before either has changed its clocks",
			lines: []string{"RRULE:FREQ=WEEKLY;COUNT=2", "EXDATE;TZID=America/New_York:20260304T030000"},
			want:  []string{"20260311T090000"},
		},
		{
			// Berlin leaves summer time on 25 October. 24 October is still
			// summer time there and in New York, six hours apart.
			name:  "an excluded date in another zone the day before Berlin ends summer time",
			lines: []string{"RRULE:FREQ=DAILY;COUNT=4", "EXDATE;TZID=America/New_York:20261024T030000"},
			start: provider.Zoned(time.Date(2026, time.October, 24, 9, 0, 0, 0, time.UTC), "Europe/Berlin"),
			want:  []string{"20261025T090000", "20261026T090000", "20261027T090000"},
		},
		{
			// From 25 October Berlin is on winter time while New York is
			// still on summer time, so the two are five hours apart.
			name:  "an excluded date in another zone the day Berlin ends summer time",
			lines: []string{"RRULE:FREQ=DAILY;COUNT=4", "EXDATE;TZID=America/New_York:20261025T040000"},
			start: provider.Zoned(time.Date(2026, time.October, 24, 9, 0, 0, 0, time.UTC), "Europe/Berlin"),
			want:  []string{"20261024T090000", "20261026T090000", "20261027T090000"},
		},
		{
			name:  "an excluded date in another zone that misses the day Berlin ends summer time by the old offset",
			lines: []string{"RRULE:FREQ=DAILY;COUNT=4", "EXDATE;TZID=America/New_York:20261025T030000"},
			start: provider.Zoned(time.Date(2026, time.October, 24, 9, 0, 0, 0, time.UTC), "Europe/Berlin"),
			want:  []string{"20261024T090000", "20261025T090000", "20261026T090000", "20261027T090000"},
		},
		{
			// 19:30 on 10 March in New York is already 00:30 on 11 March in
			// Berlin, so the excluded day is the one after the written one.
			name:  "an excluded date in another zone on the day before the occurrence",
			lines: []string{"RRULE:FREQ=WEEKLY;COUNT=3", "EXDATE;TZID=America/New_York:20260310T193000"},
			start: provider.Zoned(time.Date(2026, time.March, 4, 0, 30, 0, 0, time.UTC), "Europe/Berlin"),
			want:  []string{"20260304T003000", "20260318T003000"},
		},
		{
			name:  "an excluded date in another name for the same offset",
			lines: []string{"RRULE:FREQ=WEEKLY;COUNT=3", "EXDATE;TZID=Europe/Paris:20260311T090000"},
			want:  []string{"20260304T090000", "20260318T090000"},
		},
		{
			// 02:30 on 29 March does not exist in Berlin, the clocks jump
			// from 02:00 to 03:00. The series still names that reading, and
			// an exclusion written in the same zone names it the same way.
			name:  "an excluded date in the series' own zone at a reading the clocks skip",
			lines: []string{"RRULE:FREQ=DAILY;COUNT=4", "EXDATE;TZID=Europe/Berlin:20260329T023000"},
			start: provider.Zoned(time.Date(2026, time.March, 27, 2, 30, 0, 0, time.UTC), "Europe/Berlin"),
			want:  []string{"20260327T023000", "20260328T023000", "20260330T023000"},
		},
		{
			// 02:30 on 25 October happens twice in Berlin. The exclusion
			// names the reading, so it drops the occurrence once.
			name:  "an excluded date in the series' own zone at a reading the clocks repeat",
			lines: []string{"RRULE:FREQ=DAILY;COUNT=3", "EXDATE;TZID=Europe/Berlin:20261025T023000"},
			start: provider.Zoned(time.Date(2026, time.October, 24, 2, 30, 0, 0, time.UTC), "Europe/Berlin"),
			want:  []string{"20261024T023000", "20261026T023000"},
		},
		{
			name:  "a floating series up to a wall clock reading",
			lines: []string{"RRULE:FREQ=DAILY;UNTIL=20260306T090000"},
			start: provider.Floating(time.Date(2026, time.March, 4, 9, 0, 0, 0, time.UTC)),
			want:  []string{"20260304T090000", "20260305T090000", "20260306T090000"},
		},
		{
			name:  "a weekly rule on two days",
			lines: []string{"RRULE:FREQ=WEEKLY;BYDAY=MO,WE;COUNT=4"},
			want:  []string{"20260304T090000", "20260309T090000", "20260311T090000", "20260316T090000"},
		},
		{
			name:  "an excluded date drops one occurrence",
			lines: []string{"RRULE:FREQ=WEEKLY;COUNT=3", "EXDATE:20260311T090000"},
			want:  []string{"20260304T090000", "20260318T090000"},
		},
		{
			name:  "a monthly rule skips the months without that day",
			lines: []string{"RRULE:FREQ=MONTHLY;COUNT=4"},
			start: provider.Zoned(time.Date(2026, time.January, 31, 9, 0, 0, 0, time.UTC), "Europe/Berlin"),
			want:  []string{"20260131T090000", "20260331T090000", "20260531T090000", "20260731T090000"},
		},
		{
			name:  "a yearly rule",
			lines: []string{"RRULE:FREQ=YEARLY;COUNT=2"},
			to:    time.Date(2028, time.January, 1, 0, 0, 0, 0, time.UTC),
			want:  []string{"20260304T090000", "20270304T090000"},
		},
		{
			name:  "the window cuts the series short",
			lines: []string{"RRULE:FREQ=WEEKLY"},
			to:    time.Date(2026, time.March, 20, 0, 0, 0, 0, time.UTC),
			want:  []string{"20260304T090000", "20260311T090000", "20260318T090000"},
		},
		{
			name:  "the window hides the occurrences before it",
			lines: []string{"RRULE:FREQ=WEEKLY;COUNT=4"},
			from:  time.Date(2026, time.March, 15, 0, 0, 0, 0, time.UTC),
			want:  []string{"20260318T090000", "20260325T090000"},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			at := tt.start
			if at.IsZero() {
				at = start
			}
			begin, end := tt.from, tt.to
			if begin.IsZero() {
				begin = from
			}
			if end.IsZero() {
				end = to
			}

			parsed, err := parseRule(tt.lines)
			if err != nil {
				t.Fatalf("parse rule: %v", err)
			}

			got, err := parsed.occurrences(at, begin, end)
			if err != nil {
				t.Fatalf("expand: %v", err)
			}

			if len(got) != len(tt.want) {
				t.Fatalf("occurrences: got %v, want %v", stamps(got), tt.want)
			}
			for i, occurrence := range got {
				if stampKey(occurrence.Wall) != tt.want[i] {
					t.Fatalf("occurrence %d: got %s, want %s (all: %v)", i, stampKey(occurrence.Wall), tt.want[i], stamps(got))
				}
				if occurrence.Kind != at.Kind || occurrence.Zone != at.Zone {
					t.Fatalf("occurrence %d keeps %s in %q, want %s in %q", i, occurrence.Kind, occurrence.Zone, at.Kind, at.Zone)
				}
			}
		})
	}
}

func TestRule_occurrences_refusesASeriesItCannotReachTheWindowOf(t *testing.T) {
	t.Parallel()

	// A daily series starting three centuries before the window needs
	// more candidates than the generator produces. Returning the
	// occurrences found so far would copy a truncated series and report
	// nothing wrong.
	parsed, err := parseRule([]string{"RRULE:FREQ=DAILY"})
	if err != nil {
		t.Fatalf("parse rule: %v", err)
	}

	start := provider.Zoned(time.Date(1700, time.March, 4, 9, 0, 0, 0, time.UTC), "Europe/Berlin")
	from := time.Date(2026, time.January, 1, 0, 0, 0, 0, time.UTC)
	to := from.AddDate(0, 1, 0)

	if _, err := parsed.occurrences(start, from, to); !errors.Is(err, ErrUnsupportedRecurrence) {
		t.Fatalf("got %v, want %v", err, ErrUnsupportedRecurrence)
	}
}

func TestRule_occurrences_refusesASeriesLargerThanTheLimit(t *testing.T) {
	t.Parallel()

	parsed, err := parseRule([]string{"RRULE:FREQ=DAILY"})
	if err != nil {
		t.Fatalf("parse rule: %v", err)
	}

	start := provider.Zoned(time.Date(2026, time.March, 4, 9, 0, 0, 0, time.UTC), "Europe/Berlin")
	from := time.Date(2026, time.January, 1, 0, 0, 0, 0, time.UTC)
	to := from.AddDate(20, 0, 0)

	if _, err := parsed.occurrences(start, from, to); !errors.Is(err, ErrRecurrenceTooLarge) {
		t.Fatalf("got %v, want %v", err, ErrRecurrenceTooLarge)
	}
}

func TestRule_occurrences_refusesAZonedExclusionOnASeriesWithoutAZone(t *testing.T) {
	t.Parallel()

	// A floating or an all-day series has no zone to read the exclusion
	// in. Guessing one would drop the wrong occurrence or none at all.
	from := time.Date(2026, time.January, 1, 0, 0, 0, 0, time.UTC)
	to := time.Date(2026, time.December, 31, 0, 0, 0, 0, time.UTC)

	tests := []struct {
		name  string
		start provider.EventTime
	}{
		{name: "a floating series", start: provider.Floating(time.Date(2026, time.March, 4, 9, 0, 0, 0, time.UTC))},
		{name: "an all-day series", start: provider.Date(2026, time.March, 4)},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			parsed, err := parseRule([]string{"RRULE:FREQ=WEEKLY;COUNT=3", "EXDATE;TZID=Europe/Berlin:20260311T090000"})
			if err != nil {
				t.Fatalf("parse rule: %v", err)
			}

			if _, err := parsed.occurrences(tt.start, from, to); !errors.Is(err, ErrUnsupportedRecurrence) {
				t.Fatalf("got %v, want %v", err, ErrUnsupportedRecurrence)
			}
		})
	}
}

// stamps renders occurrences for a failure message.
func stamps(times []provider.EventTime) []string {
	out := make([]string, 0, len(times))
	for _, t := range times {
		out = append(out, stampKey(t.Wall))
	}

	return out
}
