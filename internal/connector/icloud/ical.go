// SPDX-License-Identifier: Elastic-2.0

package icloud

import (
	"bytes"
	"errors"
	"math"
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
	maxOccurrences  = 2000
	maxSteps        = 200000
	maxPeriodStarts = 100_000
)

// parseCalendar reads the events of one calendar object into occurrences inside the window. The
// result lives in memory only. href is the ID of the resource: it is the SeriesID of every
// event, and the ID of an event that does not recur.
func parseCalendar(href, data string, w connector.Window) ([]connector.Event, error) {
	cal, err := ical.NewDecoder(strings.NewReader(data)).Decode()
	if err != nil {
		return nil, errors.New("icloud: not an iCalendar object")
	}
	zones := newZones(cal)

	type group struct {
		master    *ical.Component
		overrides []*ical.Component
	}
	var events []connector.Event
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
		evs, err := expand(href, g.master, g.overrides, zones, w)
		if err != nil {
			// One event that cannot be read does not stop the others.
			continue
		}
		events = append(events, evs...)
	}
	return events, nil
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

	var bounded *rrule.ROption
	set := rrule.Set{}
	set.DTStart(start) // Setting it after RRule would rebuild the rule.
	if roption != nil {
		roption.Dtstart = start
		if !normalizeClock(roption) {
			return nil, errExpansion
		}
		normalizeDates(roption)
		rule, err := newRule(*roption)
		if err != nil {
			return nil, err
		}
		if !periodFits(rule.Options) || !subdailyReachable(rule.Options) || !subdailyDatePossible(rule.Options) {
			return nil, errExpansion
		}
		if filteredSubdaily(rule.Options) {
			bounded = &rule.Options
		} else {
			set.RRule(rule)
		}
	}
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
	occ, err := occurrences(&set, bounded, from, w.End)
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

var errExpansion = errors.New("icloud: the rule cannot be expanded")

// normalizeClock makes BYSETPOS and COUNT operate on distinct clock times.
// Before rrule-go allocates the combinations, bound them to 24*60*60 for
// daily and coarser rules and 60*60 for hourly rules. Omitted lists keep
// their DTSTART defaults.
func normalizeClock(o *rrule.ROption) bool {
	distinct := func(values *[]int, limit int) bool {
		var seen [60]bool
		out := (*values)[:0]
		for _, v := range *values {
			if v < 0 || v >= limit {
				return false
			}
			if !seen[v] {
				seen[v] = true
				out = append(out, v)
			}
		}
		*values = out
		return true
	}
	return distinct(&o.Byhour, 24) && distinct(&o.Byminute, 60) && distinct(&o.Bysecond, 60)
}

// normalizeDates keeps each date filter once because rrule-go scans
// these lists for each candidate day. A weekday includes its position.
// For each BYSETPOS value, rrule-go scans the matching days again.
func normalizeDates(o *rrule.ROption) {
	o.Bymonth = distinctValues(o.Bymonth)
	o.Bymonthday = distinctValues(o.Bymonthday)
	o.Byyearday = distinctValues(o.Byyearday)
	o.Byweekno = distinctValues(o.Byweekno)
	o.Byweekday = distinctValues(o.Byweekday)
	o.Byeaster = distinctValues(o.Byeaster)
	o.Bysetpos = distinctValues(o.Bysetpos)
}

func distinctValues[T comparable](values []T) []T {
	seen := make(map[T]bool)
	out := values[:0]
	for _, v := range values {
		if !seen[v] {
			seen[v] = true
			out = append(out, v)
		}
	}
	return out
}

// newRule confines a constructor panic to this series. The iterator has
// separate recovery in occurrences.
func newRule(o rrule.ROption) (rule *rrule.RRule, err error) {
	defer func() {
		if recover() != nil {
			rule, err = nil, errExpansion
		}
	}()
	rule, err = rrule.NewRRule(o)
	if err != nil || o.Freq > rrule.DAILY || len(o.Bysetpos) == 0 {
		return rule, err
	}

	// Validate first so an invalid position cannot disappear during pruning.
	limit := positionLimit(rule.Options)
	positions := slices.DeleteFunc(slices.Clone(o.Bysetpos), func(pos int) bool {
		return pos < -limit || pos > limit
	})
	if len(positions) == 0 {
		return nil, errExpansion
	}
	if len(positions) == len(o.Bysetpos) {
		return rule, nil
	}
	o.Bysetpos = positions
	return rrule.NewRRule(o)
}

