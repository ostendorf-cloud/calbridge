// SPDX-License-Identifier: Elastic-2.0

package projection_test

import (
	"encoding/json"
	"fmt"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/google/go-cmp/cmp"

	"github.com/ostendorf-cloud/calbridge/internal/projection"
)

var (
	t0 = time.Date(2026, 3, 4, 9, 0, 0, 0, time.UTC)
	t1 = t0.Add(time.Hour)
)

func fullEvent() projection.Event {
	return projection.Event{
		Title: "Dentist", Description: "Root canal", Location: "Main Street 1",
		Start: t0, End: t1, TimeZone: "Europe/Berlin",
		ID: "id-1", ICalUID: "uid-1", RecurringEventID: "rec-1", Organizer: "o@example.test",
		Attendees: []string{"a@example.test"}, Categories: []string{"health"},
		ExtendedProperties: map[string]string{"k": "v"}, URL: "https://example.test/e",
		ConferenceLink: "https://meet.example.test/x", Attachments: []string{"file.pdf"}, Color: "red",
	}
}

func TestProject(t *testing.T) {
	t.Parallel()
	allDay := fullEvent()
	allDay.AllDay = true
	allDay.Start = time.Date(2026, 3, 4, 0, 0, 0, 0, time.UTC)
	allDay.End = allDay.Start.AddDate(0, 0, 1)
	tests := []struct {
		name  string
		level projection.Level
		event projection.Event
		want  projection.Copy
	}{
		{"busy", projection.LevelBusy, fullEvent(), projection.Copy{Title: "Busy", Start: t0, End: t1}},
		{"title", projection.LevelTitle, fullEvent(), projection.Copy{Title: "Dentist", Start: t0, End: t1}},
		{"details", projection.LevelDetails, fullEvent(), projection.Copy{
			Title: "Dentist", Description: "Root canal", Location: "Main Street 1", Start: t0, End: t1,
		}},
		{"unknown level is busy", projection.Level("x"), fullEvent(), projection.Copy{Title: "Busy", Start: t0, End: t1}},
		{"empty level is busy", projection.Level(""), fullEvent(), projection.Copy{Title: "Busy", Start: t0, End: t1}},
		{"all day", projection.LevelTitle, allDay, projection.Copy{
			Title: "Dentist", Start: allDay.Start, End: allDay.End, AllDay: true,
		}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			if d := cmp.Diff(tt.want, projection.Project(tt.level, tt.event)); d != "" {
				t.Error(d)
			}
		})
	}
}

// canaryEvent fills every field of Event by reflection and returns the canary of each string
// field, keyed by field name.
func canaryEvent(t *testing.T) (projection.Event, map[string][]string) {
	t.Helper()
	var e projection.Event
	canaries := map[string][]string{}
	v := reflect.ValueOf(&e).Elem()
	for i := 0; i < v.NumField(); i++ {
		f, name := v.Field(i), v.Type().Field(i).Name
		c := func(suffix string) string {
			s := fmt.Sprintf("canary-%s%s-7f3a", name, suffix)
			canaries[name] = append(canaries[name], s)
			return s
		}
		switch {
		case f.Kind() == reflect.String:
			f.SetString(c(""))
		case f.Kind() == reflect.Bool:
			f.SetBool(true)
		case f.Type() == reflect.TypeOf(time.Time{}):
			f.Set(reflect.ValueOf(t0))
		case f.Kind() == reflect.Slice && f.Type().Elem().Kind() == reflect.String:
			f.Set(reflect.ValueOf([]string{c("-0"), c("-1")}))
		case f.Kind() == reflect.Map && f.Type().Key().Kind() == reflect.String && f.Type().Elem().Kind() == reflect.String:
			f.Set(reflect.ValueOf(map[string]string{c("-key"): c("-value")}))
		default:
			t.Fatalf("Event.%s has the type %s, which the canary test cannot fill", name, f.Type())
		}
	}
	return e, canaries
}

func TestProjectCanary(t *testing.T) {
	t.Parallel()
	allowed := map[projection.Level][]string{
		projection.LevelBusy:    nil,
		projection.LevelTitle:   {"Title"},
		projection.LevelDetails: {"Title", "Description", "Location"},
	}
	for level, fields := range allowed {
		t.Run(string(level), func(t *testing.T) {
			t.Parallel()
			e, canaries := canaryEvent(t)
			c := projection.Project(level, e)
			j, err := json.Marshal(c)
			if err != nil {
				t.Fatal(err)
			}
			out := string(j) + "\n" + fmt.Sprintf("%#v", c)
			for name, list := range canaries {
				want := false
				for _, f := range fields {
					want = want || f == name
				}
				for _, s := range list {
					if got := strings.Contains(out, s); got != want {
						t.Errorf("level %s: canary of Event.%s present = %v, want %v", level, name, got, want)
					}
				}
			}
		})
	}
}

func TestCopyFields(t *testing.T) {
	t.Parallel()
	var got []string
	typ := reflect.TypeOf(projection.Copy{})
	for i := 0; i < typ.NumField(); i++ {
		got = append(got, typ.Field(i).Name)
	}
	want := []string{"Title", "Description", "Location", "Start", "End", "AllDay"}
	if d := cmp.Diff(want, got); d != "" {
		t.Errorf("Copy fields changed: revisit the allow-list in Project and decision 0007\n%s", d)
	}
}

func FuzzProject(f *testing.F) {
	f.Add("Dentist", "Root canal", "Main Street 1", "o@example.test")
	f.Add("", "", "", "")
	f.Add("a b", "ünï", "\x00", "x")
	f.Fuzz(func(t *testing.T, title, desc, loc, other string) {
		const prefix = "canary-never-"
		never := prefix + other
		e := projection.Event{
			Title: "t:" + title, Description: "d:" + desc, Location: "l:" + loc,
			Start: t0, End: t1,
			ID: never, ICalUID: never, RecurringEventID: never, Organizer: never,
			Attendees: []string{never}, Categories: []string{never},
			ExtendedProperties: map[string]string{never: never}, URL: never,
			ConferenceLink: never, Attachments: []string{never}, Color: never, TimeZone: never,
		}
		for _, level := range []projection.Level{projection.LevelBusy, projection.LevelTitle, projection.LevelDetails, "x"} {
			want := projection.Copy{Title: projection.BusyTitle, Start: t0, End: t1}
			switch level {
			case projection.LevelBusy:
				// The busy copy is the default.
			case projection.LevelTitle:
				want.Title = e.Title
			case projection.LevelDetails:
				want.Title, want.Description, want.Location = e.Title, e.Description, e.Location
			}
			got := projection.Project(level, e)
			if d := cmp.Diff(want, got); d != "" {
				t.Fatalf("level %q: %s", level, d)
			}
			j, err := json.Marshal(got)
			if err != nil {
				t.Fatal(err)
			}
			if strings.Contains(string(j), prefix) {
				t.Fatalf("level %q: a never-copied field reached the copy: %s", level, j)
			}
		}
	})
}
