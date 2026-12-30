// SPDX-License-Identifier: Elastic-2.0

package syncworker_test

import (
	"bytes"
	"context"
	"fmt"
	"log/slog"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/ostendorf-cloud/calbridge/internal/account"
	"github.com/ostendorf-cloud/calbridge/internal/calendar"
	"github.com/ostendorf-cloud/calbridge/internal/config"
	"github.com/ostendorf-cloud/calbridge/internal/connector"
	"github.com/ostendorf-cloud/calbridge/internal/db/dbtest"
	"github.com/ostendorf-cloud/calbridge/internal/secretbox"
	"github.com/ostendorf-cloud/calbridge/internal/syncengine"
	"github.com/ostendorf-cloud/calbridge/internal/syncworker"
)

// fakeConnector is a Connector by hand over calendars in memory. A calendar is named by the ID at
// its provider.
type fakeConnector struct {
	mu     sync.Mutex
	events map[string]map[string]connector.Event
	next   int
	reads  map[string]int
	// gate, when set, holds every read of the calendar until it is closed. entered gets a value
	// when a read begins.
	gate    map[string]chan struct{}
	entered chan string
}

func newFake() *fakeConnector {
	return &fakeConnector{
		events: map[string]map[string]connector.Event{}, reads: map[string]int{},
		gate: map[string]chan struct{}{}, entered: make(chan string, 16),
	}
}

func (f *fakeConnector) AuthCodeURL(string, string) string { return "" }
func (f *fakeConnector) Exchange(context.Context, string, string) (connector.Credential, connector.Account, error) {
	return connector.Credential{}, connector.Account{}, nil
}

func (f *fakeConnector) Refresh(context.Context, connector.Credential) (connector.Credential, error) {
	return connector.Credential{AccessToken: "fresh", RefreshToken: "r", Expiry: time.Now().Add(time.Hour)}, nil
}

func (f *fakeConnector) Calendars(context.Context, connector.Credential) ([]connector.Calendar, error) {
	return nil, nil
}

func (f *fakeConnector) Changes(ctx context.Context, _ connector.Credential, cal string, _ *connector.Cursor, _ time.Time) (connector.Changes, error) {
	f.mu.Lock()
	f.reads[cal]++
	gate := f.gate[cal]
	f.mu.Unlock()
	if gate != nil {
		f.entered <- cal
		select {
		case <-gate:
		case <-ctx.Done():
			return connector.Changes{}, ctx.Err()
		}
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	var out []connector.Event
	for _, ev := range f.events[cal] {
		out = append(out, ev)
	}
	return connector.Changes{Events: out, Full: true}, nil
}

func (f *fakeConnector) Create(_ context.Context, _ connector.Credential, cal, copyID string, c connector.Copy) (string, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.next++
	id := fmt.Sprintf("t%d", f.next)
	if f.events[cal] == nil {
		f.events[cal] = map[string]connector.Event{}
	}
	f.events[cal][id] = connector.Event{ID: id, Start: c.Start, End: c.End, Busy: c.Busy, Title: c.Title, Marker: copyID}
	return id, nil
}

func (f *fakeConnector) Update(context.Context, connector.Credential, string, string, string, connector.Copy) error {
	return nil
}

func (f *fakeConnector) Delete(_ context.Context, _ connector.Credential, cal, id string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	delete(f.events[cal], id)
	return nil
}

func (f *fakeConnector) put(cal string, ev connector.Event) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.events[cal] == nil {
		f.events[cal] = map[string]connector.Event{}
	}
	f.events[cal][ev.ID] = ev
}

func (f *fakeConnector) count(cal string) int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return len(f.events[cal])
}

func (f *fakeConnector) readsOf(cal string) int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.reads[cal]
}

type logBuffer struct {
	mu  sync.Mutex
	buf bytes.Buffer
}

func (l *logBuffer) Write(p []byte) (int, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.buf.Write(p)
}

func (l *logBuffer) String() string {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.buf.String()
}

type env struct {
	owner, api *pgxpool.Pool
	store      *calendar.Store
	fake       *fakeConnector
	logs       *logBuffer
	org        uuid.UUID
	account    uuid.UUID
}

func openPool(t *testing.T, url string) *pgxpool.Pool {
	t.Helper()
	cfg, err := pgxpool.ParseConfig(url)
	if err != nil {
		t.Fatal(err)
	}
	cfg.MaxConns = 20
	pool, err := pgxpool.NewWithConfig(t.Context(), cfg)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(pool.Close)
	return pool
}

