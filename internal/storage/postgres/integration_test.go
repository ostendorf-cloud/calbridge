// Copyright 2026 Simon Ostendorf
// SPDX-License-Identifier: Elastic-2.0

//go:build integration

// This file needs a real, reachable Postgres and is excluded from a plain
// "go test ./..." by the build tag above; "task test:integration" is the
// only Taskfile target that passes "-tags=integration". DATABASE_URL still
// gets checked at runtime too, and t.Skip()s without it, so running this
// binary by hand with the tag but no database gives a clear skip instead
// of a confusing dial failure.
package postgres_test

import (
	"context"
	"errors"
	"fmt"
	"net/url"
	"os"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/ostendorf-cloud/calbridge/internal/storage"
	"github.com/ostendorf-cloud/calbridge/internal/storage/postgres"
)

// testAppRole is a role this test creates on the target Postgres if it is
// not already there, and then runs every assertion below through. It is
// deliberately NOSUPERUSER and NOBYPASSRLS: a Postgres superuser bypasses
// row level security regardless of FORCE ROW LEVEL SECURITY, so running
// these assertions as the admin connection from DATABASE_URL (ordinarily
// the postgres image's default superuser, which CI also uses to run the
// migrations beforehand) would prove nothing about row level security at
// all. testAppPassword and testEncryptionKey are fixed, obviously-fake
// values that only ever reach a disposable test Postgres (a CI service
// container, or a developer's own local one); neither is a credential
// for anything real.
const (
	testAppRole     = "calbridge_test_app"
	testAppPassword = "calbridge-test-only-not-a-real-secret"
)

// catalogLockKey is the advisory lock key every statement that changes a
// role or a privilege takes first. A unique role name per test does not
// help: GRANT on a table rewrites that table's own pg_class row, and two
// roles granted on the same table at once make Postgres refuse with
// "tuple concurrently updated" (SQLSTATE XX000). "go test ./internal/..."
// runs the integration packages in parallel against one database, so the
// grants are serialised instead. internal/sync's integration test carries
// the same key; the two values must stay equal.
const catalogLockKey int64 = 0x63616c6272646730

// inCatalogLock runs fn in a transaction that holds catalogLockKey. The
// lock is transaction level, so Commit or Rollback releases it and no
// path can leak it.
func inCatalogLock(ctx context.Context, pool *pgxpool.Pool, fn func(tx pgx.Tx) error) error {
	tx, err := pool.Begin(ctx)
	if err != nil {
		return fmt.Errorf("begin catalogue transaction: %w", err)
	}

	defer func() { _ = tx.Rollback(context.Background()) }()

	if _, err := tx.Exec(ctx, `SELECT pg_advisory_xact_lock($1)`, catalogLockKey); err != nil {
		return fmt.Errorf("take catalogue lock: %w", err)
	}

	if err := fn(tx); err != nil {
		return err
	}

	if err := tx.Commit(ctx); err != nil {
		return fmt.Errorf("commit catalogue transaction: %w", err)
	}

	return nil
}

// testEncryptionKey is 32 bytes, matching the AES-256 key length
// postgres.NewStore requires; its content is arbitrary and never used
// outside this test binary.
var testEncryptionKey = []byte("01234567890123456789012345678901"[:32])

// connectionRawRow mirrors the connections table's own column order and
// names, used only to decode a literal, deliberately unscoped "SELECT *
// FROM connections" below: that query has to stay exactly that, with no
// column list and no WHERE clause, to prove what it is meant to prove,
// so the test needs a destination shaped like the whole table rather
// than like one of its own queries.
type connectionRawRow struct {
	ID          uuid.UUID `db:"id"`
	UserID      uuid.UUID `db:"user_id"`
	Provider    string    `db:"provider"`
	DisplayName string    `db:"display_name"`
	Credentials []byte    `db:"credentials"`
	CreatedAt   time.Time `db:"created_at"`
	UpdatedAt   time.Time `db:"updated_at"`
}

// requireDatabaseURL returns DATABASE_URL, or stops the test: t.Skip when
// CI is unset, the local-development case where no Postgres is expected
// to be reachable, and t.Fatal when CI is set, so a job whose own env:
// block lost DATABASE_URL reports a failure instead of reporting green
// having proven nothing. GitHub Actions sets CI=true on every runner by
// default, independent of checks.yaml's own "integration" job env: block,
// which is what actually carries DATABASE_URL.
func requireDatabaseURL(t *testing.T) string {
	t.Helper()

	adminURL := os.Getenv("DATABASE_URL")
	if adminURL != "" {
		return adminURL
	}

	if os.Getenv("CI") != "" {
		t.Fatal("DATABASE_URL not set while CI is set; the integration job lost its own env: block")
	}

	t.Skip("DATABASE_URL not set; skipping the Postgres-backed test")

	return ""
}

