// SPDX-License-Identifier: Elastic-2.0

package db_test

import (
	"bytes"
	"database/sql"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/stdlib"
	"github.com/pressly/goose/v3"

	"github.com/ostendorf-cloud/calbridge/internal/db"
	"github.com/ostendorf-cloud/calbridge/internal/db/dbtest"
)

func TestMain(m *testing.M) {
	os.Exit(dbtest.Run(m))
}

func tables(t *testing.T, url string) []string {
	t.Helper()
	ctx := t.Context()
	conn, err := pgx.Connect(ctx, url)
	if err != nil {
		t.Fatalf("connect: %v", err)
	}
	defer func() { _ = conn.Close(ctx) }()
	rows, err := conn.Query(ctx, `SELECT table_name FROM information_schema.tables
		WHERE table_schema = 'public' AND table_name <> 'goose_db_version' ORDER BY table_name`)
	if err != nil {
		t.Fatalf("query: %v", err)
	}
	defer rows.Close()
	var names []string
	for rows.Next() {
		var name string
		if err := rows.Scan(&name); err != nil {
			t.Fatal(err)
		}
		names = append(names, name)
	}
	return names
}

func TestMigrateAppliesAndIsRepeatable(t *testing.T) {
	url := dbtest.New(t)
	wantApplied := len(newProvider(t, url).ListSources())
	var logs bytes.Buffer
	logger := slog.New(slog.NewTextHandler(&logs, nil))

	if err := db.Migrate(t.Context(), url, logger); err != nil {
		t.Fatalf("Migrate: %v", err)
	}
	want := []string{
		"accounts", "audit_events", "calendar_grants", "calendar_sync_state", "calendars", "connect_attempts", "connection_rules", "connection_sync_state", "connections", "copies", "deleted_organizations", "identities", "invitations",
		"organization_members", "organizations", "passkey_ceremonies", "passkey_credentials", "push_channels", "sessions", "shares", "signin_attempts",
	}
	if got := tables(t, url); strings.Join(got, ",") != strings.Join(want, ",") {
		t.Errorf("tables = %v, want %v", got, want)
	}
	if !strings.Contains(logs.String(), fmt.Sprintf("applied=%d\n", wantApplied)) {
		t.Errorf("the first run did not apply all %d migrations:\n%s", wantApplied, logs.String())
	}

	logs.Reset()
	if err := db.Migrate(t.Context(), url, logger); err != nil {
		t.Fatalf("second Migrate: %v", err)
	}
	if !strings.Contains(logs.String(), "applied=0\n") {
		t.Errorf("the second run applied migrations:\n%s", logs.String())
	}
}

// newProvider returns goose on the embedded files, for a test that moves a database down.
func newProvider(t *testing.T, url string) *goose.Provider {
	t.Helper()
	cfg, err := pgx.ParseConfig(url)
	if err != nil {
		t.Fatal(err)
	}
	conn := sql.OpenDB(stdlib.GetConnector(*cfg))
	t.Cleanup(func() { _ = conn.Close() })
	files, err := db.Migrations()
	if err != nil {
		t.Fatal(err)
	}
	provider, err := goose.NewProvider(goose.DialectPostgres, conn, files)
	if err != nil {
		t.Fatalf("provider: %v", err)
	}
	return provider
}

func TestMigrationRollsBackAndForward(t *testing.T) {
	url := dbtest.New(t)
	ctx := t.Context()
	if err := db.Migrate(ctx, url, slog.New(slog.DiscardHandler)); err != nil {
		t.Fatalf("Migrate: %v", err)
	}

	provider := newProvider(t, url)
	if _, err := provider.DownTo(ctx, 0); err != nil {
		t.Fatalf("down: %v", err)
	}
	if got := tables(t, url); len(got) != 0 {
		t.Errorf("tables after down = %v, want none", got)
	}
	if _, err := provider.Up(ctx); err != nil {
		t.Fatalf("up again: %v", err)
	}
	if got := tables(t, url); len(got) != 21 {
		t.Errorf("tables after up again = %v, want 21", got)
	}
}

// A run that stopped after the first version leaves the rest to the next one.
func TestInstallResumesAfterTheFirstVersion(t *testing.T) {
	url := dbtest.New(t)
	provider := newProvider(t, url)
	if _, err := provider.UpTo(t.Context(), 1); err != nil {
		t.Fatalf("apply version 1: %v", err)
	}
	got, err := install(t, url)
	if err != nil {
		t.Fatalf("Install: %v", err)
	}
	if want := []summary{{"account import done", 1}, {"migrations done", len(provider.ListSources()) - 1}}; !slices.Equal(got, want) {
		t.Errorf("summaries = %v, want %v", got, want)
	}
	checkImported(t, url)
}

// A branch that merges late brings a version below the ones a database already has.
func TestMigrateAppliesALowerVersionLate(t *testing.T) {
	url := dbtest.New(t)
	ctx := t.Context()
	if err := db.Migrate(ctx, url, slog.New(slog.DiscardHandler)); err != nil {
		t.Fatalf("Migrate: %v", err)
	}
	// Version 11 creates the table connect_attempts, and no later migration needs it.
	if _, err := newProvider(t, url).ApplyVersion(ctx, 11, false); err != nil {
		t.Fatalf("take back version 11: %v", err)
	}
	if slices.Contains(tables(t, url), "connect_attempts") {
		t.Fatal("setup: version 11 is still applied")
	}

	var logs bytes.Buffer
	if err := db.Migrate(ctx, url, slog.New(slog.NewTextHandler(&logs, nil))); err != nil {
		t.Fatalf("Migrate with a lower version missing: %v", err)
	}
	if !strings.Contains(logs.String(), "applied=1\n") {
		t.Errorf("the run did not apply exactly one migration:\n%s", logs.String())
	}
	if !slices.Contains(tables(t, url), "connect_attempts") {
		t.Error("version 11 was not applied")
	}
}

