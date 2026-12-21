// SPDX-License-Identifier: Elastic-2.0

package icloud

import (
	"bytes"
	"errors"
	"slices"
	"strings"
	"time"

	"github.com/emersion/go-ical"
	"github.com/teambition/rrule-go"

	"github.com/ostendorf-cloud/calbridge/internal/connector"
)

// MarkerProperty is the property of a VEVENT that holds the copy ID of decision 0002. It is a
// constant of calbridge: never change it, or copies lose their marker.
const MarkerProperty = "X-CALBRIDGE-COPY-ID"

// The bounds of the expansion of one series. A calendar can be shared by anyone, so a rule that
// would take very long, like every second since 2010, ends the expansion of that event: the event is
// left out.
const (
	maxOccurrences = 2000
	maxSteps       = 200000
)

// Level is how much of an event a copy shows.
type Level string

// The levels of a connection.
const (
	// LevelBusy is a block that says busy and nothing else.
	LevelBusy Level = "busy"
	// LevelTitle adds the title.
	LevelTitle Level = "title"
	// LevelDetails adds the location and the description. Attendees are never copied.
	LevelDetails Level = "details"
)

// busyTitle is the title of a copy at the level busy.
const busyTitle = "Busy"

// parseCalendar reads the events of one calendar object into occurrences inside the window. The
// result lives in memory only. href is the ID of the resource: it is the SeriesID of every
// event, and the ID of an event that does not recur. recurring reports whether the resource
// holds a series, so the caller knows to drop the stale occurrences of it.
func parseCalendar(href, data string, w connector.Window) (events []connector.Event, recurring bool, err error) {
	cal, err := ical.NewDecoder(strings.NewReader(data)).Decode()
	if err != nil {
		return nil, false, errors.New("icloud: not an iCalendar object")
	}
	zones := newZones(cal)

	type group struct {
		master    *ical.Component
		overrides []*ical.Component
	}
	var order []string
	groups := map[string]*group{}
	for _, c := range cal.Children {
		if c.Name != ical.CompEvent {
			continue
		}
		uid, _ := c.Props.Text(ical.PropUID)
		g := groups[uid]
		if g == nil {
			g = &group{}
			groups[uid] = g
			order = append(order, uid)
		}
		if c.Props.Get(ical.PropRecurrenceID) != nil {
			g.overrides = append(g.overrides, c)
		} else if g.master == nil {
			g.master = c
		}
	}

	for _, uid := range order {
		g := groups[uid]
		if g.master != nil && (g.master.Props.Get(ical.PropRecurrenceRule) != nil || g.master.Props.Get(ical.PropRecurrenceDates) != nil) {
			recurring = true
		}
		if len(g.overrides) > 0 {
			recurring = true
		}
		evs, err := expand(href, g.master, g.overrides, zones, w)
		if err != nil {
			// One event that cannot be read does not stop the others.
			continue
		}
		events = append(events, evs...)
	}
	return events, recurring, nil
}