// TestRowLevelSecurity is the single most important test in this
// milestone: it proves that Postgres row level security, not application
// code, is what actually keeps one user's rows out of another user's
// reach, including when a query does not even try to scope itself.
func TestRowLevelSecurity(t *testing.T) {
	adminURL := requireDatabaseURL(t)

	ctx := context.Background()

	adminPool, err := pgxpool.New(ctx, adminURL)
	if err != nil {
		t.Fatalf("open admin pool: %v", err)
	}
	t.Cleanup(adminPool.Close)

	restrictedURL := setUpTestAppRole(ctx, t, adminPool, adminURL)

	restrictedPool, err := postgres.NewPool(ctx, restrictedURL)
	if err != nil {
		t.Fatalf("open restricted pool as %s: %v", testAppRole, err)
	}
	t.Cleanup(restrictedPool.Close)

	store, err := postgres.NewStore(restrictedPool, testEncryptionKey)
	if err != nil {
		t.Fatalf("build store: %v", err)
	}

	userA, err := store.Users().Create(ctx, storage.User{Email: "a-" + uuid.NewString() + "@example.com", Status: storage.UserStatusActive})
	if err != nil {
		t.Fatalf("create user A: %v", err)
	}

	userB, err := store.Users().Create(ctx, storage.User{Email: "b-" + uuid.NewString() + "@example.com", Status: storage.UserStatusActive})
	if err != nil {
		t.Fatalf("create user B: %v", err)
	}

	var connectionA, connectionB storage.Connection

	if err := store.WithUser(ctx, userA.ID, func(ctx context.Context) error {
		var err error
		connectionA, err = store.Connections().Create(ctx, storage.Connection{
			UserID:      userA.ID,
			Provider:    storage.ConnectionProviderGoogle,
			DisplayName: "A's Google account",
			Credentials: []byte("user-a-refresh-token"),
		})

		return err
	}); err != nil {
		t.Fatalf("create connection under user A: %v", err)
	}

	if err := store.WithUser(ctx, userB.ID, func(ctx context.Context) error {
		var err error
		connectionB, err = store.Connections().Create(ctx, storage.Connection{
			UserID:      userB.ID,
			Provider:    storage.ConnectionProviderGoogle,
			DisplayName: "B's Google account",
			Credentials: []byte("user-b-refresh-token"),
		})

		return err
	}); err != nil {
		t.Fatalf("create connection under user B: %v", err)
	}

	t.Run("user A sees only its own connection through the repository", func(t *testing.T) {
		var connections []storage.Connection

		if err := store.WithUser(ctx, userA.ID, func(ctx context.Context) error {
			var err error
			connections, err = store.Connections().List(ctx)

			return err
		}); err != nil {
			t.Fatalf("list connections as user A: %v", err)
		}

		assertOnlyConnection(t, connections, connectionA.ID)
	})

	t.Run("user B sees only its own connection through the repository", func(t *testing.T) {
		var connections []storage.Connection

		if err := store.WithUser(ctx, userB.ID, func(ctx context.Context) error {
			var err error
			connections, err = store.Connections().List(ctx)

			return err
		}); err != nil {
			t.Fatalf("list connections as user B: %v", err)
		}

		assertOnlyConnection(t, connections, connectionB.ID)
	})

	t.Run("credentials round-trip decrypted and never touch the database in clear", func(t *testing.T) {
		var raw []byte

		if err := adminPool.QueryRow(ctx, `SELECT credentials FROM connections WHERE id = $1`, connectionA.ID).Scan(&raw); err != nil {
			t.Fatalf("read raw credentials as admin: %v", err)
		}

		if string(raw) == "user-a-refresh-token" {
			t.Fatal("connections.credentials holds the refresh token in clear, want it encrypted at rest")
		}

		var found storage.Connection

		if err := store.WithUser(ctx, userA.ID, func(ctx context.Context) error {
			var err error
			found, err = store.Connections().FindByID(ctx, connectionA.ID)

			return err
		}); err != nil {
			t.Fatalf("find connection as user A: %v", err)
		}

		if string(found.Credentials) != "user-a-refresh-token" {
			t.Errorf("decrypted credentials = %q, want %q", found.Credentials, "user-a-refresh-token")
		}
	})

	t.Run("an unscoped SELECT star on a transaction scoped to user B still sees only user B", func(t *testing.T) {
		tx, err := restrictedPool.Begin(ctx)
		if err != nil {
			t.Fatalf("begin: %v", err)
		}
		defer func() { _ = tx.Rollback(ctx) }()

		if _, err := tx.Exec(ctx, `SELECT set_config('app.user_id', $1, true)`, userB.ID.String()); err != nil {
			t.Fatalf("set_config: %v", err)
		}

		rows, err := tx.Query(ctx, `SELECT * FROM connections`)
		if err != nil {
			t.Fatalf("SELECT * FROM connections: %v", err)
		}

		ids := connectionIDs(t, rows)

		if len(ids) != 1 || ids[0] != connectionB.ID {
			t.Fatalf("SELECT * FROM connections while scoped to user B = %v, want exactly [%v]", ids, connectionB.ID)
		}
	})

	t.Run("no user set at all returns zero rows, not every row and not an error", func(t *testing.T) {
		tx, err := restrictedPool.Begin(ctx)
		if err != nil {
			t.Fatalf("begin: %v", err)
		}
		defer func() { _ = tx.Rollback(ctx) }()

		// Deliberately no set_config call on this transaction at all: this
		// is the "a connection never scoped by WithUser" case.

		rows, err := tx.Query(ctx, `SELECT * FROM connections`)
		if err != nil {
			t.Fatalf("SELECT * FROM connections with no user set: %v", err)
		}

		ids := connectionIDs(t, rows)

		if len(ids) != 0 {
			t.Fatalf("SELECT * FROM connections with no user set = %v, want none", ids)
		}
	})

	t.Run("a user-scoped transaction that commits, then an unscoped transaction on the same connection, still sees zero rows", func(t *testing.T) {
		// This is the case that actually failed against a real Postgres in
		// solobill's own equivalent test: a physical connection, not a
		// fresh one, held onto across two transactions via a single
		// pool.Acquire, exactly what a connection pool hands an unrelated
		// later request once it gives this connection back. set_config(...,
		// true) only reverts its *value* at COMMIT; the custom parameter
		// it created keeps existing for the rest of the session, as an
		// empty string, not as "unset". So the second, deliberately
		// unscoped transaction below must still see zero rows and no
		// error, not every row and not a cast failure on "".
		conn, err := restrictedPool.Acquire(ctx)
		if err != nil {
			t.Fatalf("acquire connection: %v", err)
		}
		defer conn.Release()

		scoped, err := conn.Begin(ctx)
		if err != nil {
			t.Fatalf("begin scoped transaction: %v", err)
		}

		if _, err := scoped.Exec(ctx, `SELECT set_config('app.user_id', $1, true)`, userB.ID.String()); err != nil {
			t.Fatalf("set_config: %v", err)
		}

		if _, err := scoped.Exec(ctx, `SELECT 1`); err != nil {
			t.Fatalf("exercise the scoped transaction: %v", err)
		}

		if err := scoped.Commit(ctx); err != nil {
			t.Fatalf("commit scoped transaction: %v", err)
		}

		unscoped, err := conn.Begin(ctx)
		if err != nil {
			t.Fatalf("begin unscoped transaction on the same connection: %v", err)
		}
		defer func() { _ = unscoped.Rollback(ctx) }()

		// Deliberately no set_config call on this second transaction: the
		// connection already carries app.user_id from the one above.

		rows, err := unscoped.Query(ctx, `SELECT * FROM connections`)
		if err != nil {
			t.Fatalf("SELECT * FROM connections on a reused connection with no user set: %v", err)
		}

		ids := connectionIDs(t, rows)

		if len(ids) != 0 {
			t.Fatalf("SELECT * FROM connections on a reused connection with no user set = %v, want none", ids)
		}
	})

	t.Run("the admin connection, a superuser that bypasses row level security, still sees both connections", func(t *testing.T) {
		rows, err := adminPool.Query(ctx, `SELECT * FROM connections WHERE id = ANY($1)`, []uuid.UUID{connectionA.ID, connectionB.ID})
		if err != nil {
			t.Fatalf("admin SELECT: %v", err)
		}

		ids := connectionIDs(t, rows)

		if len(ids) != 2 {
			t.Fatalf("admin SELECT found %d of the 2 connections, want 2: "+
				"either the inserts above did not actually happen, or row level security "+
				"is unexpectedly also filtering a superuser connection", len(ids))
		}
	})

	t.Run("an INSERT scoped to user B with user_id set to user A is rejected", func(t *testing.T) {
		// The WITH CHECK half of the policy, exercised on INSERT: a new
		// row whose user_id does not match the scope the transaction was
		// set_config'd to must be refused, not silently written under
		// the wrong user.
		tx, err := restrictedPool.Begin(ctx)
		if err != nil {
			t.Fatalf("begin: %v", err)
		}
		defer func() { _ = tx.Rollback(ctx) }()

		if _, err := tx.Exec(ctx, `SELECT set_config('app.user_id', $1, true)`, userB.ID.String()); err != nil {
			t.Fatalf("set_config: %v", err)
		}

		_, err = tx.Exec(ctx,
			`INSERT INTO connections (user_id, provider, credentials) VALUES ($1, 'google', 'x')`,
			userA.ID)
		if err == nil {
			t.Fatal("INSERT with user_id = user A while scoped to user B succeeded, want it rejected by WITH CHECK")
		}
	})

	t.Run("an UPDATE scoped to user A moving a row's user_id to user B either keeps the original user or is rejected", func(t *testing.T) {
		// The WITH CHECK half of the policy, exercised on UPDATE this
		// time: the new row version (user_id = user B) is checked
		// against the scope the transaction is set_config'd to (user A),
		// so the row can never actually move to another user.
		tx, err := restrictedPool.Begin(ctx)
		if err != nil {
			t.Fatalf("begin: %v", err)
		}
		defer func() { _ = tx.Rollback(ctx) }()

		if _, err := tx.Exec(ctx, `SELECT set_config('app.user_id', $1, true)`, userA.ID.String()); err != nil {
			t.Fatalf("set_config: %v", err)
		}

		var gotUserID uuid.UUID

		err = tx.QueryRow(ctx,
			`UPDATE connections SET user_id = $1 WHERE id = $2 RETURNING user_id`,
			userB.ID, connectionA.ID,
		).Scan(&gotUserID)
		if err != nil {
			// Rejected outright: WITH CHECK doing its job, the preferred
			// and expected outcome.
			return
		}

		if gotUserID != userA.ID {
			t.Fatalf("UPDATE moved connection A's user_id to %v, want it to stay %v or be rejected entirely", gotUserID, userA.ID)
		}
	})

	t.Run("FindByID for another user's connection id returns not found, not the real row", func(t *testing.T) {
		err := store.WithUser(ctx, userA.ID, func(ctx context.Context) error {
			_, err := store.Connections().FindByID(ctx, connectionB.ID)

			return err
		})
		if err == nil {
			t.Fatal("FindByID(connectionB.ID) while scoped to user A succeeded, want storage.ErrNotFound")
		}
		if !errors.Is(err, storage.ErrNotFound) {
			t.Fatalf("FindByID(connectionB.ID) while scoped to user A: err = %v, want errors.Is(err, storage.ErrNotFound)", err)
		}
	})

	t.Run("an unscoped SELECT on users returns zero rows", func(t *testing.T) {
		// The control first: as a superuser, which bypasses row level
		// security, both rows are unambiguously there. Without it, the
		// restricted role seeing nothing below would prove only that
		// nothing had been written.
		requireUsersExist(ctx, t, adminPool, userA.ID, userB.ID)

		ids := visibleUserIDs(ctx, t, restrictedPool, uuid.Nil)

		if len(ids) != 0 {
			t.Fatalf("SELECT id FROM users with no user set = %v, want none: "+
				"users_self_isolation should hide every row with no scope set", ids)
		}
	})

	t.Run("signup needs no user scope of its own and the row it creates is still policied", func(t *testing.T) {
		// The regression this subtest exists for. Create runs with no
		// app.user_id set by its caller, and its INSERT carries a
		// RETURNING clause, which is a read: the new row has to satisfy
		// the table's SELECT policy as well as its INSERT WITH CHECK, and
		// a FOR INSERT policy takes no part in that SELECT check. Create
		// therefore generates the new id and scopes its own transaction
		// to it. Everything below asserts that this scoping is real
		// rather than an exemption.
		email := "signup-" + uuid.NewString() + "@example.com"

		created, err := store.Users().Create(ctx, storage.User{Email: email, Status: storage.UserStatusActive})
		if err != nil {
			t.Fatalf("signup with no user scope set: %v", err)
		}

		if created.ID == uuid.Nil {
			t.Fatal("signup returned the zero id, so INSERT ... RETURNING never read the new row back")
		}

		requireUsersExist(ctx, t, adminPool, created.ID)

		t.Run("the new row stays invisible to the restricted role with no scope set", func(t *testing.T) {
			ids := visibleUserIDs(ctx, t, restrictedPool, uuid.Nil)

			if len(ids) != 0 {
				t.Fatalf("SELECT id FROM users with no user set = %v, want none: signup must not have opened the table", ids)
			}
		})

		t.Run("the new row is visible to the restricted role scoped to the new user itself", func(t *testing.T) {
			ids := visibleUserIDs(ctx, t, restrictedPool, created.ID)

			if len(ids) != 1 || ids[0] != created.ID {
				t.Fatalf("SELECT id FROM users scoped to the new user = %v, want exactly [%v]: "+
					"users_self_isolation must scope by the row's own id, not refuse or admit everything", ids, created.ID)
			}
		})

		t.Run("an INSERT naming an id other than the scope is refused by the policy itself", func(t *testing.T) {
			// What stops signup's scoping from becoming a way to write an
			// arbitrary row: the id the transaction is scoped to is the
			// only id it may insert. A permissive FOR INSERT policy beside
			// users_self_isolation would let this through, so this subtest
			// is what keeps one from being reintroduced.
			tx, err := restrictedPool.Begin(ctx)
			if err != nil {
				t.Fatalf("begin: %v", err)
			}
			defer func() { _ = tx.Rollback(ctx) }()

			if _, err := tx.Exec(ctx, `SELECT set_config('app.user_id', $1, true)`, created.ID.String()); err != nil {
				t.Fatalf("set_config: %v", err)
			}

			_, err = tx.Exec(ctx,
				`INSERT INTO users (id, email, status) VALUES ($1, $2, 'active')`,
				uuid.New(), "smuggled-"+uuid.NewString()+"@example.com")

			requirePgErrorRoutine(t, err, pgInsufficientPrivilege, pgRoutineRLSCheck)
		})
	})

	t.Run("FindByEmail still resolves a user with no user scope set, through users_find_by_email", func(t *testing.T) {
		found, err := store.Users().FindByEmail(ctx, userA.Email)
		if err != nil {
			t.Fatalf("FindByEmail(%q) with no user scope set: %v", userA.Email, err)
		}

		if found.ID != userA.ID {
			t.Fatalf("FindByEmail(%q) = user %v, want %v", userA.Email, found.ID, userA.ID)
		}
	})

	t.Run("user A cannot read or update user B's row by id", func(t *testing.T) {
		err := store.WithUser(ctx, userA.ID, func(ctx context.Context) error {
			_, err := store.Users().FindByID(ctx, userB.ID)

			return err
		})
		if !errors.Is(err, storage.ErrNotFound) {
			t.Fatalf("FindByID(userB.ID) while scoped to user A: err = %v, want errors.Is(err, storage.ErrNotFound)", err)
		}

		err = store.WithUser(ctx, userA.ID, func(ctx context.Context) error {
			_, err := store.Users().Update(ctx, storage.User{ID: userB.ID, Status: storage.UserStatusDisabled})

			return err
		})
		if !errors.Is(err, storage.ErrNotFound) {
			t.Fatalf("Update(userB.ID) while scoped to user A: err = %v, want errors.Is(err, storage.ErrNotFound)", err)
		}

		// Both assertions above run through the repository, whose own
		// queries carry "WHERE id = $1". They would pass unchanged against
		// a policy quietly rewritten to USING (true): the query's own
		// predicate, not the policy, would be doing the work. The two
		// below are what actually name the policy as the mechanism. The
		// SELECT carries no predicate at all, so with several users in the
		// table it returns exactly what row level security admits; the
		// UPDATE names user B explicitly and must still change nothing,
		// checked against the superuser's own view of the row.
		requireUsersExist(ctx, t, adminPool, userA.ID, userB.ID)

		ids := visibleUserIDs(ctx, t, restrictedPool, userA.ID)

		if len(ids) != 1 || ids[0] != userA.ID {
			t.Fatalf("SELECT id FROM users scoped to user A = %v, want exactly [%v]", ids, userA.ID)
		}

		tx, err := restrictedPool.Begin(ctx)
		if err != nil {
			t.Fatalf("begin: %v", err)
		}
		defer func() { _ = tx.Rollback(ctx) }()

		if _, err := tx.Exec(ctx, `SELECT set_config('app.user_id', $1, true)`, userA.ID.String()); err != nil {
			t.Fatalf("set_config: %v", err)
		}

		tag, err := tx.Exec(ctx, `UPDATE users SET status = 'disabled' WHERE id = $1`, userB.ID)
		if err != nil {
			t.Fatalf("UPDATE users WHERE id = user B while scoped to user A: %v", err)
		}

		if tag.RowsAffected() != 0 {
			t.Fatalf("UPDATE on user B's row while scoped to user A touched %d row(s), want 0", tag.RowsAffected())
		}

		if err := tx.Commit(ctx); err != nil {
			t.Fatalf("commit: %v", err)
		}

		var status string
		if err := adminPool.QueryRow(ctx, `SELECT status FROM users WHERE id = $1`, userB.ID).Scan(&status); err != nil {
			t.Fatalf("admin read of user B's status: %v", err)
		}

		if status != string(storage.UserStatusActive) {
			t.Fatalf("user B's status = %q after user A tried to disable it, want %q",
				status, storage.UserStatusActive)
		}
	})

	t.Run("a calendar created under user A is invisible while scoped to user B", func(t *testing.T) {
		var calendar storage.Calendar

		if err := store.WithUser(ctx, userA.ID, func(ctx context.Context) error {
			created, err := store.Calendars().Create(ctx, storage.Calendar{
				UserID:       userA.ID,
				ConnectionID: connectionA.ID,
				ExternalID:   "external-" + uuid.NewString(),
				Name:         "Privat",
			})
			if err != nil {
				return err
			}

			calendar = created

			return nil
		}); err != nil {
			t.Fatalf("create calendar under user A: %v", err)
		}

		err := store.WithUser(ctx, userB.ID, func(ctx context.Context) error {
			_, err := store.Calendars().FindByID(ctx, calendar.ID)

			return err
		})
		if err == nil {
			t.Fatal("FindByID found user A's calendar while scoped to user B, want storage.ErrNotFound")
		}
		if !errors.Is(err, storage.ErrNotFound) {
			t.Fatalf("err = %v, want errors.Is(err, storage.ErrNotFound)", err)
		}
	})

	t.Run("an edge created under user A is invisible while scoped to user B", func(t *testing.T) {
		var edge storage.Edge

		if err := store.WithUser(ctx, userA.ID, func(ctx context.Context) error {
			source, err := store.Calendars().Create(ctx, storage.Calendar{
				UserID: userA.ID, ConnectionID: connectionA.ID,
				ExternalID: "ext-src-" + uuid.NewString(), Name: "Source",
			})
			if err != nil {
				return err
			}

			target, err := store.Calendars().Create(ctx, storage.Calendar{
				UserID: userA.ID, ConnectionID: connectionA.ID,
				ExternalID: "ext-dst-" + uuid.NewString(), Name: "Target", Managed: true,
			})
			if err != nil {
				return err
			}

			created, err := store.Edges().Create(ctx, storage.Edge{
				UserID: userA.ID, SourceCalendarID: source.ID, TargetCalendarID: target.ID,
				DetailLevel: storage.DetailLevelBusyBlock,
			})
			if err != nil {
				return err
			}

			edge = created

			return nil
		}); err != nil {
			t.Fatalf("create edge under user A: %v", err)
		}

		err := store.WithUser(ctx, userB.ID, func(ctx context.Context) error {
			_, err := store.Edges().FindByID(ctx, edge.ID)

			return err
		})
		if !errors.Is(err, storage.ErrNotFound) {
			t.Fatalf("FindByID(edge.ID) while scoped to user B: err = %v, want errors.Is(err, storage.ErrNotFound)", err)
		}
	})

	t.Run("a calendar grant is visible to its owner and its grantee, and to neither a third user", func(t *testing.T) {
		userC, err := store.Users().Create(ctx, storage.User{Email: "c-" + uuid.NewString() + "@example.com", Status: storage.UserStatusActive})
		if err != nil {
			t.Fatalf("create user C: %v", err)
		}

		var sharedCalendar storage.Calendar

		if err := store.WithUser(ctx, userA.ID, func(ctx context.Context) error {
			created, err := store.Calendars().Create(ctx, storage.Calendar{
				UserID: userA.ID, ConnectionID: connectionA.ID,
				ExternalID: "ext-shared-" + uuid.NewString(), Name: "Shared with B",
			})

			sharedCalendar = created

			return err
		}); err != nil {
			t.Fatalf("create calendar to grant: %v", err)
		}

		var grant storage.CalendarGrant

		if err := store.WithUser(ctx, userA.ID, func(ctx context.Context) error {
			created, err := store.CalendarGrants().Create(ctx, storage.CalendarGrant{
				OwnerUserID: userA.ID, GranteeUserID: userB.ID,
				CalendarID: sharedCalendar.ID, MaxDetailLevel: storage.DetailLevelTitleTime,
			})

			grant = created

			return err
		}); err != nil {
			t.Fatalf("create grant: %v", err)
		}

		if err := store.WithUser(ctx, userA.ID, func(ctx context.Context) error {
			_, err := store.CalendarGrants().FindByID(ctx, grant.ID)

			return err
		}); err != nil {
			t.Fatalf("owner cannot see its own grant: %v", err)
		}

		if err := store.WithUser(ctx, userB.ID, func(ctx context.Context) error {
			_, err := store.CalendarGrants().FindByID(ctx, grant.ID)

			return err
		}); err != nil {
			t.Fatalf("grantee cannot see the grant made to it: %v", err)
		}

		err = store.WithUser(ctx, userC.ID, func(ctx context.Context) error {
			_, err := store.CalendarGrants().FindByID(ctx, grant.ID)

			return err
		})
		if !errors.Is(err, storage.ErrNotFound) {
			t.Fatalf("third user saw a grant naming neither as owner nor grantee: err = %v, want storage.ErrNotFound", err)
		}
	})

	t.Run("an edge may reference a calendar its own user does not own only where a matching grant exists", func(t *testing.T) {
		grantor, err := store.Users().Create(ctx, storage.User{Email: "grantor-" + uuid.NewString() + "@example.com", Status: storage.UserStatusActive})
		if err != nil {
			t.Fatalf("create grantor: %v", err)
		}

		grantee, err := store.Users().Create(ctx, storage.User{Email: "grantee-" + uuid.NewString() + "@example.com", Status: storage.UserStatusActive})
		if err != nil {
			t.Fatalf("create grantee: %v", err)
		}

		stranger, err := store.Users().Create(ctx, storage.User{Email: "stranger-" + uuid.NewString() + "@example.com", Status: storage.UserStatusActive})
		if err != nil {
			t.Fatalf("create stranger: %v", err)
		}

		var sharedCalendar storage.Calendar

		if err := store.WithUser(ctx, grantor.ID, func(ctx context.Context) error {
			conn, err := store.Connections().Create(ctx, storage.Connection{
				UserID: grantor.ID, Provider: storage.ConnectionProviderGoogle,
				DisplayName: "grantor's Google account", Credentials: []byte("grantor-refresh-token"),
			})
			if err != nil {
				return err
			}

			created, err := store.Calendars().Create(ctx, storage.Calendar{
				UserID: grantor.ID, ConnectionID: conn.ID,
				ExternalID: "ext-shared-" + uuid.NewString(), Name: "Shared",
			})

			sharedCalendar = created

			return err
		}); err != nil {
			t.Fatalf("set up grantor's calendar: %v", err)
		}

		if err := store.WithUser(ctx, grantor.ID, func(ctx context.Context) error {
			_, err := store.CalendarGrants().Create(ctx, storage.CalendarGrant{
				OwnerUserID: grantor.ID, GranteeUserID: grantee.ID,
				CalendarID: sharedCalendar.ID, MaxDetailLevel: storage.DetailLevelTitleTime,
			})

			return err
		}); err != nil {
			t.Fatalf("grant the shared calendar to the grantee: %v", err)
		}

		ownCalendarFor := func(t *testing.T, userID uuid.UUID) storage.Calendar {
			t.Helper()

			var calendar storage.Calendar

			if err := store.WithUser(ctx, userID, func(ctx context.Context) error {
				conn, err := store.Connections().Create(ctx, storage.Connection{
					UserID: userID, Provider: storage.ConnectionProviderGoogle,
					DisplayName: "own Google account", Credentials: []byte("own-refresh-token"),
				})
				if err != nil {
					return err
				}

				created, err := store.Calendars().Create(ctx, storage.Calendar{
					UserID: userID, ConnectionID: conn.ID,
					ExternalID: "ext-own-" + uuid.NewString(), Name: "Own", Managed: true,
				})

				calendar = created

				return err
			}); err != nil {
				t.Fatalf("set up a calendar of userID's own: %v", err)
			}

			return calendar
		}

		t.Run("the grantee builds an edge from the shared calendar into its own", func(t *testing.T) {
			target := ownCalendarFor(t, grantee.ID)

			err := store.WithUser(ctx, grantee.ID, func(ctx context.Context) error {
				_, err := store.Edges().Create(ctx, storage.Edge{
					UserID: grantee.ID, SourceCalendarID: sharedCalendar.ID, TargetCalendarID: target.ID,
					DetailLevel: storage.DetailLevelTitleTime,
				})

				return err
			})
			if err != nil {
				t.Fatalf("grantee building an edge over a calendar actually shared with it: %v", err)
			}
		})

		t.Run("a stranger with no grant cannot build an edge over the same calendar", func(t *testing.T) {
			// "Some error came back" would not prove this: the plain
			// foreign key, the row level security policy on edges and the
			// trigger all refuse a write with an error, and only the
			// trigger refuses this particular one for the right reason.
			// The SQLSTATE and the message are what name the mechanism.
			target := ownCalendarFor(t, stranger.ID)

			err := store.WithUser(ctx, stranger.ID, func(ctx context.Context) error {
				_, err := store.Edges().Create(ctx, storage.Edge{
					UserID: stranger.ID, SourceCalendarID: sharedCalendar.ID, TargetCalendarID: target.ID,
					DetailLevel: storage.DetailLevelTitleTime,
				})

				return err
			})

			requireEdgesSourceCalendarRefusal(t, err)
		})

		t.Run("a calendar id that exists under nobody is refused identically, closing the oracle", func(t *testing.T) {
			// The point of the trigger firing before the foreign key: a
			// guessed calendar UUID that exists under another user and one
			// that exists nowhere at all must be indistinguishable from
			// outside. A foreign key violation here (SQLSTATE 23503, a
			// different message) would mean the two cases fail differently
			// and the existence oracle is open again.
			target := ownCalendarFor(t, stranger.ID)

			err := store.WithUser(ctx, stranger.ID, func(ctx context.Context) error {
				_, err := store.Edges().Create(ctx, storage.Edge{
					UserID: stranger.ID, SourceCalendarID: uuid.New(), TargetCalendarID: target.ID,
					DetailLevel: storage.DetailLevelTitleTime,
				})

				return err
			})

			requireEdgesSourceCalendarRefusal(t, err)
		})
	})

	t.Run("the table owner is still scoped by row level security because of FORCE", func(t *testing.T) {
		// Every role exercised above is either DATABASE_URL's own role, a
		// superuser that bypasses row level security unconditionally
		// (FORCE included; see the subtest above), or testAppRole,
		// NOSUPERUSER NOBYPASSRLS but not the connections table's owner,
		// so ENABLE alone would already keep it scoped regardless of
		// FORCE. Neither actually exercises what FORCE itself adds:
		// binding the table's own OWNER to the policy too (ENABLE alone
		// exempts the owner). This subtest makes testOwnerRole, which is
		// NOSUPERUSER NOBYPASSRLS, own connections for its duration
		// (restored via t.Cleanup) and proves the policy still applies
		// to it.
		ownerURL := setUpTestOwnerRole(ctx, t, adminPool, adminURL)
		makeTemporaryOwner(ctx, t, adminPool, "connections", testOwnerRole)

		ownerPool, err := postgres.NewPool(ctx, ownerURL)
		if err != nil {
			t.Fatalf("open pool as %s: %v", testOwnerRole, err)
		}
		defer ownerPool.Close()

		tx, err := ownerPool.Begin(ctx)
		if err != nil {
			t.Fatalf("begin: %v", err)
		}
		defer func() { _ = tx.Rollback(ctx) }()

		if _, err := tx.Exec(ctx, `SELECT set_config('app.user_id', $1, true)`, userB.ID.String()); err != nil {
			t.Fatalf("set_config: %v", err)
		}

		rows, err := tx.Query(ctx, `SELECT * FROM connections`)
		if err != nil {
			t.Fatalf("SELECT * FROM connections as the table owner, scoped to user B: %v", err)
		}

		ids := connectionIDs(t, rows)

		if len(ids) != 1 || ids[0] != connectionB.ID {
			t.Fatalf("SELECT * FROM connections as the table owner, scoped to user B = %v, want exactly [%v]; "+
				"if every row comes back instead, FORCE ROW LEVEL SECURITY is not actually binding the table owner",
				ids, connectionB.ID)
		}
	})
}

