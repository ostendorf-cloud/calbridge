// SPDX-License-Identifier: Elastic-2.0

package account_test

import (
	"bytes"
	"fmt"
	"log/slog"
	"regexp"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/ostendorf-cloud/calbridge/internal/account"
	"github.com/ostendorf-cloud/calbridge/internal/calendar"
	"github.com/ostendorf-cloud/calbridge/internal/config"
	"github.com/ostendorf-cloud/calbridge/internal/db/dbtest"
	"github.com/ostendorf-cloud/calbridge/internal/db/dbtest/legacy"
	"github.com/ostendorf-cloud/calbridge/internal/mail/mailtest"
	"github.com/ostendorf-cloud/calbridge/internal/secretbox"
	"github.com/ostendorf-cloud/calbridge/internal/share"
)

var start = time.Date(2026, 12, 20, 12, 0, 0, 0, time.UTC)

var tokenInLink = regexp.MustCompile(`https://app\.example\.org/shares/accept#([A-Za-z0-9_-]{43})`)

const day = 24 * time.Hour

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

// person is an account that redeemed an invitation.
type person struct {
	Account uuid.UUID
	Org     uuid.UUID
	Name    string
	Email   string
}

type env struct {
	Accounts    *account.Service
	Calendars   *calendar.Store
	Google      *fakeGoogle
	Shares      *share.Service
	Invitations *legacy.Service
	// Pool is a pool of the owner of the tables, which row-level security does not bind. The
	// tests read the raw rows and make fixtures with it. The services run as the API role.
	Pool *pgxpool.Pool
	Time *clock
	Mail *mailtest.Recorder
}

func openPool(t *testing.T, url string) *pgxpool.Pool {
	t.Helper()
	cfg, err := pgxpool.ParseConfig(url)
	if err != nil {
		t.Fatalf("parse URL: %v", err)
	}
	cfg.MaxConns = 20
	pool, err := pgxpool.NewWithConfig(t.Context(), cfg)
	if err != nil {
		t.Fatalf("open pool: %v", err)
	}
	t.Cleanup(pool.Close)
	return pool
}

func newEnv(t *testing.T) *env {
	t.Helper()
	url := dbtest.NewMigrated(t)
	owner := openPool(t, url)
	api := openPool(t, dbtest.APIURL(url))
	c := &clock{now: start}
	rec := &mailtest.Recorder{}
	limits := config.ShareLimits{MaxOpenOffers: 50, MaxAccepted: 50, MaxOffersPerDay: 500, OfferTTL: 14 * day}
	keys, err := secretbox.New("a", map[string][]byte{"a": bytes.Repeat([]byte{1}, secretbox.KeySize)})
	if err != nil {
		t.Fatal(err)
	}
	store := &calendar.Store{Pool: api, Keys: keys, Now: c.Now}
	google := &fakeGoogle{}
	return &env{
		Calendars: store, Google: google,
		Accounts: &account.Service{
			Pool: api, Now: c.Now, Credentials: store,
			Connectors: map[string]any{"google": google},
			Logger:     slog.New(slog.DiscardHandler),
		},
		Shares:      &share.Service{Pool: api, Now: c.Now, Limits: limits, Mail: rec, AppURL: "https://app.example.org/"},
		Invitations: &legacy.Service{Pool: api, Now: c.Now},
		Pool:        owner, Time: c, Mail: rec,
	}
}

// person invites an address and redeems the invitation, as the sign-in will do.
func (e *env) person(t *testing.T, name string) person {
	t.Helper()
	p := person{Name: name, Email: strings.ToLower(strings.ReplaceAll(name, " ", ".")) + "@example.org"}
	created, err := e.Invitations.Create(t.Context(), p.Email, "invited "+name, time.Hour)
	if err != nil {
		t.Fatalf("create invitation: %v", err)
	}
	tx, err := e.Invitations.Pool.Begin(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = tx.Rollback(t.Context()) }()
	redeemed, err := e.Invitations.Redeem(t.Context(), tx, created.Token, p.Email, name, "en")
	if err != nil {
		t.Fatalf("redeem: %v", err)
	}
	if err := tx.Commit(t.Context()); err != nil {
		t.Fatal(err)
	}
	p.Account, p.Org = redeemed.AccountID, redeemed.OrganizationID
	return p
}

// offer makes an offer to an address and returns the share and its token.
func (e *env) offer(t *testing.T, from person, to string) (share.Share, string) {
	t.Helper()
	s, err := e.Shares.Offer(t.Context(), from.Account, from.Org, to, share.LevelTitle)
	if err != nil {
		t.Fatalf("Offer: %v", err)
	}
	msgs := e.Mail.Messages()
	m := tokenInLink.FindStringSubmatch(msgs[len(msgs)-1].Text)
	if m == nil {
		t.Fatalf("no link in the mail:\n%s", msgs[len(msgs)-1].Text)
	}
	return s, m[1]
}

