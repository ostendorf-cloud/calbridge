// SPDX-License-Identifier: Elastic-2.0

package signin_test

import (
	"sync"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/ostendorf-cloud/calbridge/internal/db/dbtest"
	"github.com/ostendorf-cloud/calbridge/internal/invitation"
	"github.com/ostendorf-cloud/calbridge/internal/signin"
)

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

type env struct {
	svc *signin.Service
	inv *invitation.Service
	// pool runs as the API role, which row-level security binds. owner is the owner of the
	// tables, for raw reads.
	pool  *pgxpool.Pool
	owner *pgxpool.Pool
	clk   *clock
}

func newEnv(t *testing.T) *env {
	t.Helper()
	url := dbtest.NewMigrated(t)
	owner := openPool(t, url)
	pool := openPool(t, dbtest.APIURL(url))
	c := &clock{now: start}
	inv := &invitation.Service{Pool: pool, Now: c.Now}
	return &env{svc: &signin.Service{Pool: pool, Invitations: inv, Now: c.Now}, inv: inv, pool: pool, owner: owner, clk: c}
}

func openPool(t *testing.T, url string) *pgxpool.Pool {
	t.Helper()
	cfg, err := pgxpool.ParseConfig(url)
	if err != nil {
		t.Fatalf("parse URL: %v", err)
	}
	cfg.MaxConns = 16
	pool, err := pgxpool.NewWithConfig(t.Context(), cfg)
	if err != nil {
		t.Fatalf("open pool: %v", err)
	}
	t.Cleanup(pool.Close)
	return pool
}

func (e *env) invite(t *testing.T, email string) string {
	t.Helper()
	created, err := e.inv.Create(t.Context(), email, "", 0)
	if err != nil {
		t.Fatalf("create invitation: %v", err)
	}
	return created.Token
}

// resolve runs ResolveSignIn in a transaction that commits on success.
func (e *env) resolve(t *testing.T, claims signin.Claims, token string) (string, error) {
	t.Helper()
	id, _, err := e.svc.SignIn(t.Context(), signin.ProviderGoogle, claims, token)
	return id.String(), err
}

func (e *env) count(t *testing.T, table string) int {
	t.Helper()
	var n int
	if err := e.owner.QueryRow(t.Context(), "SELECT count(*) FROM "+table).Scan(&n); err != nil {
		t.Fatalf("count %s: %v", table, err)
	}
	return n
}

// resolveRolledBack runs ResolveSignIn and rolls back whatever the result.
func (e *env) resolveRolledBack(t *testing.T, claims signin.Claims, token string) error {
	t.Helper()
	tx, err := e.pool.Begin(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = tx.Rollback(t.Context()) }()
	_, err = e.svc.ResolveSignIn(t.Context(), tx, signin.ProviderGoogle, claims, token)
	return err
}