// A database of the release before has connections without settings and without a run state.
func TestMigrationGivesEveryConnectionARunState(t *testing.T) {
	url := dbtest.New(t)
	ctx := t.Context()
	provider := newProvider(t, url)
	if _, err := provider.UpTo(ctx, 16); err != nil {
		t.Fatalf("up to the release before: %v", err)
	}
	conn, err := pgx.Connect(ctx, url)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = conn.Close(ctx) }()

	now := time.Now().UTC()
	org, grant, source, target, connection := uuid.New(), uuid.New(), uuid.New(), uuid.New(), uuid.New()
	for _, stmt := range []struct {
		sql  string
		args []any
	}{
		{`INSERT INTO organizations (id, name, kind, created_at, updated_at) VALUES ($1, 'A', 'shared', $2, $2)`, []any{org, now}},
		{`INSERT INTO calendar_grants (id, organization_id, provider, provider_account_id, provider_email, scopes,
			credential_ciphertext, credential_nonce, credential_key_id, status, created_at, updated_at)
			VALUES ($1, $2, 'google', 'sub', 'a@example.org', '{}', '\x01', $3, 'k', 'ok', $4, $4)`, []any{grant, org, bytes.Repeat([]byte{1}, 12), now}},
		{`INSERT INTO calendars (id, organization_id, grant_id, provider_calendar_id, display_name, color, access_role, tracked, created_at)
			VALUES ($1, $3, $4, 'source', 'C', '', 'owner', true, $5), ($2, $3, $4, 'target', 'C', '', 'owner', false, $5)`, []any{source, target, org, grant, now}},
		{`INSERT INTO connections (id, organization_id, source_calendar_id, target_calendar_id, level, state, created_at, updated_at)
			VALUES ($1, $2, $3, $4, 'busy', 'active', $5, $5)`, []any{connection, org, source, target, now}},
	} {
		if err := exec(t, conn, stmt.sql, stmt.args...); err != nil {
			t.Fatalf("fixture: %v", err)
		}
	}

	if _, err := provider.Up(ctx); err != nil {
		t.Fatalf("up: %v", err)
	}
	var claimed uuid.UUID
	if err := conn.QueryRow(ctx, `SELECT id FROM claim_connection('{}'::uuid[])`).Scan(&claimed); err != nil || claimed != connection {
		t.Errorf("claim after the migration = %v, %v, want %v", claimed, err, connection)
	}
	var (
		maxLevel *string
		keep     bool
	)
	if err := conn.QueryRow(ctx, `SELECT max_level, keep_copies FROM connections WHERE id = $1`, connection).Scan(&maxLevel, &keep); err != nil || maxLevel != nil || keep {
		t.Errorf("settings after the migration = %v, %v, %v", maxLevel, keep, err)
	}
	if err := exec(t, conn, `UPDATE connections SET keep_copies = true WHERE id = $1`, connection); err == nil {
		t.Error("an active connection took keep_copies")
	}
}

// exec runs a statement and returns the error, with the constraint it broke if any.
func exec(t *testing.T, conn *pgx.Conn, sql string, args ...any) error {
	t.Helper()
	_, err := conn.Exec(t.Context(), sql, args...)
	return err
}

