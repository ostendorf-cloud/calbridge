// SPDX-License-Identifier: Elastic-2.0

package poller_test

import (
	"bytes"
	"context"
	"log/slog"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/ostendorf-cloud/calbridge/internal/calendar"
	"github.com/ostendorf-cloud/calbridge/internal/config"
	"github.com/ostendorf-cloud/calbridge/internal/connector"
	"github.com/ostendorf-cloud/calbridge/internal/db/dbtest"
	"github.com/ostendorf-cloud/calbridge/internal/poller"
	"github.com/ostendorf-cloud/calbridge/internal/secretbox"
)

const interval = 5 * time.Minute

var start = time.Date(2026, 12, 20, 12, 0, 0, 0, time.UTC)

// clock is a clock a test moves.
type clock struct {
	mu  sync.Mutex
	now time.Time
}

func (c *clock) Now() time.Time {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.now
}

func (c *clock) Advance(d time.Duration) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.now = c.now.Add(d)
}

// logBuffer is a log output that two goroutines can write.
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

func ring(t *testing.T, current string, ids ...string) *secretbox.Keyring {
	t.Helper()
	keys := map[string][]byte{}
	for i, id := range ids {
		keys[id] = bytes.Repeat([]byte{byte(i + 1)}, secretbox.KeySize)
	}
	k, err := secretbox.New(current, keys)
	if err != nil {
		t.Fatal(err)
	}
	return k
}

