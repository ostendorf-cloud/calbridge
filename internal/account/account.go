// SPDX-License-Identifier: Elastic-2.0

// Package account deletes an account and exports what is stored about it (decisions 0008 and
// 0010).
//
// Deleting runs in two phases. Delete is the first. An account without a calendar account is
// deleted at once. Otherwise Delete marks the account (state deleting), removes its sessions and
// ends its connections, and returns pending. The sync worker then removes the copies from the
// target calendars, as it does for any ending connection. FinishDeletions is the second phase. The
// worker calls it on every tick. For each account that waits it stops the push channels, revokes
// the provider tokens where the provider has a revoke call, and deletes the rows. It waits while
// connections remain and while a revocation fails, until DeletionDeadline after the first phase.
// Then it deletes the rows anyway: copies that are left lose their rows and stay in the target
// calendar.
//
// The deletion itself runs in one transaction: it ends the shares, and deletes the account, its
// personal organization with its members, calendar accounts, calendars, connections and push
// channels, its shares of both sides and its own audit rows, and the invitations the account
// redeemed.
//
// What remains: the audit rows of the other side of a share. They name the deleted organization
// by its random ID only, no name, and show no actor. They stay for the retention of
// AuditRetentionAfterDeletion after the deletion, then PurgeDeleted removes them. The table
// deleted_organizations holds the random ID of the deleted organization and the time of the
// deletion, nothing else, until its last audit row is purged.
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

	"github.com/ostendorf-cloud/calbridge/internal/calendar"
	"github.com/ostendorf-cloud/calbridge/internal/connector"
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

// DeletionDeadline is how long the second phase waits for the copies to go and for the tokens to
// be revoked. It counts from the first phase. After it the rows are deleted anyway.
const DeletionDeadline = 7 * 24 * time.Hour

// finishBatch is how many waiting accounts one call of FinishDeletions handles.
const finishBatch = 100

// ErrNotFound is the answer for an account that does not exist, and for one that is deleted.
var ErrNotFound = errors.New("account: not found")

// errNotYet means the connections or copies of the account came back before the deadline, so the
// deletion waits for the next call.
var errNotYet = errors.New("account: copies remain")

// CredentialStore opens and renews the credentials of the grants. *calendar.Store is one.
type CredentialStore interface {
	Credential(ctx context.Context, org, grantID uuid.UUID) (connector.Credential, error)
	RefreshCredential(ctx context.Context, org, grantID uuid.UUID, stale connector.Credential,
		refresh func(context.Context, connector.Credential) (connector.Credential, error)) (connector.Credential, error)
}

var _ CredentialStore = (*calendar.Store)(nil)

