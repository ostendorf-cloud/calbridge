// SPDX-License-Identifier: Elastic-2.0

package db_test

import (
	"bytes"
	"errors"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"

	"github.com/ostendorf-cloud/calbridge/internal/db"
	"github.com/ostendorf-cloud/calbridge/internal/db/dbtest"
)

// connect opens one connection and closes it when the test ends.
func connect(t *testing.T, url string) *pgx.Conn {
	t.Helper()
	conn, err := pgx.Connect(t.Context(), url)
	if err != nil {
		t.Fatalf("connect: %v", err)
	}
	t.Cleanup(func() { _ = conn.Close(t.Context()) })
	return conn
}

// TestEveryOrganizationTableHasAPolicy fails when a table with a column that ends in
// organization_id has no row-level security or no policy. It finds a table by its columns, so a
// table a later migration adds is checked without a change here.
func TestEveryOrganizationTableHasAPolicy(t *testing.T) {
	conn := connect(t, dbtest.NewMigrated(t))
	rows, err := conn.Query(t.Context(), `
		SELECT DISTINCT c.table_name
		FROM information_schema.columns c
		JOIN information_schema.tables t
		  ON t.table_schema = c.table_schema AND t.table_name = c.table_name AND t.table_type = 'BASE TABLE'
		WHERE c.table_schema = 'public' AND c.column_name LIKE '%organization\_id'
		ORDER BY c.table_name`)
	if err != nil {
		t.Fatal(err)
	}
	tables, err := pgx.CollectRows(rows, pgx.RowTo[string])
	if err != nil {
		t.Fatal(err)
	}
	for _, known := range []string{"audit_events", "organization_members", "shares"} {
		if !slices.Contains(tables, known) {
			t.Errorf("the query does not find %s, so it cannot be trusted: %v", known, tables)
		}
	}
	for _, table := range tables {
		var enabled bool
		if err := conn.QueryRow(t.Context(),
			`SELECT relrowsecurity FROM pg_class WHERE oid = ('public.' || quote_ident($1))::regclass`, table).Scan(&enabled); err != nil {
			t.Fatalf("%s: %v", table, err)
		}
		if !enabled {
			t.Errorf("%s has an organization column and no row-level security", table)
		}
		var policies int
		if err := conn.QueryRow(t.Context(),
			`SELECT count(*) FROM pg_policies WHERE schemaname = 'public' AND tablename = $1`, table).Scan(&policies); err != nil {
			t.Fatalf("%s: %v", table, err)
		}
		if policies == 0 {
			t.Errorf("%s has an organization column and no policy", table)
		}
	}
}

// TestAPIRoleIsRestricted checks the role the API connects as: it cannot skip the policies, it
// owns nothing and it cannot change the trail or the migration history.
func TestAPIRoleIsRestricted(t *testing.T) {
	conn := connect(t, dbtest.NewMigrated(t))
	var super, bypass bool
	if err := conn.QueryRow(t.Context(),
		`SELECT rolsuper, rolbypassrls FROM pg_roles WHERE rolname = $1`, dbtest.APIRole).Scan(&super, &bypass); err != nil {
		t.Fatal(err)
	}
	if super || bypass {
		t.Errorf("%s: superuser = %v, bypassrls = %v", dbtest.APIRole, super, bypass)
	}
	var owned int
	if err := conn.QueryRow(t.Context(),
		`SELECT count(*) FROM pg_tables WHERE schemaname = 'public' AND tableowner = $1`, dbtest.APIRole).Scan(&owned); err != nil || owned != 0 {
		t.Errorf("%s owns %d tables, %v", dbtest.APIRole, owned, err)
	}

	privileges := []string{"SELECT", "INSERT", "UPDATE", "DELETE", "TRUNCATE", "REFERENCES", "TRIGGER"}
	granted := func(table string) []string {
		var out []string
		for _, p := range privileges {
			var has bool
			if err := conn.QueryRow(t.Context(),
				`SELECT has_table_privilege($1, ('public.' || quote_ident($2))::regclass, $3)`, dbtest.APIRole, table, p).Scan(&has); err != nil {
				t.Fatalf("%s %s: %v", table, p, err)
			}
			if has {
				out = append(out, p)
			}
		}
		return out
	}
	if got := granted("goose_db_version"); len(got) != 0 {
		t.Errorf("%s has %v on goose_db_version", dbtest.APIRole, got)
	}
	if got := granted("audit_events"); !slices.Equal(got, []string{"SELECT", "INSERT"}) {
		t.Errorf("%s has %v on audit_events, want SELECT and INSERT", dbtest.APIRole, got)
	}
}