// testOwnerRole and testOwnerPassword name a second disposable test role,
// alongside testAppRole: NOSUPERUSER NOBYPASSRLS like testAppRole, but
// this one is temporarily made the owner of a table (see
// makeTemporaryOwner), which testAppRole never is. testOwnerPassword is a
// fixed, obviously-fake value, the same way testAppPassword is.
const (
	testOwnerRole     = "calbridge_test_owner"
	testOwnerPassword = "calbridge-test-only-not-a-real-secret-owner"
)

// setUpTestOwnerRole creates testOwnerRole if it does not exist yet, the
// same idempotent pattern setUpTestAppRole uses, and returns a connection
// string for it. It grants no table privileges: ownership, which
// makeTemporaryOwner confers separately, already carries every privilege
// on the table it owns.
func setUpTestOwnerRole(ctx context.Context, t *testing.T, adminPool *pgxpool.Pool, adminURL string) string {
	t.Helper()

	createRole := `
DO $$
BEGIN
    IF NOT EXISTS (SELECT FROM pg_roles WHERE rolname = '` + testOwnerRole + `') THEN
        CREATE ROLE ` + testOwnerRole + ` LOGIN PASSWORD '` + testOwnerPassword + `' NOSUPERUSER NOBYPASSRLS;
    END IF;
END
$$;`

	if err := inCatalogLock(ctx, adminPool, func(tx pgx.Tx) error {
		_, err := tx.Exec(ctx, createRole)

		return err
	}); err != nil {
		t.Fatalf("create %s role: %v", testOwnerRole, err)
	}

	ownerURL, err := url.Parse(adminURL)
	if err != nil {
		t.Fatalf("parse DATABASE_URL: %v", err)
	}

	ownerURL.User = url.UserPassword(testOwnerRole, testOwnerPassword)

	return ownerURL.String()
}

// makeTemporaryOwner makes role the owner of tableName for the rest of
// the calling test, restoring whichever role owned it before via
// t.Cleanup. This is the only way to actually exercise FORCE ROW LEVEL
// SECURITY: it is specifically the clause that binds a table's OWNER to
// its own policy, and nothing else this suite connects as is both
// non-superuser and the table's owner at the same time.
func makeTemporaryOwner(ctx context.Context, t *testing.T, adminPool *pgxpool.Pool, tableName, role string) {
	t.Helper()

	var originalOwner string

	if err := adminPool.QueryRow(ctx,
		`SELECT pg_get_userbyid(relowner) FROM pg_class WHERE relname = $1`, tableName,
	).Scan(&originalOwner); err != nil {
		t.Fatalf("read current owner of %s: %v", tableName, err)
	}

	// An owner change rewrites the table's own catalogue row, the row a
	// grant on it rewrites too, so it takes the same lock.
	if err := inCatalogLock(ctx, adminPool, func(tx pgx.Tx) error {
		_, err := tx.Exec(ctx, `ALTER TABLE `+tableName+` OWNER TO `+role)

		return err
	}); err != nil {
		t.Fatalf("make %s own %s: %v", role, tableName, err)
	}

	t.Cleanup(func() {
		if err := inCatalogLock(context.Background(), adminPool, func(tx pgx.Tx) error {
			_, err := tx.Exec(context.Background(), `ALTER TABLE `+tableName+` OWNER TO `+originalOwner)

			return err
		}); err != nil {
			t.Errorf("restore %s as owner of %s: %v", originalOwner, tableName, err)
		}
	})
}

// TestEveryUserScopedTableEnforcesRowLevelSecurity introspects the schema
// itself, rather than naming identities, connections, calendars, edges,
// calendar_grants, event_mapping and users by hand, so it catches a
// future table that references users but forgets
// ENABLE ROW LEVEL SECURITY, FORCE ROW LEVEL SECURITY or CREATE POLICY:
// exactly the three properties the targeted tests above assume rather
// than verify generically. "User scoped" is defined here as "has at
// least one foreign key column referencing users(id)", which catches
// both the plain user_id columns most tables carry and calendar_grants'
// owner_user_id/grantee_user_id pair, rather than assuming every such
// column is literally named user_id. users itself holds no such foreign
// key (a row there IS a user, not something owned by one), so it can
// never be found this way; the query's second branch adds it by name
// instead, which is the only table this introspection ever needs to name
// directly. It runs as DATABASE_URL's own admin/superuser role: querying
// pg_class, pg_policies and information_schema needs no special
// privilege, and this test is about the schema's shape, not about who
// can read which row, so the restricted role TestRowLevelSecurity's own
// tests exercise is beside the point here.
func TestEveryUserScopedTableEnforcesRowLevelSecurity(t *testing.T) {
	adminURL := requireDatabaseURL(t)

	ctx := context.Background()

	adminPool, err := pgxpool.New(ctx, adminURL)
	if err != nil {
		t.Fatalf("open admin pool: %v", err)
	}
	t.Cleanup(adminPool.Close)

	rows, err := adminPool.Query(ctx, `
SELECT relname, relrowsecurity, relforcerowsecurity, has_policy FROM (
    SELECT DISTINCT
        c.relname,
        c.relrowsecurity,
        c.relforcerowsecurity,
        EXISTS (
            SELECT 1 FROM pg_policies p
            WHERE p.schemaname = 'public' AND p.tablename = c.relname
        ) AS has_policy
    FROM pg_class c
    JOIN pg_namespace n ON n.oid = c.relnamespace
    JOIN information_schema.table_constraints tc
        ON tc.table_schema = 'public' AND tc.table_name = c.relname AND tc.constraint_type = 'FOREIGN KEY'
    JOIN information_schema.constraint_column_usage ccu
        ON ccu.constraint_name = tc.constraint_name AND ccu.table_schema = tc.table_schema
    WHERE n.nspname = 'public'
      AND c.relkind = 'r'
      AND ccu.table_name = 'users'
      AND c.relname <> 'users'

    UNION ALL

    SELECT
        c.relname,
        c.relrowsecurity,
        c.relforcerowsecurity,
        EXISTS (
            SELECT 1 FROM pg_policies p
            WHERE p.schemaname = 'public' AND p.tablename = c.relname
        ) AS has_policy
    FROM pg_class c
    JOIN pg_namespace n ON n.oid = c.relnamespace
    WHERE n.nspname = 'public' AND c.relkind = 'r' AND c.relname = 'users'
) t
ORDER BY relname`)
	if err != nil {
		t.Fatalf("introspect user-scoped tables: %v", err)
	}

	type userScopedTable struct {
		Name        string `db:"relname"`
		RowSecurity bool   `db:"relrowsecurity"`
		ForceRLS    bool   `db:"relforcerowsecurity"`
		HasPolicy   bool   `db:"has_policy"`
	}

	tables, err := pgx.CollectRows(rows, pgx.RowToStructByName[userScopedTable])
	if err != nil {
		t.Fatalf("scan user-scoped tables: %v", err)
	}

	if len(tables) == 0 {
		t.Fatal("introspection found no table referencing users at all; " +
			"either the query above is broken, or db/migrations has not actually been applied")
	}

	for _, table := range tables {
		t.Run(table.Name, func(t *testing.T) {
			if !table.RowSecurity {
				t.Errorf("table %q references users but ROW LEVEL SECURITY is not enabled", table.Name)
			}
			if !table.ForceRLS {
				t.Errorf("table %q references users but FORCE ROW LEVEL SECURITY is not set", table.Name)
			}
			if !table.HasPolicy {
				t.Errorf("table %q references users but carries no row level security policy at all", table.Name)
			}
		})
	}
}

