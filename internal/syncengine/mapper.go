// SPDX-License-Identifier: Elastic-2.0

package syncengine

import (
	"crypto/sha256"
	"encoding/binary"
	"strings"
	"time"

	"github.com/google/uuid"

	"github.com/ostendorf-cloud/calbridge/internal/connector"
)

// BusyTitle is the title of a copy that shows no title.
const BusyTitle = "Busy"

// Map maps a source event to the copy by the level of the connection. A copy never has
// attendees, reminders or attachments: Copy has no field for them.
//
//   - busy keeps the times and busy or free, with the title "Busy".
//   - title adds the title.
//   - details adds the description and the location.
//
// An event marked private shows as busy, whatever the level: the person said it is not for
// others. A copy is busy or free. Tentative and out of office events are busy, because Google
// has no such state and a copy has to read back as it was written.
func Map(level Level, e connector.Event) connector.Copy {
	c := connector.Copy{
		Start:    e.Start.UTC(),
		End:      e.End.UTC(),
		AllDay:   e.AllDay,
		TimeZone: e.TimeZone,
		Busy:     connector.BusyBusy,
		Title:    BusyTitle,
	}
	if e.AllDay {
		c.TimeZone = ""
	}
	if e.Busy == connector.BusyFree {
		c.Busy = connector.BusyFree
	}
	if e.Private {
		return c
	}
	switch level {
	case LevelDetails:
		c.Description = e.Description
		c.Location = e.Location
		fallthrough
	case LevelTitle:
		if strings.TrimSpace(e.Title) != "" {
			c.Title = e.Title
		}
	case LevelBusy:
	}
	return c
}

// copyOf reads the fields of an event of a target calendar the way a copy has them.
func copyOf(e connector.Event) connector.Copy {
	c := connector.Copy{
		Start:       e.Start.UTC(),
		End:         e.End.UTC(),
		AllDay:      e.AllDay,
		TimeZone:    e.TimeZone,
		Busy:        connector.BusyBusy,
		Title:       e.Title,
		Description: e.Description,
		Location:    e.Location,
	}
	if e.Busy == connector.BusyFree {
		c.Busy = connector.BusyFree
	}
	return c
}

// ContentHash is the SHA-256 of the copy ID followed by a fixed-order encoding of the mapped
// fields. The copy ID is a salt: the hash holds no plain text and cannot be compared across
// copies. The zone is not part of it. A provider may give a zone back in another name, and the
// instants carry the time.
func ContentHash(copyID uuid.UUID, c connector.Copy) []byte {
	h := sha256.New()
	h.Write(copyID[:])
	field := func(s string) {
		var n [8]byte
		binary.BigEndian.PutUint64(n[:], uint64(len(s)))
		h.Write(n[:])
		h.Write([]byte(s))
	}
	if c.AllDay {
		field("date")
		field(c.Start.UTC().Format(time.DateOnly))
		field(c.End.UTC().Format(time.DateOnly))
	} else {
		field("time")
		field(c.Start.UTC().Format(time.RFC3339))
		field(c.End.UTC().Format(time.RFC3339))
	}
	field(string(c.Busy))
	field(text(c.Title))
	field(text(c.Description))
	field(text(c.Location))
	return h.Sum(nil)
}

// text makes a text comparable with what a provider gives back: line ends and the space around
// it can change on the way.
func text(s string) string {
	return strings.TrimSpace(strings.ReplaceAll(s, "\r\n", "\n"))
}