type env struct {
	// Pool is the owner of the tables, for fixtures and checks. API is the restricted role the
	// Store uses, so row-level security applies.
	Pool  *pgxpool.Pool
	API   *pgxpool.Pool
	Store *calendar.Store
	Clock *clock
	Logs  *logBuffer
	Org   uuid.UUID
	Acct  uuid.UUID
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

// sealedBy counts the credentials and the sync tokens a key seals, as the owner.
func (e *env) sealedBy(t *testing.T, keyID string) (credentials, tokens int64) {
	t.Helper()
	if err := e.Pool.QueryRow(t.Context(),
		`SELECT (SELECT count(*) FROM calendar_grants WHERE credential_key_id = $1),
		        (SELECT count(*) FROM calendar_sync_state WHERE sync_token_key_id = $1)`, keyID).Scan(&credentials, &tokens); err != nil {
		t.Fatal(err)
	}
	return credentials, tokens
}

func newEnv(t *testing.T, keys *secretbox.Keyring) *env {
	t.Helper()
	url := dbtest.NewMigrated(t)
	pool, api := openPool(t, url), openPool(t, dbtest.APIURL(url))
	c := &clock{now: start}
	e := &env{Pool: pool, API: api, Clock: c, Logs: &logBuffer{}, Org: uuid.New(), Acct: uuid.New()}
	e.Store = &calendar.Store{Pool: api, Keys: keys, Now: c.Now}
	if _, err := pool.Exec(t.Context(), `INSERT INTO accounts (id, display_name, state, created_at, updated_at) VALUES ($1, 'A', 'active', $2, $2)`, e.Acct, start); err != nil {
		t.Fatal(err)
	}
	if _, err := pool.Exec(t.Context(), `INSERT INTO organizations (id, name, kind, owner_account_id, created_at, updated_at) VALUES ($1, 'A', 'personal', $2, $3, $3)`, e.Org, e.Acct, start); err != nil {
		t.Fatal(err)
	}
	return e
}

// poller returns a poller of the environment with the providers.
func (e *env) poller(providers map[string]poller.Provider) *poller.Poller {
	return &poller.Poller{
		Store: e.Store, Providers: providers, Interval: interval, Now: e.Clock.Now,
		Logger: slog.New(slog.NewJSONHandler(e.Logs, &slog.HandlerOptions{Level: slog.LevelDebug})),
	}
}

func (e *env) grant(t *testing.T, store *calendar.Store, provider, accountID, access string) uuid.UUID {
	t.Helper()
	id, err := store.CreateGrant(t.Context(), e.Org, e.Acct, provider, connector.Account{ID: accountID, Email: accountID + "@example.org"}, connector.Credential{
		AccessToken: config.Secret(access), RefreshToken: config.Secret("refresh-" + access),
		Expiry: start.Add(time.Hour), Scopes: []string{"calendar.readonly"},
	})
	if err != nil {
		t.Fatalf("CreateGrant: %v", err)
	}
	return id
}

// state is a row of calendar_sync_state with the calendar's provider ID.
type state struct {
	Calendar    string
	Tracked     bool
	LastSynced  *time.Time
	LastError   *string
	Events      int
	TokenKeyID  *string
	TokenCipher []byte
}

func (e *env) states(t *testing.T, grant uuid.UUID) map[string]state {
	t.Helper()
	rows, err := e.Pool.Query(t.Context(), `SELECT c.provider_calendar_id, c.tracked, s.last_synced_at, s.last_error_code,
		COALESCE(s.events_in_window, 0), s.sync_token_key_id, s.sync_token_ciphertext
		FROM calendars c LEFT JOIN calendar_sync_state s ON s.calendar_id = c.id WHERE c.grant_id = $1`, grant)
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	out := map[string]state{}
	for rows.Next() {
		var s state
		if err := rows.Scan(&s.Calendar, &s.Tracked, &s.LastSynced, &s.LastError, &s.Events, &s.TokenKeyID, &s.TokenCipher); err != nil {
			t.Fatal(err)
		}
		out[s.Calendar] = s
	}
	return out
}

// dumpAll returns every row of every table of the database as JSON text.
func (e *env) dumpAll(t *testing.T) string {
	t.Helper()
	ctx := t.Context()
	rows, err := e.Pool.Query(ctx, `SELECT table_name FROM information_schema.tables WHERE table_schema = 'public'`)
	if err != nil {
		t.Fatal(err)
	}
	var tables []string
	for rows.Next() {
		var name string
		if err := rows.Scan(&name); err != nil {
			t.Fatal(err)
		}
		tables = append(tables, name)
	}
	rows.Close()
	var all strings.Builder
	for _, name := range tables {
		r, err := e.Pool.Query(ctx, `SELECT row_to_json(t)::text FROM "`+name+`" t`)
		if err != nil {
			t.Fatal(err)
		}
		for r.Next() {
			var doc string
			if err := r.Scan(&doc); err != nil {
				t.Fatal(err)
			}
			all.WriteString(name + " " + doc + "\n")
		}
		r.Close()
	}
	return all.String()
}

// fake is a provider whose answers a test sets. Every call is counted.
type fake struct {
	mu sync.Mutex

	calendars    func(cred connector.Credential) ([]connector.Calendar, error)
	changes      func(cred connector.Credential, calendarID string, cursor *connector.Cursor) (connector.Changes, error)
	refresh      func(cred connector.Credential) (connector.Credential, error)
	refreshes    int
	changesCalls map[string]int
	cursors      map[string][]*connector.Cursor
}

func newFake() *fake {
	f := &fake{changesCalls: map[string]int{}, cursors: map[string][]*connector.Cursor{}}
	f.calendars = func(connector.Credential) ([]connector.Calendar, error) {
		return []connector.Calendar{
			{ID: "primary", Name: "Anna", Color: "#111111", Role: connector.RoleOwner},
			{ID: "team", Name: "Team", Color: "#222222", Role: connector.RoleWriter},
			{ID: "holidays", Name: "Holidays", Color: "#333333", Role: connector.RoleReader},
		}, nil
	}
	f.changes = func(_ connector.Credential, id string, cursor *connector.Cursor) (connector.Changes, error) {
		return connector.Changes{Full: cursor == nil, Next: connector.Cursor{Window: connector.WindowAt(start), Token: "token-" + id}}, nil
	}
	f.refresh = func(c connector.Credential) (connector.Credential, error) {
		c.AccessToken, c.Expiry = "refreshed", start.Add(time.Hour)
		return c, nil
	}
	return f
}

func (f *fake) AuthCodeURL(string, string) string { return "" }

func (f *fake) Exchange(context.Context, string, string) (connector.Credential, connector.Account, error) {
	return connector.Credential{}, connector.Account{}, nil
}

func (f *fake) Refresh(_ context.Context, c connector.Credential) (connector.Credential, error) {
	f.mu.Lock()
	f.refreshes++
	fn := f.refresh
	f.mu.Unlock()
	return fn(c)
}

func (f *fake) Calendars(_ context.Context, c connector.Credential) ([]connector.Calendar, error) {
	f.mu.Lock()
	fn := f.calendars
	f.mu.Unlock()
	return fn(c)
}

func (f *fake) Changes(_ context.Context, c connector.Credential, id string, cursor *connector.Cursor, _ time.Time) (connector.Changes, error) {
	f.mu.Lock()
	f.changesCalls[id]++
	var seen *connector.Cursor
	if cursor != nil {
		cp := *cursor
		seen = &cp
	}
	f.cursors[id] = append(f.cursors[id], seen)
	fn := f.changes
	f.mu.Unlock()
	return fn(c, id, cursor)
}

func (f *fake) refreshCount() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.refreshes
}

func (f *fake) calls(id string) int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.changesCalls[id]
}

func (f *fake) cursorsOf(id string) []*connector.Cursor {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]*connector.Cursor(nil), f.cursors[id]...)
}

func providers(p poller.Provider) map[string]poller.Provider {
	return map[string]poller.Provider{"google": p}
}

func codeErr(c connector.Code) error { return &connector.Error{Code: c} }

func ctxWithCancel(t *testing.T) (context.Context, context.CancelFunc) {
	t.Helper()
	return context.WithCancel(t.Context())
}
