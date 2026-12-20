// SPDX-License-Identifier: Elastic-2.0

package db_test

import (
	"bytes"
	"database/sql"
	"log/slog"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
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
	var logs bytes.Buffer
	logger := slog.New(slog.NewTextHandler(&logs, nil))

	if err := db.Migrate(t.Context(), url, logger); err != nil {
		t.Fatalf("Migrate: %v", err)
	}
	want := []string{"accounts", "invitations", "organization_members", "organizations"}
	if got := tables(t, url); strings.Join(got, ",") != strings.Join(want, ",") {
		t.Errorf("tables = %v, want %v", got, want)
	}
	if !strings.Contains(logs.String(), "applied=1") {
		t.Errorf("the first run did not apply one migration:\n%s", logs.String())
	}

	logs.Reset()
	if err := db.Migrate(t.Context(), url, logger); err != nil {
		t.Fatalf("second Migrate: %v", err)
	}
	if !strings.Contains(logs.String(), "applied=0") {
		t.Errorf("the second run applied migrations:\n%s", logs.String())
	}
}

func TestMigrationRollsBackAndForward(t *testing.T) {
	url := dbtest.New(t)
	ctx := t.Context()
	if err := db.Migrate(ctx, url, slog.New(slog.DiscardHandler)); err != nil {
		t.Fatalf("Migrate: %v", err)
	}

	cfg, err := pgx.ParseConfig(url)
	if err != nil {
		t.Fatal(err)
	}
	conn := sql.OpenDB(stdlib.GetConnector(*cfg))
	defer func() { _ = conn.Close() }()
	files, err := db.Migrations()
	if err != nil {
		t.Fatal(err)
	}
	provider, err := goose.NewProvider(goose.DialectPostgres, conn, files)
	if err != nil {
		t.Fatalf("provider: %v", err)
	}
	if _, err := provider.DownTo(ctx, 0); err != nil {
		t.Fatalf("down: %v", err)
	}
	if got := tables(t, url); len(got) != 0 {
		t.Errorf("tables after down = %v, want none", got)
	}
	if _, err := provider.Up(ctx); err != nil {
		t.Fatalf("up again: %v", err)
	}
	if got := tables(t, url); len(got) != 4 {
		t.Errorf("tables after up again = %v, want 4", got)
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
