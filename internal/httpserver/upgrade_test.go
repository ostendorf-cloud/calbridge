// SPDX-License-Identifier: Elastic-2.0

package httpserver_test

import (
	"log/slog"
	"strings"
	"testing"

	"github.com/google/go-cmp/cmp"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgxpool"
	accounts "github.com/ostendorf-cloud/accounts-go"

	"github.com/ostendorf-cloud/calbridge/internal/api/gen"
	"github.com/ostendorf-cloud/calbridge/internal/db"
	"github.com/ostendorf-cloud/calbridge/internal/httpserver"
)

const (
	previousMigration = 20261229211020
	parkedSchema      = "ag_rb_accounts_go_20261231230200"
)

var emailPasskeyTables = []string{"email_passkey_challenges", "email_passkey_codes", "email_passkey_policies", "email_passkey_selections"}

func query[T any](t *testing.T, pool *pgxpool.Pool, sql string, args ...any) T {
	t.Helper()
	var v T
	if err := pool.QueryRow(t.Context(), sql, args...).Scan(&v); err != nil {
		t.Fatalf("%s: %v", sql, err)
	}
	return v
}

func tablesIn(t *testing.T, pool *pgxpool.Pool, schema string) []string {
	t.Helper()
	return query[[]string](t, pool, `SELECT coalesce(array_agg(tablename::text ORDER BY tablename), '{}') FROM pg_tables WHERE schemaname=$1`, schema)
}

func parkedTables(t *testing.T, pool *pgxpool.Pool) []string {
	t.Helper()
	return query[[]string](t, pool, `SELECT coalesce(array_agg(tablename::text ORDER BY tablename), '{}') FROM pg_tables
 WHERE schemaname='accounts_go' AND tablename=ANY($1)`, emailPasskeyTables)
}

func migrationLevel(t *testing.T, pool *pgxpool.Pool) int64 {
	t.Helper()
	return query[int64](t, pool, "SELECT max(version_id) FROM accounts_go.accounts_go_version WHERE is_applied")
}

// accountStorage describes the tables of the library with their columns, constraints, indexes, grants and rows.
func accountStorage(t *testing.T, pool *pgxpool.Pool) map[string]string {
	t.Helper()
	out := map[string]string{}
	for _, table := range tablesIn(t, pool, "accounts_go") {
		if table == "accounts_go_version" {
			continue
		}
		name := "accounts_go." + table
		out[table+" schema"] = query[string](t, pool, `SELECT concat_ws(E'\n',
 (SELECT string_agg(concat_ws(' ', attname, format_type(atttypid, atttypmod), attnotnull), ', ' ORDER BY attnum) FROM pg_attribute WHERE attrelid=c.oid AND attnum>0 AND NOT attisdropped),
 (SELECT string_agg(concat_ws(' ', conname, pg_get_constraintdef(oid)), ', ' ORDER BY conname) FROM pg_constraint WHERE conrelid=c.oid),
 (SELECT string_agg(indexdef, ', ' ORDER BY indexname) FROM pg_indexes WHERE schemaname='accounts_go' AND tablename=c.relname),
 (SELECT string_agg(a::text, ', ' ORDER BY a::text) FROM unnest(c.relacl) a))
 FROM pg_class c WHERE c.oid=$1::text::regclass`, name)
		// The name comes from the catalog of this test database.
		out[table+" rows"] = query[string](t, pool, `SELECT coalesce(string_agg(to_jsonb(r)::text, E'\n' ORDER BY to_jsonb(r)::text), '') FROM `+name+` r`)
	}
	return out
}

