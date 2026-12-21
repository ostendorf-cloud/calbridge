// SPDX-License-Identifier: Elastic-2.0

package syncengine_test

import (
	"bytes"
	"context"
	"fmt"
	"log/slog"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/ostendorf-cloud/calbridge/internal/connector"
	"github.com/ostendorf-cloud/calbridge/internal/syncengine"
)

var epoch = time.Date(2026, 12, 21, 10, 0, 0, 0, time.UTC)

// call is one call the fake provider got.
type call struct {
	Op, Calendar, Event string
}

type failure struct {
	err   error
	times int
}

// world is a fake provider. It keeps the calendars in memory, records its calls and fails on
// demand. It is the Provider of every grant and the Providers of the engine.
type world struct {
	mu       sync.Mutex
	cals     map[string]map[string]connector.Event
	calls    []call
	failures map[string]*failure
	nextID   int
}

func newWorld() *world {
	return &world{cals: map[string]map[string]connector.Event{}, failures: map[string]*failure{}}
}

var (
	_ syncengine.Provider  = (*world)(nil)
	_ syncengine.Providers = (*world)(nil)
)

func (w *world) Provider(context.Context, uuid.UUID, uuid.UUID) (syncengine.Provider, error) {
	return w, nil
}

// put adds or replaces an event of a calendar of a person.
func (w *world) put(cal string, ev connector.Event) {
	w.mu.Lock()
	defer w.mu.Unlock()
	if w.cals[cal] == nil {
		w.cals[cal] = map[string]connector.Event{}
	}
	w.cals[cal][ev.ID] = ev
}

func (w *world) remove(cal, id string) {
	w.mu.Lock()
	defer w.mu.Unlock()
	delete(w.cals[cal], id)
}

// events returns the events of a calendar sorted by ID.
func (w *world) events(cal string) []connector.Event {
	w.mu.Lock()
	defer w.mu.Unlock()
	var out []connector.Event
	for _, ev := range w.cals[cal] {
		out = append(out, ev)
	}
	slices.SortFunc(out, func(a, b connector.Event) int { return strings.Compare(a.ID, b.ID) })
	return out
}

// copies returns the events of a calendar that carry a marker.
func (w *world) copies(cal string) []connector.Event {
	var out []connector.Event
	for _, ev := range w.events(cal) {
		if ev.Marker != "" {
			out = append(out, ev)
		}
	}
	return out
}

// fail makes the next times calls of op (list, create, update or delete) on a calendar return
// err. A negative times means always.
func (w *world) fail(op, cal string, err error, times int) {
	w.mu.Lock()
	defer w.mu.Unlock()
	w.failures[op+":"+cal] = &failure{err: err, times: times}
}

func (w *world) clearFailures() {
	w.mu.Lock()
	defer w.mu.Unlock()
	w.failures = map[string]*failure{}
}

// writes counts the calls that change a calendar.
func (w *world) writes() int {
	w.mu.Lock()
	defer w.mu.Unlock()
	n := 0
	for _, c := range w.calls {
		if c.Op != "list" {
			n++
		}
	}
	return n
}

func (w *world) count(op string) int {
	w.mu.Lock()
	defer w.mu.Unlock()
	n := 0
	for _, c := range w.calls {
		if c.Op == op {
			n++
		}
	}
	return n
}

// begin records a call and returns the failure injected for it. The caller holds the lock.
func (w *world) begin(op, cal, id string) error {
	w.calls = append(w.calls, call{Op: op, Calendar: cal, Event: id})
	f := w.failures[op+":"+cal]
	if f == nil || f.times == 0 {
		return nil
	}
	if f.times > 0 {
		f.times--
	}
	return f.err
}

func (w *world) ListWindow(_ context.Context, cal string, now time.Time) ([]connector.Event, error) {
	w.mu.Lock()
	defer w.mu.Unlock()
	if err := w.begin("list", cal, ""); err != nil {
		return nil, err
	}
	window := connector.WindowAt(now)
	var out []connector.Event
	for _, ev := range w.cals[cal] {
		if ev.End.Before(window.Start) || !ev.Start.Before(window.End) {
			continue
		}
		out = append(out, ev)
	}
	return out, nil
}

func (w *world) Create(_ context.Context, cal, copyID string, c connector.Copy) (string, error) {
	w.mu.Lock()
	defer w.mu.Unlock()
	if err := w.begin("create", cal, ""); err != nil {
		return "", err
	}
	w.nextID++
	id := fmt.Sprintf("t%d", w.nextID)
	if w.cals[cal] == nil {
		w.cals[cal] = map[string]connector.Event{}
	}
	w.cals[cal][id] = fromCopy(id, copyID, c)
	return id, nil
}