func expand(href string, master *ical.Component, overrides []*ical.Component, zones *zones, w connector.Window) ([]connector.Event, error) {
	byID := map[int64]*ical.Component{}
	for _, o := range overrides {
		t, _, err := zones.propTime(o.Props.Get(ical.PropRecurrenceID))
		if err != nil {
			continue
		}
		byID[t.Unix()] = o
	}

	var out []connector.Event
	emit := func(c *ical.Component, occurrence bool, recurrenceStart time.Time) error {
		ev, err := zones.event(c, href)
		if err != nil {
			return err
		}
		if occurrence {
			ev.ID = href + "#" + recurrenceStart.UTC().Format(time.RFC3339)
		}
		if inWindow(ev, w) {
			out = append(out, ev)
		}
		return nil
	}

	if master == nil {
		for _, o := range overrides {
			rid, _, err := zones.propTime(o.Props.Get(ical.PropRecurrenceID))
			if err != nil {
				continue
			}
			if err := emit(o, true, rid); err != nil {
				return nil, err
			}
		}
		return out, nil
	}

	roption, err := master.Props.RecurrenceRule()
	if err != nil {
		return nil, err
	}
	rdates := master.Props.Values(ical.PropRecurrenceDates)
	if roption == nil && len(rdates) == 0 {
		if err := emit(master, false, time.Time{}); err != nil {
			return nil, err
		}
		for _, o := range overrides {
			rid, _, err := zones.propTime(o.Props.Get(ical.PropRecurrenceID))
			if err == nil {
				_ = emit(o, true, rid)
			}
		}
		return out, nil
	}

	start, allDay, err := zones.propTime(master.Props.Get(ical.PropDateTimeStart))
	if err != nil {
		return nil, err
	}
	_ = allDay
	end, err := zones.endTime(master, start)
	if err != nil {
		return nil, err
	}
	dur := end.Sub(start)

	set := rrule.Set{}
	if roption != nil {
		roption.Dtstart = start
		rule, err := rrule.NewRRule(*roption)
		if err != nil {
			return nil, err
		}
		set.RRule(rule)
	}
	set.DTStart(start)
	for _, p := range rdates {
		for _, v := range splitValues(p.Value) {
			if t, err := zones.parseValue(&p, v); err == nil {
				set.RDate(t)
			}
		}
	}
	for _, p := range master.Props.Values(ical.PropExceptionDates) {
		for _, v := range splitValues(p.Value) {
			if t, err := zones.parseValue(&p, v); err == nil {
				set.ExDate(t)
			}
		}
	}

	from := w.Start.Add(-dur - 24*time.Hour)
	occ, err := occurrences(&set, from, w.End)
	if err != nil {
		return nil, err
	}
	// An RDATE-only set has its DTSTART as the first occurrence.
	if roption == nil && !slices.ContainsFunc(occ, start.Equal) && !start.Before(from) && start.Before(w.End) {
		occ = append(occ, start)
	}
	used := map[int64]bool{}
	for _, s := range occ {
		if o, ok := byID[s.Unix()]; ok {
			used[s.Unix()] = true
			if err := emit(o, true, s); err != nil {
				continue
			}
			continue
		}
		ev, err := zones.event(master, href)
		if err != nil {
			return nil, err
		}
		ev.ID = href + "#" + s.UTC().Format(time.RFC3339)
		ev.Start, ev.End = s.UTC(), s.Add(dur).UTC()
		if inWindow(ev, w) {
			out = append(out, ev)
		}
	}
	// An override that moved an occurrence into the window has no occurrence of the rule.
	for key, o := range byID {
		if used[key] {
			continue
		}
		rid := time.Unix(key, 0).UTC()
		_ = emit(o, true, rid)
	}
	return out, nil
}

// occurrences returns the starts of a set between from and to, both included. It stops after
// maxOccurrences starts, and fails after maxSteps steps of the rule.
func occurrences(set *rrule.Set, from, to time.Time) ([]time.Time, error) {
	next := set.Iterator()
	var out []time.Time
	for steps := 0; ; steps++ {
		if steps > maxSteps {
			return nil, errors.New("icloud: the rule takes too many steps")
		}
		t, ok := next()
		if !ok || t.After(to) {
			return out, nil
		}
		if t.Before(from) {
			continue
		}
		out = append(out, t)
		if len(out) >= maxOccurrences {
			return out, nil
		}
	}
}

func inWindow(ev connector.Event, w connector.Window) bool {
	if ev.End.Equal(ev.Start) {
		return !ev.Start.Before(w.Start) && ev.Start.Before(w.End)
	}
	return ev.End.After(w.Start) && ev.Start.Before(w.End)
}

func splitValues(v string) []string {
	var out []string
	for _, s := range strings.Split(v, ",") {
		if s = strings.TrimSpace(s); s != "" {
			out = append(out, s)
		}
	}
	return out
}

// zones resolves the TZID of a property: an IANA name, or the VTIMEZONE of the object.
type zones struct {
	defined map[string]*ical.Component
	cache   map[string]*time.Location
}

func newZones(cal *ical.Calendar) *zones {
	z := &zones{defined: map[string]*ical.Component{}, cache: map[string]*time.Location{}}
	for _, c := range cal.Children {
		if c.Name == ical.CompTimezone {
			if id, err := c.Props.Text(ical.PropTimezoneID); err == nil && id != "" {
				z.defined[id] = c
			}
		}
	}
	return z
}

// location returns the zone of a TZID and its IANA name when it has one. A TZID that is not an
// IANA name takes the IANA name of X-LIC-LOCATION, or the offset of its newest observance. A
// TZID the object does not define counts as UTC.
func (z *zones) location(tzid string) (*time.Location, string) {
	if loc, ok := z.cache[tzid]; ok {
		return loc, ianaName(loc)
	}
	loc := z.resolve(tzid)
	z.cache[tzid] = loc
	return loc, ianaName(loc)
}

func ianaName(loc *time.Location) string {
	if loc == nil || loc == time.UTC || strings.HasPrefix(loc.String(), "calbridge:") {
		return ""
	}
	return loc.String()
}

