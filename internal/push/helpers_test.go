// SPDX-License-Identifier: Elastic-2.0

package push_test

import (
	"bytes"
	"context"
	"fmt"
	"log/slog"
	"sync"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/ostendorf-cloud/calbridge/internal/calendar"
	"github.com/ostendorf-cloud/calbridge/internal/config"
	"github.com/ostendorf-cloud/calbridge/internal/connector"
	"github.com/ostendorf-cloud/calbridge/internal/db/dbtest"
	"github.com/ostendorf-cloud/calbridge/internal/push"
	"github.com/ostendorf-cloud/calbridge/internal/secretbox"
	"github.com/ostendorf-cloud/calbridge/internal/syncengine"
	"github.com/ostendorf-cloud/calbridge/internal/syncworker"
)

var t0 = time.Date(2026, 12, 21, 12, 0, 0, 0, time.UTC)

const address = "https://api.example.com/v1/push/google"

type watchCall struct {
	calendar string
	channel  connector.Channel
}

type stopCall struct{ channel, resource string }

// fakeProvider is the Google side: it opens and stops channels in memory, and reads and writes
// the events of calendars for the engine. A calendar is named by the ID at its provider.
type fakeProvider struct {
	now      func() time.Time
	lifetime time.Duration

	mu      sync.Mutex
	watches []watchCall
	stops   []stopCall
	// watchErr and stopErr, when set, are the code of the next calls.
	watchErr connector.Code
	stopErr  connector.Code
	refresh  int
	// gate, when set, holds every Watch until it is closed. entered gets a value when one begins.
	gate    chan struct{}
	entered chan struct{}

	events map[string]map[string]connector.Event
	reads  map[string]int
	next   int
}

func newFakeProvider(now func() time.Time) *fakeProvider {
	return &fakeProvider{
		now: now, lifetime: 7 * 24 * time.Hour, entered: make(chan struct{}, 16),
		events: map[string]map[string]connector.Event{}, reads: map[string]int{},
	}
}

func (f *fakeProvider) AuthCodeURL(string, string) string { return "" }
func (f *fakeProvider) Exchange(context.Context, string, string) (connector.Credential, connector.Account, error) {
	return connector.Credential{}, connector.Account{}, nil
}

func (f *fakeProvider) Refresh(context.Context, connector.Credential) (connector.Credential, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.refresh++
	return connector.Credential{AccessToken: config.Secret(fmt.Sprintf("fresh%d", f.refresh)), RefreshToken: "r", Expiry: f.now().Add(time.Hour)}, nil
}

func (f *fakeProvider) Watch(ctx context.Context, _ connector.Credential, cal string, ch connector.Channel) (connector.WatchResult, error) {
	f.mu.Lock()
	gate := f.gate
	f.mu.Unlock()
	if gate != nil {
		f.entered <- struct{}{}
		select {
		case <-gate:
		case <-ctx.Done():
			return connector.WatchResult{}, ctx.Err()
		}
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	f.watches = append(f.watches, watchCall{calendar: cal, channel: ch})
	if f.watchErr != "" {
		return connector.WatchResult{}, &connector.Error{Code: f.watchErr}
	}
	return connector.WatchResult{
		ResourceID: fmt.Sprintf("resource-%d", len(f.watches)), Expires: f.now().Add(f.lifetime),
	}, nil
}

func (f *fakeProvider) RenewChannel(context.Context, connector.Credential, string, string) (connector.WatchResult, error) {
	return connector.WatchResult{}, connector.ErrNoRenewal
}

func (f *fakeProvider) StopChannel(_ context.Context, _ connector.Credential, channelID, resourceID string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.stops = append(f.stops, stopCall{channel: channelID, resource: resourceID})
	if f.stopErr != "" {
		return &connector.Error{Code: f.stopErr}
	}
	return nil
}

func (f *fakeProvider) Calendars(context.Context, connector.Credential) ([]connector.Calendar, error) {
	return nil, nil
}

func (f *fakeProvider) Changes(_ context.Context, _ connector.Credential, cal string, _ *connector.Cursor, _ time.Time) (connector.Changes, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.reads[cal]++
	var out []connector.Event
	for _, ev := range f.events[cal] {
		out = append(out, ev)
	}
	return connector.Changes{Events: out, Full: true}, nil
}

func (f *fakeProvider) Create(_ context.Context, _ connector.Credential, cal, copyID string, c connector.Copy) (string, error) {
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

func (f *fakeProvider) Update(context.Context, connector.Credential, string, string, string, connector.Copy) error {
	return nil
}

func (f *fakeProvider) Delete(_ context.Context, _ connector.Credential, cal, id string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	delete(f.events[cal], id)
	return nil
}

func (f *fakeProvider) put(cal string, ev connector.Event) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.events[cal] == nil {
		f.events[cal] = map[string]connector.Event{}
	}
	f.events[cal][ev.ID] = ev
}

func (f *fakeProvider) count(cal string) int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return len(f.events[cal])
}

