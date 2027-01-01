// SPDX-License-Identifier: Elastic-2.0

package db

import (
	"context"
	"database/sql"
	"embed"
	"fmt"
	"io/fs"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/jackc/pgx/v5/stdlib"
	accounts "github.com/ostendorf-cloud/accounts-go"
	"github.com/pressly/goose/v3"
	"github.com/pressly/goose/v3/lock"
)

// The library runs its own Goose provider. Serialize it across migration jobs
// on a separate connection so even a pool of size one can run the migrations.
func prepareAccounts(ctx context.Context, conn *sql.DB, cfg *pgxpool.Config) error {
	tx, err := conn.BeginTx(ctx, nil)
	if err != nil {
		return fmt.Errorf("begin account preparation: %w", err)
	}
	defer func() { _ = tx.Rollback() }()
	if _, err = tx.ExecContext(ctx, "SELECT pg_advisory_xact_lock(hashtextextended('calbridge.accounts_go',0))"); err != nil {
		return fmt.Errorf("lock account preparation: %w", err)
	}
	pool, err := pgxpool.NewWithConfig(ctx, cfg)
	if err != nil {
		return fmt.Errorf("open account migration pool: %w", err)
	}
	defer pool.Close()
	if err = (accounts.PostgresConfig{}).Migrate(ctx, pool); err != nil {
		return fmt.Errorf("migrate accounts_go: %w", err)
	}
	if _, err = tx.ExecContext(ctx, accountGrants); err != nil {
		return fmt.Errorf("grant account access: %w", err)
	}
	if err = tx.Commit(); err != nil {
		return fmt.Errorf("commit account grants: %w", err)
	}
	return nil
}

// Match accounts-go v0.9.1-0.20270101004653-ee49ef647143 docs/serve.sql. Never grant default privileges
// on this schema, which also holds the library's migration history.
const accountGrants = `
GRANT USAGE ON SCHEMA accounts_go TO calbridge_api;
GRANT SELECT, INSERT, UPDATE, DELETE ON
    accounts_go.invitations, accounts_go.invitation_flows, accounts_go.invitation_acceptances,
    accounts_go.email_sign_ins, accounts_go.accounts, accounts_go.sessions, accounts_go.totp_enrollments,
    accounts_go.totp_recovery_codes, accounts_go.totp_challenges,
    accounts_go.passkey_credentials, accounts_go.account_mail_tokens,
    accounts_go.api_keys, accounts_go.deletion_challenges,
    accounts_go.credential_authorizations, accounts_go.oidc_returns, accounts_go.apple_refresh_tokens
    TO calbridge_api;
GRANT SELECT, INSERT, DELETE ON accounts_go.passkey_ceremonies,
    accounts_go.oidc_identities, accounts_go.oidc_attempts TO calbridge_api;
GRANT SELECT, INSERT, UPDATE ON accounts_go.account_deletions,
    accounts_go.account_profiles TO calbridge_api;
GRANT SELECT, INSERT ON accounts_go.oidc_identity_emails TO calbridge_api;
GRANT SELECT, UPDATE, DELETE ON accounts_go.microsoft_identity_imports TO calbridge_api;
GRANT SELECT, INSERT, DELETE ON accounts_go.mobile_authorizations TO calbridge_api;
GRANT SELECT, INSERT, UPDATE, DELETE ON accounts_go.mobile_tokens TO calbridge_api;
`

//go:embed cutover/*.sql
var cutoverFiles embed.FS

// ImportAccounts runs once, after operators have stopped all old writers.
func ImportAccounts(ctx context.Context, url, microsoftClient string) error {
	cfg, err := pgx.ParseConfig(url)
	if err != nil {
		return fmt.Errorf("parse migration database URL: %w", err)
	}
	conn := sql.OpenDB(stdlib.GetConnector(*cfg, stdlib.OptionAfterConnect(func(ctx context.Context, c *pgx.Conn) error {
		_, err := c.Exec(ctx, "SELECT set_config('calbridge.microsoft_client', $1, false)", microsoftClient)
		return err
	})))
	defer func() { _ = conn.Close() }()
	files, err := fs.Sub(cutoverFiles, "cutover")
	if err != nil {
		return fmt.Errorf("load account import: %w", err)
	}
	locker, err := lock.NewPostgresSessionLocker()
	if err != nil {
		return fmt.Errorf("create account import lock: %w", err)
	}
	provider, err := goose.NewProvider(goose.DialectPostgres, conn, files, goose.WithAllowOutofOrder(true), goose.WithSessionLocker(locker))
	if err != nil {
		return fmt.Errorf("open account import: %w", err)
	}
	if _, err = provider.Up(ctx); err != nil {
		return fmt.Errorf("import accounts: %w", err)
	}
	return nil
}