// world is the fixtures of the isolation test: two organizations with a member each, a share from
// A to B, an open offer of A, and an audit row for each side.
type world struct {
	orgA, orgB         uuid.UUID
	accountA, accountB uuid.UUID
	acceptedShare      uuid.UUID
	openOffer          uuid.UUID
	openToken          []byte
}

func newWorld(t *testing.T, owner *pgx.Conn) world {
	t.Helper()
	w := world{
		orgA: uuid.New(), orgB: uuid.New(), accountA: uuid.New(), accountB: uuid.New(),
		acceptedShare: uuid.New(), openOffer: uuid.New(), openToken: bytes.Repeat([]byte{7}, 32),
	}
	now := time.Now().UTC()
	later := now.Add(time.Hour)
	statements := []struct {
		sql  string
		args []any
	}{
		{`INSERT INTO accounts (id, display_name, state, created_at, updated_at) VALUES ($1, 'A', 'active', $3, $3), ($2, 'B', 'active', $3, $3)`, []any{w.accountA, w.accountB, now}},
		{`INSERT INTO organizations (id, name, kind, created_at, updated_at) VALUES ($1, 'Org A', 'shared', $3, $3), ($2, 'Org B', 'shared', $3, $3)`, []any{w.orgA, w.orgB, now}},
		{`INSERT INTO organization_members (organization_id, account_id, role, created_at) VALUES ($1, $3, 'owner', $5), ($2, $4, 'owner', $5)`, []any{w.orgA, w.orgB, w.accountA, w.accountB, now}},
		{
			`INSERT INTO shares (id, from_organization_id, to_organization_id, to_email, level, state, token_hash, expires_at,
			proposed_by_account_id, accepted_by_account_id, accepted_at, created_at, updated_at)
			VALUES ($1, $2, $3, 'b@example.org', 'busy', 'accepted', $4, $5, $6, $7, $8, $8, $8)`,
			[]any{w.acceptedShare, w.orgA, w.orgB, bytes.Repeat([]byte{1}, 32), later, w.accountA, w.accountB, now},
		},
		{
			`INSERT INTO shares (id, from_organization_id, to_email, level, state, token_hash, expires_at, proposed_by_account_id, created_at, updated_at)
			VALUES ($1, $2, 'c@example.org', 'busy', 'proposed', $3, $4, $5, $6, $6)`,
			[]any{w.openOffer, w.orgA, w.openToken, later, w.accountA, now},
		},
		{
			`INSERT INTO audit_events (id, organization_id, actor_account_id, action, subject_type, subject_id, other_organization_id, at)
			VALUES ($1, $2, $3, 'share.accepted', 'share', $4, $5, $6), ($7, $5, $8, 'share.accepted', 'share', $4, $2, $6)`,
			[]any{uuid.New(), w.orgA, w.accountA, w.acceptedShare, w.orgB, now, uuid.New(), w.accountB},
		},
	}
	for _, s := range statements {
		if _, err := owner.Exec(t.Context(), s.sql, s.args...); err != nil {
			t.Fatalf("fixture: %v\n%s", err, s.sql)
		}
	}
	return w
}

// inTx runs fn in a transaction of conn that is rolled back at the end. With a non-nil org the
// transaction sets it the way the API does.
func inTx(t *testing.T, conn *pgx.Conn, org *uuid.UUID, fn func(tx pgx.Tx)) {
	t.Helper()
	tx, err := conn.Begin(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = tx.Rollback(t.Context()) }()
	if org != nil {
		if err := db.SetOrganization(t.Context(), tx, *org); err != nil {
			t.Fatal(err)
		}
	}
	fn(tx)
}

func countRows(t *testing.T, tx pgx.Tx, sql string, args ...any) int {
	t.Helper()
	var n int
	if err := tx.QueryRow(t.Context(), sql, args...).Scan(&n); err != nil {
		t.Fatalf("count: %v", err)
	}
	return n
}

// wantCode checks that err is a PostgreSQL error with the code, and that its message holds text.
func wantCode(t *testing.T, err error, code, text string) {
	t.Helper()
	var pgErr *pgconn.PgError
	if !errors.As(err, &pgErr) {
		t.Fatalf("error = %v, want a PostgreSQL error %s", err, code)
	}
	if pgErr.Code != code || !strings.Contains(pgErr.Message, text) {
		t.Errorf("error = %s %q, want %s with %q", pgErr.Code, pgErr.Message, code, text)
	}
}