// The previous release used the same application migrations and the account storage before
// email_passkeys. Its accounts are made first, because this library reads the new tables at
// every sign-in by email link.
func TestUpgradeFromThePreviousAccountStorage(t *testing.T) {
	in := &testInbox{}
	e := newMailEnv(t, in)
	ctx := t.Context()
	owner := e.owner(t)
	logger := slog.New(slog.DiscardHandler)
	if err := db.Install(ctx, e.url, logger); err != nil {
		t.Fatal(err)
	}

	const withPassword = "first@example.org"
	token := e.invite(t, withPassword)
	if err := e.service.Shared.RequestInvitationConfirmation(ctx, token, "en"); err != nil || in.confirmation == "" {
		t.Fatalf("confirmation: %v", err)
	}
	session := cookieNamed(e.sharedWrite(t, "POST", "accounts", []byte(signupBody(token, in.confirmation)), nil, nil, 201), httpserver.SessionCookie)
	if session == nil {
		t.Fatal("no session")
	}
	ids := map[string]uuid.UUID{withPassword: decode[gen.Me](t, e.req("GET", "/v1/me", nil, session)).Id}
	for _, email := range []string{"second@example.org", "third@example.org"} {
		ids[email] = e.emailSignIn(t, in, email, e.invite(t, email)).id
	}

	storage := accounts.PostgresConfig{}
	if err := storage.Rollback(ctx, owner); err != nil {
		t.Fatal(err)
	}
	if diff := cmp.Diff(emailPasskeyTables, tablesIn(t, owner, parkedSchema)); diff != "" {
		t.Fatalf("parked tables (-want +got):\n%s", diff)
	}
	for _, table := range emailPasskeyTables {
		if n := query[int](t, owner, "SELECT count(*) FROM "+parkedSchema+"."+table); n != 0 {
			t.Fatalf("%s holds %d rows before the first upgrade", table, n)
		}
	}
	if _, err := owner.Exec(ctx, "DROP SCHEMA "+parkedSchema+" CASCADE"); err != nil {
		t.Fatal(err)
	}
	if level, left := migrationLevel(t, owner), parkedTables(t, owner); level != previousMigration || len(left) != 0 {
		t.Fatalf("previous storage at %d with %v", level, left)
	}
	before := accountStorage(t, owner)

	if err := db.Install(ctx, e.url, logger); err != nil {
		t.Fatal(err)
	}
	if diff := cmp.Diff(emailPasskeyTables, parkedTables(t, owner)); diff != "" {
		t.Fatalf("tables after the upgrade (-want +got):\n%s", diff)
	}
	upgraded := accountStorage(t, owner)
	for _, table := range emailPasskeyTables {
		if !strings.Contains(upgraded[table+" schema"], "calbridge_api=") {
			t.Errorf("%s has no grant for the API role", table)
		}
		delete(upgraded, table+" schema")
		delete(upgraded, table+" rows")
	}
	if diff := cmp.Diff(before, upgraded); diff != "" {
		t.Fatalf("the upgrade changed existing tables (-before +after):\n%s", diff)
	}

	login := e.sharedWrite(t, "POST", "sessions", []byte(`{"email":"`+withPassword+`","password":"example password"}`), nil, nil, 200)
	session = cookieNamed(login, httpserver.SessionCookie)
	if session == nil {
		t.Fatal("no session after the upgrade")
	}
	if got := decode[gen.Me](t, e.req("GET", "/v1/me", nil, session)).Id; got != ids[withPassword] {
		t.Errorf("%s is %s after the upgrade, want %s", withPassword, got, ids[withPassword])
	}
	for _, email := range []string{"second@example.org", "third@example.org"} {
		if got := e.emailSignIn(t, in, email, "").id; got != ids[email] {
			t.Errorf("%s is %s after the upgrade, want %s", email, got, ids[email])
		}
	}

	// Rows nobody can make while the feature is off show that a round trip keeps them.
	if _, err := owner.Exec(ctx, `WITH policy AS (
 INSERT INTO accounts_go.email_passkey_policies(id,account_id,created_at,updated_at) VALUES(uuidv7(),$1,now(),now()) RETURNING account_id)
 INSERT INTO accounts_go.email_passkey_challenges(id,account_id,created_at,updated_at,expires_at,challenge_hash,stage,email_binding)
 SELECT uuidv7(),account_id,now(),now(),now()+interval '5 minutes',sha256('challenge'),'login',sha256('binding') FROM policy`, ids[withPassword]); err != nil {
		t.Fatal(err)
	}
	full := accountStorage(t, owner)
	if err := storage.Rollback(ctx, owner); err != nil {
		t.Fatal(err)
	}
	if level, left := migrationLevel(t, owner), parkedTables(t, owner); level != previousMigration || len(left) != 0 {
		t.Fatalf("storage after the rollback at %d with %v", level, left)
	}
	if err := db.Install(ctx, e.url, logger); err != nil {
		t.Fatal(err)
	}
	if diff := cmp.Diff(full, accountStorage(t, owner)); diff != "" {
		t.Errorf("the round trip changed the storage (-before +after):\n%s", diff)
	}
	if left := tablesIn(t, owner, parkedSchema); len(left) != 0 {
		t.Errorf("tables still parked: %v", left)
	}
}