func (w *world) Update(_ context.Context, cal, id, copyID string, c connector.Copy) error {
	w.mu.Lock()
	defer w.mu.Unlock()
	if err := w.begin("update", cal, id); err != nil {
		return err
	}
	if _, ok := w.cals[cal][id]; !ok {
		return &connector.Error{Code: connector.CodeNotFound}
	}
	w.cals[cal][id] = fromCopy(id, copyID, c)
	return nil
}

func (w *world) Delete(_ context.Context, cal, id string) error {
	w.mu.Lock()
	defer w.mu.Unlock()
	if err := w.begin("delete", cal, id); err != nil {
		return err
	}
	if _, ok := w.cals[cal][id]; !ok {
		return &connector.Error{Code: connector.CodeNotFound}
	}
	delete(w.cals[cal], id)
	return nil
}

func fromCopy(id, copyID string, c connector.Copy) connector.Event {
	return connector.Event{
		ID: id, Start: c.Start, End: c.End, AllDay: c.AllDay, TimeZone: c.TimeZone, Busy: c.Busy,
		Title: c.Title, Description: c.Description, Location: c.Location, Marker: copyID,
	}
}

// memStore is the Store in memory. It checks the rules of the table: a unique key, and the time
// of needs_attention set exactly in that state.
type memStore struct {
	mu   sync.Mutex
	rows map[uuid.UUID]*syncengine.Copy
	// failSave makes the next SaveTarget calls fail.
	failSave int
}

var _ syncengine.Store = (*memStore)(nil)

func newMemStore() *memStore { return &memStore{rows: map[uuid.UUID]*syncengine.Copy{}} }

func (s *memStore) List(_ context.Context, org, conn uuid.UUID) ([]syncengine.Copy, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	var out []syncengine.Copy
	for _, r := range s.rows {
		if r.OrganizationID == org && r.ConnectionID == conn {
			out = append(out, *r)
		}
	}
	slices.SortFunc(out, func(a, b syncengine.Copy) int { return strings.Compare(a.Key, b.Key) })
	return out, nil
}

func (s *memStore) Insert(_ context.Context, c syncengine.Copy, _ time.Time) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, r := range s.rows {
		if r.ConnectionID == c.ConnectionID && r.Key == c.Key {
			return fmt.Errorf("duplicate key")
		}
	}
	c.State, c.TargetEventID, c.ContentHash, c.NeedsAttentionSince = syncengine.StateSynced, "", nil, nil
	s.rows[c.ID] = &c
	return nil
}

func (s *memStore) SaveTarget(_ context.Context, org, id uuid.UUID, target string, hash []byte, _ time.Time) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.failSave > 0 {
		s.failSave--
		return fmt.Errorf("the database is away")
	}
	r, ok := s.rows[id]
	if !ok || r.OrganizationID != org {
		return syncengine.ErrCopyNotFound
	}
	r.TargetEventID, r.ContentHash = target, hash
	return nil
}

func (s *memStore) SetState(_ context.Context, org, conn uuid.UUID, from []syncengine.State, to syncengine.State, now time.Time) (int64, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	var n int64
	for _, r := range s.rows {
		if r.OrganizationID != org || r.ConnectionID != conn || !slices.Contains(from, r.State) {
			continue
		}
		r.State = to
		r.NeedsAttentionSince = nil
		if to == syncengine.StateNeedsAttention {
			r.NeedsAttentionSince = &now
		}
		n++
	}
	return n, nil
}

func (s *memStore) ExpireToRemoving(_ context.Context, org, conn uuid.UUID, before, _ time.Time) (int64, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	var n int64
	for _, r := range s.rows {
		if r.OrganizationID == org && r.ConnectionID == conn && r.State == syncengine.StateNeedsAttention &&
			!r.NeedsAttentionSince.After(before) {
			r.State, r.NeedsAttentionSince = syncengine.StateRemoving, nil
			n++
		}
	}
	return n, nil
}

func (s *memStore) Delete(_ context.Context, org, id uuid.UUID) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if r, ok := s.rows[id]; ok && r.OrganizationID == org {
		delete(s.rows, id)
	}
	return nil
}