func newEnv(t *testing.T) *env {
	t.Helper()
	url := dbtest.NewMigrated(t)
	keys, err := secretbox.New("a", map[string][]byte{"a": bytes.Repeat([]byte{1}, secretbox.KeySize)})
	if err != nil {
		t.Fatal(err)
	}
	e := &env{owner: openPool(t, url), api: openPool(t, dbtest.APIURL(url)), fake: newFake(), logs: &logBuffer{}, org: uuid.New(), account: uuid.New()}
	e.store = &calendar.Store{Pool: e.api, Keys: keys}
	ctx := t.Context()
	if _, err := e.owner.Exec(ctx, `INSERT INTO accounts (id, display_name, state, created_at, updated_at) VALUES ($1, 'A', 'active', now(), now())`, e.account); err != nil {
		t.Fatal(err)
	}
	if _, err := e.owner.Exec(ctx, `INSERT INTO organizations (id, name, kind, owner_account_id, created_at, updated_at) VALUES ($1, 'A', 'personal', $2, now(), now())`, e.org, e.account); err != nil {
		t.Fatal(err)
	}
	return e
}

// calendar makes a grant with a good credential and one calendar, and returns the calendar ID.
func (e *env) calendar(t *testing.T, providerCalendar string) uuid.UUID {
	t.Helper()
	grant, err := e.store.CreateGrant(t.Context(), e.org, e.account, "google", connector.Account{ID: providerCalendar}, connector.Credential{
		AccessToken: config.Secret("tok"), RefreshToken: "r", Expiry: time.Now().Add(time.Hour), Scopes: []string{"calendar"},
	})
	if err != nil {
		t.Fatal(err)
	}
	id := uuid.New()
	if _, err := e.owner.Exec(t.Context(), `INSERT INTO calendars (id, organization_id, grant_id, provider_calendar_id, display_name, color, access_role, tracked, created_at)
		VALUES ($1, $2, $3, $4, 'C', '', 'owner', true, now())`, id, e.org, grant, providerCalendar); err != nil {
		t.Fatal(err)
	}
	return id
}

// connection makes a connection from source to target in the state.
func (e *env) connection(t *testing.T, source, target, state string) uuid.UUID {
	t.Helper()
	id := uuid.New()
	if _, err := e.owner.Exec(t.Context(), `INSERT INTO connections (id, organization_id, source_calendar_id, target_calendar_id, level, state, created_at, updated_at)
		VALUES ($1, $2, $3, $4, 'busy', $5, now(), now())`, id, e.org, e.calendar(t, source), e.calendar(t, target), state); err != nil {
		t.Fatal(err)
	}
	// The row a pass locks.
	if _, err := e.owner.Exec(t.Context(), `INSERT INTO connection_sync_state (connection_id, organization_id, created_at, updated_at)
		VALUES ($1, $2, now(), now())`, id, e.org); err != nil {
		t.Fatal(err)
	}
	return id
}

func (e *env) setState(t *testing.T, id uuid.UUID, state string) {
	t.Helper()
	if _, err := e.owner.Exec(t.Context(), `UPDATE connections SET state = $2 WHERE id = $1`, id, state); err != nil {
		t.Fatal(err)
	}
}

func (e *env) rows(t *testing.T, table string) int {
	t.Helper()
	var n int
	if err := e.owner.QueryRow(t.Context(), `SELECT count(*) FROM `+table).Scan(&n); err != nil { //nolint:gosec // The names are the constants of the tests.
		t.Fatal(err)
	}
	return n
}

func (e *env) worker(interval time.Duration) *syncworker.Worker {
	logger := slog.New(slog.NewJSONHandler(e.logs, nil))
	engine := &syncengine.Engine{
		Connections: &syncengine.PgConnections{Pool: e.api},
		Providers: &syncengine.GrantProviders{
			Credentials: e.store, Connectors: map[string]syncengine.Connector{"google": e.fake},
		},
		Store:  &syncengine.PgStore{Pool: e.api},
		Logger: logger,
	}
	return &syncworker.Worker{
		Pool: e.api, Engine: engine, Interval: interval,
		Logger: logger,
	}
}

// meeting is a source event of one hour, tomorrow.
func meeting(id string) connector.Event {
	start := time.Now().UTC().Truncate(time.Hour).Add(24 * time.Hour)
	return connector.Event{ID: id, Start: start, End: start.Add(time.Hour), Busy: connector.BusyBusy, Title: "Dinner with X"}
}