func (f *fakeProvider) watched() []watchCall {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]watchCall(nil), f.watches...)
}

func (f *fakeProvider) stopped() []stopCall {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]stopCall(nil), f.stops...)
}

// clock is a clock the tests move.
type clock struct {
	mu sync.Mutex
	t  time.Time
}

func (c *clock) now() time.Time {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.t
}

func (c *clock) set(t time.Time) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.t = t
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
	prov       *fakeProvider
	clock      *clock
	logs       *logBuffer
	logger     *slog.Logger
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
	clk := &clock{t: t0}
	e := &env{
		owner: openPool(t, url), api: openPool(t, dbtest.APIURL(url)), clock: clk, logs: &logBuffer{},
		org: uuid.New(), account: uuid.New(),
	}
	e.prov = newFakeProvider(clk.now)
	e.logger = slog.New(slog.NewJSONHandler(e.logs, &slog.HandlerOptions{Level: slog.LevelDebug}))
	e.store = &calendar.Store{Pool: e.api, Keys: keys, Now: clk.now}
	ctx := t.Context()
	if _, err := e.owner.Exec(ctx, `INSERT INTO accounts (id, display_name, state, created_at, updated_at) VALUES ($1, 'A', 'active', now(), now())`, e.account); err != nil {
		t.Fatal(err)
	}
	if _, err := e.owner.Exec(ctx, `INSERT INTO organizations (id, name, kind, owner_account_id, created_at, updated_at) VALUES ($1, 'A', 'personal', $2, now(), now())`, e.org, e.account); err != nil {
		t.Fatal(err)
	}
	return e
}

// grant makes a Google grant with a good credential and returns its ID.
func (e *env) grant(t *testing.T, accountID string) uuid.UUID {
	t.Helper()
	id, err := e.store.CreateGrant(t.Context(), e.org, e.account, "google", connector.Account{ID: accountID}, connector.Credential{
		AccessToken: config.Secret("tok"), RefreshToken: "r", Expiry: e.clock.now().Add(time.Hour), Scopes: []string{"calendar"},
	})
	if err != nil {
		t.Fatal(err)
	}
	return id
}

// calendar adds a calendar to the grant and returns its ID.
func (e *env) calendar(t *testing.T, grant uuid.UUID, providerID string, tracked bool) uuid.UUID {
	t.Helper()
	id := uuid.New()
	if _, err := e.owner.Exec(t.Context(), `INSERT INTO calendars (id, organization_id, grant_id, provider_calendar_id, display_name, color, access_role, tracked, created_at)
		VALUES ($1, $2, $3, $4, 'C', '', 'owner', $5, now())`, id, e.org, grant, providerID, tracked); err != nil {
		t.Fatal(err)
	}
	return id
}

// connection makes a connection between two calendars in the state.
func (e *env) connection(t *testing.T, source, target uuid.UUID, state string) uuid.UUID {
	t.Helper()
	id := uuid.New()
	if _, err := e.owner.Exec(t.Context(), `INSERT INTO connections (id, organization_id, source_calendar_id, target_calendar_id, level, state, created_at, updated_at)
		VALUES ($1, $2, $3, $4, 'busy', $5, now(), now())`, id, e.org, source, target, state); err != nil {
		t.Fatal(err)
	}
	// The row a pass locks.
	if _, err := e.owner.Exec(t.Context(), `INSERT INTO connection_sync_state (connection_id, organization_id, created_at, updated_at)
		VALUES ($1, $2, now(), now())`, id, e.org); err != nil {
		t.Fatal(err)
	}
	return id
}