func TestConstraints(t *testing.T) {
	url := dbtest.NewMigrated(t)
	ctx := t.Context()
	conn, err := pgx.Connect(ctx, url)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = conn.Close(ctx) }()

	now := time.Now().UTC()
	account := uuid.New()
	other := uuid.New()
	for _, id := range []uuid.UUID{account, other} {
		if err := exec(t, conn, `INSERT INTO accounts (id, display_name, state, created_at, updated_at) VALUES ($1, 'A', 'active', $2, $2)`, id, now); err != nil {
			t.Fatalf("insert account: %v", err)
		}
	}
	personal := uuid.New()
	if err := exec(t, conn, `INSERT INTO organizations (id, name, kind, owner_account_id, created_at, updated_at) VALUES ($1, 'A', 'personal', $2, $3, $3)`, personal, account, now); err != nil {
		t.Fatalf("insert personal organization: %v", err)
	}

	token := bytes.Repeat([]byte{1}, 32)
	tests := []struct {
		name string
		sql  string
		args []any
	}{
		{
			"second personal organization of one account",
			`INSERT INTO organizations (id, name, kind, owner_account_id, created_at, updated_at) VALUES ($1, 'B', 'personal', $2, $3, $3)`,
			[]any{uuid.New(), account, now},
		},
		{
			"personal organization without owner",
			`INSERT INTO organizations (id, name, kind, created_at, updated_at) VALUES ($1, 'B', 'personal', $2, $2)`,
			[]any{uuid.New(), now},
		},
		{
			"shared organization with owner",
			`INSERT INTO organizations (id, name, kind, owner_account_id, created_at, updated_at) VALUES ($1, 'B', 'shared', $2, $3, $3)`,
			[]any{uuid.New(), other, now},
		},
		{
			"unknown organization kind",
			`INSERT INTO organizations (id, name, kind, created_at, updated_at) VALUES ($1, 'B', 'team', $2, $2)`,
			[]any{uuid.New(), now},
		},
		{
			"foreign member of a personal organization",
			`INSERT INTO organization_members (organization_id, account_id, role, created_at) VALUES ($1, $2, 'owner', $3)`,
			[]any{personal, other, now},
		},
		{
			"member role in a personal organization",
			`INSERT INTO organization_members (organization_id, account_id, role, created_at) VALUES ($1, $2, 'member', $3)`,
			[]any{personal, account, now},
		},
		{
			"unknown account state",
			`INSERT INTO accounts (id, display_name, state, created_at, updated_at) VALUES ($1, 'x', 'gone', $2, $2)`,
			[]any{uuid.New(), now},
		},
		{
			"upper case invitation e-mail",
			`INSERT INTO invitations (id, token_hash, email, expires_at, created_at, updated_at) VALUES ($1, $2, 'A@Example.org', $3, $4, $4)`,
			[]any{uuid.New(), token, now.Add(time.Hour), now},
		},
		{
			"short token hash",
			`INSERT INTO invitations (id, token_hash, email, expires_at, created_at, updated_at) VALUES ($1, $2, 'a@example.org', $3, $4, $4)`,
			[]any{uuid.New(), []byte{1, 2, 3}, now.Add(time.Hour), now},
		},
		{
			"invitation that expires before it exists",
			`INSERT INTO invitations (id, token_hash, email, expires_at, created_at, updated_at) VALUES ($1, $2, 'a@example.org', $3, $4, $4)`,
			[]any{uuid.New(), token, now.Add(-time.Hour), now},
		},
		{
			"invitation used without an account",
			`INSERT INTO invitations (id, token_hash, email, expires_at, used_at, created_at, updated_at) VALUES ($1, $2, 'a@example.org', $3, $4, $4, $4)`,
			[]any{uuid.New(), token, now.Add(time.Hour), now},
		},
	}
	for _, tt := range tests {
		if err := exec(t, conn, tt.sql, tt.args...); err == nil {
			t.Errorf("%s: the insert succeeded", tt.name)
		}
	}

	// The owner may be a member of the personal organization, once.
	if err := exec(t, conn, `INSERT INTO organization_members (organization_id, account_id, role, created_at) VALUES ($1, $2, 'owner', $3)`, personal, account, now); err != nil {
		t.Errorf("the owner of a personal organization was refused: %v", err)
	}
	// A shared organization takes members of both roles.
	shared := uuid.New()
	if err := exec(t, conn, `INSERT INTO organizations (id, name, kind, created_at, updated_at) VALUES ($1, 'Family', 'shared', $2, $2)`, shared, now); err != nil {
		t.Fatalf("insert shared organization: %v", err)
	}
	for _, m := range []struct {
		account uuid.UUID
		role    string
	}{{account, "owner"}, {other, "member"}} {
		if err := exec(t, conn, `INSERT INTO organization_members (organization_id, account_id, role, created_at) VALUES ($1, $2, $3, $4)`, shared, m.account, m.role, now); err != nil {
			t.Errorf("a %s of a shared organization was refused: %v", m.role, err)
		}
	}
	// Deleting an account removes its memberships and its personal organization.
	if err := exec(t, conn, `DELETE FROM accounts WHERE id = $1`, account); err != nil {
		t.Fatalf("delete account: %v", err)
	}
	var left int
	if err := conn.QueryRow(ctx, `SELECT count(*) FROM organizations WHERE id = $1`, personal).Scan(&left); err != nil || left != 0 {
		t.Errorf("personal organization left after its account was deleted: %d, %v", left, err)
	}
}