func TestTickPassesActiveConnectionsOnly(t *testing.T) {
	e := newEnv(t)
	e.fake.put("src", meeting("e1"))
	e.fake.put("psrc", meeting("e2"))
	e.connection(t, "src", "tgt", "active")
	e.connection(t, "psrc", "ptgt", "paused")

	e.worker(time.Minute).Tick(t.Context())

	if n := e.fake.count("tgt"); n != 1 {
		t.Errorf("events in the target of the active connection = %d, want 1", n)
	}
	if n := e.fake.count("ptgt"); n != 0 || e.fake.readsOf("psrc") != 0 {
		t.Errorf("the paused connection was passed: %d events, %d reads", n, e.fake.readsOf("psrc"))
	}
	if n := e.rows(t, "copies"); n != 1 {
		t.Errorf("copies = %d, want 1", n)
	}
	logs := e.logs.String()
	// The engine and the worker share the logger: one line for the pass, from the worker.
	if n := strings.Count(logs, `"msg":"copies passed"`); n != 1 || !strings.Contains(logs, `"created":1`) {
		t.Errorf("the log has no line of the pass:\n%s", logs)
	}
	if strings.Contains(logs, "Dinner with X") {
		t.Errorf("the log holds event content:\n%s", logs)
	}
}

func TestTickEndsAConnection(t *testing.T) {
	e := newEnv(t)
	e.fake.put("src", meeting("e1"))
	e.fake.put("src", meeting("e2"))
	id := e.connection(t, "src", "tgt", "active")
	w := e.worker(time.Minute)
	w.Tick(t.Context())
	if e.fake.count("tgt") != 2 || e.rows(t, "copies") != 2 {
		t.Fatalf("setup: %d events, %d copies", e.fake.count("tgt"), e.rows(t, "copies"))
	}

	e.setState(t, id, "ending")
	w.Tick(t.Context())

	if n := e.fake.count("tgt"); n != 0 {
		t.Errorf("events left in the target = %d", n)
	}
	if e.rows(t, "copies") != 0 || e.rows(t, "connections") != 0 {
		t.Errorf("copies = %d, connections = %d, want none", e.rows(t, "copies"), e.rows(t, "connections"))
	}
	if e.fake.count("src") != 2 {
		t.Error("the source calendar changed")
	}
}

func TestTickKeepsAnEndingConnectionWhileCopiesRemain(t *testing.T) {
	e := newEnv(t)
	e.fake.put("src", meeting("e1"))
	id := e.connection(t, "src", "tgt", "active")
	w := e.worker(time.Minute)
	w.Tick(t.Context())
	e.setState(t, id, "ending")
	// The credential of the target is gone, so the delete cannot run.
	if _, err := e.owner.Exec(t.Context(), `UPDATE calendar_grants SET status = 'needs_attention', status_reason = 'reauthorize'
		WHERE id = (SELECT grant_id FROM calendars WHERE provider_calendar_id = 'tgt')`); err != nil {
		t.Fatal(err)
	}

	w.Tick(t.Context())

	if e.rows(t, "connections") != 1 || e.rows(t, "copies") != 1 {
		t.Errorf("connections = %d, copies = %d, want the connection and its copy kept", e.rows(t, "connections"), e.rows(t, "copies"))
	}
	if !strings.Contains(e.logs.String(), `"code":"reauthorize"`) {
		t.Errorf("the log has no code:\n%s", e.logs.String())
	}
}

func TestOneFailingConnectionDoesNotStopTheTick(t *testing.T) {
	e := newEnv(t)
	e.fake.put("bsrc", meeting("e1"))
	// The first connection has a source grant that needs attention. IDs are random, so make both
	// orders work: the good one must be passed either way.
	bad := e.connection(t, "asrc", "atgt", "active")
	e.connection(t, "bsrc", "btgt", "active")
	if _, err := e.owner.Exec(t.Context(), `UPDATE calendar_grants SET status = 'needs_attention', status_reason = 'reauthorize'
		WHERE id = (SELECT c.grant_id FROM calendars c JOIN connections n ON n.source_calendar_id = c.id WHERE n.id = $1)`, bad); err != nil {
		t.Fatal(err)
	}

	e.worker(time.Minute).Tick(t.Context())

	if e.fake.count("btgt") != 1 {
		t.Errorf("the good connection was not passed: %d events", e.fake.count("btgt"))
	}
	if !strings.Contains(e.logs.String(), `"code":"reauthorize"`) {
		t.Errorf("the failure is not logged with its code:\n%s", e.logs.String())
	}
}