// TestIdentitiesNeverResolveThroughConnections proves, at the schema
// level, that identities (a provider identity used to sign in) and
// connections (a provider account connected as a calendar) are genuinely
// separate: no foreign key, in either direction, connects the two
// tables, so no query can follow a column from one straight into the
// other. db/migrations records the reasoning; this test is what actually
// enforces it stays true as the schema evolves. internal/auth, a later
// step, is what will add the lookup that resolves a sign-in identity to
// a user; it is deliberately absent from this milestone (see the issue's
// "no login" scope), so there is no application code to exercise here
// beyond the schema's own shape and the two repositories' own, disjoint
// result types.
func TestIdentitiesNeverResolveThroughConnections(t *testing.T) {
	adminURL := requireDatabaseURL(t)

	ctx := context.Background()

	adminPool, err := pgxpool.New(ctx, adminURL)
	if err != nil {
		t.Fatalf("open admin pool: %v", err)
	}
	t.Cleanup(adminPool.Close)

	var count int

	if err := adminPool.QueryRow(ctx, `
SELECT count(*)
FROM information_schema.table_constraints tc
JOIN information_schema.constraint_column_usage ccu
    ON ccu.constraint_name = tc.constraint_name AND ccu.table_schema = tc.table_schema
WHERE tc.table_schema = 'public'
  AND tc.constraint_type = 'FOREIGN KEY'
  AND (
    (tc.table_name = 'identities' AND ccu.table_name = 'connections')
    OR (tc.table_name = 'connections' AND ccu.table_name = 'identities')
  )`).Scan(&count); err != nil {
		t.Fatalf("introspect identities/connections foreign keys: %v", err)
	}

	if count != 0 {
		t.Fatalf("found %d foreign key(s) between identities and connections, want 0: "+
			"a provider identity used to sign in must never be resolvable through a connection, or the reverse", count)
	}

	// The second half of the same rule, now that there is a lookup to
	// check: identities_find_by_provider_subject is the one query that
	// resolves a sign-in before any user scope exists, and it is
	// SECURITY DEFINER, so whatever it reads it reads with no row level
	// security in the way at all. It must therefore read identities and
	// nothing else; a join to connections added here would be invisible
	// to every other test in this file.
	var body string

	// Qualified by schema: without pronamespace a same-named function in
	// another schema makes this return two rows, which fails the Scan
	// rather than the assertion, and would read as an infrastructure
	// problem instead of the rule being broken.
	if err := adminPool.QueryRow(ctx, `
SELECT prosrc
FROM pg_proc
WHERE proname = 'identities_find_by_provider_subject'
  AND pronamespace = 'public'::regnamespace`).Scan(&body); err != nil {
		t.Fatalf("read identities_find_by_provider_subject's body: %v", err)
	}

	// A substring check, which catches the obvious way this rule gets
	// broken, a join added to the body, and not an indirect one through
	// a view or another function. The behavioural half of the same rule
	// is TestASignInLookupNeverFindsAnotherUsersCalendarConnection
	// below, which does not care how the lookup is written.
	for _, forbidden := range []string{"connections", "calendars", "edges", "calendar_grants", "event_mapping"} {
		if strings.Contains(body, forbidden) {
			t.Fatalf("identities_find_by_provider_subject names %q; it runs SECURITY DEFINER and may read "+
				"identities and nothing else", forbidden)
		}
	}
}

// TestTheSecurityDefinerLookupsAreNotExecutableByPublic covers what
// db/migrations' two REVOKE statements are for. PostgreSQL grants
// EXECUTE on a new function to PUBLIC by default, so without them every
// role in the database could call a function that bypasses row level
// security, and the explicit grant to the application role would decide
// nothing.
func TestTheSecurityDefinerLookupsAreNotExecutableByPublic(t *testing.T) {
	adminURL := requireDatabaseURL(t)

	ctx := context.Background()

	adminPool, err := pgxpool.New(ctx, adminURL)
	if err != nil {
		t.Fatalf("open admin pool: %v", err)
	}
	t.Cleanup(adminPool.Close)

	for _, signature := range []string{
		"users_find_by_email(text)",
		"identities_find_by_provider_subject(text, text)",
		"grant_counterparties()",
		"edge_owners()",
		"edges_naming_calendar(uuid, uuid)",
		"api_tokens_find_by_hash(bytea)",
	} {
		var executableByPublic bool

		if err := adminPool.QueryRow(ctx,
			`SELECT has_function_privilege('public', $1, 'EXECUTE')`, signature).Scan(&executableByPublic); err != nil {
			t.Fatalf("read PUBLIC's privileges on %s: %v", signature, err)
		}

		if executableByPublic {
			t.Errorf("%s is executable by PUBLIC; a SECURITY DEFINER function that bypasses row level "+
				"security must be callable only by the roles explicitly granted it", signature)
		}
	}
}

// TestEverySecurityDefinerFunctionPinsPgTempLast covers the search_path
// of each SECURITY DEFINER function. Each one pins the setting so the
// schema lookup order is explicit and pg_temp is searched last. The check
// reads pg_proc.proconfig rather than a migration file, so it holds for
// whatever the migrations have left behind, and a future SECURITY DEFINER
// function is covered without an edit here.
func TestEverySecurityDefinerFunctionPinsPgTempLast(t *testing.T) {
	adminURL := requireDatabaseURL(t)

	ctx := context.Background()

	adminPool, err := pgxpool.New(ctx, adminURL)
	if err != nil {
		t.Fatalf("open admin pool: %v", err)
	}
	t.Cleanup(adminPool.Close)

	rows, err := adminPool.Query(ctx, `
SELECT proname, proconfig
FROM pg_proc
WHERE prosecdef
  AND pronamespace = 'public'::regnamespace
ORDER BY proname`)
	if err != nil {
		t.Fatalf("read the SECURITY DEFINER functions: %v", err)
	}
	defer rows.Close()

	found := map[string]bool{}

	for rows.Next() {
		var (
			name   string
			config []string
		)

		if err := rows.Scan(&name, &config); err != nil {
			t.Fatalf("scan a SECURITY DEFINER function: %v", err)
		}

		found[name] = true

		if !searchPathEndsInPgTemp(config) {
			t.Errorf("%s has proconfig %q; a SECURITY DEFINER function must set search_path with pg_temp last",
				name, config)
		}
	}

	if err := rows.Err(); err != nil {
		t.Fatalf("iterate the SECURITY DEFINER functions: %v", err)
	}

	// An empty result would pass the loop above for the wrong reason, so
	// the six functions this schema is known to carry must be present.
	for _, name := range []string{
		"users_find_by_email",
		"identities_find_by_provider_subject",
		"grant_counterparties",
		"edge_owners",
		"edges_naming_calendar",
		"api_tokens_find_by_hash",
	} {
		if !found[name] {
			t.Errorf("%s is not a SECURITY DEFINER function in the public schema; the check saw nothing to hold down", name)
		}
	}
}

// searchPathEndsInPgTemp reports whether a function's proconfig carries a
// search_path whose last entry is pg_temp. A function with no search_path
// setting at all fails, the same as one that omits pg_temp or names it
// anywhere but last.
func searchPathEndsInPgTemp(proconfig []string) bool {
	const prefix = "search_path="

	for _, setting := range proconfig {
		value, ok := strings.CutPrefix(setting, prefix)
		if !ok {
			continue
		}

		entries := strings.Split(value, ",")

		return strings.TrimSpace(entries[len(entries)-1]) == "pg_temp"
	}

	return false
}

// TestSearchPathCheckRejectsEverySettingThatDoesNotEndInPgTemp holds the
// check above down without a database: it needs no Postgres, so it shows
// the check can fail, which a run that skips cannot.
func TestSearchPathCheckRejectsEverySettingThatDoesNotEndInPgTemp(t *testing.T) {
	t.Parallel()

	tests := map[string]struct {
		proconfig []string
		want      bool
	}{
		"pg_temp last":              {proconfig: []string{"search_path=pg_catalog, public, pg_temp"}, want: true},
		"pg_temp last, no spaces":   {proconfig: []string{"search_path=pg_catalog,public,pg_temp"}, want: true},
		"pg_temp alone":             {proconfig: []string{"search_path=pg_temp"}, want: true},
		"another setting first":     {proconfig: []string{"statement_timeout=5s", "search_path=pg_catalog, public, pg_temp"}, want: true},
		"pg_temp not named":         {proconfig: []string{"search_path=pg_catalog, public"}, want: false},
		"pg_temp first":             {proconfig: []string{"search_path=pg_temp, pg_catalog, public"}, want: false},
		"pg_temp in the middle":     {proconfig: []string{"search_path=pg_catalog, pg_temp, public"}, want: false},
		"no search_path at all":     {proconfig: []string{"statement_timeout=5s"}, want: false},
		"no settings at all":        {proconfig: nil, want: false},
		"a schema that ends in tmp": {proconfig: []string{"search_path=pg_catalog, public, pg_temp_1"}, want: false},
	}

	for name, test := range tests {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			if got := searchPathEndsInPgTemp(test.proconfig); got != test.want {
				t.Fatalf("searchPathEndsInPgTemp(%q) = %v, want %v", test.proconfig, got, test.want)
			}
		})
	}
}

// TestASignInLookupNeverFindsAnotherUsersCalendarConnection is the same
// security boundary internal/auth's own test holds down, asserted here
// against the real schema: the pre-login lookup is given a provider
// account that exists only as somebody's calendar connection, and it
// must find nothing. internal/auth then creates a separate account,
// which is the outcome this makes possible.
func TestASignInLookupNeverFindsAnotherUsersCalendarConnection(t *testing.T) {
	adminURL := requireDatabaseURL(t)

	ctx := context.Background()

	adminPool, err := pgxpool.New(ctx, adminURL)
	if err != nil {
		t.Fatalf("open admin pool: %v", err)
	}
	t.Cleanup(adminPool.Close)

	store := restrictedStore(ctx, t, adminPool, adminURL)

	subject := "google-account-" + uuid.NewString()

	owner, err := store.Users().Create(ctx, storage.User{
		Email:  "owner-" + uuid.NewString() + "@example.com",
		Status: storage.UserStatusActive,
	})
	if err != nil {
		t.Fatalf("create the owner: %v", err)
	}

	if err := store.WithUser(ctx, owner.ID, func(ctx context.Context) error {
		_, err := store.Connections().Create(ctx, storage.Connection{
			UserID:      owner.ID,
			Provider:    storage.ConnectionProviderGoogle,
			DisplayName: subject,
			Credentials: []byte("the connected calendar's refresh token"),
		})

		return err
	}); err != nil {
		t.Fatalf("create the calendar connection: %v", err)
	}

	_, err = store.Identities().FindByProviderSubject(ctx, storage.IdentityProviderGoogle, subject)
	if !errors.Is(err, storage.ErrNotFound) {
		t.Fatalf("FindByProviderSubject() error = %v, want storage.ErrNotFound: a calendar connection must "+
			"never resolve a sign-in", err)
	}
}

// TestIdentityLookupResolvesASignInBeforeAnyUserScopeExists covers the
// lookup's own job: an identity written under one user is found by
// (provider, subject) with no scope set at all, which is the state every
// sign-in starts from, and a subject nobody registered is not found.
func TestIdentityLookupResolvesASignInBeforeAnyUserScopeExists(t *testing.T) {
	adminURL := requireDatabaseURL(t)

	ctx := context.Background()

	adminPool, err := pgxpool.New(ctx, adminURL)
	if err != nil {
		t.Fatalf("open admin pool: %v", err)
	}
	t.Cleanup(adminPool.Close)

	store := restrictedStore(ctx, t, adminPool, adminURL)

	user, err := store.Users().Create(ctx, storage.User{
		Email:  "signin-" + uuid.NewString() + "@example.com",
		Status: storage.UserStatusActive,
	})
	if err != nil {
		t.Fatalf("create the user: %v", err)
	}

	subject := "apple-subject-" + uuid.NewString()

	var created storage.Identity

	if err := store.WithUser(ctx, user.ID, func(ctx context.Context) error {
		var err error
		created, err = store.Identities().Create(ctx, storage.Identity{
			UserID:   user.ID,
			Provider: storage.IdentityProviderApple,
			Subject:  subject,
		})

		return err
	}); err != nil {
		t.Fatalf("create the identity: %v", err)
	}

	found, err := store.Identities().FindByProviderSubject(ctx, storage.IdentityProviderApple, subject)
	if err != nil {
		t.Fatalf("FindByProviderSubject() error = %v, want the identity back with no user scope set", err)
	}

	if found.ID != created.ID || found.UserID != user.ID {
		t.Fatalf("FindByProviderSubject() = %+v, want identity %s of user %s", found, created.ID, user.ID)
	}

	// The same subject at another provider is a different person.
	if _, err := store.Identities().FindByProviderSubject(ctx, storage.IdentityProviderGoogle, subject); !errors.Is(err, storage.ErrNotFound) {
		t.Fatalf("FindByProviderSubject() at another provider error = %v, want storage.ErrNotFound", err)
	}
}

