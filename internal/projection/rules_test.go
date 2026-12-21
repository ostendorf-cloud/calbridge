// SPDX-License-Identifier: Elastic-2.0

package projection_test

import (
	"errors"
	"testing"
	"time"

	"github.com/google/go-cmp/cmp"

	"github.com/ostendorf-cloud/calbridge/internal/projection"
)

func at(tz string, y int, m time.Month, d, h, minute int) time.Time {
	loc, err := time.LoadLocation(tz)
	if err != nil {
		panic(err)
	}
	return time.Date(y, m, d, h, minute, 0, 0, loc)
}

func ev(mod func(*projection.Event)) projection.Event {
	e := projection.Event{Title: "Team sync", Start: t0, End: t1} // a Wednesday
	if mod != nil {
		mod(&e)
	}
	return e
}

func conn(level, ceiling projection.Level, rules ...projection.Rule) projection.Connection {
	return projection.Connection{Level: level, MaxLevel: ceiling, Rules: rules}
}

func word(w string, a projection.Action) projection.Rule {
	return projection.Rule{Match: projection.Match{TitleWord: w}, Action: a}
}

func TestDecide(t *testing.T) {
	t.Parallel()
	const L, T, D = projection.LevelBusy, projection.LevelTitle, projection.LevelDetails
	skipPrivate := projection.Rule{Match: projection.Match{Private: true}, Action: projection.ActionSkip}
	skipAllDay := projection.Rule{Match: projection.Match{AllDay: true}, Action: projection.ActionSkip}
	skipWeekend := projection.Rule{Match: projection.Match{Weekend: true}, Action: projection.ActionSkip}
	tests := []struct {
		name   string
		c      projection.Connection
		e      projection.Event
		want   projection.Level
		wantOK bool
	}{
		{"no rules", conn(T, ""), ev(nil), T, true},
		{"private skip", conn(T, "", skipPrivate), ev(func(e *projection.Event) { e.Private = true }), "", false},
		{"private rule, public event", conn(T, "", skipPrivate), ev(nil), T, true},
		{"all-day skip", conn(T, "", skipAllDay), ev(func(e *projection.Event) { e.AllDay = true }), "", false},
		{"weekend skip, Saturday", conn(T, "", skipWeekend), ev(func(e *projection.Event) {
			e.Start = time.Date(2026, 3, 7, 10, 0, 0, 0, time.UTC)
		}), "", false},
		{"weekend skip, Sunday", conn(T, "", skipWeekend), ev(func(e *projection.Event) {
			e.Start = time.Date(2026, 3, 8, 10, 0, 0, 0, time.UTC)
		}), "", false},
		{"weekday kept", conn(T, "", skipWeekend), ev(nil), T, true},
		{"Sunday UTC is Monday in Berlin", conn(T, "", skipWeekend), ev(func(e *projection.Event) {
			e.Start = at("UTC", 2026, 3, 8, 23, 30)
			e.TimeZone = "Europe/Berlin"
		}), T, true},
		{"Friday UTC is Saturday in Berlin", conn(T, "", skipWeekend), ev(func(e *projection.Event) {
			e.Start = at("UTC", 2026, 3, 6, 23, 30)
			e.TimeZone = "Europe/Berlin"
		}), "", false},
		{"unknown zone falls back to UTC", conn(T, "", skipWeekend), ev(func(e *projection.Event) {
			e.Start = at("UTC", 2026, 3, 8, 23, 30)
			e.TimeZone = "Nowhere/Land"
		}), "", false},
		{"word lowers to busy", conn(D, "", word("sync", projection.ActionBusy)), ev(nil), L, true},
		{"word raises", conn(T, D, word("sync", projection.ActionDetails)), ev(nil), D, true},
		{"raise capped by max level", conn(L, T, word("sync", projection.ActionTitle)), ev(nil), T, true},
		{"lower and raise: lower wins", conn(T, D, word("sync", projection.ActionDetails), word("team", projection.ActionBusy)), ev(nil), L, true},
		{"lowest lowering wins", conn(D, "", word("sync", projection.ActionTitle), word("team", projection.ActionBusy)), ev(nil), L, true},
		{"highest raise wins", conn(L, D, word("sync", projection.ActionTitle), word("team", projection.ActionDetails)), ev(nil), D, true},
		{"skip beats raise", conn(T, D, word("sync", projection.ActionDetails), skipAllDay), ev(func(e *projection.Event) { e.AllDay = true }), "", false},
		{"skip beats lower", conn(T, "", word("sync", projection.ActionBusy), skipPrivate), ev(func(e *projection.Event) { e.Private = true }), "", false},
		{"raise does not apply to private", conn(T, D, word("sync", projection.ActionDetails)), ev(func(e *projection.Event) { e.Private = true }), L, true},
		{"private is busy at title", conn(T, ""), ev(func(e *projection.Event) { e.Private = true }), L, true},
		{"private is busy at details", conn(D, ""), ev(func(e *projection.Event) { e.Private = true }), L, true},
		{"all-day Saturday in New York is a weekend", conn(T, "", skipWeekend), ev(func(e *projection.Event) {
			e.AllDay, e.TimeZone = true, "America/New_York"
			e.Start = time.Date(2026, 3, 7, 0, 0, 0, 0, time.UTC)
		}), "", false},
		{"all-day Monday in New York is kept", conn(T, "", skipWeekend), ev(func(e *projection.Event) {
			e.AllDay, e.TimeZone = true, "America/New_York"
			e.Start = time.Date(2026, 3, 9, 0, 0, 0, 0, time.UTC)
		}), T, true},
		{"all-day Sunday in Berlin is a weekend", conn(T, "", skipWeekend), ev(func(e *projection.Event) {
			e.AllDay, e.TimeZone = true, "Europe/Berlin"
			e.Start = time.Date(2026, 3, 8, 0, 0, 0, 0, time.UTC)
		}), "", false},
		{"word matches whole word, any case", conn(D, "", word("lunch", projection.ActionBusy)), ev(func(e *projection.Event) { e.Title = "Lunch break" }), L, true},
		{"word in upper case", conn(D, "", word("LUNCH", projection.ActionBusy)), ev(func(e *projection.Event) { e.Title = "team-lunch!" }), L, true},
		{"word is not a prefix", conn(D, "", word("lunch", projection.ActionBusy)), ev(func(e *projection.Event) { e.Title = "Lunchroom" }), D, true},
		{
			"all conditions must hold", conn(T, "", projection.Rule{Match: projection.Match{AllDay: true, Private: true}, Action: projection.ActionSkip}),
			ev(func(e *projection.Event) { e.AllDay = true }), T, true,
		},
		{"invalid connection skips", conn("x", ""), ev(nil), "", false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			got, ok := projection.Decide(tt.c, tt.e)
			if got != tt.want || ok != tt.wantOK {
				t.Errorf("Decide = %q, %v; want %q, %v", got, ok, tt.want, tt.wantOK)
			}
		})
	}
}

