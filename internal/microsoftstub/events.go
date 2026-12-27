// SPDX-License-Identifier: Elastic-2.0

package microsoftstub

import (
	"encoding/json"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"time"

	// The image of the stub has no zone database, and a copy is written in the zone of its event.
	_ "time/tzdata"
)

// The calendars everybody has. Holidays can only be read through Graph. The control routes
// write to both.
const (
	calendarOwn      = "calendar"
	calendarHolidays = "holidays"
)

// extendedProperty is a single-value extended property of Graph. The stub keeps the first one
// of an event: the marker of a copy.
type extendedProperty struct {
	ID    string `json:"id"`
	Value string `json:"value"`
}

// Event is an event of a calendar of the stub, in the form of the control routes.
type Event struct {
	ID          string    `json:"id"`
	Subject     string    `json:"subject"`
	Start       time.Time `json:"start"`
	End         time.Time `json:"end"`
	AllDay      bool      `json:"all_day"`
	TimeZone    string    `json:"time_zone,omitempty"`
	ShowAs      string    `json:"show_as,omitempty"`
	Private     bool      `json:"private,omitempty"`
	Location    string    `json:"location,omitempty"`
	Description string    `json:"description,omitempty"`
	// Marker is the extended property of a copy.
	Marker *extendedProperty `json:"marker,omitempty"`
}

type calendarKey struct{ email, calendar string }

type dateTime struct {
	DateTime string `json:"dateTime"`
	TimeZone string `json:"timeZone"`
}

// graphEvent is an event as Graph writes and reads it.
type graphEvent struct {
	ID                    string   `json:"id,omitempty"`
	Subject               *string  `json:"subject"`
	IsAllDay              bool     `json:"isAllDay"`
	ShowAs                string   `json:"showAs"`
	Sensitivity           string   `json:"sensitivity"`
	Start                 dateTime `json:"start"`
	End                   dateTime `json:"end"`
	OriginalStartTimeZone string   `json:"originalStartTimeZone,omitempty"`
	Location              struct {
		DisplayName string `json:"displayName"`
	} `json:"location"`
	Body struct {
		ContentType string `json:"contentType"`
		Content     string `json:"content"`
	} `json:"body"`
	Properties []extendedProperty `json:"singleValueExtendedProperties,omitempty"`
}

const localLayout = "2006-01-02T15:04:05.0000000"

func parseLocal(d dateTime) (time.Time, bool) {
	loc := time.UTC
	if d.TimeZone != "" && d.TimeZone != "UTC" {
		l, err := time.LoadLocation(d.TimeZone)
		if err != nil {
			return time.Time{}, false
		}
		loc = l
	}
	t, err := time.ParseInLocation("2006-01-02T15:04:05.999999999", d.DateTime, loc)
	return t.UTC(), err == nil
}

// eventOf reads the body of a write into an event. It keeps the marker of the old one.
func eventOf(r *http.Request, old Event) (Event, bool) {
	var g graphEvent
	if json.NewDecoder(http.MaxBytesReader(nil, r.Body, 1<<20)).Decode(&g) != nil || g.Subject == nil {
		return Event{}, false
	}
	start, ok1 := parseLocal(g.Start)
	end, ok2 := parseLocal(g.End)
	if !ok1 || !ok2 {
		return Event{}, false
	}
	e := Event{
		ID: old.ID, Subject: *g.Subject, Start: start, End: end, AllDay: g.IsAllDay, TimeZone: g.Start.TimeZone,
		ShowAs: g.ShowAs, Location: g.Location.DisplayName, Description: g.Body.Content, Marker: old.Marker,
	}
	if len(g.Properties) > 0 {
		e.Marker = &g.Properties[0]
	}
	return e, true
}

