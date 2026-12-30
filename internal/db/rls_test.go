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
	// The tables of the passkeys have no organization column, so only grants guard them.
	if got := granted("passkey_credentials"); !slices.Equal(got, []string{"SELECT", "INSERT", "UPDATE", "DELETE"}) {
		t.Errorf("%s has %v on passkey_credentials, want SELECT, INSERT, UPDATE and DELETE", dbtest.APIRole, got)
	}
	if got := granted("passkey_ceremonies"); !slices.Equal(got, []string{"SELECT", "INSERT", "DELETE"}) {
		t.Errorf("%s has %v on passkey_ceremonies, want SELECT, INSERT and DELETE", dbtest.APIRole, got)
	}
	// The tombstone is written by a trigger of the owner and purged through a function.
	if got := granted("deleted_organizations"); len(got) != 0 {
		t.Errorf("%s has %v on deleted_organizations, want nothing", dbtest.APIRole, got)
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
	// connA and connB are one connection of each organization.
	connA, connB uuid.UUID
}

func newWorld(t *testing.T, owner *pgx.Conn) world {
	t.Helper()
	w := world{
		orgA: uuid.New(), orgB: uuid.New(), accountA: uuid.New(), accountB: uuid.New(),
		acceptedShare: uuid.New(), openOffer: uuid.New(), openToken: bytes.Repeat([]byte{7}, 32),
		connA: uuid.New(), connB: uuid.New(),
	}
	calA1, calA2, calB1, calB2, grantA, grantB := uuid.New(), uuid.New(), uuid.New(), uuid.New(), uuid.New(), uuid.New()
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
		{
			`INSERT INTO calendar_grants (id, organization_id, provider, provider_account_id, provider_email, scopes,
			credential_ciphertext, credential_nonce, credential_key_id, status, created_at, updated_at)
			VALUES ($1, $2, 'google', 'a', 'a@example.org', '{}', '\x01', $5, 'k', 'ok', $6, $6),
			       ($3, $4, 'google', 'b', 'b@example.org', '{}', '\x01', $5, 'k', 'ok', $6, $6)`,
			[]any{grantA, w.orgA, grantB, w.orgB, bytes.Repeat([]byte{1}, 12), now},
		},
		{
			`INSERT INTO calendars (id, organization_id, grant_id, provider_calendar_id, display_name, color, access_role, tracked, created_at)
			VALUES ($1, $5, $6, 'one', 'A1', '', 'owner', true, $9), ($2, $5, $6, 'two', 'A2', '', 'owner', false, $9),
			       ($3, $7, $8, 'one', 'B1', '', 'owner', true, $9), ($4, $7, $8, 'two', 'B2', '', 'owner', false, $9)`,
			[]any{calA1, calA2, calB1, calB2, w.orgA, grantA, w.orgB, grantB, now},
		},
		{
			`INSERT INTO connections (id, organization_id, source_calendar_id, target_calendar_id, level, state, created_at, updated_at)
			VALUES ($1, $2, $3, $4, 'busy', 'active', $9, $9), ($5, $6, $7, $8, 'busy', 'active', $9, $9)`,
			[]any{w.connA, w.orgA, calA1, calA2, w.connB, w.orgB, calB1, calB2, now},
		},
		{
			`INSERT INTO connection_sync_state (connection_id, organization_id, created_at, updated_at)
			VALUES ($1, $2, $5, $5), ($3, $4, $5, $5)`,
			[]any{w.connA, w.orgA, w.connB, w.orgB, now},
		},
		{
			`INSERT INTO connection_rules (id, organization_id, connection_id, position, match, action, created_at, updated_at)
			VALUES ($1, $2, $3, 0, '{"all_day": true}', 'skip', $7, $7), ($4, $5, $6, 0, '{"all_day": true}', 'skip', $7, $7)`,
			[]any{uuid.New(), w.orgA, w.connA, uuid.New(), w.orgB, w.connB, now},
		},
		{
			`INSERT INTO push_channels (id, organization_id, calendar_id, provider, provider_resource_id, token_hash, expires_at, renew_at, created_at)
			VALUES ($1, $2, $3, 'microsoft', 'sub-a', $7, $8, $8, $9), ($4, $5, $6, 'microsoft', 'sub-b', $7, $8, $8, $9)`,
			[]any{uuid.New(), w.orgA, calA1, uuid.New(), w.orgB, calB1, bytes.Repeat([]byte{2}, 32), later, now},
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

// TestExpiredAttentionLeavesOutPausedConnections runs the function of the sweep as the API role.
func TestExpiredAttentionLeavesOutPausedConnections(t *testing.T) {
	url := dbtest.NewMigrated(t)
	owner := connect(t, url)
	w := newWorld(t, owner)
	now := time.Now().UTC()
	if _, err := owner.Exec(t.Context(),
		`INSERT INTO copies (id, organization_id, connection_id, source_instance_key, state, needs_attention_since, created_at, updated_at)
		 VALUES ($1, $2, $3, 'a', 'needs_attention', $7, $7, $7), ($4, $5, $6, 'b', 'needs_attention', $7, $7, $7)`,
		uuid.New(), w.orgA, w.connA, uuid.New(), w.orgB, w.connB, now.Add(-time.Hour)); err != nil {
		t.Fatal(err)
	}
	if _, err := owner.Exec(t.Context(), `UPDATE connections SET state = 'paused' WHERE id = $1`, w.connB); err != nil {
		t.Fatal(err)
	}
	inTx(t, connect(t, dbtest.APIURL(url)), nil, func(tx pgx.Tx) {
		rows, err := tx.Query(t.Context(), `SELECT connection_id FROM expired_attention_connections($1, 10)`, now)
		if err != nil {
			t.Fatal(err)
		}
		got, err := pgx.CollectRows(rows, pgx.RowTo[uuid.UUID])
		if err != nil {
			t.Fatal(err)
		}
		if !slices.Equal(got, []uuid.UUID{w.connA}) {
			t.Errorf("connections = %v, want only the active one %v", got, w.connA)
		}
	})
	for _, name := range []string{"A1", "A2"} {
		for _, tc := range []struct {
			missing, gone bool
			age           time.Duration
			want          int
		}{
			{true, false, 0, 0}, {true, true, 0, 0}, {false, false, 14*24*time.Hour - time.Minute, 0}, {false, false, 14*24*time.Hour + time.Minute, 1},
		} {
			if _, err := owner.Exec(t.Context(), `UPDATE calendars SET missing_since=CASE WHEN $1 THEN now() END,gone_at=CASE WHEN $2 THEN now() END,returned_at=$3 WHERE display_name=$4`, tc.missing, tc.gone, now.Add(14*24*time.Hour-tc.age), name); err != nil {
				t.Fatal(err)
			}
			var n int
			if err := owner.QueryRow(t.Context(), `SELECT count(*) FROM expired_attention_connections($1,10)`, now).Scan(&n); err != nil || n != tc.want {
				t.Fatalf("%s %+v: %d %v", name, tc, n, err)
			}
		}
	}
}

func TestGoneCalendarMigration(t *testing.T) {
	url := dbtest.NewMigrated(t)
	ctx := t.Context()
	owner := connect(t, url)
	w := newWorld(t, owner)
	p := newProvider(t, url)
	for range 2 {
		if _, err := p.DownTo(ctx, 20261229005418); err != nil {
			t.Fatal(err)
		}
		if _, err := p.Up(ctx); err != nil {
			t.Fatal(err)
		}
		var n int
		if err := owner.QueryRow(ctx, `SELECT count(*) FROM calendars WHERE gone_at IS NULL AND missing_since IS NULL AND returned_at IS NULL AND tracked=(provider_calendar_id='one')`).Scan(&n); err != nil || n != 4 {
			t.Fatalf("calendars: %d %v", n, err)
		}
	}
	_, err := owner.Exec(ctx, `UPDATE calendars SET gone_at=now()`)
	wantCode(t, err, "23514", "calendars_gone_after_missing")
	if _, err := owner.Exec(ctx, `UPDATE shares SET source_calendar_id=(SELECT source_calendar_id FROM connections WHERE id=$1) WHERE id=$2`, w.connA, w.acceptedShare); err != nil {
		t.Fatal(err)
	}
	if _, err := owner.Exec(ctx, `UPDATE calendars SET missing_since=now(),gone_at=now()`); err != nil {
		t.Fatal(err)
	}
	api := connect(t, dbtest.APIURL(url))
	stranger := uuid.New()
	for _, org := range []uuid.UUID{w.orgA, w.orgB, stranger} {
		inTx(t, api, &org, func(tx pgx.Tx) {
			var gone bool
			if err := tx.QueryRow(ctx, `SELECT share_source_gone($1)`, w.acceptedShare).Scan(&gone); err != nil || gone != (org != stranger) {
				t.Fatalf("gone: %v, %v", gone, err)
			}
		})
	}
	var public bool
	if err := owner.QueryRow(ctx, `SELECT EXISTS (SELECT FROM pg_proc p, aclexplode(p.proacl) a WHERE proname='share_source_gone' AND a.grantee=0 AND privilege_type='EXECUTE')`).Scan(&public); err != nil || public {
		t.Fatalf("public access: %v %v", public, err)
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
		{"A sees its own connection only", &w.orgA, func(t *testing.T, tx pgx.Tx) {
			if n := countRows(t, tx, `SELECT count(*) FROM connections`); n != 1 {
				t.Errorf("connections = %d, want 1", n)
			}
			if n := countRows(t, tx, `SELECT count(*) FROM connections WHERE id = $1`, w.connB); n != 0 {
				t.Errorf("the connection of B is visible to A")
			}
		}},
		{"A cannot change or delete the connection of B", &w.orgA, func(t *testing.T, tx pgx.Tx) {
			// The update reaches the one connection of A and not the one of B.
			tag, err := tx.Exec(t.Context(), `UPDATE connections SET state = 'paused'`)
			if err != nil || tag.RowsAffected() != 1 {
				t.Errorf("update: %v rows, %v", tag.RowsAffected(), err)
			}
			tag, err = tx.Exec(t.Context(), `DELETE FROM connections WHERE id = $1`, w.connB)
			if err != nil || tag.RowsAffected() != 0 {
				t.Errorf("delete: %v rows, %v", tag.RowsAffected(), err)
			}
		}},
		{"A cannot insert a connection of B", &w.orgA, func(t *testing.T, tx pgx.Tx) {
			_, err := tx.Exec(t.Context(), `INSERT INTO connections (id, organization_id, source_calendar_id, target_calendar_id, level, state, created_at, updated_at)
				SELECT $1, organization_id, target_calendar_id, source_calendar_id, 'busy', 'active', $2, $2 FROM connections WHERE id = $3`,
				uuid.New(), now, w.connA)
			if err != nil {
				t.Fatalf("a connection of A for A: %v", err)
			}
			_, err = tx.Exec(t.Context(), `INSERT INTO connections (id, organization_id, source_calendar_id, target_calendar_id, level, state, created_at, updated_at)
				SELECT $1, $4, source_calendar_id, target_calendar_id, 'busy', 'active', $2, $2 FROM connections WHERE id = $3`,
				uuid.New(), now, w.connA, w.orgB)
			wantCode(t, err, "42501", "row-level security")
		}},
		{"A sees and changes its own rules and run state only", &w.orgA, func(t *testing.T, tx pgx.Tx) {
			for _, table := range []string{"connection_rules", "connection_sync_state"} {
				if n := countRows(t, tx, `SELECT count(*) FROM `+table); n != 1 { //nolint:gosec // The names are the constants above.
					t.Errorf("A sees %d rows of %s, want 1", n, table)
				}
				for _, stmt := range []string{`UPDATE ` + table + ` SET updated_at = now()`, `DELETE FROM ` + table} {
					tag, err := tx.Exec(t.Context(), stmt+` WHERE organization_id = $1`, w.orgB)
					if err != nil || tag.RowsAffected() != 0 {
						t.Errorf("%s of B: %v rows, %v", stmt, tag.RowsAffected(), err)
					}
				}
			}
		}},
		{"A cannot insert a rule of B", &w.orgA, func(t *testing.T, tx pgx.Tx) {
			_, err := tx.Exec(t.Context(), `INSERT INTO connection_rules (id, organization_id, connection_id, position, match, action, created_at, updated_at)
				VALUES ($1, $2, $3, 1, '{}', 'skip', $4, $4)`, uuid.New(), w.orgB, w.connB, now)
			wantCode(t, err, "42501", "row-level security")
		}},
		{"A cannot insert a run state of B", &w.orgA, func(t *testing.T, tx pgx.Tx) {
			_, err := tx.Exec(t.Context(), `INSERT INTO connection_sync_state (connection_id, organization_id, created_at, updated_at)
				VALUES ($1, $2, $3, $3)`, w.connB, w.orgB, now)
			wantCode(t, err, "42501", "row-level security")
		}},
		{"the API role looks a connection up and claims one without a setting", nil, func(t *testing.T, tx pgx.Tx) {
			var org uuid.UUID
			var grant uuid.UUID
			if err := tx.QueryRow(t.Context(), `SELECT organization_id, source_grant_id FROM sync_connection($1)`, w.connA).Scan(&org, &grant); err != nil || org != w.orgA {
				t.Errorf("sync_connection = %v, %v", org, err)
			}
			var id uuid.UUID
			if err := tx.QueryRow(t.Context(), `SELECT id FROM claim_connection($1::uuid[])`, []uuid.UUID{w.connA}).Scan(&id); err != nil || id != w.connB {
				t.Errorf("claim_connection with A skipped = %v, %v, want B", id, err)
			}
			if err := tx.QueryRow(t.Context(), `SELECT id FROM claim_connection($1::uuid[])`, []uuid.UUID{w.connA, w.connB}).Scan(&id); !errors.Is(err, pgx.ErrNoRows) {
				t.Errorf("claim_connection with both skipped = %v, want no row", err)
			}
		}},
		{"without a setting no table shows a row", nil, func(t *testing.T, tx pgx.Tx) {
			for _, table := range []string{"organization_members", "shares", "audit_events", "connections", "connection_rules", "connection_sync_state", "push_channels"} {
				if n := countRows(t, tx, `SELECT count(*) FROM `+table); n != 0 { //nolint:gosec // The names are the constants above.
					t.Errorf("%s shows %d rows without a setting", table, n)
				}
			}
		}},
		{"A sees and changes its own push channels only", &w.orgA, func(t *testing.T, tx pgx.Tx) {
			if n := countRows(t, tx, `SELECT count(*) FROM push_channels`); n != 1 {
				t.Errorf("A sees %d channels, want 1", n)
			}
			tag, err := tx.Exec(t.Context(), `UPDATE push_channels SET renew_at = now() WHERE organization_id = $1`, w.orgB)
			if err != nil || tag.RowsAffected() != 0 {
				t.Errorf("update of B = %v, %v", tag, err)
			}
		}},
		{"the webhook finds channels by resource ID without a setting", nil, func(t *testing.T, tx pgx.Tx) {
			if n := countRows(t, tx, `SELECT count(*) FROM push_channels_of_resources('microsoft', '{sub-a,sub-b,sub-c}')`); n != 2 {
				t.Errorf("lookup found %d channels, want 2", n)
			}
			if n := countRows(t, tx, `SELECT count(*) FROM push_channels_of_resources('google', '{sub-a}')`); n != 0 {
				t.Errorf("lookup of google found %d channels", n)
			}
		}},
		{"the claim of the release before still works", nil, func(t *testing.T, tx pgx.Tx) {
			// A server that is being replaced calls it without a provider. Only the call itself is checked.
			countRows(t, tx, `SELECT count(*) FROM claim_channel_grant('{}'::uuid[], now())`)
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
		for _, table := range []string{"organization_members", "shares", "audit_events", "connections", "connection_rules", "connection_sync_state", "push_channels"} {
			var n int
			if err := api.QueryRow(t.Context(), `SELECT count(*) FROM `+table).Scan(&n); err != nil || n != 0 { //nolint:gosec // The names are the constants above.
				t.Errorf("%s shows %d rows after a committed transaction, %v", table, n, err)
			}
		}
	})
}

func TestSharedSourceUpgrade(t *testing.T) {
	url := dbtest.New(t)
	ctx := t.Context()
	p := newProvider(t, url)
	if _, err := p.UpTo(ctx, 17); err != nil {
		t.Fatal(err)
	}
	owner := connect(t, url)
	w := newWorld(t, owner)
	if _, err := owner.Exec(ctx, `INSERT INTO audit_events (id, organization_id, action, subject_type, subject_id, at)
 VALUES($1,$2,'identity.passkey_counter_rejected','identity',$3,$4)`, uuid.New(), w.orgA, uuid.New(), time.Now().UTC()); err != nil {
		t.Fatal(err)
	}
	for i := range 2 {
		if _, err := p.Up(ctx); err != nil {
			t.Fatal(err)
		}
		var n int
		if err := owner.QueryRow(ctx, `SELECT count(*) FROM connections
			WHERE local_source_id = source_calendar_id AND share_id IS NULL`).Scan(&n); err != nil || n != 2 {
			t.Fatalf("local rows = %d, %v", n, err)
		}
		if err := owner.QueryRow(ctx, `SELECT count(*) FROM shares WHERE source_calendar_id IS NULL`).Scan(&n); err != nil || n != 2 {
			t.Fatalf("unbound shares = %d, %v", n, err)
		}
		if i == 0 {
			if _, err := p.DownTo(ctx, 17); err != nil {
				t.Fatal(err)
			}
		}
	}
	if _, err := owner.Exec(ctx, `UPDATE shares SET source_calendar_id =
		(SELECT source_calendar_id FROM connections WHERE id = $1) WHERE id = $2`, w.connA, w.acceptedShare); err != nil {
		t.Fatal(err)
	}
	api := connect(t, dbtest.APIURL(url))
	inTx(t, api, &w.orgB, func(tx pgx.Tx) {
		_, err := tx.Exec(ctx, `UPDATE shares SET level='details' WHERE id=$1`, w.acceptedShare)
		wantCode(t, err, "42501", "shares")
	})
	inTx(t, api, &w.orgB, func(tx pgx.Tx) {
		_, err := tx.Exec(ctx, `UPDATE connections SET share_id = $1 WHERE id = $2`, w.acceptedShare, w.connB)
		wantCode(t, err, "23503", "connections_share_fk")
	})
	inTx(t, api, &w.orgB, func(tx pgx.Tx) {
		_, err := tx.Exec(ctx, `UPDATE connections SET share_id = s.id, source_calendar_id = s.source_calendar_id,
			level = s.level FROM shares s WHERE s.id = $1 AND connections.id = $2`, w.acceptedShare, w.connB)
		if err != nil {
			t.Fatal(err)
		}
		if countRows(t, tx, `SELECT count(*) FROM sync_connection($1)`, w.connB) != 0 ||
			countRows(t, tx, `SELECT count(*) FROM claim_connection(ARRAY[$1::uuid])`, w.connA) != 0 {
			t.Fatal("legacy worker sees shared connection")
		}
		if countRows(t, tx, `SELECT count(*) FROM claim_sync_connection(
 (SELECT source_calendar_id FROM shares WHERE id=$1),ARRAY[$2::uuid]) WHERE id=$3`, w.acceptedShare, w.connA, w.connB) != 1 {
			t.Fatal("push missed shared connection")
		}
		if countRows(t, tx, `SELECT count(*) FROM sync_endpoints($1) WHERE source_organization_id=$2 AND organization_id=$3`, w.connB, w.orgA, w.orgB) != 1 {
			t.Fatal("wrong endpoint organizations")
		}
		_, err = tx.Exec(ctx, `UPDATE connections SET state = 'paused' WHERE id = $1`, w.connB)
		wantCode(t, err, "23514", "connections_shared_settings")
	})

	checkRefusal := func(reason string, connected bool) {
		t.Helper()
		_, err := p.DownTo(ctx, 17)
		var pgErr *pgconn.PgError
		if !errors.As(err, &pgErr) || pgErr.Code != "P0001" || pgErr.Message != reason {
			t.Fatalf("down with connected=%v: %v, want %q", connected, err, reason)
		}
		inTx(t, api, &w.orgB, func(tx pgx.Tx) {
			if countRows(t, tx, `SELECT count(*) FROM shares h JOIN connections c ON c.id=$2
 JOIN LATERAL sync_endpoints(c.id) e ON e.id=c.id
 WHERE h.id=$1 AND h.source_calendar_id IS NOT NULL AND h.state='accepted'
 AND ((e.share_id IS NULL AND NOT $3::boolean) OR
 (e.share_id=h.id AND c.source_calendar_id=h.source_calendar_id AND $3))`, w.acceptedShare, w.connB, connected) != 1 {
				t.Fatal("rollback changed the binding or connection")
			}
			if countRows(t, tx, `SELECT count(*) FROM pg_policies WHERE schemaname='public'
 AND policyname IN ('rules_local','connections_acceptance','shares_change','shares_offer')`) != 4 {
				t.Fatal("rollback lost shared calendar policies")
			}
			if countRows(t, tx, `SELECT count(*) FROM pg_proc WHERE pronamespace='public'::regnamespace
 AND proname IN ('share_status','forget_outgoing','same_shared_calendar','apply_share',
 'shared_source_active','sync_endpoints','claim_sync_connection')`) != 7 {
				t.Fatal("rollback lost shared calendar functions")
			}
		})
	}
	checkRefusal("end bound shares before rollback", false)
	if _, err := owner.Exec(ctx, `UPDATE connections SET share_id=s.id, source_calendar_id=s.source_calendar_id,
 level=s.level FROM shares s WHERE s.id=$1 AND connections.id=$2`, w.acceptedShare, w.connB); err != nil {
		t.Fatal(err)
	}
	checkRefusal("wait for shared connections to finish cleanup", true)
}

func TestSharePurgePrivileges(t *testing.T) {
	url := dbtest.NewMigrated(t)
	api := connect(t, dbtest.APIURL(url))
	_, err := api.Exec(t.Context(), "DELETE FROM shares")
	wantCode(t, err, "42501", "shares")
	var public bool
	if err := api.QueryRow(t.Context(), `SELECT EXISTS (SELECT FROM pg_proc p, aclexplode(COALESCE(p.proacl,acldefault('f',p.proowner))) a WHERE p.oid='purge_shares()'::regprocedure AND a.grantee=0 AND a.privilege_type='EXECUTE')`).Scan(&public); err != nil || public {
		t.Fatalf("public execute: %v %v", public, err)
	}
}

func TestSharedAccountPrivileges(t *testing.T) {
	conn := connect(t, dbtest.APIURL(dbtest.NewMigrated(t)))
	var ok bool
	err := conn.QueryRow(t.Context(), `
 SELECT has_schema_privilege('accounts_go','USAGE')
 AND NOT has_schema_privilege('accounts_go','CREATE')
 AND NOT has_table_privilege('accounts_go.accounts_go_version','SELECT,INSERT,UPDATE,DELETE,TRUNCATE')
 AND NOT has_table_privilege('public.audit_events','UPDATE,DELETE,TRUNCATE')
 AND has_table_privilege('accounts_go.sessions','INSERT')
 AND has_table_privilege('accounts_go.accounts','SELECT')
 AND NOT has_table_privilege('accounts_go.microsoft_identity_imports','INSERT')
 AND NOT EXISTS (SELECT FROM pg_catalog.pg_tables WHERE schemaname='accounts_go' AND tableowner=current_user)
 AND 'accounts_go.accounts'::regclass <> 'public.accounts'::regclass
 AND 'accounts_go.sessions'::regclass <> 'public.sessions'::regclass
 AND 'accounts_go.invitations'::regclass <> 'public.invitations'::regclass`).Scan(&ok)
	if err != nil || !ok {
		t.Fatalf("shared account privileges = %t, %v", ok, err)
	}
}

func TestGrantUsedElsewhereMigration(t *testing.T) {
	ctx := t.Context()
	url := dbtest.NewMigrated(t)
	owner := connect(t, url)
	w := newWorld(t, owner)
	p := newProvider(t, url)
	if _, err := p.DownTo(ctx, 20261229014900); err != nil {
		t.Fatal(err)
	}
	if _, err := p.Up(ctx); err != nil {
		t.Fatal(err)
	}
	var public bool
	if err := owner.QueryRow(ctx, `SELECT EXISTS (SELECT FROM pg_proc p, aclexplode(p.proacl) a WHERE p.oid='grant_used_elsewhere(uuid)'::regprocedure AND a.grantee=0 AND privilege_type='EXECUTE')`).Scan(&public); err != nil || public {
		t.Fatalf("public execution = %v, err %v", public, err)
	}
	if _, err := owner.Exec(ctx, `UPDATE calendar_grants SET provider_account_id='same'`); err != nil {
		t.Fatal(err)
	}
	if _, err := owner.Exec(ctx, `UPDATE organizations o SET kind='personal', owner_account_id=m.account_id
 FROM organization_members m WHERE m.organization_id=o.id AND m.role='owner'`); err != nil {
		t.Fatal(err)
	}
	var grant uuid.UUID
	if err := owner.QueryRow(ctx, `SELECT id FROM calendar_grants WHERE organization_id=$1`, w.orgA).Scan(&grant); err != nil {
		t.Fatal(err)
	}
	api := connect(t, dbtest.APIURL(url))
	check := func(org uuid.UUID, want bool) {
		t.Helper()
		if _, err := api.Exec(ctx, `SELECT set_config('app.organization_id',$1,false)`, org.String()); err != nil {
			t.Fatal(err)
		}
		var used bool
		if err := api.QueryRow(ctx, `SELECT grant_used_elsewhere($1)`, grant).Scan(&used); err != nil || used != want {
			t.Fatalf("grant of A from %v = %v, %v, want %v", org, used, err, want)
		}
	}
	check(w.orgA, false)
	if _, err := owner.Exec(ctx, `UPDATE accounts SET state='deleting', deletion_requested_at=now() WHERE id=$1`, w.accountA); err != nil {
		t.Fatal(err)
	}
	check(w.orgA, true)
	check(w.orgB, false)
}