// Service deletes and exports accounts.
type Service struct {
	Pool *pgxpool.Pool
	// Now is the clock. The default is the wall clock.
	Now func() time.Time
	// Logger gets the log lines. The default is slog.Default.
	Logger *slog.Logger
	// Credentials and Connectors are what FinishDeletions needs to stop push channels and to
	// revoke tokens. Connectors are by the provider name stored in a grant. A connector that
	// implements connector.Revoker is revoked, and one that implements connector.Watcher gets its
	// push channels stopped. The command line leaves both nil and never calls FinishDeletions.
	Credentials CredentialStore
	Connectors  map[string]any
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

// Delete is the first phase of the deletion. An unknown or deleted account is ErrNotFound and
// nothing changes.
//
// An account without a calendar account is deleted at once and pending is false. Otherwise the
// account is marked, its sessions are deleted and its connections end, and pending is true: the
// worker removes the copies and FinishDeletions deletes the rest. An account that waits already
// is pending and nothing changes.
//
// It locks the personal organization first and the account second, the order of an offer, so an
// offer of the account that runs at the same moment waits and then finds the organization gone.
// Accepting an offer locks the share before the organization, so an accept by the same account at
// the same moment can end in a deadlock that PostgreSQL resolves by aborting one transaction.
// Delete runs again when it is the one.
func (s *Service) Delete(ctx context.Context, accountID uuid.UUID) (pending bool, err error) {
	var r deleteResult
	for attempt := 1; attempt <= deleteAttempts; attempt++ {
		r, err = s.deleteOnce(ctx, accountID, modeStart)
		if err == nil || !isRetryable(err) {
			break
		}
	}
	if err != nil {
		return false, err
	}
	switch {
	case r.alreadyWaiting:
	case r.pending:
		s.logger().InfoContext(ctx, "account deletion started", "account_id", accountID, "organization_id", r.orgID, "connections_ending", r.connections)
	default:
		s.logger().InfoContext(ctx, "account deleted", "account_id", accountID, "organization_id", r.orgID, "ended_shares", r.ended)
	}
	return r.pending, nil
}

// deleteAttempts is how often a deletion runs when PostgreSQL aborts it for a deadlock.
const deleteAttempts = 3

// isRetryable reports whether PostgreSQL aborted the transaction for a deadlock or a failed
// serialization. Nothing was changed then.
func isRetryable(err error) bool {
	var pgErr *pgconn.PgError
	return errors.As(err, &pgErr) && (pgErr.Code == "40P01" || pgErr.Code == "40001")
}

type deleteResult struct {
	orgID uuid.UUID
	// pending: the account waits for the second phase.
	pending        bool
	alreadyWaiting bool
	ended          int
	connections    int64
	copiesLeft     int64
}

// The modes of deleteOnce.
type mode int

const (
	// modeStart is the first phase: it deletes an account without grants and marks one with grants.
	modeStart mode = iota
	// modeFinish is the second phase: it deletes the rows of an account that waits, and refuses
	// while connections remain.
	modeFinish
	// modeForce is the second phase after the deadline: it deletes the copies and connections
	// that are left as well.
	modeForce
)

// deleteOnce runs one transaction of the deletion in the given mode.
func (s *Service) deleteOnce(ctx context.Context, accountID uuid.UUID, m mode) (r deleteResult, err error) {
	now := s.now()
	final := m != modeStart
	err = db.InPgxTx(ctx, s.Pool, func(tx pgx.Tx) error {
		r = deleteResult{}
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
		state, err := q.GetAccountState(ctx, accountID)
		if err != nil {
			return fmt.Errorf("read account state: %w", err)
		}
		if final && state != "deleting" {
			// Another caller finished it, or it is not waiting.
			return ErrNotFound
		}
		if !final && state == "deleting" {
			r.pending, r.alreadyWaiting = true, true
			return nil
		}
		if hasOrg {
			r.orgID = org.ID
			if r.ended, err = share.EndAll(ctx, q, now, accountID, org.ID); err != nil {
				return err
			}

			if !final {
				grants, err := q.CountGrantsOfOrganization(ctx, org.ID)
				if err != nil {
					return fmt.Errorf("count grants: %w", err)
				}
				if grants > 0 {
					return s.markDeleting(ctx, q, now, accountID, org.ID, &r)
				}
			} else if err := s.clearCopies(ctx, q, org.ID, m == modeForce, &r); err != nil {
				return err
			}
			if _, err := q.DeletePersonalOrganization(ctx, sqlcgen.DeletePersonalOrganizationParams{OrganizationID: org.ID, AccountID: &accountID}); err != nil {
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
	return r, err
}

// markDeleting is the first phase for an account with calendar accounts.
func (s *Service) markDeleting(ctx context.Context, q *sqlcgen.Queries, now time.Time, accountID, orgID uuid.UUID, r *deleteResult) error {
	if _, err := q.MarkAccountDeleting(ctx, sqlcgen.MarkAccountDeletingParams{ID: accountID, Now: now}); err != nil {
		return fmt.Errorf("mark account: %w", err)
	}
	if _, err := q.DeleteSessionsOfAccount(ctx, accountID); err != nil {
		return fmt.Errorf("delete sessions: %w", err)
	}
	n, err := q.EndConnectionsOfOrganization(ctx, sqlcgen.EndConnectionsOfOrganizationParams{OrganizationID: orgID, Now: now})
	if err != nil {
		return fmt.Errorf("end connections: %w", err)
	}
	r.pending, r.connections = true, n
	return nil
}

// clearCopies checks that nothing waits for the worker, or, when forced, deletes the rows of the
// copies and connections that are left. The events of the copies stay in the target calendars.
func (s *Service) clearCopies(ctx context.Context, q *sqlcgen.Queries, orgID uuid.UUID, forced bool, r *deleteResult) error {
	connections, err := q.CountDeletionConnections(ctx, orgID)
	if err != nil {
		return fmt.Errorf("count connections: %w", err)
	}
	if connections > 0 && !forced {
		return errNotYet
	}
	if forced {
		if r.copiesLeft, err = q.ForgetOutgoing(ctx, sqlcgen.ForgetOutgoingParams{OrganizationID: orgID, Now: s.now()}); err != nil {
			return fmt.Errorf("forget outgoing connections: %w", err)
		}
	}
	local, err := q.DeleteCopiesOfOrganization(ctx, orgID)
	if err != nil {
		return fmt.Errorf("delete copies: %w", err)
	}
	r.copiesLeft += local
	if _, err := q.DeleteConnectionsOfOrganization(ctx, orgID); err != nil {
		return fmt.Errorf("delete connections: %w", err)
	}
	return q.ReleaseEndedShares(ctx, orgID)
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