func (z *zones) resolve(tzid string) *time.Location {
	if loc, err := time.LoadLocation(tzid); err == nil && tzid != "" && tzid != "Local" {
		return loc
	}
	def := z.defined[tzid]
	if def == nil {
		return time.UTC
	}
	if p := def.Props.Get("X-LIC-LOCATION"); p != nil {
		if loc, err := time.LoadLocation(strings.TrimSpace(p.Value)); err == nil {
			return loc
		}
	}
	// The offset of the observance that starts last.
	var best *ical.Component
	var bestStart string
	for _, c := range def.Children {
		if c.Name != ical.CompTimezoneStandard && c.Name != ical.CompTimezoneDaylight {
			continue
		}
		var s string
		if p := c.Props.Get(ical.PropDateTimeStart); p != nil {
			s = p.Value
		}
		if best == nil || s > bestStart {
			best, bestStart = c, s
		}
	}
	if best == nil {
		return time.UTC
	}
	p := best.Props.Get(ical.PropTimezoneOffsetTo)
	if p == nil {
		return time.UTC
	}
	secs, ok := parseOffset(p.Value)
	if !ok {
		return time.UTC
	}
	return time.FixedZone("calbridge:"+tzid, secs)
}

func parseOffset(s string) (int, bool) {
	s = strings.TrimSpace(s)
	if len(s) != 5 && len(s) != 7 || (s[0] != '+' && s[0] != '-') {
		return 0, false
	}
	num := func(a string) (int, bool) {
		n := 0
		for _, c := range a {
			if c < '0' || c > '9' {
				return 0, false
			}
			n = n*10 + int(c-'0')
		}
		return n, true
	}
	h, ok1 := num(s[1:3])
	m, ok2 := num(s[3:5])
	sec := 0
	ok3 := true
	if len(s) == 7 {
		sec, ok3 = num(s[5:7])
	}
	if !ok1 || !ok2 || !ok3 {
		return 0, false
	}
	total := h*3600 + m*60 + sec
	if s[0] == '-' {
		total = -total
	}
	return total, true
}

// propTime reads a DATE or DATE-TIME property. A date is midnight UTC and allDay is true. A
// time with Z is UTC, one with a TZID is in that zone and a floating time counts as UTC.
func (z *zones) propTime(p *ical.Prop) (time.Time, bool, error) {
	if p == nil {
		return time.Time{}, false, errors.New("icloud: no time")
	}
	return z.timeOf(p, strings.TrimSpace(p.Value))
}

func (z *zones) parseValue(p *ical.Prop, v string) (time.Time, error) {
	t, _, err := z.timeOf(p, v)
	return t, err
}

func (z *zones) timeOf(p *ical.Prop, v string) (time.Time, bool, error) {
	isDate := strings.EqualFold(p.Params.Get("VALUE"), "DATE") || len(v) == len("20060102")
	if isDate {
		t, err := time.ParseInLocation("20060102", v, time.UTC)
		return t, true, err
	}
	if strings.HasSuffix(v, "Z") {
		t, err := time.ParseInLocation("20060102T150405Z", v, time.UTC)
		return t, false, err
	}
	loc := time.UTC
	if tzid := p.Params.Get(ical.PropTimezoneID); tzid != "" {
		loc, _ = z.location(tzid)
	}
	t, err := time.ParseInLocation("20060102T150405", v, loc)
	return t, false, err
}

// endTime returns the end of an event: DTEND, or DTSTART plus DURATION, or the end of the day for
// an all-day event, or the start.
func (z *zones) endTime(c *ical.Component, start time.Time) (time.Time, error) {
	if p := c.Props.Get(ical.PropDateTimeEnd); p != nil {
		t, _, err := z.propTime(p)
		return t, err
	}
	sp := c.Props.Get(ical.PropDateTimeStart)
	allDay := sp != nil && (strings.EqualFold(sp.Params.Get("VALUE"), "DATE") || len(strings.TrimSpace(sp.Value)) == len("20060102"))
	if d := c.Props.Get(ical.PropDuration); d != nil {
		dur, err := d.Duration()
		if err != nil {
			return time.Time{}, err
		}
		return start.Add(dur), nil
	}
	if allDay {
		return start.Add(24 * time.Hour), nil
	}
	return start, nil
}

