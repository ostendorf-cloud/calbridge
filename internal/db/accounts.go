// SPDX-License-Identifier: Elastic-2.0

package db

import (
	"context"
	"database/sql"
	"fmt"

	"github.com/jackc/pgx/v5/pgxpool"
	accounts "github.com/ostendorf-cloud/accounts-go"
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

// Match accounts-go v0.7.0 docs/serve.sql. Never grant default privileges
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
`
