// SPDX-License-Identifier: Elastic-2.0

package invitation_test

import (
	"context"
	"errors"
	"sync"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/ostendorf-cloud/calbridge/internal/db"
	"github.com/ostendorf-cloud/calbridge/internal/db/dbtest"
	"github.com/ostendorf-cloud/calbridge/internal/db/dbtest/legacy"
	"github.com/ostendorf-cloud/calbridge/internal/invitation"
)

const concurrentCallers = 8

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

// newService returns a service that runs as the API role, a pool of the owner of the tables for
// fixtures and raw reads, which row-level security does not bind, and a clock.
func newService(t *testing.T) (*legacy.Service, *pgxpool.Pool, *clock) {
	t.Helper()
	url := dbtest.NewMigrated(t)
	owner := openPool(t, url)
	api := openPool(t, dbtest.APIURL(url))
	c := &clock{now: start}
	return &legacy.Service{Pool: api, Now: c.Now}, owner, c
}

func openPool(t *testing.T, url string) *pgxpool.Pool {
	t.Helper()
	cfg, err := pgxpool.ParseConfig(url)
	if err != nil {
		t.Fatalf("parse URL: %v", err)
	}
	// The concurrent test holds one connection for each caller. The default of the pool is
	// the number of CPUs, at least 4, so a small runner would wait for itself.
	cfg.MaxConns = 2 * concurrentCallers
	pool, err := pgxpool.NewWithConfig(t.Context(), cfg)
	if err != nil {
		t.Fatalf("open pool: %v", err)
	}
	t.Cleanup(pool.Close)
	return pool
}

// redeem runs Redeem in a transaction, which it commits only on success.
func redeem(ctx context.Context, svc *legacy.Service, token, email string) (legacy.Redeemed, error) {
	tx, err := svc.Pool.Begin(ctx)
	if err != nil {
		return legacy.Redeemed{}, err
	}
	res, err := svc.Redeem(ctx, tx, token, email, "Anna Muster", "en")
	if err != nil {
		_ = tx.Rollback(ctx)
		return legacy.Redeemed{}, err
	}
	return res, tx.Commit(ctx)
}

func count(t *testing.T, pool *pgxpool.Pool, table string) int {
	t.Helper()
	var n int
	if err := pool.QueryRow(t.Context(), "SELECT count(*) FROM "+table).Scan(&n); err != nil {
		t.Fatalf("count %s: %v", table, err)
	}
	return n
}

func mustCreate(t *testing.T, svc *legacy.Service, email string) invitation.Created {
	t.Helper()
	created, err := svc.Create(t.Context(), email, "for Anna", 0)
	if err != nil {
		t.Fatalf("Create: %v", err)
	}
	return created
}

func TestCreateStoresOnlyTheHash(t *testing.T) {
	svc, pool, _ := newService(t)
	created, err := svc.Create(t.Context(), "  Anna@Example.ORG ", " for Anna ", 0)
	if err != nil {
		t.Fatalf("Create: %v", err)
	}
	if created.Email != "anna@example.org" || created.Note != "for Anna" {
		t.Errorf("invitation = %+v", created.Invitation)
	}
	if want := start.Add(invitation.DefaultTTL); !created.ExpiresAt.Equal(want) {
		t.Errorf("ExpiresAt = %s, want %s", created.ExpiresAt, want)
	}
	if _, err := invitation.ParseToken(created.Token); err != nil {
		t.Errorf("the token is not a token: %v", err)
	}

	// No column of any table holds the token, in any spelling.
	var found int
	err = pool.QueryRow(t.Context(), `
		SELECT count(*) FROM invitations
		WHERE position($1 in id::text || email || note || encode(token_hash, 'hex') || encode(token_hash, 'base64')) > 0`,
		created.Token).Scan(&found)
	if err != nil || found != 0 {
		t.Errorf("the token is stored: %d rows, %v", found, err)
	}
	var hashLen int
	if err := pool.QueryRow(t.Context(), `SELECT octet_length(token_hash) FROM invitations`).Scan(&hashLen); err != nil || hashLen != 32 {
		t.Errorf("hash length = %d, %v", hashLen, err)
	}
}