func TestASecondWorkerSkipsAHeldConnection(t *testing.T) {
	e := newEnv(t)
	e.fake.put("src", meeting("e1"))
	e.connection(t, "src", "tgt", "active")
	release := make(chan struct{})
	e.fake.gate["src"] = release

	first := make(chan struct{})
	go func() {
		defer close(first)
		e.worker(time.Minute).Tick(context.WithoutCancel(t.Context()))
	}()
	select {
	case <-e.fake.entered:
	case <-time.After(10 * time.Second):
		t.Fatal("the first worker did not start its pass")
	}

	// The second worker finds the one connection locked and returns without a pass.
	done := make(chan struct{})
	go func() {
		defer close(done)
		e.worker(time.Minute).Tick(context.WithoutCancel(t.Context()))
	}()
	select {
	case <-done:
	case <-time.After(10 * time.Second):
		t.Fatal("the second worker waited for the lock")
	}
	if n := e.fake.readsOf("src"); n != 1 {
		t.Errorf("reads of the source = %d, want 1: only the first worker passes", n)
	}

	close(release)
	<-first
	if e.fake.count("tgt") != 1 {
		t.Errorf("the first worker did not finish its pass: %d events", e.fake.count("tgt"))
	}
}

func TestRun(t *testing.T) {
	e := newEnv(t)
	e.fake.put("src", meeting("e1"))
	e.connection(t, "src", "tgt", "active")

	ctx, cancel := context.WithCancel(t.Context())
	done := make(chan error, 1)
	go func() { done <- e.worker(20 * time.Millisecond).Run(ctx) }()

	deadline := time.Now().Add(10 * time.Second)
	for e.fake.readsOf("src") < 2 {
		if time.Now().After(deadline) {
			t.Fatal("Run did not tick twice")
		}
		time.Sleep(10 * time.Millisecond)
	}
	cancel()
	select {
	case err := <-done:
		if err != nil {
			t.Errorf("Run = %v after the context ended, want nil", err)
		}
	case <-time.After(10 * time.Second):
		t.Fatal("Run did not stop")
	}
	if e.fake.count("tgt") != 1 {
		t.Errorf("events in the target = %d, want 1 and no duplicate", e.fake.count("tgt"))
	}
}

func TestRunNeedsAPositiveInterval(t *testing.T) {
	e := newEnv(t)
	for _, d := range []time.Duration{0, -time.Second} {
		if err := e.worker(d).Run(t.Context()); err == nil {
			t.Errorf("Run with interval %v succeeded", d)
		}
	}
}

// recorder is a Deletions that records when it was called.
type recorder struct {
	mu    sync.Mutex
	calls int
	// seen is what the test saw of the copies when the call came.
	seen func() int
	at   []int
	err  error
}

func (r *recorder) FinishDeletions(context.Context) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.calls++
	if r.seen != nil {
		r.at = append(r.at, r.seen())
	}
	return r.err
}

func TestTickCallsDeletionsAfterTheSweep(t *testing.T) {
	e := newEnv(t)
	e.fake.put("src", meeting("e1"))
	e.connection(t, "src", "tgt", "active")
	rec := &recorder{seen: func() int { return e.rows(t, "copies") }}
	w := e.worker(time.Minute)
	w.Deletions = rec

	w.Tick(t.Context())

	if rec.calls != 1 {
		t.Fatalf("Deletions called %d times, want 1", rec.calls)
	}
	if len(rec.at) != 1 || rec.at[0] != 1 {
		t.Errorf("copies at the call = %v, want the pass done before it", rec.at)
	}
}

func TestADeletionErrorDoesNotStopTheTick(t *testing.T) {
	e := newEnv(t)
	e.fake.put("src", meeting("e1"))
	e.connection(t, "src", "tgt", "active")
	rec := &recorder{err: fmt.Errorf("provider down")}
	w := e.worker(time.Minute)
	w.Deletions = rec

	w.Tick(t.Context())
	w.Tick(t.Context())

	if rec.calls != 2 {
		t.Errorf("Deletions called %d times, want once for each tick", rec.calls)
	}
	if n := e.fake.count("tgt"); n != 1 {
		t.Errorf("the pass did not run: %d events", n)
	}
	if !strings.Contains(e.logs.String(), "account deletions failed") {
		t.Errorf("the error is not logged:\n%s", e.logs.String())
	}
}