func TestShareConstraints(t *testing.T) {
	url := dbtest.NewMigrated(t)
	ctx := t.Context()
	conn, err := pgx.Connect(ctx, url)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = conn.Close(ctx) }()

	now := time.Now().UTC()
	var accounts, orgs [2]uuid.UUID
	for i := range accounts {
		accounts[i], orgs[i] = uuid.New(), uuid.New()
		if err := exec(t, conn, `INSERT INTO accounts (id, display_name, state, created_at, updated_at) VALUES ($1, 'A', 'active', $2, $2)`, accounts[i], now); err != nil {
			t.Fatal(err)
		}
		if err := exec(t, conn, `INSERT INTO organizations (id, name, kind, owner_account_id, created_at, updated_at) VALUES ($1, 'A', 'personal', $2, $3, $3)`, orgs[i], accounts[i], now); err != nil {
			t.Fatal(err)
		}
	}
	const insert = `INSERT INTO shares (id, from_organization_id, to_organization_id, to_email, level, state, token_hash,
		expires_at, proposed_by_account_id, accepted_by_account_id, accepted_at, ended_at, created_at, updated_at)
		VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11, $12, $8, $8)`
	hash := func(b byte) []byte { return bytes.Repeat([]byte{b}, 32) }
	later := now.Add(time.Hour)
	var noOrg *uuid.UUID
	var noAccount *uuid.UUID
	var noTime *time.Time
	to, acc := &orgs[1], &accounts[1]

	tests := []struct {
		name string
		args []any
		ok   bool
	}{
		{"a proposed offer", []any{uuid.New(), orgs[0], noOrg, "b@example.org", "busy", "proposed", hash(1), later, accounts[0], noAccount, noTime, noTime}, true},
		{"an accepted share", []any{uuid.New(), orgs[0], to, "b@example.org", "details", "accepted", hash(2), later, accounts[0], acc, &now, noTime}, true},
		{"an ended share", []any{uuid.New(), orgs[0], noOrg, "b@example.org", "title", "ended", hash(3), later, accounts[0], noAccount, noTime, &now}, true},
		{"a share to its own organization", []any{uuid.New(), orgs[0], &orgs[0], "b@example.org", "busy", "proposed", hash(4), later, accounts[0], noAccount, noTime, noTime}, false},
		{"an accepted share without the to side", []any{uuid.New(), orgs[0], noOrg, "b@example.org", "busy", "accepted", hash(5), later, accounts[0], noAccount, noTime, noTime}, false},
		{"an accepted share without the time", []any{uuid.New(), orgs[0], to, "b@example.org", "busy", "accepted", hash(6), later, accounts[0], acc, noTime, noTime}, false},
		{"an ended share without the time", []any{uuid.New(), orgs[0], noOrg, "b@example.org", "busy", "ended", hash(7), later, accounts[0], noAccount, noTime, noTime}, false},
		{"a proposed share with an end time", []any{uuid.New(), orgs[0], noOrg, "b@example.org", "busy", "proposed", hash(8), later, accounts[0], noAccount, noTime, &now}, false},
		{"an unknown level", []any{uuid.New(), orgs[0], noOrg, "b@example.org", "all", "proposed", hash(9), later, accounts[0], noAccount, noTime, noTime}, false},
		{"an unknown state", []any{uuid.New(), orgs[0], noOrg, "b@example.org", "busy", "paused", hash(10), later, accounts[0], noAccount, noTime, noTime}, false},
		{"an upper case address", []any{uuid.New(), orgs[0], noOrg, "B@Example.org", "busy", "proposed", hash(11), later, accounts[0], noAccount, noTime, noTime}, false},
		{"a short token hash", []any{uuid.New(), orgs[0], noOrg, "b@example.org", "busy", "proposed", []byte{1}, later, accounts[0], noAccount, noTime, noTime}, false},
		{"a token hash used twice", []any{uuid.New(), orgs[0], noOrg, "b@example.org", "busy", "proposed", hash(1), later, accounts[0], noAccount, noTime, noTime}, false},
	}
	for _, tt := range tests {
		err := exec(t, conn, insert, tt.args...)
		if tt.ok && err != nil {
			t.Errorf("%s: refused: %v", tt.name, err)
		}
		if !tt.ok && err == nil {
			t.Errorf("%s: the insert succeeded", tt.name)
		}
	}

	if err := exec(t, conn, `INSERT INTO audit_events (id, organization_id, action, subject_type, subject_id, at) VALUES ($1, $2, 'share.offered', 'share', $3, $4)`, uuid.New(), orgs[0], uuid.New(), now); err != nil {
		t.Errorf("an audit event was refused: %v", err)
	}
	for _, action := range []string{"share.deleted", ""} {
		if err := exec(t, conn, `INSERT INTO audit_events (id, organization_id, action, subject_type, subject_id, at) VALUES ($1, $2, $3, 'share', $4, $5)`, uuid.New(), orgs[0], action, uuid.New(), now); err == nil {
			t.Errorf("an audit event with the action %q was accepted", action)
		}
	}

	for _, action := range []string{"identity.added", "identity.removed", "identity.passkey_counter_rejected"} {
		if err := exec(t, conn, `INSERT INTO audit_events (id, organization_id, action, subject_type, subject_id, at) VALUES ($1, $2, $3, 'identity', $4, $5)`, uuid.New(), orgs[0], action, uuid.New(), now); err != nil {
			t.Errorf("an audit event with the action %q was refused: %v", action, err)
		}
	}
	if err := exec(t, conn, `INSERT INTO audit_events (id, organization_id, action, subject_type, subject_id, at) VALUES ($1, $2, 'identity.added', 'session', $3, $4)`, uuid.New(), orgs[0], uuid.New(), now); err == nil {
		t.Error("an audit event with an unknown subject type was accepted")
	}

	// Deleting an organization removes its shares and audit events, but the history of the
	// other side stays.
	if err := exec(t, conn, `DELETE FROM organizations WHERE id = $1`, orgs[0]); err != nil {
		t.Fatalf("delete organization: %v", err)
	}
	var left int
	if err := conn.QueryRow(ctx, `SELECT (SELECT count(*) FROM shares) + (SELECT count(*) FROM audit_events)`).Scan(&left); err != nil || left != 0 {
		t.Errorf("rows left after the organization was deleted: %d, %v", left, err)
	}
}

func TestSignInConstraints(t *testing.T) {
	url := dbtest.NewMigrated(t)
	ctx := t.Context()
	conn, err := pgx.Connect(ctx, url)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = conn.Close(ctx) }()
	now := time.Date(2026, 12, 20, 12, 0, 0, 0, time.UTC)
	account := uuid.New()
	if err := exec(t, conn, `INSERT INTO accounts (id, display_name, state, created_at, updated_at) VALUES ($1, 'A', 'active', $2, $2)`, account, now); err != nil {
		t.Fatal(err)
	}
	identity := `INSERT INTO identities (id, account_id, provider, subject, email, created_at, last_used_at) VALUES ($1, $2, $3, $4, 'a@example.org', $5, $5)`
	if err := exec(t, conn, identity, uuid.New(), account, "google", "sub", now); err != nil {
		t.Fatalf("insert identity: %v", err)
	}
	for name, args := range map[string][]any{
		"the same subject twice": {uuid.New(), account, "google", "sub", now},
		"an unknown provider":    {uuid.New(), account, "facebook", "other", now},
		"an empty subject":       {uuid.New(), account, "google", "", now},
		"an account that is not": {uuid.New(), uuid.New(), "google", "other", now},
	} {
		if err := exec(t, conn, identity, args...); err == nil {
			t.Errorf("identities accepted %s", name)
		}
	}

	session := `INSERT INTO sessions (id, account_id, token_hash, created_at, last_seen_at, expires_at) VALUES ($1, $2, $3, $4, $4, $4)`
	if err := exec(t, conn, session, uuid.New(), account, make([]byte, 32), now); err != nil {
		t.Fatalf("insert session: %v", err)
	}
	if err := exec(t, conn, session, uuid.New(), account, make([]byte, 32), now); err == nil {
		t.Error("sessions accepted the same hash twice")
	}
	if err := exec(t, conn, session, uuid.New(), account, make([]byte, 16), now); err == nil {
		t.Error("sessions accepted a short hash")
	}

	attempt := `INSERT INTO signin_attempts (id, browser_hash, state_hash, nonce, code_verifier, provider, created_at, expires_at) VALUES ($1, $2, $3, 'n', 'v', $4, $5, $5)`
	if err := exec(t, conn, attempt, uuid.New(), make([]byte, 32), make([]byte, 32), "google", now); err != nil {
		t.Fatalf("insert attempt: %v", err)
	}
	if err := exec(t, conn, attempt, uuid.New(), make([]byte, 32), make([]byte, 32), "google", now); err == nil {
		t.Error("signin_attempts accepted the same browser hash twice")
	}
	if err := exec(t, conn, attempt, uuid.New(), append(make([]byte, 31), 1), make([]byte, 31), "google", now); err == nil {
		t.Error("signin_attempts accepted a short state hash")
	}
	if err := exec(t, conn, attempt, uuid.New(), append(make([]byte, 31), 4), make([]byte, 32), "apple", now); err != nil {
		t.Errorf("signin_attempts refused an apple attempt: %v", err)
	}
	if err := exec(t, conn, attempt, uuid.New(), append(make([]byte, 31), 2), make([]byte, 32), "passkey", now); err == nil {
		t.Error("signin_attempts accepted a provider that has no sign-in yet")
	}
	if err := exec(t, conn, attempt, uuid.New(), append(make([]byte, 31), 3), make([]byte, 32), "microsoft", now); err != nil {
		t.Errorf("signin_attempts refused microsoft: %v", err)
	}

	if err := exec(t, conn, `DELETE FROM accounts WHERE id = $1`, account); err != nil {
		t.Fatal(err)
	}
	for _, table := range []string{"identities", "sessions"} {
		var n int
		if err := conn.QueryRow(ctx, "SELECT count(*) FROM "+table).Scan(&n); err != nil || n != 0 {
			t.Errorf("%s after the account is deleted = %d, %v", table, n, err)
		}
	}
}