func TestCreateHonorsTimeToLive(t *testing.T) {
	svc, _, _ := newService(t)
	created, err := svc.Create(t.Context(), "a@example.org", "", 336*time.Hour)
	if err != nil {
		t.Fatal(err)
	}
	if want := start.Add(336 * time.Hour); !created.ExpiresAt.Equal(want) {
		t.Errorf("ExpiresAt = %s, want %s", created.ExpiresAt, want)
	}
	if _, err := svc.Create(t.Context(), "a@example.org", "", invitation.MaxTTL); err != nil {
		t.Errorf("the longest time to live was refused: %v", err)
	}
}

func TestListAndRevoke(t *testing.T) {
	svc, _, clk := newService(t)
	first := mustCreate(t, svc, "a@example.org")
	clk.Advance(time.Minute)
	second := mustCreate(t, svc, "b@example.org")

	list, err := svc.List(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	if len(list) != 2 || list[0].ID != second.ID || list[1].ID != first.ID {
		t.Fatalf("List = %+v, want the newest first", list)
	}
	if got := list[0].State(clk.Now()); got != invitation.StatePending {
		t.Errorf("state = %q", got)
	}

	if err := svc.Revoke(t.Context(), first.ID); err != nil {
		t.Fatalf("Revoke: %v", err)
	}
	if err := svc.Revoke(t.Context(), first.ID); err != nil {
		t.Errorf("a second Revoke failed: %v", err)
	}
	if err := svc.Revoke(t.Context(), uuid.New()); !errors.Is(err, invitation.ErrNotFound) {
		t.Errorf("Revoke of an unknown ID = %v, want ErrNotFound", err)
	}
	list, _ = svc.List(t.Context())
	if got := list[1].State(clk.Now()); got != invitation.StateRevoked {
		t.Errorf("state after Revoke = %q", got)
	}
}

func TestRedeemSuccessCreatesAccountOrganizationAndMembership(t *testing.T) {
	svc, pool, clk := newService(t)
	created := mustCreate(t, svc, "anna@example.org")
	clk.Advance(time.Hour)

	res, err := redeem(t.Context(), svc, created.Token, "Anna@Example.org")
	if err != nil {
		t.Fatalf("Redeem: %v", err)
	}
	if got := count(t, pool, "accounts"); got != 1 {
		t.Errorf("accounts = %d, want 1", got)
	}
	if got := count(t, pool, "organizations"); got != 1 {
		t.Errorf("organizations = %d, want 1", got)
	}
	if got := count(t, pool, "organization_members"); got != 1 {
		t.Errorf("memberships = %d, want 1", got)
	}

	var name, locale, state, kind, role string
	var owner uuid.UUID
	err = pool.QueryRow(t.Context(), `
		SELECT a.display_name, a.locale, a.state, o.kind, o.owner_account_id, m.role
		FROM accounts a
		JOIN organizations o ON o.id = $2
		JOIN organization_members m ON m.organization_id = o.id AND m.account_id = a.id
		WHERE a.id = $1`, res.AccountID, res.OrganizationID).Scan(&name, &locale, &state, &kind, &owner, &role)
	if err != nil {
		t.Fatalf("read back: %v", err)
	}
	if name != "Anna Muster" || locale != "en" || state != "active" || kind != "personal" || owner != res.AccountID || role != "owner" {
		t.Errorf("rows = %q %q %q %q %s %q", name, locale, state, kind, owner, role)
	}

	list, _ := svc.List(t.Context())
	if got := list[0].State(clk.Now()); got != invitation.StateUsed {
		t.Errorf("state after Redeem = %q, want used", got)
	}
	if list[0].UsedByAccountID == nil || *list[0].UsedByAccountID != res.AccountID || list[0].UsedAt == nil || !list[0].UsedAt.Equal(clk.Now()) {
		t.Errorf("used by = %v at %v", list[0].UsedByAccountID, list[0].UsedAt)
	}
}

func TestRedeemFallsBackToTheEmailForTheName(t *testing.T) {
	svc, pool, _ := newService(t)
	created := mustCreate(t, svc, "anna@example.org")
	tx, err := svc.Pool.Begin(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	res, err := svc.Redeem(t.Context(), tx, created.Token, "anna@example.org", "  ", "fr")
	if err != nil {
		t.Fatal(err)
	}
	if err := tx.Commit(t.Context()); err != nil {
		t.Fatal(err)
	}
	var name, locale string
	if err := pool.QueryRow(t.Context(), `SELECT display_name, locale FROM accounts WHERE id = $1`, res.AccountID).Scan(&name, &locale); err != nil {
		t.Fatal(err)
	}
	if name != "anna" || locale != "de" {
		t.Errorf("name = %q, locale = %q, want anna and de", name, locale)
	}
}

func TestRedeemRefusals(t *testing.T) {
	tests := []struct {
		name  string
		setup func(t *testing.T, svc *legacy.Service, pool *pgxpool.Pool, clk *clock) (token, email string)
		want  error
	}{
		{"unknown token", func(t *testing.T, svc *legacy.Service, _ *pgxpool.Pool, _ *clock) (string, string) {
			mustCreate(t, svc, "a@example.org")
			token, _, _ := invitation.NewToken(invitation.RandomSource())
			return token, "a@example.org"
		}, invitation.ErrInvalid},
		{"text that is no token", func(t *testing.T, svc *legacy.Service, _ *pgxpool.Pool, _ *clock) (string, string) {
			mustCreate(t, svc, "a@example.org")
			return "not-a-token", "a@example.org"
		}, invitation.ErrInvalid},
		{"expired", func(t *testing.T, svc *legacy.Service, _ *pgxpool.Pool, clk *clock) (string, string) {
			c := mustCreate(t, svc, "a@example.org")
			clk.Advance(invitation.DefaultTTL)
			return c.Token, "a@example.org"
		}, invitation.ErrExpired},
		{"revoked", func(t *testing.T, svc *legacy.Service, _ *pgxpool.Pool, _ *clock) (string, string) {
			c := mustCreate(t, svc, "a@example.org")
			if err := svc.Revoke(t.Context(), c.ID); err != nil {
				t.Fatal(err)
			}
			return c.Token, "a@example.org"
		}, invitation.ErrInvalid},
		{"used", func(t *testing.T, svc *legacy.Service, _ *pgxpool.Pool, _ *clock) (string, string) {
			c := mustCreate(t, svc, "a@example.org")
			if _, err := redeem(t.Context(), svc, c.Token, "a@example.org"); err != nil {
				t.Fatal(err)
			}
			return c.Token, "a@example.org"
		}, invitation.ErrUsed},
		{"other e-mail", func(t *testing.T, svc *legacy.Service, _ *pgxpool.Pool, _ *clock) (string, string) {
			c := mustCreate(t, svc, "a@example.org")
			return c.Token, "b@example.org"
		}, invitation.ErrEmailMismatch},
		{"empty e-mail", func(t *testing.T, svc *legacy.Service, _ *pgxpool.Pool, _ *clock) (string, string) {
			c := mustCreate(t, svc, "a@example.org")
			return c.Token, ""
		}, invitation.ErrEmailMismatch},
		{"e-mail with a name", func(t *testing.T, svc *legacy.Service, _ *pgxpool.Pool, _ *clock) (string, string) {
			c := mustCreate(t, svc, "a@example.org")
			return c.Token, "Anna <a@example.org>"
		}, invitation.ErrEmailMismatch},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			svc, pool, clk := newService(t)
			token, email := tt.setup(t, svc, pool, clk)
			accountsBefore := count(t, pool, "accounts")

			_, err := redeem(t.Context(), svc, token, email)
			if !errors.Is(err, tt.want) {
				t.Fatalf("Redeem error = %v, want %v", err, tt.want)
			}
			// A refusal creates no row.
			if got := count(t, pool, "accounts"); got != accountsBefore {
				t.Errorf("accounts = %d, want %d", got, accountsBefore)
			}
			wantOrgs := accountsBefore
			if got := count(t, pool, "organizations"); got != wantOrgs {
				t.Errorf("organizations = %d, want %d", got, wantOrgs)
			}
			if got := count(t, pool, "organization_members"); got != accountsBefore {
				t.Errorf("memberships = %d, want %d", got, accountsBefore)
			}
		})
	}
}