// positionLimit counts matching days without asking rrule-go to rescan
// each period for every position. Stop once all positions fit. COUNT and
// UNTIL limit occurrences only after the rule has selected its positions.
func positionLimit(o rrule.ROption) int {
	clocks := clockCount(o)
	bound := periodDays(o) * clocks
	target := 0
	for _, pos := range o.Bysetpos {
		if -bound <= pos && pos <= bound {
			target = max(target, pos, -pos)
		}
	}
	if target == 0 {
		return 0
	}

	// Options already holds the defaults from DTSTART. Monthly and yearly
	// positions include days before DTSTART in the first period. The first
	// week, in contrast, starts on DTSTART in rrule-go.
	o.Dtstart = civilDay(o.Dtstart)
	if o.Freq != rrule.WEEKLY {
		o.Dtstart = periodStart(o, o.Dtstart)
	}
	// A shift of 400 years preserves weekdays and leap days. Leave at
	// least INTERVAL cycles plus the partial first period before MAXYEAR
	// so even a probe with no matching date finishes. Easter does not repeat
	// on this cycle.
	if cycles := (rrule.MAXYEAR - 1 - o.Dtstart.Year()) / 400; len(o.Byeaster) == 0 && cycles > o.Interval {
		o.Dtstart = o.Dtstart.AddDate(400*(cycles-o.Interval), 0, 0)
	}
	// Midnight on January 1 of year 1 means an omitted DTSTART to rrule-go.
	if o.Dtstart.IsZero() {
		o.Dtstart = o.Dtstart.Add(time.Hour)
	}
	o.Byhour, o.Byminute, o.Bysecond, o.Bysetpos = nil, nil, nil, nil
	o.Count = 0
	o.Until = time.Date(rrule.MAXYEAR, time.December, 31, 23, 59, 59, 0, time.UTC)
	probe, err := rrule.NewRRule(o)
	if err != nil {
		return 0
	}
	next := probe.Iterator()
	var period time.Time
	var starts, limit int
	for day, ok := next(); ok; day, ok = next() {
		if start := periodStart(o, day); !start.Equal(period) {
			period, starts = start, 0
		}
		starts += clocks
		limit = max(limit, starts)
		if limit >= target {
			break
		}
	}
	return limit
}

func periodStart(o rrule.ROption, day time.Time) time.Time {
	switch o.Freq {
	case rrule.YEARLY:
		return time.Date(day.Year(), time.January, 1, 0, 0, 0, 0, time.UTC)
	case rrule.MONTHLY:
		return time.Date(day.Year(), day.Month(), 1, 0, 0, 0, 0, time.UTC)
	case rrule.WEEKLY:
		return day.AddDate(0, 0, -(int(day.Weekday())+6-o.Wkst.Day())%7)
	case rrule.DAILY, rrule.HOURLY, rrule.MINUTELY, rrule.SECONDLY:
		return day
	}
	return day
}

func filteredSubdaily(o rrule.ROption) bool {
	return (o.Freq == rrule.HOURLY || o.Freq == rrule.MINUTELY || o.Freq == rrule.SECONDLY) &&
		len(o.Bymonth)+len(o.Bymonthday)+len(o.Byyearday)+len(o.Byweekno)+len(o.Byweekday)+len(o.Byeaster) != 0
}

// civilDay uses UTC midnight as a label for a local calendar date.
func civilDay(t time.Time) time.Time {
	return time.Date(t.Year(), t.Month(), t.Day(), 0, 0, 0, 0, time.UTC)
}