func graphOf(e Event) graphEvent {
	subject := e.Subject
	g := graphEvent{
		ID: e.ID, Subject: &subject, IsAllDay: e.AllDay, ShowAs: e.ShowAs, Sensitivity: "normal",
		Start:                 dateTime{DateTime: e.Start.UTC().Format(localLayout), TimeZone: "UTC"},
		End:                   dateTime{DateTime: e.End.UTC().Format(localLayout), TimeZone: "UTC"},
		OriginalStartTimeZone: e.TimeZone,
	}
	if e.ShowAs == "" {
		g.ShowAs = "busy"
	}
	if e.Private {
		g.Sensitivity = "private"
	}
	g.Location.DisplayName = e.Location
	g.Body.ContentType, g.Body.Content = "text", e.Description
	return g
}

func graphError(w http.ResponseWriter, status int, code string) {
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(map[string]any{"error": map[string]string{"code": code, "message": code}})
}

// list returns the events of a calendar, the earliest first.
func (s *Stub) list(key calendarKey) []Event {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := make([]Event, 0, len(s.events[key]))
	for _, e := range s.events[key] {
		out = append(out, e)
	}
	slices.SortFunc(out, func(a, b Event) int {
		if c := a.Start.Compare(b.Start); c != 0 {
			return c
		}
		return strings.Compare(a.ID, b.ID)
	})
	return out
}

func (s *Stub) put(key calendarKey, e Event) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.events[key] == nil {
		s.events[key] = map[string]Event{}
	}
	s.events[key][e.ID] = e
}

func (s *Stub) find(key calendarKey, id string) (Event, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	e, ok := s.events[key][id]
	return e, ok
}

func (s *Stub) remove(key calendarKey, id string) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	_, ok := s.events[key][id]
	delete(s.events[key], id)
	return ok
}

// keyOf is the calendar a request names. It answers 404 for a calendar nobody has.
func (s *Stub) keyOf(w http.ResponseWriter, r *http.Request, email string) (calendarKey, bool) {
	id := r.PathValue("id")
	s.mu.Lock()
	known := id == calendarOwn || id == calendarHolidays || slices.Contains(s.more[email], id)
	s.mu.Unlock()
	if !known {
		graphError(w, http.StatusNotFound, "ErrorItemNotFound")
		return calendarKey{}, false
	}
	return calendarKey{email: email, calendar: id}, true
}

// writable is keyOf for a write through Graph.
func (s *Stub) writable(w http.ResponseWriter, r *http.Request, email string) (calendarKey, bool) {
	key, ok := s.keyOf(w, r, email)
	if ok && key.calendar == calendarHolidays {
		graphError(w, http.StatusForbidden, "ErrorAccessDenied")
		return calendarKey{}, false
	}
	return key, ok
}

// delta answers every event of the calendar, whatever the window: the connector filters by it
// and calbridge reads without a cursor. The delta link is under the Graph base, so it passes
// the check of the connector for links.
func (s *Stub) delta(w http.ResponseWriter, r *http.Request, email string) {
	key, ok := s.keyOf(w, r, email)
	if !ok {
		return
	}
	events := s.list(key)
	value := make([]graphEvent, 0, len(events))
	for _, e := range events {
		value = append(value, graphOf(e))
	}
	link := s.graphURL + "/me/calendars/" + url.PathEscape(key.calendar) + "/calendarView/delta?" +
		url.Values{"$deltatoken": {randomHex(8)}}.Encode()
	_ = json.NewEncoder(w).Encode(map[string]any{"value": value, "@odata.deltaLink": link})
}

func (s *Stub) createEvent(w http.ResponseWriter, r *http.Request, email string) {
	key, ok := s.writable(w, r, email)
	if !ok {
		return
	}
	e, ok := eventOf(r, Event{ID: randomHex(16)})
	if !ok {
		graphError(w, http.StatusBadRequest, "ErrorInvalidRequest")
		return
	}
	s.put(key, e)
	w.WriteHeader(http.StatusCreated)
	_ = json.NewEncoder(w).Encode(graphOf(e))
}

