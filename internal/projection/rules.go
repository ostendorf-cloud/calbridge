// SPDX-License-Identifier: Elastic-2.0

package projection

import (
	"errors"
	"fmt"
	"strings"
	"time"
	"unicode"

	// The zone database comes with the binary, so the weekday of an event does not depend on
	// the host.
	_ "time/tzdata"
)

// Errors of [Connection.Validate]. Each is wrapped with the position of the rule.
var (
	ErrLevel = errors.New("invalid level")
	ErrRule  = errors.New("invalid rule")
)

// Action is what a matching rule does. The values are those of connection_rules.action in
// decision 0001.
type Action string

// The actions.
const (
	ActionSkip    Action = "skip"
	ActionBusy    Action = "busy"
	ActionTitle   Action = "title"
	ActionDetails Action = "details"
)

func (a Action) level() (Level, bool) {
	switch a {
	case ActionSkip:
		return "", false
	case ActionBusy:
		return LevelBusy, true
	case ActionTitle:
		return LevelTitle, true
	case ActionDetails:
		return LevelDetails, true
	}
	return "", false
}

// Match holds the conditions of a rule. Every set condition must hold.
type Match struct {
	Private bool `json:"private,omitempty"`
	AllDay  bool `json:"all_day,omitempty"`
	Weekend bool `json:"weekend,omitempty"`
	// TitleWord matches a whole word of the title, ignoring case.
	TitleWord string `json:"title_word,omitempty"`
}

func (m Match) empty() bool {
	return !m.Private && !m.AllDay && !m.Weekend && m.TitleWord == ""
}

// Rule is one per-event rule of a connection.
type Rule struct {
	Match  Match
	Action Action
}

// Connection is the part of a connection that decides a copy. Rules are in position order.
type Connection struct {
	Level Level
	// MaxLevel is the ceiling that a raising rule cannot pass. Empty means Level.
	MaxLevel Level
	Rules    []Rule
}

func (c Connection) max() Level {
	if c.MaxLevel == "" {
		return c.Level
	}
	return c.MaxLevel
}

func isSeparator(r rune) bool { return !unicode.IsLetter(r) && !unicode.IsDigit(r) }

// Validate reports why a connection cannot be used. Callers validate when they save.
func (c Connection) Validate() error {
	if !c.Level.Valid() {
		return fmt.Errorf("%w: level %q", ErrLevel, c.Level)
	}
	ceiling := c.max()
	if !ceiling.Valid() {
		return fmt.Errorf("%w: max level %q", ErrLevel, c.MaxLevel)
	}
	if ceiling.rank() < c.Level.rank() {
		return fmt.Errorf("%w: max level %q is below level %q", ErrLevel, ceiling, c.Level)
	}
	for i, r := range c.Rules {
		if r.Match.empty() {
			return fmt.Errorf("%w: rule %d has no condition", ErrRule, i)
		}
		if w := r.Match.TitleWord; w != "" && strings.IndexFunc(w, isSeparator) >= 0 {
			return fmt.Errorf("%w: rule %d: the title word must be one word", ErrRule, i)
		}
		if r.Action == ActionSkip {
			continue
		}
		l, ok := r.Action.level()
		if !ok {
			return fmt.Errorf("%w: rule %d has action %q", ErrRule, i, r.Action)
		}
		if l.rank() > c.Level.rank() {
			if r.Match.TitleWord == "" {
				return fmt.Errorf("%w: rule %d raises the level without a title word", ErrRule, i)
			}
			if l.rank() > ceiling.rank() {
				return fmt.Errorf("%w: rule %d raises above the max level", ErrRule, i)
			}
		}
	}
	return nil
}

func (m Match) matches(e Event) bool {
	if m.Private && !e.Private {
		return false
	}
	if m.AllDay && !e.AllDay {
		return false
	}
	if m.Weekend && !isWeekend(e) {
		return false
	}
	if m.TitleWord != "" && !hasWord(e.Title, m.TitleWord) {
		return false
	}
	return true
}

func isWeekend(e Event) bool {
	loc := time.UTC
	if e.TimeZone != "" {
		if l, err := time.LoadLocation(e.TimeZone); err == nil {
			loc = l
		}
	}
	start := e.Start.In(loc)
	if e.AllDay {
		// A connector gives the date of an all-day event as midnight UTC. A zone west of
		// UTC would move it to the day before.
		start = e.Start.UTC()
	}
	d := start.Weekday()
	return d == time.Saturday || d == time.Sunday
}

func hasWord(title, word string) bool {
	for _, part := range strings.FieldsFunc(title, isSeparator) {
		if strings.EqualFold(part, word) {
			return true
		}
	}
	return false
}

// Decide returns the level of the copy of e, or false when no copy is written. The order: a
// matching skip wins; else the lowest matching lowering rule; else the highest matching raising
// rule, capped at MaxLevel; else Level. A private event is busy whatever the result. An invalid connection
// skips.
func Decide(c Connection, e Event) (Level, bool) {
	if c.Validate() != nil {
		return "", false
	}
	lowest := Level("")
	highest := Level("")
	for _, r := range c.Rules {
		if !r.Match.matches(e) {
			continue
		}
		if r.Action == ActionSkip {
			return "", false
		}
		l, _ := r.Action.level()
		switch {
		case l.rank() < c.Level.rank():
			if lowest == "" || l.rank() < lowest.rank() {
				lowest = l
			}
		case l.rank() > c.Level.rank():
			if l.rank() > highest.rank() {
				highest = l
			}
		}
	}
	level := c.Level
	switch {
	case lowest != "":
		level = lowest
	case highest != "":
		level = highest
		if level.rank() > c.max().rank() {
			level = c.max()
		}
	}
	// An event marked private shows as busy at every level (decision 0006).
	if e.Private {
		level = LevelBusy
	}
	return level, true
}

// Apply decides and projects: the copy to write, or false for no copy.
func Apply(c Connection, e Event) (Copy, bool) {
	l, ok := Decide(c, e)
	if !ok {
		return Copy{}, false
	}
	return Project(l, e), true
}