func dateRule(o rrule.ROption, start time.Time) (*rrule.RRule, error) {
	return newRule(rrule.ROption{
		Freq: rrule.DAILY, Interval: 1, Dtstart: start,
		Until: time.Date(rrule.MAXYEAR, time.December, 31, 23, 59, 59, 0, time.UTC),
		Wkst:  o.Wkst, Bymonth: o.Bymonth, Bymonthday: o.Bymonthday,
		Byyearday: o.Byyearday, Byweekno: o.Byweekno, Byweekday: o.Byweekday, Byeaster: o.Byeaster,
	})
}

// subdailyDatePossible uses the date filters that rrule-go shares between
// daily and sub-daily rules. Without clock lists or BYSETPOS, the daily
// iterator checks one candidate per day. It stops at the library's year
// limit even when no day matches.
func subdailyDatePossible(o rrule.ROption) (possible bool) {
	if !filteredSubdaily(o) {
		return true
	}

	// The final 400 years cover the Gregorian cycle. Set UNTIL explicitly
	// because the default spans only about 292 years. Easter follows a
	// different cycle, so search from the local date of DTSTART in UTC.
	start := time.Date(9600, time.January, 1, 0, 0, 0, 0, time.UTC)
	if len(o.Byeaster) != 0 {
		start = civilDay(o.Dtstart)
	}
	probe, err := dateRule(o, start)
	if err != nil {
		return false
	}
	defer func() {
		if recover() != nil {
			possible = false
		}
	}()
	_, possible = probe.Iterator()()
	return possible
}

// periodFits bounds the starts rrule-go buffers before one iterator call
// returns. A day or less fits after clock normalization. COUNT stops
// generation, and BYSETPOS retains only distinct selections from the
// validated positions -366 to -1 and 1 to 366.
func periodFits(o rrule.ROption) bool {
	if (o.Count > 0 && o.Count <= maxPeriodStarts) || len(o.Bysetpos) > 0 {
		return true
	}

	return periodDays(o)*clockCount(o) <= maxPeriodStarts
}

func clockCount(o rrule.ROption) int {
	return max(1, len(o.Byhour)) * max(1, len(o.Byminute)) * max(1, len(o.Bysecond))
}

func periodDays(o rrule.ROption) int {
	// Use the effective date lists, including defaults from DTSTART. Other
	// filters, UNTIL and the read window do not reduce this conservative bound.
	bound := func(length, maximum int) int {
		if length == 0 {
			return maximum
		}
		return min(length, maximum)
	}
	var days int
	switch o.Freq {
	case rrule.YEARLY:
		months := bound(len(o.Bymonth), 12)
		days = min(months*bound(len(o.Bymonthday), 31), bound(len(o.Byyearday), 366))
	case rrule.MONTHLY:
		days = bound(len(o.Bymonthday), 31)
	case rrule.WEEKLY:
		days = bound(len(o.Byweekday), 7)
	case rrule.DAILY, rrule.HOURLY, rrule.MINUTELY, rrule.SECONDLY:
		return 1
	}
	return days
}

// subdailyClock describes the local periods in one civil day.
type subdailyClock struct {
	start, units, candidates int
	matches                  func(int) bool
}

func clockFor(o rrule.ROption) subdailyClock {
	h, m, s := o.Dtstart.Clock()
	var start, units, candidates int
	matches := func(filter []int, value int) bool {
		return len(filter) == 0 || slices.Contains(filter, value)
	}
	var matchClock func(int) bool
	// Smaller units supply candidates within a step. An omitted list defaults
	// to the corresponding field of DTSTART inside rrule-go.
	switch o.Freq {
	case rrule.YEARLY, rrule.MONTHLY, rrule.WEEKLY, rrule.DAILY:
		return subdailyClock{}
	case rrule.HOURLY:
		start, units = h, 24
		candidates = max(1, len(o.Byminute)) * max(1, len(o.Bysecond))
		matchClock = func(hour int) bool { return matches(o.Byhour, hour) }
	case rrule.MINUTELY:
		start, units = h*60+m, 24*60
		candidates = max(1, len(o.Bysecond))
		matchClock = func(minute int) bool {
			return matches(o.Byhour, minute/60) && matches(o.Byminute, minute%60)
		}
	case rrule.SECONDLY:
		start, units = h*3600+m*60+s, 24*3600
		candidates = 1
		matchClock = func(second int) bool {
			return matches(o.Byhour, second/3600) && matches(o.Byminute, second/60%60) && matches(o.Bysecond, second%60)
		}
	default:
		return subdailyClock{}
	}

	return subdailyClock{start, units, candidates, matchClock}
}

