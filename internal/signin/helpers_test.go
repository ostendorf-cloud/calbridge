// SPDX-License-Identifier: Elastic-2.0

package signin_test

import (
	"sync"
	"testing"
	"time"

	"github.com/google/uuid"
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

// resolveWith runs SignIn for a provider and commits on success.
func (e *env) resolveWith(t *testing.T, provider string, claims signin.Claims, token string) (string, error) {
	t.Helper()
	id, _, err := e.svc.SignIn(t.Context(), provider, claims, token)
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

// register makes an account through an invitation and returns its ID.
func (e *env) register(t *testing.T, provider, subject, email string) uuid.UUID {
	t.Helper()
	id, _, err := e.svc.SignIn(t.Context(), provider, claimsFor(subject, email), e.invite(t, email))
	if err != nil {
		t.Fatalf("register %s: %v", email, err)
	}
	return id
}

// audit returns the actions of the audit entries of the identity subject, oldest first.
func (e *env) audit(t *testing.T) []string {
	t.Helper()
	rows, err := e.owner.Query(t.Context(), "SELECT action FROM audit_events ORDER BY at, id")
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	var out []string
	for rows.Next() {
		var a string
		if err := rows.Scan(&a); err != nil {
			t.Fatal(err)
		}
		out = append(out, a)
	}
	return out
}

// identityCount is the number of identities of the account.
func (e *env) identityCount(t *testing.T, account uuid.UUID) int {
	t.Helper()
	var n int
	if err := e.owner.QueryRow(t.Context(), "SELECT count(*) FROM identities WHERE account_id = $1", account).Scan(&n); err != nil {
		t.Fatal(err)
	}
	return n
}
