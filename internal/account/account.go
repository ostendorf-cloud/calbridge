// SPDX-License-Identifier: Elastic-2.0

// Package account deletes an account and exports what is stored about it (decision 0008).
//
// Delete removes, in one transaction: the account, its personal organization with its members,
// its shares of both sides and its own audit rows, and the invitations the account redeemed. It
// ends every share first, so the other side finds a share.ended entry in its audit trail.
//
// What remains: the audit rows of the other side of a share. They name the deleted organization
// by its random ID only, no name, and show no actor. They stay for the retention of
// AuditRetentionAfterDeletion after the deletion, then PurgeDeleted removes them. The table
// deleted_organizations holds the random ID of the deleted organization and the time of the
// deletion, nothing else, until its last audit row is purged.
//
// This is the first part. The rows that later tables hold (identities, sessions, calendar
// grants, calendars, connections and copies), the removal of copies from target calendars and
// the revocation of provider tokens come with the sync engine and extend Delete and Export.
//
// While the account has a connected calendar account or a copy in a target calendar, Delete
// returns ErrConnected and changes nothing, until the removal of copies and the revocation of
// provider tokens exist.
//
// The package has no HTTP endpoints. The operator runs it through `calbridge-server account`. A log line holds IDs and counts only, never a name or an address.
package account

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/ostendorf-cloud/calbridge/internal/db"
	"github.com/ostendorf-cloud/calbridge/internal/db/sqlcgen"
	"github.com/ostendorf-cloud/calbridge/internal/share"
)

// AuditRetentionAfterDeletion is how long the other side of a share keeps its audit rows about a
// deleted account, and it goes on the privacy page. The purge itself takes the period from the
// function purge_deleted_organizations (migration 00012), not from this constant. A test ages the
// tombstones by this value and fails when the two differ. To change the retention, write a new
// migration that replaces the function, change this constant and change the privacy page.
const AuditRetentionAfterDeletion = 90 * 24 * time.Hour

// The errors of deletion and export.
var (
	// ErrNotFound is the answer for an account that does not exist, and for one that is deleted.
	ErrNotFound = errors.New("account: not found")
	// ErrConnected is the answer when the account still has a connected calendar account or a
	// copy in a target calendar. Deleting the rows alone would leave the copies where they are
	// and the provider tokens valid. The removal of copies and the revocation of tokens come with
	// a later step, and until then the account is disconnected first.
	ErrConnected = errors.New("account: still has connected calendar accounts or copies")
)

// Service deletes and exports accounts.
type Service struct {
	Pool *pgxpool.Pool
	// Now is the clock. The default is the wall clock.
	Now func() time.Time
	// Logger gets the log lines. The default is slog.Default.
	Logger *slog.Logger
}

func (s *Service) now() time.Time {
	if s.Now != nil {
		return s.Now().UTC()
	}
	return time.Now().UTC()
}

func (s *Service) logger() *slog.Logger {
	if s.Logger != nil {
		return s.Logger
	}
	return slog.Default()
}

// Delete deletes the account with every row that belongs to it. An unknown or deleted account is
// ErrNotFound and nothing changes.
//
// It locks the personal organization first and the account second, the order of an offer, so an
// offer of the account that runs at the same moment waits and then finds the organization gone.
// Then it ends the shares, writes the tombstone, deletes the organization (the cascade removes
// members, shares and its audit rows), the redeemed invitations and the account. The audit rows of
// the other side stay, and their actor, the deleted account, becomes null.
//
// Accepting an offer locks the share before the organization, so an accept by the same account at
// the same moment can end in a deadlock that PostgreSQL resolves by aborting one transaction.
// Delete runs again when it is the one.
func (s *Service) Delete(ctx context.Context, accountID uuid.UUID) error {
	var orgID uuid.UUID
	var ended int
	var err error
	for attempt := 1; attempt <= deleteAttempts; attempt++ {
		orgID, ended, err = s.deleteOnce(ctx, accountID)
		if err == nil || !isRetryable(err) {
			break
		}
	}
	if err != nil {
		return err
	}
	s.logger().InfoContext(ctx, "account deleted", "account_id", accountID, "organization_id", orgID, "ended_shares", ended)
	return nil
}