// event converts one VEVENT. The ID is the href: the caller sets the ID of an occurrence.
func (z *zones) event(c *ical.Component, href string) (connector.Event, error) {
	sp := c.Props.Get(ical.PropDateTimeStart)
	start, allDay, err := z.propTime(sp)
	if err != nil {
		return connector.Event{}, err
	}
	end, err := z.endTime(c, start)
	if err != nil {
		return connector.Event{}, err
	}
	ev := connector.Event{
		ID: href, SeriesID: href, Start: start.UTC(), End: end.UTC(), AllDay: allDay, Busy: connector.BusyBusy,
	}
	if tz := sp.Params.Get(ical.PropTimezoneID); tz != "" && !allDay {
		_, ev.TimeZone = z.location(tz)
	}
	ev.Title, _ = c.Props.Text(ical.PropSummary)
	ev.Location, _ = c.Props.Text(ical.PropLocation)
	ev.Description, _ = c.Props.Text(ical.PropDescription)
	if class, _ := c.Props.Text(ical.PropClass); strings.EqualFold(class, "PRIVATE") || strings.EqualFold(class, "CONFIDENTIAL") {
		ev.Private = true
	}
	switch status, _ := c.Props.Text(ical.PropStatus); strings.ToUpper(status) {
	case "CANCELLED": // spelling-ok: the value of the STATUS property
		ev.Canceled = true
	case "TENTATIVE":
		ev.Busy = connector.BusyTentative
	}
	if transp, _ := c.Props.Text(ical.PropTransparency); strings.EqualFold(transp, "TRANSPARENT") {
		ev.Busy = connector.BusyFree
	}
	if m := c.Props.Get(MarkerProperty); m != nil {
		ev.Marker = strings.TrimSpace(m.Value)
	}
	return ev, nil
}

// BuildCopy returns the calendar object to write for a copy of an event at a level. The object
// holds the times, whether the block is free or busy, the marker and, by level, the title and
// the details. It never holds the UID of the source, attendees, the organizer, links or
// alarms. The UID of the copy is its copy ID.
func BuildCopy(copyID string, src connector.Event, level Level, now time.Time) ([]byte, error) {
	if !validCopyID(copyID) {
		return nil, errors.New("icloud: not a copy ID")
	}
	switch level {
	case LevelBusy, LevelTitle, LevelDetails:
	default:
		return nil, errors.New("icloud: not a level")
	}
	cal := ical.NewCalendar()
	cal.Props.SetText(ical.PropVersion, "2.0")
	cal.Props.SetText(ical.PropProductID, "-//calbridge//calbridge//EN")

	ev := ical.NewEvent()
	ev.Props.SetText(ical.PropUID, copyID)
	ev.Props.SetDateTime(ical.PropDateTimeStamp, now.UTC())
	if src.AllDay {
		ev.Props.SetDate(ical.PropDateTimeStart, src.Start.UTC())
		end := src.End.UTC()
		if !end.After(src.Start) {
			end = src.Start.UTC().Add(24 * time.Hour)
		}
		ev.Props.SetDate(ical.PropDateTimeEnd, end)
	} else {
		ev.Props.SetDateTime(ical.PropDateTimeStart, src.Start.UTC())
		ev.Props.SetDateTime(ical.PropDateTimeEnd, src.End.UTC())
	}
	if src.Busy == connector.BusyFree {
		ev.Props.SetText(ical.PropTransparency, "TRANSPARENT")
	} else {
		ev.Props.SetText(ical.PropTransparency, "OPAQUE")
	}
	if src.Busy == connector.BusyTentative {
		ev.SetStatus(ical.EventTentative)
	}
	switch level {
	case LevelBusy:
		ev.Props.SetText(ical.PropSummary, busyTitle)
	case LevelTitle:
		ev.Props.SetText(ical.PropSummary, titleOrBusy(src.Title))
	case LevelDetails:
		ev.Props.SetText(ical.PropSummary, titleOrBusy(src.Title))
		if src.Location != "" {
			ev.Props.SetText(ical.PropLocation, src.Location)
		}
		if src.Description != "" {
			ev.Props.SetText(ical.PropDescription, src.Description)
		}
		if src.Private {
			ev.Props.SetText(ical.PropClass, "PRIVATE")
		}
	}
	marker := ical.NewProp(MarkerProperty)
	marker.Value = copyID
	ev.Props.Set(marker)
	cal.Children = append(cal.Children, ev.Component)

	var b bytes.Buffer
	if err := ical.NewEncoder(&b).Encode(cal); err != nil {
		return nil, errors.New("icloud: cannot encode the event")
	}
	return b.Bytes(), nil
}

func titleOrBusy(t string) string {
	if strings.TrimSpace(t) == "" {
		return busyTitle
	}
	return t
}