func TestCalendarConstraints(t *testing.T) {
	url := dbtest.NewMigrated(t)
	ctx := t.Context()
	conn, err := pgx.Connect(ctx, url)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = conn.Close(ctx) }()

	now := time.Now().UTC()
	account, org := uuid.New(), uuid.New()
	if err := exec(t, conn, `INSERT INTO accounts (id, display_name, state, created_at, updated_at) VALUES ($1, 'A', 'active', $2, $2)`, account, now); err != nil {
		t.Fatal(err)
	}
	if err := exec(t, conn, `INSERT INTO organizations (id, name, kind, owner_account_id, created_at, updated_at) VALUES ($1, 'A', 'personal', $2, $3, $3)`, org, account, now); err != nil {
		t.Fatal(err)
	}

	const grant = `INSERT INTO calendar_grants (id, organization_id, provider, provider_account_id, provider_email, scopes,
		credential_ciphertext, credential_nonce, credential_key_id, status, status_reason, created_at, updated_at)
		VALUES ($1, $2, $3, $4, 'a@example.org', '{}', '\x01', $5, $6, $7, $8, $9, $9)`
	nonce := bytes.Repeat([]byte{1}, 12)
	reason := func(s string) *string { return &s }
	good := uuid.New()
	grants := []struct {
		name string
		args []any
		ok   bool
	}{
		{"an ok grant", []any{good, org, "google", "sub-1", nonce, "k1", "ok", (*string)(nil), now}, true},
		{"a grant that needs attention", []any{uuid.New(), org, "microsoft", "sub-1", nonce, "k1", "needs_attention", reason("reauthorize"), now}, true},
		{"an unreadable credential", []any{uuid.New(), org, "google", "sub-2", nonce, "k1", "needs_attention", reason("credential_unreadable"), now}, true},
		{"the same account twice", []any{uuid.New(), org, "google", "sub-1", nonce, "k1", "ok", (*string)(nil), now}, false},
		{"an iCloud grant", []any{uuid.New(), org, "icloud", "/1234/principal/", nonce, "k1", "ok", (*string)(nil), now}, true},
		{"an unknown provider", []any{uuid.New(), org, "apple", "sub-3", nonce, "k1", "ok", (*string)(nil), now}, false},
		{"an empty account ID", []any{uuid.New(), org, "google", "", nonce, "k1", "ok", (*string)(nil), now}, false},
		{"a short nonce", []any{uuid.New(), org, "google", "sub-4", []byte{1}, "k1", "ok", (*string)(nil), now}, false},
		{"an empty key ID", []any{uuid.New(), org, "google", "sub-5", nonce, "", "ok", (*string)(nil), now}, false},
		{"a reason on an ok grant", []any{uuid.New(), org, "google", "sub-6", nonce, "k1", "ok", reason("reauthorize"), now}, false},
		{"no reason on a grant that needs attention", []any{uuid.New(), org, "google", "sub-7", nonce, "k1", "needs_attention", (*string)(nil), now}, false},
		{"a reason that is no code", []any{uuid.New(), org, "google", "sub-8", nonce, "k1", "needs_attention", reason("invalid_grant: token expired"), now}, false},
		{"an unknown status", []any{uuid.New(), org, "google", "sub-9", nonce, "k1", "paused", (*string)(nil), now}, false},
	}
	for _, tt := range grants {
		err := exec(t, conn, grant, tt.args...)
		if tt.ok && err != nil {
			t.Errorf("%s: refused: %v", tt.name, err)
		}
		if !tt.ok && err == nil {
			t.Errorf("%s: the insert succeeded", tt.name)
		}
	}

	// The read interval of a grant: none, or between 5 minutes and 24 hours.
	for _, tt := range []struct {
		seconds any
		ok      bool
	}{
		{nil, true}, {300, true}, {900, true}, {86400, true}, {299, false}, {0, false}, {86401, false}, {-1, false},
	} {
		err := exec(t, conn, `UPDATE calendar_grants SET poll_interval_seconds = $2 WHERE id = $1`, good, tt.seconds)
		if tt.ok && err != nil {
			t.Errorf("interval %v: refused: %v", tt.seconds, err)
		}
		if !tt.ok && err == nil {
			t.Errorf("interval %v: accepted", tt.seconds)
		}
	}

	const calendar = `INSERT INTO calendars (id, organization_id, grant_id, provider_calendar_id, display_name, color, access_role, tracked, created_at)
		VALUES ($1, $2, $3, $4, 'Work', '', $5, true, $6)`
	cal := uuid.New()
	for _, tt := range []struct {
		name string
		args []any
		ok   bool
	}{
		{"a calendar", []any{cal, org, good, "primary", "owner", now}, true},
		{"the same calendar twice", []any{uuid.New(), org, good, "primary", "owner", now}, false},
		{"an unknown role", []any{uuid.New(), org, good, "other", "admin", now}, false},
		{"a calendar of no grant", []any{uuid.New(), org, uuid.New(), "other", "owner", now}, false},
	} {
		err := exec(t, conn, calendar, tt.args...)
		if tt.ok && err != nil {
			t.Errorf("%s: refused: %v", tt.name, err)
		}
		if !tt.ok && err == nil {
			t.Errorf("%s: the insert succeeded", tt.name)
		}
	}

	const state = `INSERT INTO calendar_sync_state (calendar_id, organization_id, sync_token_ciphertext, sync_token_nonce, sync_token_key_id,
		last_error_code, events_in_window) VALUES ($1, $2, $3, $4, $5, $6, $7)`
	var noBytes []byte
	var noText *string
	for i, tt := range []struct {
		name string
		args []any
		ok   bool
	}{
		{"a state with a token", []any{cal, org, []byte{1}, nonce, reason("k1"), noText, 3}, true},
		{"a token without a nonce", []any{uuid.New(), org, []byte{1}, noBytes, reason("k1"), noText, 0}, false},
		{"a nonce without a token", []any{uuid.New(), org, noBytes, nonce, reason("k1"), noText, 0}, false},
		{"a key ID without a token", []any{uuid.New(), org, noBytes, noBytes, reason("k1"), noText, 0}, false},
		{"a negative count", []any{uuid.New(), org, noBytes, noBytes, noText, noText, -1}, false},
		{"an error that is no code", []any{uuid.New(), org, noBytes, noBytes, noText, reason("HTTP 500 for Dinner with X"), 0}, false},
	} {
		if i > 0 {
			// Each rejected row has a calendar of its own, so a duplicate key cannot be the reason.
			own := uuid.New()
			if err := exec(t, conn, calendar, own, org, good, "state-"+tt.name, "owner", now); err != nil {
				t.Fatal(err)
			}
			tt.args[0] = own
		}
		err := exec(t, conn, state, tt.args...)
		if tt.ok && err != nil {
			t.Errorf("%s: refused: %v", tt.name, err)
		}
		if !tt.ok && err == nil {
			t.Errorf("%s: the insert succeeded", tt.name)
		}
	}

	// Deleting the organization removes the grants, calendars and sync state.
	if err := exec(t, conn, `DELETE FROM organizations WHERE id = $1`, org); err != nil {
		t.Fatalf("delete organization: %v", err)
	}
	var left int
	if err := conn.QueryRow(ctx, `SELECT (SELECT count(*) FROM calendar_grants) + (SELECT count(*) FROM calendars) + (SELECT count(*) FROM calendar_sync_state)`).Scan(&left); err != nil || left != 0 {
		t.Errorf("rows left after the organization was deleted: %d, %v", left, err)
	}
}

