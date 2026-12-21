// SPDX-License-Identifier: Elastic-2.0

package syncengine

import (
	"crypto/sha256"
	"encoding/binary"
	"strings"
	"time"

	"github.com/google/uuid"

	"github.com/ostendorf-cloud/calbridge/internal/connector"
	"github.com/ostendorf-cloud/calbridge/internal/projection"
)

// Map builds the copy of a source event for a connection. projection.Apply decides and builds
// it: it is the only path from a source event to a target, and a false means no copy. Only
// busy or free and the zone are set here, because they belong to the writer and not to the
// projection. Tentative and out of office events are busy, because Google has no such state and
// a copy has to read back as it was written. A blank title becomes the busy title, so a copy
// never shows an empty one.
func Map(c projection.Connection, e connector.Event) (connector.Copy, bool) {
	p, ok := projection.Apply(c, projection.Event{
		Title:       e.Title,
		Description: e.Description,
		Location:    e.Location,
		Start:       e.Start,
		End:         e.End,
		AllDay:      e.AllDay,
		TimeZone:    e.TimeZone,
		Private:     e.Private,
	})
	if !ok {
		return connector.Copy{}, false
	}
	out := connector.Copy{
		Title:       p.Title,
		Description: p.Description,
		Location:    p.Location,
		Start:       p.Start,
		End:         p.End,
		AllDay:      p.AllDay,
		TimeZone:    e.TimeZone,
		Busy:        connector.BusyBusy,
	}
	if e.AllDay {
		out.TimeZone = ""
	}
	if e.Busy == connector.BusyFree {
		out.Busy = connector.BusyFree
	}
	if strings.TrimSpace(out.Title) == "" {
		out.Title = projection.BusyTitle
	}
	return out, true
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