func TestRowLevelSecurityIsolatesTwoOrganizations(t *testing.T) {
	url := dbtest.NewMigrated(t)
	w := newWorld(t, connect(t, url))
	api := connect(t, dbtest.APIURL(url))
	now := time.Now().UTC().Truncate(time.Microsecond) // PostgreSQL keeps microseconds.

	tests := []struct {
		name string
		org  *uuid.UUID
		run  func(t *testing.T, tx pgx.Tx)
	}{
		{"A sees its own members only", &w.orgA, func(t *testing.T, tx pgx.Tx) {
			if n := countRows(t, tx, `SELECT count(*) FROM organization_members`); n != 1 {
				t.Errorf("members = %d, want 1", n)
			}
			if n := countRows(t, tx, `SELECT count(*) FROM organization_members WHERE organization_id = $1`, w.orgB); n != 0 {
				t.Errorf("members of B = %d, want 0", n)
			}
		}},
		{"A sees both of its shares", &w.orgA, func(t *testing.T, tx pgx.Tx) {
			if n := countRows(t, tx, `SELECT count(*) FROM shares`); n != 2 {
				t.Errorf("shares = %d, want 2", n)
			}
		}},
		{"B sees the share to it, not the open offer of A", &w.orgB, func(t *testing.T, tx pgx.Tx) {
			if n := countRows(t, tx, `SELECT count(*) FROM shares`); n != 1 {
				t.Errorf("shares = %d, want 1", n)
			}
			if n := countRows(t, tx, `SELECT count(*) FROM shares WHERE id = $1`, w.acceptedShare); n != 1 {
				t.Errorf("the share A to B is not visible to B")
			}
			if n := countRows(t, tx, `SELECT count(*) FROM shares WHERE id = $1`, w.openOffer); n != 0 {
				t.Errorf("the open offer of A is visible to B")
			}
		}},
		{"A reads its own audit rows only", &w.orgA, func(t *testing.T, tx pgx.Tx) {
			if n := countRows(t, tx, `SELECT count(*) FROM audit_events`); n != 1 {
				t.Errorf("audit rows = %d, want 1", n)
			}
			if n := countRows(t, tx, `SELECT count(*) FROM audit_events WHERE organization_id = $1`, w.orgB); n != 0 {
				t.Errorf("audit rows of B = %d, want 0", n)
			}
		}},
		{"A cannot update a member of B", &w.orgA, func(t *testing.T, tx pgx.Tx) {
			tag, err := tx.Exec(t.Context(), `UPDATE organization_members SET role = 'member' WHERE organization_id = $1`, w.orgB)
			if err != nil || tag.RowsAffected() != 0 {
				t.Errorf("update: %v rows, %v", tag.RowsAffected(), err)
			}
		}},
		{"A cannot delete a member of B", &w.orgA, func(t *testing.T, tx pgx.Tx) {
			tag, err := tx.Exec(t.Context(), `DELETE FROM organization_members WHERE organization_id = $1`, w.orgB)
			if err != nil || tag.RowsAffected() != 0 {
				t.Errorf("delete: %v rows, %v", tag.RowsAffected(), err)
			}
		}},
		{"A cannot insert a member of B", &w.orgA, func(t *testing.T, tx pgx.Tx) {
			_, err := tx.Exec(t.Context(),
				`INSERT INTO organization_members (organization_id, account_id, role, created_at) VALUES ($1, $2, 'member', $3)`, w.orgB, w.accountA, now)
			wantCode(t, err, "42501", "row-level security")
		}},
		{"A cannot insert an audit row of B that does not name A", &w.orgA, func(t *testing.T, tx pgx.Tx) {
			_, err := tx.Exec(t.Context(),
				`INSERT INTO audit_events (id, organization_id, action, subject_type, subject_id, at) VALUES ($1, $2, 'share.ended', 'share', $3, $4)`,
				uuid.New(), w.orgB, w.acceptedShare, now)
			wantCode(t, err, "42501", "row-level security")
		}},
		{"A can insert the mirror audit row of B", &w.orgA, func(t *testing.T, tx pgx.Tx) {
			_, err := tx.Exec(t.Context(),
				`INSERT INTO audit_events (id, organization_id, action, subject_type, subject_id, other_organization_id, at)
				 VALUES ($1, $2, 'share.ended', 'share', $3, $4, $5)`, uuid.New(), w.orgB, w.acceptedShare, w.orgA, now)
			if err != nil {
				t.Errorf("insert: %v", err)
			}
			if n := countRows(t, tx, `SELECT count(*) FROM audit_events`); n != 1 {
				t.Errorf("A reads %d audit rows, want its own 1: the mirror row is B's", n)
			}
		}},
		{"A cannot change an audit row", &w.orgA, func(t *testing.T, tx pgx.Tx) {
			_, err := tx.Exec(t.Context(), `UPDATE audit_events SET action = 'share.ended'`)
			wantCode(t, err, "42501", "permission denied")
		}},
		{"A cannot delete an audit row", &w.orgA, func(t *testing.T, tx pgx.Tx) {
			_, err := tx.Exec(t.Context(), `DELETE FROM audit_events`)
			wantCode(t, err, "42501", "permission denied")
		}},
		{"without a setting no table shows a row", nil, func(t *testing.T, tx pgx.Tx) {
			for _, table := range []string{"organization_members", "shares", "audit_events"} {
				if n := countRows(t, tx, `SELECT count(*) FROM `+table); n != 0 { //nolint:gosec // The names are the constants above.
					t.Errorf("%s shows %d rows without a setting", table, n)
				}
			}
		}},
		{"B locks the open offer of A by its token", &w.orgB, func(t *testing.T, tx pgx.Tx) {
			var id uuid.UUID
			if err := tx.QueryRow(t.Context(), `SELECT id FROM lock_share_by_token_hash($1)`, w.openToken).Scan(&id); err != nil || id != w.openOffer {
				t.Errorf("lock = %v, %v, want %v", id, err, w.openOffer)
			}
		}},
		{"B accepts for itself, once", &w.orgB, func(t *testing.T, tx pgx.Tx) {
			if _, err := tx.Exec(t.Context(), `SELECT accept_share($1, $2, $3)`, w.openOffer, w.accountB, now); err != nil {
				t.Fatalf("accept_share: %v", err)
			}
			var to uuid.UUID
			var state string
			if err := tx.QueryRow(t.Context(), `SELECT to_organization_id, state FROM shares WHERE id = $1`, w.openOffer).Scan(&to, &state); err != nil {
				t.Fatal(err)
			}
			if to != w.orgB || state != "accepted" {
				t.Errorf("share = %s %s, want accepted for B", state, to)
			}
			// A second call finds no open offer and changes nothing.
			if _, err := tx.Exec(t.Context(), `SELECT accept_share($1, $2, $3)`, w.openOffer, w.accountA, now.Add(time.Minute)); err != nil {
				t.Fatalf("second accept_share: %v", err)
			}
			var by uuid.UUID
			var at time.Time
			if err := tx.QueryRow(t.Context(), `SELECT accepted_by_account_id, accepted_at FROM shares WHERE id = $1`, w.openOffer).Scan(&by, &at); err != nil {
				t.Fatal(err)
			}
			if by != w.accountB || !at.Equal(now) {
				t.Errorf("the second call changed the share: %s at %v", by, at)
			}
		}},
		{"accept_share needs the setting", nil, func(t *testing.T, tx pgx.Tx) {
			_, err := tx.Exec(t.Context(), `SELECT accept_share($1, $2, $3)`, w.openOffer, w.accountB, now)
			wantCode(t, err, "P0001", "app.organization_id")
		}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			inTx(t, api, tt.org, func(tx pgx.Tx) { tt.run(t, tx) })
		})
	}

	t.Run("a connection keeps no setting after its transaction", func(t *testing.T) {
		inTx(t, api, &w.orgA, func(tx pgx.Tx) {
			if n := countRows(t, tx, `SELECT count(*) FROM shares`); n != 2 {
				t.Fatalf("shares = %d, want 2", n)
			}
			if err := tx.Commit(t.Context()); err != nil {
				t.Fatal(err)
			}
		})
		for _, table := range []string{"organization_members", "shares", "audit_events"} {
			var n int
			if err := api.QueryRow(t.Context(), `SELECT count(*) FROM `+table).Scan(&n); err != nil || n != 0 { //nolint:gosec // The names are the constants above.
				t.Errorf("%s shows %d rows after a committed transaction, %v", table, n, err)
			}
		}
	})
}