// subdailyReachable checks whether rrule-go can reach a matching clock and position.
// A single iterator call can loop without returning or panicking, so neither maxSteps
// nor recovery in occurrences can stop it. The local clock repeats once the interval
// brings it back to the starting slot, even across daylight-saving changes.
// Limit intervals to 2^52 so rrule-go's float64 division preserves clock
// boundaries. On 32-bit systems also leave room for a day in its int counters.
func subdailyReachable(o rrule.ROption) bool {
	clock := clockFor(o)
	if clock.units == 0 {
		return true
	}
	const maxInterval = min(1<<52, math.MaxInt-24*3600)
	if o.Interval > maxInterval {
		return false
	}
	if len(o.Bysetpos) > 0 && !slices.ContainsFunc(o.Bysetpos, func(pos int) bool {
		return -clock.candidates <= pos && pos <= clock.candidates
	}) {
		return false
	}
	step := o.Interval % clock.units
	slot := clock.start
	for !clock.matches(slot) {
		slot = (slot + step) % clock.units
		if slot == clock.start {
			return false
		}
	}
	return true
}

// periodOffsets selects seconds within one aligned period. BYSETPOS
// indexes the sorted combinations before DTSTART and UNTIL are applied.
func periodOffsets(o rrule.ROption) []int {
	minutes, seconds := []int{0}, []int{0}
	if o.Freq == rrule.HOURLY {
		minutes = o.Byminute
		if len(minutes) == 0 {
			minutes = []int{o.Dtstart.Minute()}
		}
	}
	if o.Freq != rrule.SECONDLY {
		seconds = o.Bysecond
		if len(seconds) == 0 {
			seconds = []int{o.Dtstart.Second()}
		}
	}
	var offsets []int
	for _, m := range minutes {
		for _, s := range seconds {
			offsets = append(offsets, m*60+s)
		}
	}
	slices.Sort(offsets)
	if len(o.Bysetpos) == 0 {
		return offsets
	}
	selected := make([]bool, len(offsets))
	for _, pos := range o.Bysetpos {
		if pos < 0 {
			pos += len(offsets) + 1
		}
		if pos > 0 && pos <= len(offsets) {
			selected[pos-1] = true
		}
	}
	out := offsets[:0]
	for i, v := range offsets {
		if selected[i] {
			out = append(out, v)
		}
	}
	return out
}

func addSubdaily(set *rrule.Set, o rrule.ROption, from, to time.Time) error {
	start := o.Dtstart
	first := civilDay(start)
	end := to.Add(-time.Nanosecond)
	if !o.Until.IsZero() && o.Until.Before(end) {
		end = o.Until
	}
	if start.After(end) {
		return nil
	}
	last := civilDay(end.In(start.Location()))
	dates, err := dateRule(o, first)
	if err != nil {
		return err
	}
	next := dates.Iterator()
	clock := clockFor(o)
	offsets := periodOffsets(o)
	const daySeconds = 86400
	width := daySeconds / clock.units
	interval := int64(o.Interval)
	seen := make(map[int64]bool)
	count, inRange := 0, 0
	for day, ok := next(); ok && !day.After(last); day, ok = next() {
		// Subtract civil labels in seconds to avoid duration overflow and
		// keep the phase across days with a daylight-saving transition.
		days := (day.Unix() - first.Unix()) / daySeconds
		slot := (int64(clock.start) - days*int64(clock.units)) % interval
		if slot < 0 {
			slot += interval
		}
		if days == 0 {
			slot = int64(clock.start)
		}
		atSecond := func(second int) time.Time {
			return time.Date(day.Year(), day.Month(), day.Day(), second/3600, second/60%60, second%60, 0, start.Location())
		}
		for ; slot < int64(clock.units); slot += interval {
			if !clock.matches(int(slot)) {
				continue
			}
			base := int(slot) * width
			for _, offset := range offsets {
				t := atSecond(base + offset)
				// time.Date can move a missing spring hour forward. A later
				// local slot can still fall within the window.
				if t.Before(start) || t.After(end) {
					continue
				}
				count++
				if !seen[t.Unix()] {
					seen[t.Unix()] = true
					set.RDate(t)
					if !t.Before(from) {
						inRange++
					}
				}
				// Even if every EXDATE removes a distinct start, the set
				// will reach a limit before it needs another rule date.
				if count == o.Count || len(seen) > maxSteps+len(set.GetExDate()) || inRange >= maxOccurrences+len(set.GetExDate()) {
					return nil
				}
			}
		}
		if day.Equal(last) {
			break
		}
	}
	return nil
}