// TestAdvanceTOTPCounterLetsExactlyOneConcurrentLoginThrough is the
// replay guard against the real database, where the race it exists for
// actually happens: two logins with the same captured code, each on its
// own connection, each having read the same counter.
//
// The refusal comes from the statement's own WHERE clause, so the
// database decides, and nothing in Go has to hold a lock across a
// roughly 0.3 second password verify to make it true.
func TestAdvanceTOTPCounterLetsExactlyOneConcurrentLoginThrough(t *testing.T) {
	adminURL := requireDatabaseURL(t)

	ctx := context.Background()

	adminPool, err := pgxpool.New(ctx, adminURL)
	if err != nil {
		t.Fatalf("open admin pool: %v", err)
	}
	t.Cleanup(adminPool.Close)

	store := restrictedStore(ctx, t, adminPool, adminURL)

	user, err := store.Users().Create(ctx, storage.User{
		Email:  "racing-" + uuid.NewString() + "@example.com",
		Status: storage.UserStatusActive,
	})
	if err != nil {
		t.Fatalf("create the user: %v", err)
	}

	const (
		attempts = 8
		counter  = int64(58_000_000)
	)

	var (
		wg      sync.WaitGroup
		mu      sync.Mutex
		granted int
		start   = make(chan struct{})
	)

	for range attempts {
		wg.Add(1)

		go func() {
			defer wg.Done()

			<-start

			err := store.WithUser(ctx, user.ID, func(ctx context.Context) error {
				return store.Users().AdvanceTOTPCounter(ctx, user.ID, counter)
			})

			mu.Lock()
			defer mu.Unlock()

			switch {
			case err == nil:
				granted++
			case errors.Is(err, storage.ErrNotFound):
			default:
				t.Errorf("AdvanceTOTPCounter() error = %v, want nil or storage.ErrNotFound", err)
			}
		}()
	}

	close(start)
	wg.Wait()

	if granted != 1 {
		t.Fatalf("%d of %d concurrent advances to the same counter succeeded, want exactly 1: "+
			"the same TOTP code must be usable once", granted, attempts)
	}

	// An older counter is refused too, which is the other half of RFC
	// 6238 section 5.2: a code from a previous step is still a code that
	// has been superseded.
	if err := store.WithUser(ctx, user.ID, func(ctx context.Context) error {
		return store.Users().AdvanceTOTPCounter(ctx, user.ID, counter-1)
	}); !errors.Is(err, storage.ErrNotFound) {
		t.Fatalf("AdvanceTOTPCounter() with an older counter error = %v, want storage.ErrNotFound", err)
	}

	// A newer one is accepted: the account is not locked out of its own
	// next code.
	if err := store.WithUser(ctx, user.ID, func(ctx context.Context) error {
		return store.Users().AdvanceTOTPCounter(ctx, user.ID, counter+1)
	}); err != nil {
		t.Fatalf("AdvanceTOTPCounter() with the next counter error = %v, want it to succeed", err)
	}

	// Nothing but the counter moved: a login must not write back a
	// password hash, a TOTP secret or a status it read before the
	// verify.
	var (
		passwordHash *string
		totpSecret   *string
		status       string
	)

	if err := adminPool.QueryRow(ctx,
		`SELECT password_hash, totp_secret, status FROM users WHERE id = $1`,
		user.ID).Scan(&passwordHash, &totpSecret, &status); err != nil {
		t.Fatalf("read the user back: %v", err)
	}

	if passwordHash != nil || totpSecret != nil {
		t.Error("advancing the counter wrote a password hash or a totp secret, want neither touched")
	}

	if status != string(storage.UserStatusActive) {
		t.Errorf("status = %q, want it untouched at %q", status, storage.UserStatusActive)
	}
}

// TestDeleteAccountRemovesEverythingTheUserOwns runs the deletion
// against the real schema, where the order the rows go in is what the
// foreign keys actually enforce, and checks through a connection that
// bypasses row level security that nothing is left behind.
func TestDeleteAccountRemovesEverythingTheUserOwns(t *testing.T) {
	adminURL := requireDatabaseURL(t)

	ctx := context.Background()

	adminPool, err := pgxpool.New(ctx, adminURL)
	if err != nil {
		t.Fatalf("open admin pool: %v", err)
	}
	t.Cleanup(adminPool.Close)

	store := restrictedStore(ctx, t, adminPool, adminURL)

	user, err := store.Users().Create(ctx, storage.User{
		Email:  "leaving-" + uuid.NewString() + "@example.com",
		Status: storage.UserStatusActive,
	})
	if err != nil {
		t.Fatalf("create the user: %v", err)
	}

	staying, err := store.Users().Create(ctx, storage.User{
		Email:  "staying-" + uuid.NewString() + "@example.com",
		Status: storage.UserStatusActive,
	})
	if err != nil {
		t.Fatalf("create the second user: %v", err)
	}

	// Everything this account owns, one row per user-owned table, built
	// in the order the foreign keys require.
	if err := store.WithUser(ctx, user.ID, func(ctx context.Context) error {
		if _, err := store.Identities().Create(ctx, storage.Identity{
			UserID:   user.ID,
			Provider: storage.IdentityProviderGoogle,
			Subject:  "google-subject-" + uuid.NewString(),
		}); err != nil {
			return err
		}

		connection, err := store.Connections().Create(ctx, storage.Connection{
			UserID:      user.ID,
			Provider:    storage.ConnectionProviderGoogle,
			DisplayName: "a connected account",
			Credentials: []byte("a refresh token"),
		})
		if err != nil {
			return err
		}

		source, err := store.Calendars().Create(ctx, storage.Calendar{
			UserID:       user.ID,
			ConnectionID: connection.ID,
			ExternalID:   "source-" + uuid.NewString(),
			Name:         "Source",
		})
		if err != nil {
			return err
		}

		target, err := store.Calendars().Create(ctx, storage.Calendar{
			UserID:       user.ID,
			ConnectionID: connection.ID,
			ExternalID:   "target-" + uuid.NewString(),
			Name:         "Target",
			Managed:      true,
		})
		if err != nil {
			return err
		}

		edge, err := store.Edges().Create(ctx, storage.Edge{
			UserID:           user.ID,
			SourceCalendarID: source.ID,
			TargetCalendarID: target.ID,
			DetailLevel:      storage.DetailLevelBusyBlock,
		})
		if err != nil {
			return err
		}

		if _, err := store.CalendarGrants().Create(ctx, storage.CalendarGrant{
			OwnerUserID:    user.ID,
			GranteeUserID:  staying.ID,
			CalendarID:     source.ID,
			MaxDetailLevel: storage.DetailLevelBusyBlock,
		}); err != nil {
			return err
		}

		token, err := store.APITokens().Create(ctx, storage.APIToken{
			UserID:    user.ID,
			Name:      "an agent",
			Scope:     storage.APITokenScopeWrite,
			ExpiresAt: time.Now().UTC().Add(time.Hour),
		}, []byte("0123456789abcdef0123456789abcdef"))
		if err != nil {
			return err
		}

		if _, err := store.MCPAudit().Record(ctx, storage.MCPAuditEntry{
			UserID:    user.ID,
			TokenID:   token.ID,
			Action:    storage.MCPAuditActionCreateEdge,
			SubjectID: edge.ID,
		}); err != nil {
			return err
		}

		_, err = store.EventMappings().Create(ctx, storage.EventMapping{
			UserID:        user.ID,
			EdgeID:        edge.ID,
			SourceEventID: "source-event",
			TargetEventID: "target-event",
			StartsAt:      time.Now().UTC().Truncate(time.Second),
			EndsAt:        time.Now().UTC().Add(time.Hour).Truncate(time.Second),
			ContentHash:   "a-content-hash",
			Details:       []byte("a copied title"),
		})

		return err
	}); err != nil {
		t.Fatalf("seed the account's rows: %v", err)
	}

	if err := store.Users().DeleteAccount(ctx, user.ID); err != nil {
		t.Fatalf("DeleteAccount() error = %v", err)
	}

	tables := []string{
		"identities", "connections", "calendars", "edges", "event_mapping", "api_tokens", "mcp_audit_log",
	}
	for _, table := range tables {
		var left int

		// Through the admin pool, which bypasses row level security: an
		// empty result read as the deleted user would prove nothing.
		if err := adminPool.QueryRow(ctx,
			`SELECT count(*) FROM `+table+` WHERE user_id = $1`, user.ID).Scan(&left); err != nil {
			t.Fatalf("count the remaining %s rows: %v", table, err)
		}

		if left != 0 {
			t.Errorf("%s left %d row(s) behind, want 0", table, left)
		}
	}

	var grantsLeft int
	if err := adminPool.QueryRow(ctx,
		`SELECT count(*) FROM calendar_grants WHERE owner_user_id = $1 OR grantee_user_id = $1`,
		user.ID).Scan(&grantsLeft); err != nil {
		t.Fatalf("count the remaining grants: %v", err)
	}

	if grantsLeft != 0 {
		t.Errorf("calendar_grants left %d row(s) behind, want 0", grantsLeft)
	}

	var usersLeft int
	if err := adminPool.QueryRow(ctx, `SELECT count(*) FROM users WHERE id = $1`, user.ID).Scan(&usersLeft); err != nil {
		t.Fatalf("count the remaining user rows: %v", err)
	}

	if usersLeft != 0 {
		t.Errorf("users left %d row(s) behind, want 0", usersLeft)
	}

	requireUsersExist(ctx, t, adminPool, staying.ID)

	// Deleting again reports that there is nothing left to delete, rather
	// than reporting success for a row it did not touch.
	if err := store.Users().DeleteAccount(ctx, user.ID); !errors.Is(err, storage.ErrNotFound) {
		t.Fatalf("second DeleteAccount() error = %v, want storage.ErrNotFound", err)
	}
}

// restrictedStore builds a Store on a pool connected as testAppRole, the
// NOSUPERUSER NOBYPASSRLS role every assertion in this file has to run
// through for row level security to mean anything.
func restrictedStore(ctx context.Context, t *testing.T, adminPool *pgxpool.Pool, adminURL string) *postgres.Store {
	t.Helper()

	restrictedPool, err := postgres.NewPool(ctx, setUpTestAppRole(ctx, t, adminPool, adminURL))
	if err != nil {
		t.Fatalf("open restricted pool as %s: %v", testAppRole, err)
	}
	t.Cleanup(restrictedPool.Close)

	store, err := postgres.NewStore(restrictedPool, testEncryptionKey)
	if err != nil {
		t.Fatalf("build store: %v", err)
	}

	return store
}

// setUpTestAppRole creates testAppRole on the database adminURL points
// at, if it does not exist yet, grants it exactly the privileges the
// application needs on the user-scoped tables, and returns a connection
// string for it. Role creation has no "IF NOT EXISTS" in Postgres, so
// this checks pg_roles itself to stay safe to run repeatedly against the
// same, persistent database.
func setUpTestAppRole(ctx context.Context, t *testing.T, adminPool *pgxpool.Pool, adminURL string) string {
	t.Helper()

	createRole := `
DO $$
BEGIN
    IF NOT EXISTS (SELECT FROM pg_roles WHERE rolname = '` + testAppRole + `') THEN
        CREATE ROLE ` + testAppRole + ` LOGIN PASSWORD '` + testAppPassword + `' NOSUPERUSER NOBYPASSRLS;
    END IF;
END
$$;`

	// Mirrors docker-compose.yaml's "grant-app-role" service: every table
	// gets exactly the privileges its own repository in
	// internal/storage/postgres actually uses. users gets DELETE because
	// userRepository.DeleteAccount removes the row itself, and the three
	// SECURITY DEFINER lookup functions get EXECUTE because the lookups
	// that cannot run under the asking user's own scope go through them.
	//
	// The ALTER DEFAULT PRIVILEGES line is the standing rule for a table
	// a later migration adds, and it is here for the same reason the
	// explicit grants are: without it, the first such table would arrive
	// with UPDATE in the deployment and without it on this role, and an
	// assertion about what this role may not do would hold for a reason
	// production does not have. internal/depsync's
	// TestTheApplicationRoleAndTheTestRoleHoldTheSameGrants compares this
	// statement with the deployment's and the chart's.
	grant := `
GRANT USAGE ON SCHEMA public TO ` + testAppRole + `;
GRANT SELECT, INSERT, UPDATE, DELETE ON users TO ` + testAppRole + `;
GRANT EXECUTE ON FUNCTION users_find_by_email(text) TO ` + testAppRole + `;
GRANT EXECUTE ON FUNCTION identities_find_by_provider_subject(text, text) TO ` + testAppRole + `;
GRANT EXECUTE ON FUNCTION grant_counterparties() TO ` + testAppRole + `;
GRANT EXECUTE ON FUNCTION edge_owners() TO ` + testAppRole + `;
GRANT EXECUTE ON FUNCTION edges_naming_calendar(uuid, uuid) TO ` + testAppRole + `;
GRANT EXECUTE ON FUNCTION api_tokens_find_by_hash(bytea) TO ` + testAppRole + `;
GRANT SELECT, INSERT, DELETE ON identities, calendars, mcp_audit_log TO ` + testAppRole + `;
GRANT SELECT, INSERT, UPDATE, DELETE ON connections, edges, event_mapping, api_tokens, calendar_grants TO ` + testAppRole + `;
ALTER DEFAULT PRIVILEGES IN SCHEMA public GRANT SELECT, INSERT, UPDATE, DELETE ON TABLES TO ` + testAppRole + `;`

	// Role creation and the grants share one transaction under the
	// catalogue lock, so no other test binary updates the same catalogue
	// rows between the two.
	if err := inCatalogLock(ctx, adminPool, func(tx pgx.Tx) error {
		if _, err := tx.Exec(ctx, createRole); err != nil {
			return fmt.Errorf("create %s role: %w", testAppRole, err)
		}

		if _, err := tx.Exec(ctx, grant); err != nil {
			return fmt.Errorf("grant %s privileges: %w", testAppRole, err)
		}

		return nil
	}); err != nil {
		t.Fatal(err)
	}

	restricted, err := url.Parse(adminURL)
	if err != nil {
		t.Fatalf("parse DATABASE_URL: %v", err)
	}

	restricted.User = url.UserPassword(testAppRole, testAppPassword)

	return restricted.String()
}