func TestRedeemInARolledBackTransactionLeavesTheInvitationUnused(t *testing.T) {
	svc, pool, _ := newService(t)
	created := mustCreate(t, svc, "a@example.org")
	tx, err := svc.Pool.Begin(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	if _, err := svc.Redeem(t.Context(), tx, created.Token, "a@example.org", "A", "de"); err != nil {
		t.Fatal(err)
	}
	if err := tx.Rollback(t.Context()); err != nil {
		t.Fatal(err)
	}
	if got := count(t, pool, "accounts"); got != 0 {
		t.Errorf("accounts = %d after the rollback", got)
	}
	if _, err := redeem(t.Context(), svc, created.Token, "a@example.org"); err != nil {
		t.Errorf("the invitation was not usable after the rollback: %v", err)
	}
}

func TestRevokeOfAUsedInvitationIsRefused(t *testing.T) {
	svc, _, _ := newService(t)
	created := mustCreate(t, svc, "a@example.org")
	if _, err := redeem(t.Context(), svc, created.Token, "a@example.org"); err != nil {
		t.Fatal(err)
	}
	if err := svc.Revoke(t.Context(), created.ID); !errors.Is(err, invitation.ErrUsed) {
		t.Errorf("Revoke = %v, want ErrUsed", err)
	}
}

func TestConcurrentRedeemCreatesOneAccount(t *testing.T) {
	svc, pool, _ := newService(t)
	created := mustCreate(t, svc, "a@example.org")

	const callers = concurrentCallers
	results := make(chan error, callers)
	var ready, done sync.WaitGroup
	ready.Add(callers)
	gate := make(chan struct{})
	for range callers {
		done.Add(1)
		go func() {
			defer done.Done()
			tx, err := svc.Pool.Begin(t.Context())
			if err != nil {
				results <- err
				ready.Done()
				return
			}
			ready.Done()
			<-gate
			_, err = svc.Redeem(t.Context(), tx, created.Token, "a@example.org", "A", "de")
			if err != nil {
				_ = tx.Rollback(t.Context())
				results <- err
				return
			}
			results <- tx.Commit(t.Context())
		}()
	}
	ready.Wait()
	close(gate)
	done.Wait()
	close(results)

	var succeeded, used int
	for err := range results {
		switch {
		case err == nil:
			succeeded++
		case errors.Is(err, invitation.ErrUsed):
			used++
		default:
			t.Errorf("unexpected error: %v", err)
		}
	}
	if succeeded != 1 || used != callers-1 {
		t.Errorf("%d succeeded and %d found it used, want 1 and %d", succeeded, used, callers-1)
	}
	if got := count(t, pool, "accounts"); got != 1 {
		t.Errorf("accounts = %d, want 1", got)
	}
	if got := count(t, pool, "organizations"); got != 1 {
		t.Errorf("organizations = %d, want 1", got)
	}
}

func TestOnePersonalOrganizationForEachAccount(t *testing.T) {
	svc, pool, _ := newService(t)
	created := mustCreate(t, svc, "a@example.org")
	res, err := redeem(t.Context(), svc, created.Token, "a@example.org")
	if err != nil {
		t.Fatal(err)
	}
	_, err = pool.Exec(t.Context(), `INSERT INTO organizations (id, name, kind, owner_account_id, created_at, updated_at)
		VALUES ($1, 'second', 'personal', $2, now(), now())`, uuid.New(), res.AccountID)
	if !db.IsUniqueViolation(err, "organizations_personal_owner_idx") {
		t.Errorf("a second personal organization: error = %v, want a unique violation", err)
	}
}