func (e *env) setState(t *testing.T, connection uuid.UUID, state string) {
	t.Helper()
	if _, err := e.owner.Exec(t.Context(), `UPDATE connections SET state = $2 WHERE id = $1`, connection, state); err != nil {
		t.Fatal(err)
	}
}

// source makes a calendar that is the source of an active connection, in a grant of its own.
func (e *env) source(t *testing.T, name string) (calendarID uuid.UUID) {
	t.Helper()
	src := e.calendar(t, e.grant(t, name), name, true)
	e.connection(t, src, e.calendar(t, e.grant(t, name+"-target"), name+"-target", true), "active")
	return src
}

// channel inserts a channel row with the token and returns its ID.
func (e *env) channel(t *testing.T, calendarID uuid.UUID, token, resource string, expires time.Time) uuid.UUID {
	t.Helper()
	id := uuid.New()
	if _, err := e.owner.Exec(t.Context(), `INSERT INTO push_channels (id, organization_id, calendar_id, provider, provider_resource_id, token_hash, expires_at, renew_at, created_at)
		VALUES ($1, $2, $3, 'google', $4, $5, $6, $7, $8)`,
		id, e.org, calendarID, resource, push.HashToken(token), expires, push.RenewAt(e.clock.now(), expires), e.clock.now()); err != nil {
		t.Fatal(err)
	}
	return id
}

type channelRow struct {
	ID         uuid.UUID
	CalendarID uuid.UUID
	ResourceID string
	TokenHash  []byte
	ExpiresAt  time.Time
	RenewAt    time.Time
}

func (e *env) channels(t *testing.T) []channelRow {
	t.Helper()
	rows, err := e.owner.Query(t.Context(), `SELECT id, calendar_id, provider_resource_id, token_hash, expires_at, renew_at FROM push_channels ORDER BY created_at, id`)
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	var out []channelRow
	for rows.Next() {
		var r channelRow
		if err := rows.Scan(&r.ID, &r.CalendarID, &r.ResourceID, &r.TokenHash, &r.ExpiresAt, &r.RenewAt); err != nil {
			t.Fatal(err)
		}
		out = append(out, r)
	}
	if err := rows.Err(); err != nil {
		t.Fatal(err)
	}
	return out
}

func (e *env) grantStatus(t *testing.T, grant uuid.UUID) (status, reason string) {
	t.Helper()
	var r *string
	if err := e.owner.QueryRow(t.Context(), `SELECT status, status_reason FROM calendar_grants WHERE id = $1`, grant).Scan(&status, &r); err != nil {
		t.Fatal(err)
	}
	if r != nil {
		reason = *r
	}
	return status, reason
}

func (e *env) keeper() *push.Keeper {
	return &push.Keeper{
		Store: e.store, Name: "google", Provider: e.prov, Address: address, Interval: time.Minute, Logger: e.logger, Now: e.clock.now,
	}
}

func (e *env) passer() *syncworker.Passer {
	return &syncworker.Passer{
		Pool: e.api, Logger: e.logger,
		Engine: &syncengine.Engine{
			Connections: &syncengine.PgConnections{Pool: e.api},
			Providers: &syncengine.GrantProviders{
				Credentials: e.store, Connectors: map[string]syncengine.Connector{"google": e.prov},
			},
			Store:  &syncengine.PgStore{Pool: e.api},
			Logger: e.logger,
		},
	}
}

// grantOf returns the grant of a calendar.
func (e *env) grantOf(t *testing.T, calendarID uuid.UUID) uuid.UUID {
	t.Helper()
	var id uuid.UUID
	if err := e.owner.QueryRow(t.Context(), `SELECT grant_id FROM calendars WHERE id = $1`, calendarID).Scan(&id); err != nil {
		t.Fatal(err)
	}
	return id
}
