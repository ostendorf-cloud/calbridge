// SPDX-License-Identifier: Elastic-2.0

package db

import (
	"context"
	"database/sql"
	"embed"
	"errors"
	"fmt"
	"io/fs"
	"log/slog"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/jackc/pgx/v5/stdlib"
	accounts "github.com/ostendorf-cloud/accounts-go"
	"github.com/pressly/goose/v3"
	"github.com/pressly/goose/v3/lock"

	"github.com/ostendorf-cloud/calbridge/internal/dbwait"
)

// ErrImportIncomplete tells the operator how to finish the account import.
var ErrImportIncomplete = errors.New("account import incomplete: stop writers and run migrate --import-accounts")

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

// Match accounts-go v0.10.0 docs/serve.sql. Never grant default privileges
// on this schema, which also holds the library's migration history.
const accountGrants = `
GRANT USAGE ON SCHEMA accounts_go TO calbridge_api;
GRANT SELECT, INSERT, UPDATE, DELETE ON
    accounts_go.invitations, accounts_go.invitation_flows, accounts_go.invitation_acceptances,
    accounts_go.email_passkey_challenges, accounts_go.email_passkey_codes,
    accounts_go.email_sign_ins, accounts_go.accounts, accounts_go.sessions, accounts_go.totp_enrollments,
    accounts_go.totp_recovery_codes, accounts_go.totp_challenges,
    accounts_go.passkey_credentials, accounts_go.account_mail_tokens,
    accounts_go.api_keys, accounts_go.deletion_challenges,
    accounts_go.credential_authorizations, accounts_go.oidc_returns, accounts_go.apple_refresh_tokens
    TO calbridge_api;
GRANT SELECT, INSERT, DELETE ON accounts_go.passkey_ceremonies,
    accounts_go.email_passkey_policies, accounts_go.email_passkey_selections,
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

// importState reads the version and the rows in one statement, so an import that
// commits in between cannot look like a missing one. The view
// account_import_complete does not exist before the import.
const importState = `SELECT
    EXISTS (SELECT FROM public.goose_db_version WHERE version_id = 20261229110600 AND is_applied),
    EXISTS (SELECT FROM public.accounts) OR EXISTS (SELECT FROM public.invitations)`

// finishImport imports only when there is nothing to lose: the import revokes
// open invitations and needs a write pause once an installation has data.
func finishImport(ctx context.Context, conn *sql.DB, url string, logger *slog.Logger) error {
	var applied, used bool
	if err := conn.QueryRowContext(ctx, importState).Scan(&applied, &used); err != nil {
		return fmt.Errorf("read account import state: %w", err)
	}
	if applied {
		return nil
	}
	if used {
		return ErrImportIncomplete
	}
	importConn, err := openImport(url, "")
	if err != nil {
		return err
	}
	defer func() { _ = importConn.Close() }()
	return importAccounts(ctx, importConn, logger)
}

// ImportAccounts imports the accounts of an existing installation, after operators
// have stopped all old writers. A completed import does not run again.
func ImportAccounts(ctx context.Context, url, microsoftClient string, logger *slog.Logger, opts ...Option) error {
	conn, err := openImport(url, microsoftClient)
	if err != nil {
		return err
	}
	defer func() { _ = conn.Close() }()
	if err := dbwait.For(ctx, conn.PingContext, waitOf(opts)); err != nil {
		return fmt.Errorf("ping database: %w", err)
	}
	return importAccounts(ctx, conn, logger)
}

func openImport(url, microsoftClient string) (*sql.DB, error) {
	cfg, err := pgx.ParseConfig(url)
	if err != nil {
		return nil, fmt.Errorf("parse migration database URL: %w", err)
	}
	return sql.OpenDB(stdlib.GetConnector(*cfg, stdlib.OptionAfterConnect(func(ctx context.Context, c *pgx.Conn) error {
		_, err := c.Exec(ctx, "SELECT set_config('calbridge.microsoft_client', $1, false)", microsoftClient)
		return err
	}))), nil
}

func importAccounts(ctx context.Context, conn *sql.DB, logger *slog.Logger) error {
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
	results, err := provider.Up(ctx)
	if err != nil {
		return fmt.Errorf("import accounts: %w", err)
	}
	logger.InfoContext(ctx, "account import done", "applied", len(results))
	return nil
}