// The SQLSTATEs the assertions above name a refusing mechanism by. See
// https://www.postgresql.org/docs/current/errcodes-appendix.html.
const (
	// pgInsufficientPrivilege is carried by two different refusals, and
	// an assertion using it has to name the message as well as the code
	// to say which one it got.
	//
	// A row level security policy raises it when it refuses a write
	// outright rather than filtering a row away: "new row violates row
	// level security policy for table ...". A missing table privilege
	// raises it too, before any policy is consulted at all: "permission
	// denied for table ...". The first means the role may attempt the
	// command and this row was refused; the second means the role may
	// not attempt the command. Asserting only the code cannot tell a
	// guarantee the schema makes from one a GRANT list makes.
	pgInsufficientPrivilege = "42501"
	// pgRaiseException is what a plpgsql RAISE EXCEPTION that names no
	// ERRCODE of its own carries, which is how
	// edges_check_calendar_access refuses.
	pgRaiseException = "P0001"
)

// The two PostgreSQL C functions that raise pgInsufficientPrivilege, as
// carried in pgconn.PgError.Routine. The message text for either comes
// through lc_messages and is translated on a server running a non-English
// locale; Routine names the mechanism directly and is stable regardless.
const (
	// pgRoutineAclCheck is aclcheck_error, raised when the role may not
	// even attempt the command: a missing table privilege, consulted
	// before any row level security policy.
	pgRoutineAclCheck = "aclcheck_error"
	// pgRoutineRLSCheck is ExecWithCheckOptions, raised when a row level
	// security policy's WITH CHECK clause refuses a row the role was
	// allowed to attempt writing.
	pgRoutineRLSCheck = "ExecWithCheckOptions"
)

// edgesSourceCalendarRefusal is the message edges_check_calendar_access
// raises for a source calendar the edge's own user neither owns nor was
// granted. It is spelled out here, matching db/migrations, so a test can
// assert which check refused a write rather than only that one did.
const edgesSourceCalendarRefusal = "edges: source_calendar_id is not owned by or granted to this edge's user"

// requireEdgesSourceCalendarRefusal fails unless err carries a Postgres
// error with SQLSTATE pgRaiseException and a message containing
// edgesSourceCalendarRefusal: the edges_check_calendar_access trigger's
// own refusal, which is the only RAISE EXCEPTION any test in this file
// still asserts on message text. That message is plpgsql's own literal,
// written once in db/migrations and spelled out again here; it is not a
// server-generated message translated through lc_messages, so asserting
// it is still locale-independent, unlike requirePgErrorRoutine's two
// callers, which have to use Routine instead because pgInsufficientPrivilege
// covers a privilege denial and a row level security refusal that share
// one SQLSTATE and differ only in a message Postgres itself generates and
// translates. A test that only asserts "an error came back" cannot tell
// this trigger's refusal from a row level security refusal, a foreign key
// violation or a check constraint, so it keeps passing when the check it
// is about is removed and a different one happens to refuse in its place.
func requireEdgesSourceCalendarRefusal(t *testing.T, err error) {
	t.Helper()

	if err == nil {
		t.Fatalf("got no error, want SQLSTATE %s with a message containing %q",
			pgRaiseException, edgesSourceCalendarRefusal)
	}

	var pgErr *pgconn.PgError
	if !errors.As(err, &pgErr) {
		t.Fatalf("err = %v, want a Postgres error with SQLSTATE %s", err, pgRaiseException)
	}

	if pgErr.Code != pgRaiseException {
		t.Fatalf("SQLSTATE = %s (%q), want %s: a different mechanism refused this write than the one under test",
			pgErr.Code, pgErr.Message, pgRaiseException)
	}

	if !strings.Contains(pgErr.Message, edgesSourceCalendarRefusal) {
		t.Fatalf("message = %q, want it to contain %q", pgErr.Message, edgesSourceCalendarRefusal)
	}
}

// requirePgErrorRoutine fails unless err carries a Postgres error with the
// given SQLSTATE and Routine. pgInsufficientPrivilege (42501) is raised by
// two different mechanisms with two different messages, and the message
// text is server-locale dependent, translated through lc_messages. Routine
// names the C function that raised the error and does not vary with the
// locale, so it is what this assertion names the mechanism by; the message
// is still read into the failure output, where it helps explain what went
// wrong, but it is never what the assertion depends on.
func requirePgErrorRoutine(t *testing.T, err error, code, wantRoutine string) {
	t.Helper()

	if err == nil {
		t.Fatalf("got no error, want SQLSTATE %s raised by %s", code, wantRoutine)
	}

	var pgErr *pgconn.PgError
	if !errors.As(err, &pgErr) {
		t.Fatalf("err = %v, want a Postgres error with SQLSTATE %s", err, code)
	}

	if pgErr.Code != code {
		t.Fatalf("SQLSTATE = %s (%q), want %s: a different mechanism refused this write than the one under test",
			pgErr.Code, pgErr.Message, code)
	}

	if pgErr.Routine != wantRoutine {
		t.Fatalf("Routine = %q (message %q), want %s: a different mechanism refused this write than the one under test",
			pgErr.Routine, pgErr.Message, wantRoutine)
	}
}

// requireUsersExist asserts, through a connection that bypasses row level
// security, that every id is really in the users table. It is the control
// every "the restricted role sees nothing" assertion needs: without it,
// an empty result proves only that nothing was ever written.
func requireUsersExist(ctx context.Context, t *testing.T, adminPool *pgxpool.Pool, ids ...uuid.UUID) {
	t.Helper()

	var found int

	if err := adminPool.QueryRow(ctx, `SELECT count(*) FROM users WHERE id = ANY($1)`, ids).Scan(&found); err != nil {
		t.Fatalf("admin count of users %v: %v", ids, err)
	}

	if found != len(ids) {
		t.Fatalf("admin found %d of the %d expected user rows; the assertions that follow would prove nothing", found, len(ids))
	}
}

// visibleUserIDs runs a deliberately unfiltered "SELECT id FROM users"
// through pool, in a transaction scoped to scope, or in one scoped to no
// user at all when scope is uuid.Nil. The query carries no predicate of
// its own on purpose: with several users in the table, whatever comes
// back is what the policy admitted and nothing else, so a policy quietly
// replaced with USING (true) fails this where a repository call, whose
// query filters by id itself, would still pass.
func visibleUserIDs(ctx context.Context, t *testing.T, pool *pgxpool.Pool, scope uuid.UUID) []uuid.UUID {
	t.Helper()

	tx, err := pool.Begin(ctx)
	if err != nil {
		t.Fatalf("begin: %v", err)
	}
	defer func() { _ = tx.Rollback(ctx) }()

	if scope != uuid.Nil {
		if _, err := tx.Exec(ctx, `SELECT set_config('app.user_id', $1, true)`, scope.String()); err != nil {
			t.Fatalf("set_config: %v", err)
		}
	}

	rows, err := tx.Query(ctx, `SELECT id FROM users`)
	if err != nil {
		t.Fatalf("SELECT id FROM users: %v", err)
	}

	ids, err := pgx.CollectRows(rows, pgx.RowTo[uuid.UUID])
	if err != nil {
		t.Fatalf("scan users: %v", err)
	}

	return ids
}

// connectionIDs decodes a literal "SELECT * FROM connections" result
// into the ids it carries. connectionRawRow's "db" tags, not column
// position, do the matching, so the test stays correct even if a later
// migration adds a column to connections.
func connectionIDs(t *testing.T, rows pgx.Rows) []uuid.UUID {
	t.Helper()

	records, err := pgx.CollectRows(rows, pgx.RowToStructByName[connectionRawRow])
	if err != nil {
		t.Fatalf("scan connections: %v", err)
	}

	ids := make([]uuid.UUID, len(records))
	for i, record := range records {
		ids[i] = record.ID
	}

	return ids
}

// sharingFixture is two accounts, each with a connection and a
// calendar, and one grant from the owner's calendar to the grantee. It
// is what every assertion about the sharing surface needs in front of
// it.
type sharingFixture struct {
	store *postgres.Store

	owner            storage.User
	ownerCalendar    storage.Calendar
	grantee          storage.User
	granteeCalendar  storage.Calendar
	unrelated        storage.User
	grant            storage.CalendarGrant
	grantDetailLevel storage.DetailLevel
}

// seedSharing builds that fixture through the restricted role, so every
// row in it was written under the same policies the assertions then run
// against.
func seedSharing(ctx context.Context, t *testing.T, store *postgres.Store) sharingFixture {
	t.Helper()

	fixture := sharingFixture{store: store, grantDetailLevel: storage.DetailLevelTitleTime}

	for _, seat := range []struct {
		user     *storage.User
		calendar *storage.Calendar
		prefix   string
	}{
		{&fixture.owner, &fixture.ownerCalendar, "owner"},
		{&fixture.grantee, &fixture.granteeCalendar, "grantee"},
		{&fixture.unrelated, nil, "unrelated"},
	} {
		user, err := store.Users().Create(ctx, storage.User{
			Email:  seat.prefix + "-" + uuid.NewString() + "@example.com",
			Status: storage.UserStatusActive,
		})
		if err != nil {
			t.Fatalf("create the %s user: %v", seat.prefix, err)
		}

		*seat.user = user

		if seat.calendar == nil {
			continue
		}

		if err := store.WithUser(ctx, user.ID, func(ctx context.Context) error {
			connection, err := store.Connections().Create(ctx, storage.Connection{
				UserID:      user.ID,
				Provider:    storage.ConnectionProviderGoogle,
				DisplayName: seat.prefix + "'s Google account",
				Credentials: []byte("not-a-real-refresh-token"),
			})
			if err != nil {
				return err
			}

			calendar, err := store.Calendars().Create(ctx, storage.Calendar{
				UserID:       user.ID,
				ConnectionID: connection.ID,
				ExternalID:   seat.prefix + "-" + uuid.NewString(),
				Name:         seat.prefix + "'s calendar",
			})
			if err != nil {
				return err
			}

			*seat.calendar = calendar

			return nil
		}); err != nil {
			t.Fatalf("seed the %s calendar: %v", seat.prefix, err)
		}
	}

	if err := store.WithUser(ctx, fixture.owner.ID, func(ctx context.Context) error {
		grant, err := store.CalendarGrants().Create(ctx, storage.CalendarGrant{
			OwnerUserID:    fixture.owner.ID,
			GranteeUserID:  fixture.grantee.ID,
			CalendarID:     fixture.ownerCalendar.ID,
			MaxDetailLevel: fixture.grantDetailLevel,
		})
		if err != nil {
			return err
		}

		fixture.grant = grant

		return nil
	}); err != nil {
		t.Fatalf("create the grant: %v", err)
	}

	return fixture
}

// TestAGrantIsWhatLetsAGranteeReadTheSharedCalendar holds down the
// policy this milestone added: calendars_grantee_read, and nothing else,
// is what admits a calendar somebody else owns, and it admits exactly
// the ones a grant names.
func TestAGrantIsWhatLetsAGranteeReadTheSharedCalendar(t *testing.T) {
	adminURL := requireDatabaseURL(t)

	ctx := context.Background()

	adminPool, err := pgxpool.New(ctx, adminURL)
	if err != nil {
		t.Fatalf("open admin pool: %v", err)
	}
	t.Cleanup(adminPool.Close)

	store := restrictedStore(ctx, t, adminPool, adminURL)
	fixture := seedSharing(ctx, t, store)

	var shared []storage.SharedCalendar

	if err := store.WithUser(ctx, fixture.grantee.ID, func(ctx context.Context) error {
		var err error
		shared, err = store.Sharing().ListCalendarsSharedWithMe(ctx)

		return err
	}); err != nil {
		t.Fatalf("list the calendars shared with the grantee: %v", err)
	}

	if len(shared) != 1 {
		t.Fatalf("the grantee sees %d shared calendars, want exactly the one the grant names", len(shared))
	}

	if shared[0].ID != fixture.ownerCalendar.ID {
		t.Errorf("shared calendar = %v, want %v", shared[0].ID, fixture.ownerCalendar.ID)
	}

	if shared[0].UserID != fixture.owner.ID {
		t.Errorf("shared calendar's owner = %v, want %v", shared[0].UserID, fixture.owner.ID)
	}

	if shared[0].MaxDetailLevel != fixture.grantDetailLevel {
		t.Errorf("max detail level = %q, want %q; a shared calendar without its bound is the thing "+
			"storage.SharedCalendar exists to prevent", shared[0].MaxDetailLevel, fixture.grantDetailLevel)
	}

	if shared[0].GrantID != fixture.grant.ID {
		t.Errorf("grant id = %v, want %v", shared[0].GrantID, fixture.grant.ID)
	}

	// The control: an account no grant names sees nothing, even though
	// the very same row is really there and the very same query runs.
	var unrelated []storage.SharedCalendar

	if err := store.WithUser(ctx, fixture.unrelated.ID, func(ctx context.Context) error {
		var err error
		unrelated, err = store.Sharing().ListCalendarsSharedWithMe(ctx)

		return err
	}); err != nil {
		t.Fatalf("list the calendars shared with an unrelated account: %v", err)
	}

	if len(unrelated) != 0 {
		t.Fatalf("an account no grant names sees %d shared calendars, want none", len(unrelated))
	}
}

