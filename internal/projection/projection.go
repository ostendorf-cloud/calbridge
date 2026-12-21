// SPDX-License-Identifier: Elastic-2.0

// Package projection decides what a copy of a source event holds. It is pure: no database,
// no provider, no clock.
//
// The guarantee, recorded in decision 0007: a copy holds only the fields of its detail level.
// Every other field of the source event never reaches the target. [Project] is the only place
// that builds a [Copy], field by field from an allow-list, and [Copy] has no field of the type
// [Event]. The tests plant a canary string in every field of [Event] and fail when one shows up
// in a copy where its level does not allow it.
package projection

import "time"

// Level is how much of an event a copy shows. The values are those of connections.level in
// decision 0001.
type Level string

// The levels, from the least to the most.
const (
	LevelBusy    Level = "busy"
	LevelTitle   Level = "title"
	LevelDetails Level = "details"
)

// BusyTitle is the fixed title of a busy copy. No source text appears in a busy copy.
const BusyTitle = "Busy"

func (l Level) rank() int {
	switch l {
	case LevelBusy:
		return 1
	case LevelTitle:
		return 2
	case LevelDetails:
		return 3
	}
	return 0
}

// Valid reports whether l is one of the three levels.
func (l Level) Valid() bool { return l.rank() > 0 }

// Event is a source event in memory. Connectors fill it. Only Title, Description, Location,
// Start, End and AllDay can reach a copy. TimeZone and Private are read by the rules. The other
// fields are never copied: they exist so a connector can fill them and the tests can plant
// canaries in them.
type Event struct {
	Title       string
	Description string
	Location    string
	Start       time.Time
	End         time.Time
	AllDay      bool
	// TimeZone is the IANA name of the zone of the event. It is not copied.
	TimeZone string
	// Private is true when the source visibility is private or confidential.
	Private bool

	// Never copied.
	ID                 string
	ICalUID            string
	RecurringEventID   string
	Organizer          string
	Attendees          []string
	Categories         []string
	ExtendedProperties map[string]string
	URL                string
	ConferenceLink     string
	Attachments        []string
	Color              string
}

// Copy is what the target gets. It has exactly these fields and holds no reference into the
// source event.
type Copy struct {
	Title       string
	Description string
	Location    string
	Start       time.Time
	End         time.Time
	AllDay      bool
}

// Project builds the copy of e for a level. Busy holds the fixed title and the times. Title adds
// the title of the event. Details adds the description and the location. An unknown level gives
// the busy copy.
func Project(level Level, e Event) Copy {
	c := Copy{
		Title:  BusyTitle,
		Start:  e.Start.UTC(),
		End:    e.End.UTC(),
		AllDay: e.AllDay,
	}
	switch level {
	case LevelBusy:
		// The busy copy is the default.
	case LevelTitle:
		c.Title = e.Title
	case LevelDetails:
		c.Title = e.Title
		c.Description = e.Description
		c.Location = e.Location
	}
	return c
}