func (s *Stub) updateEvent(w http.ResponseWriter, r *http.Request, email string) {
	key, ok := s.writable(w, r, email)
	if !ok {
		return
	}
	old, found := s.find(key, r.PathValue("event"))
	if !found {
		graphError(w, http.StatusNotFound, "ErrorItemNotFound")
		return
	}
	e, ok := eventOf(r, old)
	if !ok {
		graphError(w, http.StatusBadRequest, "ErrorInvalidRequest")
		return
	}
	s.put(key, e)
	_ = json.NewEncoder(w).Encode(graphOf(e))
}

func (s *Stub) deleteEvent(w http.ResponseWriter, r *http.Request, email string) {
	key, ok := s.writable(w, r, email)
	if !ok {
		return
	}
	if !s.remove(key, r.PathValue("event")) {
		graphError(w, http.StatusNotFound, "ErrorItemNotFound")
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

// batch answers the JSON batch the connector reads the markers with: one GET of an event for
// each request.
func (s *Stub) batch(w http.ResponseWriter, r *http.Request, email string) {
	var in struct {
		Requests []struct {
			ID     string `json:"id"`
			Method string `json:"method"`
			URL    string `json:"url"`
		} `json:"requests"`
	}
	if json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<20)).Decode(&in) != nil || len(in.Requests) > 20 {
		graphError(w, http.StatusBadRequest, "ErrorInvalidRequest")
		return
	}
	responses := make([]map[string]any, 0, len(in.Requests))
	for _, req := range in.Requests {
		answer := map[string]any{"id": req.ID, "status": http.StatusNotFound}
		if u, err := url.Parse(req.URL); err == nil && req.Method == http.MethodGet {
			// The path is /me/calendars/{calendar}/events/{event}.
			parts := strings.Split(strings.TrimPrefix(u.Path, "/"), "/")
			if len(parts) == 5 && parts[0] == "me" && parts[1] == "calendars" && parts[3] == "events" {
				if e, ok := s.find(calendarKey{email: email, calendar: parts[2]}, parts[4]); ok {
					body := map[string]any{"id": e.ID}
					if e.Marker != nil {
						body["singleValueExtendedProperties"] = []extendedProperty{*e.Marker}
					}
					answer["status"], answer["body"] = http.StatusOK, body
				}
			}
		}
		responses = append(responses, answer)
	}
	_ = json.NewEncoder(w).Encode(map[string]any{"responses": responses})
}

// AddCalendar gives a person one more calendar of their own, with id as its name.
func (s *Stub) AddCalendar(email, id string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.more[email] = append(s.more[email], id)
}

// The control routes of the tests. They need no token: the stub never runs in production.

func (s *Stub) listStub(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Type", "application/json")
	key, ok := s.keyOf(w, r, strings.ToLower(r.PathValue("email")))
	if !ok {
		return
	}
	_ = json.NewEncoder(w).Encode(map[string]any{"value": s.list(key)})
}

// putStub adds an event, or replaces the one with the same ID.
func (s *Stub) putStub(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Type", "application/json")
	key, ok := s.keyOf(w, r, strings.ToLower(r.PathValue("email")))
	if !ok {
		return
	}
	var e Event
	if json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<20)).Decode(&e) != nil || e.Start.IsZero() || e.End.IsZero() {
		graphError(w, http.StatusBadRequest, "ErrorInvalidRequest")
		return
	}
	if e.ID == "" {
		e.ID = randomHex(16)
	}
	s.put(key, e)
	w.WriteHeader(http.StatusCreated)
	_ = json.NewEncoder(w).Encode(e)
}

func (s *Stub) deleteStub(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Type", "application/json")
	key, ok := s.keyOf(w, r, strings.ToLower(r.PathValue("email")))
	if !ok {
		return
	}
	if !s.remove(key, r.PathValue("event")) {
		graphError(w, http.StatusNotFound, "ErrorItemNotFound")
		return
	}
	w.WriteHeader(http.StatusNoContent)
}