// TestOnlyTheOwnerOfAGrantCanChangeItsLevel holds down the one update the
// application role may run on calendar_grants. The query names the owner
// itself, and the policy's WITH CHECK is a second refusal behind it.
func TestOnlyTheOwnerOfAGrantCanChangeItsLevel(t *testing.T) {
	adminURL := requireDatabaseURL(t)

	ctx := context.Background()

	adminPool, err := pgxpool.New(ctx, adminURL)
	if err != nil {
		t.Fatalf("open admin pool: %v", err)
	}
	t.Cleanup(adminPool.Close)

	store := restrictedStore(ctx, t, adminPool, adminURL)
	fixture := seedSharing(ctx, t, store)

	update := func(userID uuid.UUID, id uuid.UUID, level storage.DetailLevel) (storage.CalendarGrant, error) {
		var changed storage.CalendarGrant

		err := store.WithUser(ctx, userID, func(ctx context.Context) error {
			var err error
			changed, err = store.CalendarGrants().UpdateMaxDetailLevel(ctx, id, level)

			return err
		})

		return changed, err
	}

	for name, userID := range map[string]uuid.UUID{"the grantee": fixture.grantee.ID, "an unrelated account": fixture.unrelated.ID} {
		if _, err := update(userID, fixture.grant.ID, storage.DetailLevelFull); !errors.Is(err, storage.ErrNotFound) {
			t.Errorf("%s changing the grant: error = %v, want ErrNotFound", name, err)
		}
	}

	if _, err := update(fixture.owner.ID, uuid.New(), storage.DetailLevelFull); !errors.Is(err, storage.ErrNotFound) {
		t.Errorf("the owner changing a grant that does not exist: error = %v, want ErrNotFound", err)
	}

	changed, err := update(fixture.owner.ID, fixture.grant.ID, storage.DetailLevelBusyBlock)
	if err != nil {
		t.Fatalf("the owner changing the grant: %v", err)
	}

	if changed.ID != fixture.grant.ID || changed.MaxDetailLevel != storage.DetailLevelBusyBlock {
		t.Errorf("changed grant = %+v, want the same grant at busy_block", changed)
	}

	if changed.OwnerUserID != fixture.owner.ID || changed.GranteeUserID != fixture.grantee.ID {
		t.Errorf("changed grant = %+v, want the parties unchanged", changed)
	}
}

// TestAGranteeMayReadASharedCalendarAndNothingElseWithIt is the other
// half of calendars_grantee_read: it is FOR SELECT, so it widens what
// comes back and cannot widen what may be written.
//
// The two writes it tries are refused by two different mechanisms, and
// the difference is the point of this test rather than an accident of
// it:
//
//   - UPDATE is refused before any policy is consulted, because the
//     application role holds no UPDATE privilege on calendars at all.
//     internal/storage's CalendarRepository has no update method and
//     queries/calendars.sql contains no UPDATE statement, so the grant
//     lists in docker-compose.yaml's grant-app-role service and in
//     setUpTestAppRole below both give calendars SELECT, INSERT and
//     DELETE and nothing more. That is a table privilege, so it raises
//     42501 rather than filtering a row.
//   - DELETE is granted at the table level, so it reaches the policies,
//     and calendars_user_isolation's USING clause is what refuses it.
//     A USING clause refuses by matching no row, not by raising, so
//     this one comes back with no error and zero rows affected.
//
// calendars_grantee_read still matters even though UPDATE is denied
// outright: DELETE is reachable at the table level and the policy is the
// only thing standing between a grantee and deleting somebody else's
// calendar. And the privilege list is not a guarantee of the schema, it
// is a choice recorded in two deployment files: the day a calendar gains
// a rename, UPDATE gets granted and the policy becomes the only refusal
// left on that path too. Both halves are asserted here so that neither
// can quietly become the only one.
//
// The privileges themselves are read out of the database first, rather
// than assumed from those two files, so that this test states what it
// depends on. internal/depsync is what keeps the two files agreeing with
// each other.
func TestAGranteeMayReadASharedCalendarAndNothingElseWithIt(t *testing.T) {
	adminURL := requireDatabaseURL(t)

	ctx := context.Background()

	adminPool, err := pgxpool.New(ctx, adminURL)
	if err != nil {
		t.Fatalf("open admin pool: %v", err)
	}
	t.Cleanup(adminPool.Close)

	store := restrictedStore(ctx, t, adminPool, adminURL)
	fixture := seedSharing(ctx, t, store)

	restrictedPool, err := postgres.NewPool(ctx, setUpTestAppRole(ctx, t, adminPool, adminURL))
	if err != nil {
		t.Fatalf("open restricted pool as %s: %v", testAppRole, err)
	}
	t.Cleanup(restrictedPool.Close)

	// What the role may attempt at all, before any policy has a say. An
	// UPDATE that is denied here never reaches calendars_user_isolation,
	// and a DELETE that is allowed here reaches it and nothing else.
	for _, privilege := range []struct {
		name string
		want bool
	}{
		{"SELECT", true},
		{"INSERT", true},
		{"DELETE", true},
		{"UPDATE", false},
	} {
		var held bool

		// $1 is cast to name explicitly: has_table_privilege has both a
		// (name, text, text) and a (oid, text, text) overload, and an
		// untyped parameter could resolve to either, which Postgres
		// refuses as "function is not unique" rather than guessing.
		if err := adminPool.QueryRow(ctx,
			`SELECT has_table_privilege($1::name, 'calendars', $2)`, testAppRole, privilege.name).Scan(&held); err != nil {
			t.Fatalf("read %s's %s privilege on calendars: %v", testAppRole, privilege.name, err)
		}

		if held != privilege.want {
			t.Fatalf("%s on calendars is held = %t, want %t; the grant lists in docker-compose.yaml and "+
				"in setUpTestAppRole give calendars exactly the privileges its own repository uses, and "+
				"the two refusals asserted below depend on which of them this is",
				privilege.name, held, privilege.want)
		}
	}

	// The read the new policy admits, run with no predicate on user_id
	// at all, so what comes back is what the policies admitted.
	var visible int

	granteeTx(ctx, t, restrictedPool, fixture.grantee.ID, func(tx pgx.Tx) {
		if err := tx.QueryRow(ctx,
			`SELECT count(*) FROM calendars WHERE id = $1`, fixture.ownerCalendar.ID).Scan(&visible); err != nil {
			t.Fatalf("read the shared calendar as the grantee: %v", err)
		}
	})

	if visible != 1 {
		t.Fatalf("the grantee reads %d rows for the shared calendar, want 1; calendars_grantee_read "+
			"is what admits it", visible)
	}

	// The UPDATE, refused at the table level. It gets a transaction of
	// its own because a raised error aborts the one it happened in, and
	// every later statement there would then fail with 25P02 rather than
	// with whatever it was meant to prove. Routine, not the message, is
	// what separates a missing table privilege from a policy's own
	// 42501; see pgInsufficientPrivilege.
	var updateErr error

	granteeTx(ctx, t, restrictedPool, fixture.grantee.ID, func(tx pgx.Tx) {
		_, updateErr = tx.Exec(ctx,
			`UPDATE calendars SET name = 'renamed by the grantee' WHERE id = $1`, fixture.ownerCalendar.ID)
	})

	requirePgErrorRoutine(t, updateErr, pgInsufficientPrivilege, pgRoutineAclCheck)

	// The DELETE, refused by the policy. The role may attempt it, so
	// this reaches calendars_user_isolation, whose USING clause the
	// grantee does not satisfy: no error, no row.
	var (
		tag       pgconn.CommandTag
		deleteErr error
	)

	granteeTx(ctx, t, restrictedPool, fixture.grantee.ID, func(tx pgx.Tx) {
		tag, deleteErr = tx.Exec(ctx, `DELETE FROM calendars WHERE id = $1`, fixture.ownerCalendar.ID)
	})

	if deleteErr != nil {
		t.Fatalf("delete the shared calendar as the grantee: %v, want it filtered away by "+
			"calendars_user_isolation rather than refused with an error", deleteErr)
	}

	if tag.RowsAffected() != 0 {
		t.Errorf("the grantee's delete touched %d rows, want 0: calendars_grantee_read is FOR SELECT "+
			"and must not widen a write", tag.RowsAffected())
	}

	// And the row really is still there and unchanged, read through a
	// connection that bypasses row level security. Without this the
	// assertions above would pass against an empty table.
	var name string

	if err := adminPool.QueryRow(ctx,
		`SELECT name FROM calendars WHERE id = $1`, fixture.ownerCalendar.ID).Scan(&name); err != nil {
		t.Fatalf("admin read of the shared calendar: %v", err)
	}

	if name != fixture.ownerCalendar.Name {
		t.Errorf("the shared calendar is now named %q, want %q", name, fixture.ownerCalendar.Name)
	}
}

// granteeTx opens a transaction on pool scoped to userID, runs fn against
// it and rolls it back as soon as fn returns, rather than deferring the
// rollback to t.Cleanup. Each caller gets a transaction of its own,
// because a statement that raises aborts the transaction it ran in:
// reusing one would turn every assertion after the first refusal into
// 25P02, "current transaction is aborted", whatever it was meant to
// check.
//
// Rolling back immediately, instead of at the end of the test, is what
// keeps this safe to call more than a handful of times in one test: a
// transaction held open until t.Cleanup keeps its pooled connection
// checked out for the rest of the test, and pool's default MaxConns is 4.
// A test with four or more calls would have its fourth granteeTx block in
// Begin, on a context.Background() with no deadline, and hang rather
// than fail. Rolling back here returns the connection before the next
// call needs one, so the number of calls in one test is no longer bounded
// by MaxConns.
func granteeTx(ctx context.Context, t *testing.T, pool *pgxpool.Pool, userID uuid.UUID, fn func(tx pgx.Tx)) {
	t.Helper()

	tx, err := pool.Begin(ctx)
	if err != nil {
		t.Fatalf("begin: %v", err)
	}
	defer func() { _ = tx.Rollback(context.Background()) }()

	if _, err := tx.Exec(ctx, `SELECT set_config('app.user_id', $1, true)`, userID.String()); err != nil {
		t.Fatalf("scope the transaction to %s: %v", userID, err)
	}

	fn(tx)
}

// TestEdgeOwnersNamesTheUsersWhoOwnAnEdgeAndNobodyElse holds down the
// function the scheduled reconcile learns whose edges to run from. It
// bypasses row level security on edges, so what it returns is the whole
// of what it discloses: the user who built an edge, never the owner of
// a calendar the edge only reads across a grant.
func TestEdgeOwnersNamesTheUsersWhoOwnAnEdgeAndNobodyElse(t *testing.T) {
	adminURL := requireDatabaseURL(t)

	ctx := context.Background()

	adminPool, err := pgxpool.New(ctx, adminURL)
	if err != nil {
		t.Fatalf("open admin pool: %v", err)
	}
	t.Cleanup(adminPool.Close)

	store := restrictedStore(ctx, t, adminPool, adminURL)
	fixture := seedSharing(ctx, t, store)

	requireUsersExist(ctx, t, adminPool, fixture.owner.ID, fixture.grantee.ID, fixture.unrelated.ID)

	if err := store.WithUser(ctx, fixture.grantee.ID, func(ctx context.Context) error {
		_, err := store.Edges().Create(ctx, storage.Edge{
			UserID:           fixture.grantee.ID,
			SourceCalendarID: fixture.ownerCalendar.ID,
			TargetCalendarID: fixture.granteeCalendar.ID,
			DetailLevel:      fixture.grantDetailLevel,
		})

		return err
	}); err != nil {
		t.Fatalf("create the grantee's edge: %v", err)
	}

	owners, err := store.ListEdgeOwners(ctx)
	if err != nil {
		t.Fatalf("list the edge owners: %v", err)
	}

	if !slices.Contains(owners, fixture.grantee.ID) {
		t.Errorf("edge owners = %v, want it to hold the grantee %v", owners, fixture.grantee.ID)
	}

	for name, absent := range map[string]uuid.UUID{
		"the owner of the shared calendar, who built no edge": fixture.owner.ID,
		"an account with no edge at all":                      fixture.unrelated.ID,
	} {
		if slices.Contains(owners, absent) {
			t.Errorf("edge owners holds %s (%v)", name, absent)
		}
	}
}