// occurrences returns the starts of a set between from and to, both included. It stops after
// maxOccurrences starts, and fails after maxSteps steps of the rule. rrule-go panics on some rules
// it accepted, like a weekly one in year 0 or BYDAY=53MO in a month: such a rule is an error.
func occurrences(set *rrule.Set, bounded *rrule.ROption, from, to time.Time) (out []time.Time, err error) {
	defer func() {
		if recover() != nil {
			out, err = nil, errExpansion
		}
	}()
	// Set.Iterator primes the rule and advances it before returning a hit.
	// UNTIL only applies to matching candidates, so either call could search
	// centuries of clock periods. Merge bounded starts as dates instead.
	// Exhaustion leaves independent RDATEs and overrides intact.
	if bounded != nil {
		if err := addSubdaily(set, *bounded, from, to); err != nil {
			return nil, err
		}
	}
	next := set.Iterator()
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

// buildCopy returns the calendar object to write for a copy. The engine has decided what the
// copy shows, so the object holds what the Copy holds: the times, whether the block is free or
// busy, the title, the location and the description when they are set, and the marker. It never
// holds the UID of the source, attendees, the organizer, links or alarms: the UID of the object
// is the copy ID.
//
// Times are written in UTC. The instant is the same as in the zone of the Copy, and an object in
// another zone would need a VTIMEZONE (RFC 5545), which the copy does not carry.
func buildCopy(copyID string, c connector.Copy, now time.Time) ([]byte, error) {
	if !validCopyID(copyID) {
		return nil, errors.New("icloud: not a copy ID")
	}
	cal := ical.NewCalendar()
	cal.Props.SetText(ical.PropVersion, "2.0")
	cal.Props.SetText(ical.PropProductID, "-//calbridge//calbridge//EN")

	ev := ical.NewEvent()
	ev.Props.SetText(ical.PropUID, copyID)
	ev.Props.SetDateTime(ical.PropDateTimeStamp, now.UTC())
	if c.AllDay {
		ev.Props.SetDate(ical.PropDateTimeStart, c.Start.UTC())
		end := c.End.UTC()
		if !end.After(c.Start) {
			end = c.Start.UTC().Add(24 * time.Hour)
		}
		ev.Props.SetDate(ical.PropDateTimeEnd, end)
	} else {
		ev.Props.SetDateTime(ical.PropDateTimeStart, c.Start.UTC())
		ev.Props.SetDateTime(ical.PropDateTimeEnd, c.End.UTC())
	}
	if c.Busy == connector.BusyFree {
		ev.Props.SetText(ical.PropTransparency, "TRANSPARENT")
	} else {
		ev.Props.SetText(ical.PropTransparency, "OPAQUE")
	}
	if c.Title != "" {
		ev.Props.SetText(ical.PropSummary, c.Title)
	}
	if c.Location != "" {
		ev.Props.SetText(ical.PropLocation, c.Location)
	}
	if c.Description != "" {
		ev.Props.SetText(ical.PropDescription, c.Description)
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