func (s *memStore) ExpiredConnections(_ context.Context, before time.Time, limit int) ([]syncengine.ConnectionRef, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	var out []syncengine.ConnectionRef
	for _, r := range s.rows {
		ref := syncengine.ConnectionRef{OrganizationID: r.OrganizationID, ConnectionID: r.ConnectionID}
		if r.State == syncengine.StateNeedsAttention && !r.NeedsAttentionSince.After(before) &&
			!slices.Contains(out, ref) && len(out) < limit {
			out = append(out, ref)
		}
	}
	return out, nil
}

func (s *memStore) states(conn uuid.UUID) map[syncengine.State]int {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := map[syncengine.State]int{}
	for _, r := range s.rows {
		if r.ConnectionID == conn {
			out[r.State]++
		}
	}
	return out
}

func (s *memStore) rowsOf(conn uuid.UUID) []syncengine.Copy {
	rows, _ := s.List(context.Background(), org, conn)
	return rows
}

// connections is the ConnectionSource.
type connections struct {
	mu sync.Mutex
	m  map[uuid.UUID]syncengine.Connection
}

func (c *connections) Connection(_ context.Context, id uuid.UUID) (syncengine.Connection, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	conn, ok := c.m[id]
	if !ok {
		return syncengine.Connection{}, syncengine.ErrConnectionNotFound
	}
	return conn, nil
}

func (c *connections) setState(id uuid.UUID, state syncengine.ConnectionState) {
	c.mu.Lock()
	defer c.mu.Unlock()
	conn := c.m[id]
	conn.State = state
	c.m[id] = conn
}

var org = uuid.MustParse("00000000-0000-7000-8000-0000000000aa")

// harness is an engine on the fakes, with a clock and a sleeper a test controls.
type harness struct {
	t      *testing.T
	w      *world
	store  *memStore
	conns  *connections
	e      *syncengine.Engine
	logs   *bytes.Buffer
	mu     sync.Mutex
	now    time.Time
	sleeps []time.Duration
	ids    int
}

func newHarness(t *testing.T) *harness {
	t.Helper()
	h := &harness{
		t: t, w: newWorld(), store: newMemStore(), conns: &connections{m: map[uuid.UUID]syncengine.Connection{}},
		logs: &bytes.Buffer{}, now: epoch,
	}
	h.e = &syncengine.Engine{
		Connections: h.conns,
		Providers:   h.w,
		Store:       h.store,
		Limits:      syncengine.Limits{PerSecond: 1e6, Burst: 1000},
		Logger:      slog.New(slog.NewJSONHandler(h.logs, &slog.HandlerOptions{Level: slog.LevelDebug})),
		Now:         func() time.Time { h.mu.Lock(); defer h.mu.Unlock(); return h.now },
		Sleep: func(_ context.Context, d time.Duration) error {
			h.mu.Lock()
			defer h.mu.Unlock()
			h.sleeps = append(h.sleeps, d)
			return nil
		},
		Jitter: func() float64 { return 0.5 },
		NewID: func() (uuid.UUID, error) {
			h.ids++
			return uuid.MustParse(fmt.Sprintf("00000000-0000-7000-8000-%012d", h.ids)), nil
		},
	}
	return h
}

func (h *harness) advance(d time.Duration) {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.now = h.now.Add(d)
}

func (h *harness) slept() []time.Duration {
	h.mu.Lock()
	defer h.mu.Unlock()
	return slices.Clone(h.sleeps)
}

// connect adds a connection from the source calendar to the target calendar.
func (h *harness) connect(source, target string, level syncengine.Level) uuid.UUID {
	h.t.Helper()
	h.ids++
	id := uuid.MustParse(fmt.Sprintf("00000000-0000-7000-9000-%012d", h.ids))
	h.conns.m[id] = syncengine.Connection{
		ID: id, OrganizationID: org, Level: level, State: syncengine.ConnectionActive,
		Source: syncengine.Calendar{GrantID: uuid.New(), Provider: "google", ID: source},
		Target: syncengine.Calendar{GrantID: uuid.New(), Provider: "microsoft", ID: target},
	}
	return id
}

func (h *harness) pass(id uuid.UUID) syncengine.Result {
	h.t.Helper()
	res, err := h.e.Pass(context.Background(), id)
	if err != nil {
		h.t.Fatalf("Pass: %v", err)
	}
	return res
}

// timed is a source event of one hour, a day after the epoch plus day days.
func timed(id, title string, day int) connector.Event {
	start := epoch.Add(time.Duration(day)*24*time.Hour + time.Hour)
	return connector.Event{
		ID: id, Start: start, End: start.Add(time.Hour), TimeZone: "Europe/Berlin", Busy: connector.BusyBusy,
		Title: title, Description: "Agenda of " + title, Location: "Room of " + title,
	}
}