// TestGrantCounterpartiesDisclosesOnlyThePeopleAGrantAlreadyNames holds
// down the SECURITY DEFINER function this milestone added. It bypasses
// row level security on users and calendar_grants by design, so its own
// WHERE clause is the whole of the access control and is what this
// checks: both sides of a grant see each other, an account on neither
// side sees nobody, and nothing but the address comes back.
func TestGrantCounterpartiesDisclosesOnlyThePeopleAGrantAlreadyNames(t *testing.T) {
	adminURL := requireDatabaseURL(t)

	ctx := context.Background()

	adminPool, err := pgxpool.New(ctx, adminURL)
	if err != nil {
		t.Fatalf("open admin pool: %v", err)
	}
	t.Cleanup(adminPool.Close)

	store := restrictedStore(ctx, t, adminPool, adminURL)
	fixture := seedSharing(ctx, t, store)

	requireUsersExist(ctx, t, adminPool, fixture.owner.ID, fixture.grantee.ID, fixture.unrelated.ID)

	cases := []struct {
		name      string
		scope     uuid.UUID
		wantID    uuid.UUID
		wantEmail string
		wantNone  bool
	}{
		{
			name:      "the owner sees the account they shared with",
			scope:     fixture.owner.ID,
			wantID:    fixture.grantee.ID,
			wantEmail: fixture.grantee.Email,
		},
		{
			name:      "the grantee sees the account that shared with them",
			scope:     fixture.grantee.ID,
			wantID:    fixture.owner.ID,
			wantEmail: fixture.owner.Email,
		},
		{
			name:     "an account on neither side of any grant sees nobody",
			scope:    fixture.unrelated.ID,
			wantNone: true,
		},
	}

	for _, testCase := range cases {
		t.Run(testCase.name, func(t *testing.T) {
			var counterparties []storage.GrantCounterparty

			if err := store.WithUser(ctx, testCase.scope, func(ctx context.Context) error {
				var err error
				counterparties, err = store.Sharing().ListGrantCounterparties(ctx)

				return err
			}); err != nil {
				t.Fatalf("list the counterparties: %v", err)
			}

			if testCase.wantNone {
				if len(counterparties) != 0 {
					t.Fatalf("got %d counterparties, want none: the function's own WHERE clause is "+
						"the only thing bounding it", len(counterparties))
				}

				return
			}

			if len(counterparties) != 1 {
				t.Fatalf("got %d counterparties, want exactly the one the grant names", len(counterparties))
			}

			if counterparties[0].UserID != testCase.wantID {
				t.Errorf("counterparty = %v, want %v", counterparties[0].UserID, testCase.wantID)
			}

			if counterparties[0].Email != testCase.wantEmail {
				t.Errorf("email = %q, want %q", counterparties[0].Email, testCase.wantEmail)
			}
		})
	}
}

// TestGrantCounterpartiesCarriesNoCredentialAtAll is the other half of
// the function above: not what rows it returns, but what is in them.
//
// It returns SETOF users, because sqlc resolves a function's columns
// from the table a SETOF names and from nothing else, so the rowtype is
// the whole of users, password_hash and totp_secret included. The body
// substitutes NULL for the three credential columns, which is what makes
// the wide rowtype harmless: a query one directory away that projected
// them would read NULL rather than a hash. This asserts that directly,
// from the restricted role, against a counterparty whose real row does
// hold all three.
func TestGrantCounterpartiesCarriesNoCredentialAtAll(t *testing.T) {
	adminURL := requireDatabaseURL(t)

	ctx := context.Background()

	adminPool, err := pgxpool.New(ctx, adminURL)
	if err != nil {
		t.Fatalf("open admin pool: %v", err)
	}
	t.Cleanup(adminPool.Close)

	store := restrictedStore(ctx, t, adminPool, adminURL)
	fixture := seedSharing(ctx, t, store)

	// The owner is the grantee's counterparty, so the owner's row is
	// what the grantee's call returns. Writing the credentials through
	// the admin pool keeps this test independent of whether any
	// repository method sets them yet.
	const (
		seededHash   = "$argon2id$v=19$m=65536,t=3,p=4$not-a-real-salt$not-a-real-hash"
		seededSecret = "AAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAA"
		seededCount  = int64(12345)
	)

	if _, err := adminPool.Exec(ctx,
		`UPDATE users SET password_hash = $2, totp_secret = $3, totp_last_counter = $4 WHERE id = $1`,
		fixture.owner.ID, seededHash, seededSecret, seededCount); err != nil {
		t.Fatalf("seed the owner's credentials: %v", err)
	}

	// The control: the columns really do hold those values, read through
	// a connection that bypasses row level security. Without this the
	// assertions below would pass against three empty columns.
	var (
		storedHash   *string
		storedSecret *string
		storedCount  *int64
	)

	if err := adminPool.QueryRow(ctx,
		`SELECT password_hash, totp_secret, totp_last_counter FROM users WHERE id = $1`,
		fixture.owner.ID).Scan(&storedHash, &storedSecret, &storedCount); err != nil {
		t.Fatalf("admin read of the owner's credentials: %v", err)
	}

	if storedHash == nil || *storedHash != seededHash {
		t.Fatalf("the owner's stored password_hash is %v, want the seeded hash; the assertion below "+
			"proves nothing against an empty column", storedHash)
	}

	if storedSecret == nil || storedCount == nil {
		t.Fatalf("the owner's stored totp_secret is %v and totp_last_counter is %v, want both seeded",
			storedSecret, storedCount)
	}

	restrictedPool, err := postgres.NewPool(ctx, setUpTestAppRole(ctx, t, adminPool, adminURL))
	if err != nil {
		t.Fatalf("open restricted pool as %s: %v", testAppRole, err)
	}
	t.Cleanup(restrictedPool.Close)

	// Every column of the counterparty row, asked for by name, as the
	// restricted role the application connects as.
	var (
		gotID     uuid.UUID
		gotEmail  string
		gotHash   *string
		gotSecret *string
		gotCount  *int64
	)

	granteeTx(ctx, t, restrictedPool, fixture.grantee.ID, func(tx pgx.Tx) {
		if err := tx.QueryRow(ctx,
			`SELECT id, email, password_hash, totp_secret, totp_last_counter FROM grant_counterparties()`,
		).Scan(&gotID, &gotEmail, &gotHash, &gotSecret, &gotCount); err != nil {
			t.Fatalf("read the counterparty's columns as the grantee: %v", err)
		}
	})

	if gotID != fixture.owner.ID {
		t.Fatalf("counterparty = %v, want the owner %v", gotID, fixture.owner.ID)
	}

	if gotEmail != fixture.owner.Email {
		t.Errorf("email = %q, want %q; the address is what the function exists to disclose",
			gotEmail, fixture.owner.Email)
	}

	for _, column := range []struct {
		name  string
		value any
	}{
		{"password_hash", gotHash},
		{"totp_secret", gotSecret},
		{"totp_last_counter", gotCount},
	} {
		switch value := column.value.(type) {
		case *string:
			if value != nil {
				t.Errorf("%s came back as %q, want NULL: the function's body nulls it, so no "+
					"projection above the database can read it", column.name, *value)
			}
		case *int64:
			if value != nil {
				t.Errorf("%s came back as %d, want NULL: the function's body nulls it, so no "+
					"projection above the database can read it", column.name, *value)
			}
		}
	}
}

// TestTheProjectionIsWhatWithholdsASharedCalendarsProviderIdentifier
// records which layer keeps external_id from a grantee.
//
// calendars_grantee_read is a row level policy, so it admits every
// column of a shared row, and this asserts that it does: a grantee
// asking for external_id by name gets it. That is why the projection in
// queries/calendars.sql leaves the column out and
// storage.SharedCalendar has no field for it, which
// internal/storage/postgres's own TestASharedCalendarCarriesNoProviderIdentifier
// is what holds down. If this test ever starts failing because the
// policy withholds the column, the Go-side defence has become belt
// without braces rather than the only thing in the way.
func TestTheProjectionIsWhatWithholdsASharedCalendarsProviderIdentifier(t *testing.T) {
	adminURL := requireDatabaseURL(t)

	ctx := context.Background()

	adminPool, err := pgxpool.New(ctx, adminURL)
	if err != nil {
		t.Fatalf("open admin pool: %v", err)
	}
	t.Cleanup(adminPool.Close)

	store := restrictedStore(ctx, t, adminPool, adminURL)
	fixture := seedSharing(ctx, t, store)

	restrictedPool, err := postgres.NewPool(ctx, setUpTestAppRole(ctx, t, adminPool, adminURL))
	if err != nil {
		t.Fatalf("open restricted pool as %s: %v", testAppRole, err)
	}
	t.Cleanup(restrictedPool.Close)

	var admitted string

	granteeTx(ctx, t, restrictedPool, fixture.grantee.ID, func(tx pgx.Tx) {
		if err := tx.QueryRow(ctx,
			`SELECT external_id FROM calendars WHERE id = $1`, fixture.ownerCalendar.ID).Scan(&admitted); err != nil {
			t.Fatalf("read the shared calendar's external_id as the grantee: %v", err)
		}
	})

	if admitted != fixture.ownerCalendar.ExternalID {
		t.Errorf("external_id = %q, want %q", admitted, fixture.ownerCalendar.ExternalID)
	}

	// And what the repository hands back carries no such value, which is
	// the whole of the defence this records.
	var shared []storage.SharedCalendar

	if err := store.WithUser(ctx, fixture.grantee.ID, func(ctx context.Context) error {
		var err error
		shared, err = store.Sharing().ListCalendarsSharedWithMe(ctx)

		return err
	}); err != nil {
		t.Fatalf("list the calendars shared with the grantee: %v", err)
	}

	if len(shared) != 1 {
		t.Fatalf("the grantee sees %d shared calendars, want exactly the one the grant names", len(shared))
	}

	if shared[0].Name != fixture.ownerCalendar.Name {
		t.Errorf("shared calendar name = %q, want %q", shared[0].Name, fixture.ownerCalendar.Name)
	}
}

// TestFindUserIDByEmailAnswersOnlyTheID holds down the projection
// queries/users.sql relies on: the SECURITY DEFINER function behind it
// returns a whole users row, and what leaves the database is the id.
func TestFindUserIDByEmailAnswersOnlyTheID(t *testing.T) {
	adminURL := requireDatabaseURL(t)

	ctx := context.Background()

	adminPool, err := pgxpool.New(ctx, adminURL)
	if err != nil {
		t.Fatalf("open admin pool: %v", err)
	}
	t.Cleanup(adminPool.Close)

	store := restrictedStore(ctx, t, adminPool, adminURL)
	fixture := seedSharing(ctx, t, store)

	found, err := store.Sharing().FindUserIDByEmail(ctx, fixture.grantee.Email)
	if err != nil {
		t.Fatalf("find the grantee by address: %v", err)
	}

	if found != fixture.grantee.ID {
		t.Errorf("found %v, want %v", found, fixture.grantee.ID)
	}

	if _, err := store.Sharing().FindUserIDByEmail(ctx, "nobody-"+uuid.NewString()+"@example.com"); !errors.Is(err, storage.ErrNotFound) {
		t.Errorf("err = %v, want storage.ErrNotFound for an address no account has", err)
	}
}

// TestAnEdgeOverACalendarNoGrantSharesIsRefusedByTheTrigger is the rule
// internal/httpapi relies on underneath its own checks: the database
// refuses the edge whatever the handler did or did not look at first.
// It names the mechanism by SQLSTATE and message, so a different check
// refusing in the trigger's place fails here.
func TestAnEdgeOverACalendarNoGrantSharesIsRefusedByTheTrigger(t *testing.T) {
	adminURL := requireDatabaseURL(t)

	ctx := context.Background()

	adminPool, err := pgxpool.New(ctx, adminURL)
	if err != nil {
		t.Fatalf("open admin pool: %v", err)
	}
	t.Cleanup(adminPool.Close)

	store := restrictedStore(ctx, t, adminPool, adminURL)
	fixture := seedSharing(ctx, t, store)

	// The unrelated account owns no calendar at all, so it builds its
	// edge naming the owner's calendar as source and, as target, a
	// calendar the grantee owns. Neither is reachable from it.
	err = store.WithUser(ctx, fixture.unrelated.ID, func(ctx context.Context) error {
		_, err := store.Edges().Create(ctx, storage.Edge{
			UserID:           fixture.unrelated.ID,
			SourceCalendarID: fixture.ownerCalendar.ID,
			TargetCalendarID: fixture.granteeCalendar.ID,
			DetailLevel:      storage.DetailLevelBusyBlock,
		})

		return err
	})

	requireEdgesSourceCalendarRefusal(t, err)

	// A calendar id that names nothing at all is refused by the same
	// trigger with the same message, which is what keeps the two cases
	// indistinguishable at the database as well as at the API.
	err = store.WithUser(ctx, fixture.unrelated.ID, func(ctx context.Context) error {
		_, err := store.Edges().Create(ctx, storage.Edge{
			UserID:           fixture.unrelated.ID,
			SourceCalendarID: uuid.New(),
			TargetCalendarID: fixture.granteeCalendar.ID,
			DetailLevel:      storage.DetailLevelBusyBlock,
		})

		return err
	})

	requireEdgesSourceCalendarRefusal(t, err)

	// And the grantee, who does hold a grant, may build the same edge
	// over the same source. Without this the two refusals above would
	// prove only that the trigger refuses everything.
	if err := store.WithUser(ctx, fixture.grantee.ID, func(ctx context.Context) error {
		_, err := store.Edges().Create(ctx, storage.Edge{
			UserID:           fixture.grantee.ID,
			SourceCalendarID: fixture.ownerCalendar.ID,
			TargetCalendarID: fixture.granteeCalendar.ID,
			DetailLevel:      storage.DetailLevelBusyBlock,
		})

		return err
	}); err != nil {
		t.Fatalf("the grantee's own edge over the shared calendar was refused: %v", err)
	}
}

func assertOnlyConnection(t *testing.T, connections []storage.Connection, wantID uuid.UUID) {
	t.Helper()

	if len(connections) != 1 {
		t.Fatalf("got %d connections, want exactly 1", len(connections))
	}

	if connections[0].ID != wantID {
		t.Fatalf("got connection %v, want %v", connections[0].ID, wantID)
	}
}