func TestConnectionConstraints(t *testing.T) {
	url := dbtest.NewMigrated(t)
	ctx := t.Context()
	conn, err := pgx.Connect(ctx, url)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = conn.Close(ctx) }()

	now := time.Now().UTC()
	nonce := bytes.Repeat([]byte{1}, 12)
	orgs := []uuid.UUID{uuid.New(), uuid.New()}
	cals := map[string]uuid.UUID{}
	for i, org := range orgs {
		account, grant := uuid.New(), uuid.New()
		for _, stmt := range []struct {
			sql  string
			args []any
		}{
			{`INSERT INTO accounts (id, display_name, state, created_at, updated_at) VALUES ($1, 'A', 'active', $2, $2)`, []any{account, now}},
			{`INSERT INTO organizations (id, name, kind, owner_account_id, created_at, updated_at) VALUES ($1, 'A', 'personal', $2, $3, $3)`, []any{org, account, now}},
			{`INSERT INTO calendar_grants (id, organization_id, provider, provider_account_id, provider_email, scopes,
				credential_ciphertext, credential_nonce, credential_key_id, status, created_at, updated_at)
				VALUES ($1, $2, 'google', 'sub', 'a@example.org', '{}', '\x01', $3, 'k', 'ok', $4, $4)`, []any{grant, org, nonce, now}},
		} {
			if err := exec(t, conn, stmt.sql, stmt.args...); err != nil {
				t.Fatal(err)
			}
		}
		for _, name := range []string{"source", "target", "spare"} {
			id := uuid.New()
			cals[name+string(rune('A'+i))] = id
			if err := exec(t, conn, `INSERT INTO calendars (id, organization_id, grant_id, provider_calendar_id, display_name, color, access_role, tracked, created_at)
				VALUES ($1, $2, $3, $4, 'C', '', 'owner', true, $5)`, id, org, grant, name, now); err != nil {
				t.Fatal(err)
			}
		}
	}

	const insert = `INSERT INTO connections (id, organization_id, source_calendar_id, target_calendar_id, level, state, created_at, updated_at)
		VALUES ($1, $2, $3, $4, $5, $6, $7, $7)`
	good := uuid.New()
	for _, tt := range []struct {
		name string
		args []any
		ok   bool
	}{
		{"a connection", []any{good, orgs[0], cals["sourceA"], cals["targetA"], "title", "active", now}, true},
		{"the other direction", []any{uuid.New(), orgs[0], cals["targetA"], cals["sourceA"], "busy", "paused", now}, true},
		{"the same direction twice", []any{uuid.New(), orgs[0], cals["sourceA"], cals["targetA"], "busy", "active", now}, false},
		{"a source of another organization", []any{uuid.New(), orgs[0], cals["sourceB"], cals["spareA"], "busy", "active", now}, false},
		{"a target of another organization", []any{uuid.New(), orgs[0], cals["spareA"], cals["targetB"], "busy", "active", now}, false},
		{"one calendar as source and target", []any{uuid.New(), orgs[0], cals["spareA"], cals["spareA"], "busy", "active", now}, false},
		{"an unknown level", []any{uuid.New(), orgs[0], cals["spareA"], cals["sourceA"], "everything", "active", now}, false},
		{"an unknown state", []any{uuid.New(), orgs[0], cals["spareA"], cals["sourceA"], "busy", "gone", now}, false},
		{"a calendar that does not exist", []any{uuid.New(), orgs[0], cals["spareA"], uuid.New(), "busy", "active", now}, false},
	} {
		err := exec(t, conn, insert, tt.args...)
		if tt.ok && err != nil {
			t.Errorf("%s: refused: %v", tt.name, err)
		}
		if !tt.ok && err == nil {
			t.Errorf("%s: the insert succeeded", tt.name)
		}
	}

	// A calendar cannot go while a connection uses it.
	if err := exec(t, conn, `DELETE FROM calendars WHERE id = $1`, cals["sourceA"]); err == nil {
		t.Error("a calendar of a connection was deleted")
	}
	if err := exec(t, conn, `DELETE FROM calendar_grants WHERE organization_id = $1`, orgs[0]); err == nil {
		t.Error("a grant of a connection was deleted")
	}

	// A connection with a copy cannot go. Without copies it can.
	if err := exec(t, conn, `INSERT INTO copies (id, organization_id, connection_id, source_instance_key, state, created_at, updated_at)
		VALUES ($1, $2, $3, 'e1', 'synced', $4, $4)`, uuid.New(), orgs[0], good, now); err != nil {
		t.Fatal(err)
	}
	var pgErr *pgconn.PgError
	if err := exec(t, conn, `DELETE FROM connections WHERE id = $1`, good); !errors.As(err, &pgErr) || pgErr.Code != "23001" {
		t.Errorf("delete of a connection with a copy = %v, want 23001 (restrict_violation)", err)
	}
	if err := exec(t, conn, `INSERT INTO copies (id, organization_id, connection_id, source_instance_key, state, created_at, updated_at)
		VALUES ($1, $2, $3, 'e1', 'synced', $4, $4)`, uuid.New(), orgs[0], uuid.New(), now); err == nil {
		t.Error("a copy of a connection that does not exist was inserted")
	}
	if err := exec(t, conn, `DELETE FROM copies WHERE connection_id = $1`, good); err != nil {
		t.Fatal(err)
	}
	if err := exec(t, conn, `DELETE FROM connections WHERE id = $1`, good); err != nil {
		t.Errorf("delete of a connection without copies: %v", err)
	}

	// Deleting the organization removes its connections, copies and calendars in one go.
	other := uuid.New()
	if err := exec(t, conn, insert, other, orgs[1], cals["sourceB"], cals["targetB"], "busy", "active", now); err != nil {
		t.Fatal(err)
	}
	if err := exec(t, conn, `INSERT INTO copies (id, organization_id, connection_id, source_instance_key, state, created_at, updated_at)
		VALUES ($1, $2, $3, 'e1', 'synced', $4, $4)`, uuid.New(), orgs[1], other, now); err != nil {
		t.Fatal(err)
	}
	for _, org := range orgs {
		if err := exec(t, conn, `DELETE FROM organizations WHERE id = $1`, org); err != nil {
			t.Fatalf("delete organization: %v", err)
		}
	}
	var left int
	if err := conn.QueryRow(ctx, `SELECT (SELECT count(*) FROM connections) + (SELECT count(*) FROM copies) + (SELECT count(*) FROM calendars)`).Scan(&left); err != nil || left != 0 {
		t.Errorf("rows left after the organizations were deleted: %d, %v", left, err)
	}
}