// deleteAttempts is how often Delete runs when PostgreSQL aborts it for a deadlock.
const deleteAttempts = 3

// isRetryable reports whether PostgreSQL aborted the transaction for a deadlock or a failed
// serialization. Nothing was changed then.
func isRetryable(err error) bool {
	var pgErr *pgconn.PgError
	return errors.As(err, &pgErr) && (pgErr.Code == "40P01" || pgErr.Code == "40001")
}

func (s *Service) deleteOnce(ctx context.Context, accountID uuid.UUID) (orgID uuid.UUID, ended int, err error) {
	now := s.now()
	err = db.InPgxTx(ctx, s.Pool, func(tx pgx.Tx) error {
		q := sqlcgen.New(tx)
		org, err := q.GetPersonalOrganizationOfAccount(ctx, accountID)
		hasOrg := err == nil
		if err != nil && !db.IsNoRows(err) {
			return fmt.Errorf("read organization: %w", err)
		}
		if hasOrg {
			// The policies of row-level security match the rows of this organization. The
			// cascades of the foreign keys run as the owner of the tables and see every row.
			if err := db.SetOrganization(ctx, tx, org.ID); err != nil {
				return err
			}
			if _, err := q.LockOrganization(ctx, org.ID); err != nil {
				if db.IsNoRows(err) {
					return ErrNotFound
				}
				return fmt.Errorf("lock organization: %w", err)
			}
		}
		if _, err := q.LockAccount(ctx, accountID); err != nil {
			if db.IsNoRows(err) {
				return ErrNotFound
			}
			return fmt.Errorf("lock account: %w", err)
		}
		if hasOrg {
			orgID = org.ID
			if err := requireDisconnected(ctx, q, orgID); err != nil {
				return err
			}
			if ended, err = share.EndAll(ctx, q, now, accountID, orgID); err != nil {
				return err
			}
			if _, err := q.DeletePersonalOrganization(ctx, sqlcgen.DeletePersonalOrganizationParams{OrganizationID: orgID, AccountID: &accountID}); err != nil {
				return fmt.Errorf("delete organization: %w", err)
			}
		}
		if _, err := q.DeleteInvitationsUsedBy(ctx, &accountID); err != nil {
			return fmt.Errorf("delete invitations: %w", err)
		}
		if _, err := q.DeleteAccount(ctx, accountID); err != nil {
			return fmt.Errorf("delete account: %w", err)
		}
		return nil
	})
	return orgID, ended, err
}

// requireDisconnected is ErrConnected while the organization has a grant or a copy.
func requireDisconnected(ctx context.Context, q *sqlcgen.Queries, orgID uuid.UUID) error {
	grants, err := q.CountGrantsOfOrganization(ctx, orgID)
	if err != nil {
		return fmt.Errorf("count grants: %w", err)
	}
	copies, err := q.CountCopiesOfOrganization(ctx, orgID)
	if err != nil {
		return fmt.Errorf("count copies: %w", err)
	}
	if grants > 0 || copies > 0 {
		return ErrConnected
	}
	return nil
}

// PurgeDeleted removes the audit rows that name an organization deleted more than the retention
// ago (the function purge_deleted_organizations sets it, see AuditRetentionAfterDeletion), and
// then those tombstones, in one transaction. It returns the number of rows removed, audit rows
// and tombstones together. It is the one place that deletes audit rows (decision 0008). Running
// it twice, or on several servers, is harmless.
func (s *Service) PurgeDeleted(ctx context.Context) (int, error) {
	removed, err := sqlcgen.New(s.Pool).PurgeDeletedOrganizations(ctx)
	if err != nil {
		return 0, fmt.Errorf("purge deleted organizations: %w", err)
	}
	return int(removed), nil
}
