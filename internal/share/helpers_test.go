// SPDX-License-Identifier: Elastic-2.0

package share_test

import (
	"regexp"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/ostendorf-cloud/calbridge/internal/config"
	"github.com/ostendorf-cloud/calbridge/internal/db/dbtest"
	"github.com/ostendorf-cloud/calbridge/internal/db/sqlcgen"
	"github.com/ostendorf-cloud/calbridge/internal/mail/mailtest"
	"github.com/ostendorf-cloud/calbridge/internal/share"
)

const concurrentCallers = 10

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

// person is an account with its personal organization.
type person struct {
	Account uuid.UUID
	Org     uuid.UUID
	Name    string
}

type env struct {
	Svc *share.Service
	// Owner is a pool of the owner of the tables, which row-level security does not bind. The
	// tests make their fixtures and read the raw rows with it. Svc runs as the API role.
	Owner *pgxpool.Pool
	Time  *clock
	Mail  *mailtest.Recorder
}

var defaultLimits = config.ShareLimits{MaxOpenOffers: 10, MaxAccepted: 20, MaxOffersPerDay: 50, OfferTTL: 14 * 24 * time.Hour}

func newEnv(t *testing.T, limits config.ShareLimits) *env {
	t.Helper()
	url := dbtest.NewMigrated(t)
	owner := openPool(t, url)
	api := openPool(t, dbtest.APIURL(url))
	c := &clock{now: start}
	rec := &mailtest.Recorder{}
	return &env{
		Svc: &share.Service{
			Pool: api, Now: c.Now, Limits: limits, Mail: rec, AppURL: "https://app.example.org/",
		},
		Owner: owner, Time: c, Mail: rec,
	}
}

func openPool(t *testing.T, url string) *pgxpool.Pool {
	t.Helper()
	cfg, err := pgxpool.ParseConfig(url)
	if err != nil {
		t.Fatalf("parse URL: %v", err)
	}
	cfg.MaxConns = 2 * concurrentCallers
	pool, err := pgxpool.NewWithConfig(t.Context(), cfg)
	if err != nil {
		t.Fatalf("open pool: %v", err)
	}
	t.Cleanup(pool.Close)
	return pool
}

// person creates an account and its personal organization.
func (e *env) person(t *testing.T, name, locale string) person {
	t.Helper()
	p := person{Account: uuid.New(), Org: uuid.New(), Name: name}
	q := sqlcgen.New(e.Owner)
	now := e.Time.Now()
	if _, err := q.InsertAccount(t.Context(), sqlcgen.InsertAccountParams{ID: p.Account, DisplayName: name, Locale: locale, Now: now}); err != nil {
		t.Fatalf("insert account: %v", err)
	}
	if _, err := q.InsertPersonalOrganization(t.Context(), sqlcgen.InsertPersonalOrganizationParams{ID: p.Org, Name: name, OwnerAccountID: &p.Account, Now: now}); err != nil {
		t.Fatalf("insert organization: %v", err)
	}
	if err := q.InsertOrganizationMember(t.Context(), sqlcgen.InsertOrganizationMemberParams{OrganizationID: p.Org, AccountID: p.Account, Role: "owner", Now: now}); err != nil {
		t.Fatalf("insert membership: %v", err)
	}
	return p
}

var tokenInLink = regexp.MustCompile(`https://app\.example\.org/shares/accept#([A-Za-z0-9_-]{43})`)

// lastToken returns the token in the last mail the fake recorded.
func (e *env) lastToken(t *testing.T) string {
	t.Helper()
	msgs := e.Mail.Messages()
	if len(msgs) == 0 {
		t.Fatal("no mail was sent")
	}
	m := tokenInLink.FindStringSubmatch(msgs[len(msgs)-1].Text)
	if m == nil {
		t.Fatalf("no link in the mail:\n%s", msgs[len(msgs)-1].Text)
	}
	return m[1]
}

// offer makes an offer from one person to an address and returns the share and its token.
func (e *env) offer(t *testing.T, from person, to string, level share.Level) (share.Share, string) {
	t.Helper()
	s, err := e.Svc.Offer(t.Context(), from.Account, from.Org, to, level)
	if err != nil {
		t.Fatalf("Offer: %v", err)
	}
	return s, e.lastToken(t)
}

// accept makes an offer from one person and has the other accept it.
func (e *env) shared(t *testing.T, from, to person, level share.Level) share.Share {
	t.Helper()
	s, token := e.offer(t, from, strings.ToLower(to.Name)+"@example.org", level)
	if _, err := e.Svc.Accept(t.Context(), to.Account, token); err != nil {
		t.Fatalf("Accept: %v", err)
	}
	return s
}

// audit returns every audit entry of a person, the newest first.
func (e *env) audit(t *testing.T, p person) []share.AuditEntry {
	t.Helper()
	page, err := e.Svc.Audit(t.Context(), p.Account, p.Org, nil, share.MaxAuditPage)
	if err != nil {
		t.Fatalf("Audit: %v", err)
	}
	return page.Entries
}

func actions(entries []share.AuditEntry) []share.Action {
	out := make([]share.Action, 0, len(entries))
	for i := len(entries) - 1; i >= 0; i-- {
		out = append(out, entries[i].Action)
	}
	return out
}

func count(t *testing.T, pool *pgxpool.Pool, query string, args ...any) int {
	t.Helper()
	var n int
	if err := pool.QueryRow(t.Context(), query, args...).Scan(&n); err != nil {
		t.Fatalf("count: %v", err)
	}
	return n
}

// listAll walks every page of the shares of an organization, with a small page size so a walk
// crosses pages.
func listAll(t *testing.T, svc *share.Service, actor, org uuid.UUID) ([]share.Share, error) {
	t.Helper()
	var all []share.Share
	var cursor *share.Cursor
	for range 1000 {
		page, err := svc.List(t.Context(), actor, org, cursor, 2)
		if err != nil {
			return nil, err
		}
		all = append(all, page.Shares...)
		if page.Next == nil {
			return all, nil
		}
		cursor = page.Next
	}
	t.Fatal("the pages of the list do not end")
	return nil, nil
}