// TestTickRemovesCopiesAndThenFinishesTheDeletion runs both phases through the real service: the
// first marks the account and ends its connection, a tick removes the copy from the target, and the
// next call of the second phase deletes the account.
func TestTickRemovesCopiesAndThenFinishesTheDeletion(t *testing.T) {
	e := newEnv(t)
	e.fake.put("src", meeting("e1"))
	e.connection(t, "src", "tgt", "active")
	w := e.worker(time.Minute)
	svc := &account.Service{
		Pool: e.api, Credentials: e.store,
		Connectors: map[string]any{"google": e.fake}, Logger: slog.New(slog.NewJSONHandler(e.logs, nil)),
	}
	w.Deletions = svc
	w.Tick(t.Context())
	if e.fake.count("tgt") != 1 {
		t.Fatalf("setup: %d events in the target", e.fake.count("tgt"))
	}

	pending, err := svc.Delete(t.Context(), e.account)
	if err != nil || !pending {
		t.Fatalf("Delete = %v, %v, want pending", pending, err)
	}
	w.Tick(t.Context())

	if n := e.fake.count("tgt"); n != 0 {
		t.Errorf("events left in the target = %d", n)
	}
	for _, table := range []string{"accounts", "organizations", "calendar_grants", "calendars", "connections", "copies"} {
		if n := e.rows(t, table); n != 0 {
			t.Errorf("%s has %d rows after the tick", table, n)
		}
	}
	if !strings.Contains(e.logs.String(), `"msg":"account deleted"`) || !strings.Contains(e.logs.String(), `"copies_left":0`) {
		t.Errorf("no line for the deletion:\n%s", e.logs.String())
	}
}

func TestDeletionRespectsCopiesAlreadyKept(t *testing.T) {
	e := newEnv(t)
	ctx := t.Context()
	e.fake.put("src", meeting("e1"))
	id := e.connection(t, "src", "tgt", "active")
	w := e.worker(time.Minute)
	svc := &account.Service{Pool: e.api, Credentials: e.store, Connectors: map[string]any{"google": e.fake}, Logger: slog.New(slog.NewJSONHandler(e.logs, nil))}
	w.Deletions = svc
	w.Tick(ctx)
	if e.fake.count("tgt") != 1 {
		t.Fatal("missing copy")
	}
	if _, err := e.owner.Exec(ctx, `UPDATE connections SET state='ending',keep_copies=true WHERE id=$1`, id); err != nil {
		t.Fatal(err)
	}
	if pending, err := svc.Delete(ctx, e.account); err != nil || !pending {
		t.Fatalf("delete: %v, %v", pending, err)
	}
	w.Tick(ctx)
	if e.fake.count("tgt") != 1 || e.fake.count("src") != 1 || e.rows(t, "accounts") != 0 {
		t.Fatal("deletion changed kept events or stalled")
	}
}

func TestWorkersDeleteOnlySharedCopies(t *testing.T) {
	e := newEnv(t)
	ctx := t.Context()
	sender, _, shared, _ := sharedSource(t, e)
	own := uuid.New()
	if _, err := e.owner.Exec(ctx, `INSERT INTO connections(id,organization_id,source_calendar_id,target_calendar_id,level,state,created_at,updated_at)
 SELECT $1,organization_id,$2,target_calendar_id,'busy','active',now(),now() FROM connections WHERE id=$3`, own, e.calendar(t, "private"), shared); err != nil {
		t.Fatal(err)
	}
	if _, err := e.owner.Exec(ctx, `INSERT INTO connection_sync_state(connection_id,organization_id,created_at,updated_at) VALUES($1,$2,now(),now())`, own, e.org); err != nil {
		t.Fatal(err)
	}
	e.fake.put("src", meeting("shared"))
	e.fake.put("private", meeting("private"))
	e.fake.put("tgt", meeting("original"))
	e.worker(time.Minute).Tick(ctx)
	if e.fake.count("tgt") != 3 || e.rows(t, "copies") != 2 {
		t.Fatal("expected an original and two copies")
	}
	svc := &account.Service{Pool: e.api, Credentials: e.store, Connectors: map[string]any{"google": e.fake}, Logger: slog.New(slog.NewJSONHandler(e.logs, nil))}
	if pending, err := svc.Delete(ctx, sender.account); err != nil || !pending {
		t.Fatalf("delete: %v, %v", pending, err)
	}
	var workers sync.WaitGroup
	for range 2 {
		workers.Go(func() {
			w := e.worker(time.Minute)
			w.Deletions = svc
			w.Tick(ctx)
		})
	}
	workers.Wait()
	if strings.Count(e.logs.String(), `"msg":"account deleted"`) != 1 || e.rows(t, "accounts") != 1 {
		t.Fatal("expected one completed deletion")
	}
	if e.fake.count("tgt") != 2 || e.fake.events["tgt"]["original"].ID != "original" || e.rows(t, "copies") != 1 || !e.runState(t, own).Synced {
		t.Fatal("deletion changed an unrelated event or copy")
	}
}