// TestDeletingAnAccountRemovesItsRedeemedInvitation: the foreign key of invitations.used_by_account_id
// cascades, so a plain delete of the account does not fail and leaves no address behind.
func TestDeletingAnAccountRemovesItsRedeemedInvitation(t *testing.T) {
	url := dbtest.NewMigrated(t)
	ctx := t.Context()
	conn, err := pgx.Connect(ctx, url)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = conn.Close(ctx) }()

	now := time.Now().UTC()
	account := uuid.New()
	if err := exec(t, conn, `INSERT INTO accounts (id, display_name, state, created_at, updated_at) VALUES ($1, 'A', 'active', $2, $2)`, account, now); err != nil {
		t.Fatal(err)
	}
	const insert = `INSERT INTO invitations (id, token_hash, email, expires_at, used_at, used_by_account_id, created_at, updated_at)
		VALUES ($1, $2, $3, $4, $5, $6, $7, $7)`
	if err := exec(t, conn, insert, uuid.New(), bytes.Repeat([]byte{1}, 32), "used@example.org", now.Add(time.Hour), now, account, now); err != nil {
		t.Fatalf("insert used invitation: %v", err)
	}
	if err := exec(t, conn, insert, uuid.New(), bytes.Repeat([]byte{2}, 32), "open@example.org", now.Add(time.Hour), nil, nil, now); err != nil {
		t.Fatalf("insert open invitation: %v", err)
	}
	if err := exec(t, conn, `DELETE FROM accounts WHERE id = $1`, account); err != nil {
		t.Fatalf("delete account: %v", err)
	}
	var emails []string
	rows, err := conn.Query(ctx, `SELECT email FROM invitations`)
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	for rows.Next() {
		var email string
		if err := rows.Scan(&email); err != nil {
			t.Fatal(err)
		}
		emails = append(emails, email)
	}
	if strings.Join(emails, ",") != "open@example.org" {
		t.Errorf("invitations after the deletion = %v, want only the open one", emails)
	}
}