func TestValidate(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name string
		c    projection.Connection
		want error
	}{
		{"valid, no rules", conn(projection.LevelTitle, ""), nil},
		{"valid, max above", conn(projection.LevelBusy, projection.LevelDetails, word("a", projection.ActionDetails)), nil},
		{"valid, skip", conn(projection.LevelTitle, "", projection.Rule{Match: projection.Match{Weekend: true}, Action: projection.ActionSkip}), nil},
		{"valid, lowering without a word", conn(projection.LevelTitle, "", projection.Rule{Match: projection.Match{Private: true}, Action: projection.ActionBusy}), nil},
		{"unknown level", conn("x", ""), projection.ErrLevel},
		{"empty level", conn("", ""), projection.ErrLevel},
		{"unknown max level", conn(projection.LevelTitle, "x"), projection.ErrLevel},
		{"max below level", conn(projection.LevelDetails, projection.LevelTitle), projection.ErrLevel},
		{"unknown action", conn(projection.LevelTitle, "", word("a", "zap")), projection.ErrRule},
		{"empty match", conn(projection.LevelTitle, "", projection.Rule{Action: projection.ActionSkip}), projection.ErrRule},
		{"raise without word", conn(projection.LevelBusy, projection.LevelDetails, projection.Rule{Match: projection.Match{AllDay: true}, Action: projection.ActionDetails}), projection.ErrRule},
		{"raise above max", conn(projection.LevelBusy, projection.LevelTitle, word("a", projection.ActionDetails)), projection.ErrRule},
		{"raise above level without max", conn(projection.LevelBusy, "", word("a", projection.ActionTitle)), projection.ErrRule},
		{"word with space", conn(projection.LevelTitle, "", word("a b", projection.ActionSkip)), projection.ErrRule},
		{"word with punctuation", conn(projection.LevelTitle, "", word("a-b", projection.ActionSkip)), projection.ErrRule},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			err := tt.c.Validate()
			if !errors.Is(err, tt.want) || (tt.want == nil) != (err == nil) {
				t.Errorf("Validate = %v, want %v", err, tt.want)
			}
		})
	}
}

func TestApply(t *testing.T) {
	t.Parallel()
	c := conn(projection.LevelDetails, "", word("sync", projection.ActionTitle))
	e := fullEvent()
	e.Title = "Team sync"
	got, ok := projection.Apply(c, e)
	if !ok {
		t.Fatal("Apply skipped")
	}
	if d := cmp.Diff(projection.Project(projection.LevelTitle, e), got); d != "" {
		t.Error(d)
	}
	skip := conn(projection.LevelDetails, "", word("sync", projection.ActionSkip))
	if _, ok := projection.Apply(skip, e); ok {
		t.Error("Apply wrote a copy for a skipped event")
	}
}