// shared makes an accepted share from one person to another.
func (e *env) shared(t *testing.T, from, to person) share.Share {
	t.Helper()
	s, token := e.offer(t, from, to.Email)
	if _, err := e.Shares.Accept(t.Context(), to.Account, token); err != nil {
		t.Fatalf("Accept: %v", err)
	}
	return s
}

func (e *env) audit(t *testing.T, p person) []share.AuditEntry {
	t.Helper()
	page, err := e.Shares.Audit(t.Context(), p.Account, p.Org, nil, share.MaxAuditPage)
	if err != nil {
		t.Fatalf("Audit: %v", err)
	}
	return page.Entries
}

// holders is every column that references accounts or organizations through a foreign key.
type holder struct{ Table, Column, References string }

func (e *env) holders(t *testing.T) []holder {
	t.Helper()
	rows, err := e.Pool.Query(t.Context(), `
		SELECT c.conrelid::regclass::text, a.attname, c.confrelid::regclass::text
		FROM pg_constraint c
		JOIN pg_attribute a ON a.attrelid = c.conrelid AND a.attnum = ANY (c.conkey)
		WHERE c.contype = 'f' AND c.confrelid IN ('accounts'::regclass, 'organizations'::regclass, 'accounts_go.accounts'::regclass)
		ORDER BY 1, 2`)
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	var out []holder
	for rows.Next() {
		var h holder
		if err := rows.Scan(&h.Table, &h.Column, &h.References); err != nil {
			t.Fatal(err)
		}
		out = append(out, h)
	}
	if err := rows.Err(); err != nil {
		t.Fatal(err)
	}
	return out
}

// rowsOf counts, for every foreign key to accounts or organizations, the rows that hold the
// account ID or the organization ID of the person. It reads the catalog, so a table that a later
// migration adds is counted without a change here. The result names each table and column that
// holds a row.
func (e *env) rowsOf(t *testing.T, p person) map[string]int {
	t.Helper()
	out := map[string]int{}
	for _, h := range e.holders(t) {
		id := p.Account
		if h.References == "organizations" {
			id = p.Org
		}
		query := fmt.Sprintf("SELECT count(*) FROM %s WHERE %s = $1", pgx.Identifier(strings.Split(h.Table, ".")).Sanitize(), pgx.Identifier{h.Column}.Sanitize())
		var n int
		if err := e.Pool.QueryRow(t.Context(), query, id).Scan(&n); err != nil {
			t.Fatalf("count %s.%s: %v", h.Table, h.Column, err)
		}
		if n > 0 {
			out[h.Table+"."+h.Column] = n
		}
	}
	return out
}

// tablesHolding lists the tables with a row whose text holds the needle.
func (e *env) tablesHolding(t *testing.T, needle string) []string {
	t.Helper()
	rows, err := e.Pool.Query(t.Context(), `SELECT CASE WHEN table_schema='public' THEN table_name ELSE table_schema||'.'||table_name END
 FROM information_schema.tables WHERE table_schema IN ('public','accounts_go') AND table_type = 'BASE TABLE' ORDER BY 1`)
	if err != nil {
		t.Fatal(err)
	}
	var names []string
	for rows.Next() {
		var name string
		if err := rows.Scan(&name); err != nil {
			t.Fatal(err)
		}
		names = append(names, name)
	}
	rows.Close()
	var found []string
	for _, name := range names {
		query := fmt.Sprintf("SELECT count(*) FROM %s r WHERE r::text ILIKE '%%' || $1 || '%%'", pgx.Identifier(strings.Split(name, ".")).Sanitize())
		var n int
		if err := e.Pool.QueryRow(t.Context(), query, needle).Scan(&n); err != nil {
			t.Fatalf("search %s: %v", name, err)
		}
		if n > 0 {
			found = append(found, name)
		}
	}
	return found
}

func count(t *testing.T, pool *pgxpool.Pool, query string, args ...any) int {
	t.Helper()
	var n int
	if err := pool.QueryRow(t.Context(), query, args...).Scan(&n); err != nil {
		t.Fatalf("count: %v", err)
	}
	return n
}

// dump is the text of every row of a query, in a fixed order.
func dump(t *testing.T, pool *pgxpool.Pool, query string, args ...any) string {
	t.Helper()
	var out string
	if err := pool.QueryRow(t.Context(), "SELECT COALESCE(string_agg(r::text, E'\\n' ORDER BY r::text), '') FROM ("+query+") r", args...).Scan(&out); err != nil {
		t.Fatalf("dump: %v", err)
	}
	return out
}

// listShares returns the first page of the shares of an organization.
func listShares(t *testing.T, svc *share.Service, actor, org uuid.UUID) ([]share.Share, error) {
	t.Helper()
	page, err := svc.List(t.Context(), actor, org, nil, share.MaxAuditPage)
	return page.Shares, err
}