// TestAccountDeletingState: the state deleting and its time go together.
func TestAccountDeletingState(t *testing.T) {
	url := dbtest.NewMigrated(t)
	ctx := t.Context()
	conn, err := pgx.Connect(ctx, url)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = conn.Close(ctx) }()

	now := time.Now().UTC()
	tests := []struct {
		name  string
		state string
		at    any
		ok    bool
	}{
		{"active", "active", nil, true},
		{"disabled", "disabled", nil, true},
		{"deleting with a time", "deleting", now, true},
		{"deleting without a time", "deleting", nil, false},
		{"active with a time", "active", now, false},
		{"unknown state", "gone", nil, false},
	}
	for _, tt := range tests {
		err := exec(t, conn, `INSERT INTO accounts (id, display_name, state, deletion_requested_at, created_at, updated_at) VALUES ($1, 'A', $2, $3, $4, $4)`,
			uuid.New(), tt.state, tt.at, now)
		if (err == nil) != tt.ok {
			t.Errorf("%s: error = %v, want ok = %v", tt.name, err, tt.ok)
		}
	}
}

func TestIssuerMigration(t *testing.T) {
	ctx := t.Context()
	url := dbtest.New(t)
	p := newProvider(t, url)
	if _, err := p.UpTo(ctx, 17); err != nil {
		t.Fatal(err)
	}
	c, err := pgx.Connect(ctx, url)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = c.Close(ctx) }()
	run := func(query string, args ...any) {
		t.Helper()
		if _, err := c.Exec(ctx, query, args...); err != nil {
			t.Fatal(err)
		}
	}
	run("INSERT INTO accounts (id,display_name,state,created_at,updated_at) VALUES (uuidv7(),'A','active',now(),now())")
	run("INSERT INTO identities (id,account_id,provider,subject,email,created_at,last_used_at) SELECT uuidv7(),id,'google','s','a@example.org',now(),now() FROM accounts")
	snapshot := func() string {
		t.Helper()
		var s string
		if err := c.QueryRow(ctx, "SELECT row_to_json(i)::text FROM identities i WHERE provider='google'").Scan(&s); err != nil {
			t.Fatal(err)
		}
		return s
	}
	before := snapshot()
	var after string
	for i := range 2 {
		if _, err := p.Up(ctx); err != nil {
			t.Fatal(err)
		}
		if i == 1 && snapshot() != after {
			t.Fatal("identity changed on second upgrade")
		}
		after = snapshot()
		for _, tc := range []struct {
			provider, issuer string
			ok               bool
		}{
			{"google", "", false}, {"apple", "a", false}, {"unknown", "", false}, {"oidc", "", false}, {"oidc", "a", true}, {"oidc", "a", false}, {"oidc", "b", true},
		} {
			_, err := c.Exec(ctx, "INSERT INTO identities (id,account_id,provider,subject,email,created_at,last_used_at,issuer) SELECT uuidv7(),id,$1,'s','a@example.org',now(),now(),$2 FROM accounts", tc.provider, tc.issuer)
			if (err == nil) != tc.ok {
				t.Fatalf("%v: %v", tc, err)
			}
		}
		if _, err := p.DownTo(ctx, 17); err == nil {
			t.Fatal("downgraded with identities")
		}
		run("DELETE FROM identities WHERE provider='oidc'")
		run("INSERT INTO signin_attempts (id,browser_hash,state_hash,nonce,code_verifier,provider,created_at,expires_at) VALUES (uuidv7(),repeat('x',32)::bytea,repeat('y',32)::bytea,'n','v','oidc',now(),now())")
		if _, err := p.DownTo(ctx, 17); err == nil {
			t.Fatal("downgraded with attempt")
		}
		run("DELETE FROM signin_attempts")
		if _, err := p.DownTo(ctx, 17); err != nil {
			t.Fatal(err)
		}
		if snapshot() != before {
			t.Fatal("legacy identity changed")
		}
	}
}

func TestHiddenSharesUpgrade(t *testing.T) {
	url := dbtest.New(t)
	ctx := t.Context()
	p := newProvider(t, url)
	const previous = 20261228165702
	if _, err := p.UpTo(ctx, previous); err != nil {
		t.Fatal(err)
	}
	owner := connect(t, url)
	w := newWorld(t, owner)
	snapshot := func() string {
		t.Helper()
		var rows string
		if err := owner.QueryRow(ctx, `SELECT jsonb_agg(to_jsonb(s)-'hidden_by_from_at'-'hidden_by_to_at' ORDER BY id)::text FROM shares s`).Scan(&rows); err != nil {
			t.Fatal(err)
		}
		return rows
	}
	before := snapshot()
	for i := range 2 {
		if _, err := p.Up(ctx); err != nil {
			t.Fatal(err)
		}
		if snapshot() != before {
			t.Fatal("share data changed on upgrade")
		}
		_, err := owner.Exec(ctx, "UPDATE shares SET hidden_by_from_at=now() WHERE id=$1", w.acceptedShare)
		wantCode(t, err, "23514", "shares_hidden_from")
		_, err = owner.Exec(ctx, "UPDATE shares SET hidden_by_to_at=now() WHERE id=$1", w.openOffer)
		wantCode(t, err, "23514", "shares_hidden_to")
		if i == 0 {
			if _, err := p.DownTo(ctx, previous); err != nil {
				t.Fatal(err)
			}
			if snapshot() != before {
				t.Fatal("share data changed on rollback")
			}
		}
	}
}
