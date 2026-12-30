// SPDX-License-Identifier: Elastic-2.0

package account

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/google/uuid"

	"github.com/ostendorf-cloud/calbridge/internal/calendar"
	"github.com/ostendorf-cloud/calbridge/internal/connector"
	"github.com/ostendorf-cloud/calbridge/internal/db"
	"github.com/ostendorf-cloud/calbridge/internal/db/sqlcgen"
)

// refreshMargin is how long before its expiry an access token is renewed.
const refreshMargin = 5 * time.Minute

// FinishDeletions is the second phase of the deletion. For each account that waits (state
// deleting) it does the following, and goes on with the next account when one fails:
//
//   - It skips the account while connections remain, so the worker is still removing copies, unless
//     DeletionDeadline has passed since the first phase.
//   - It stops the push channels of the grants, best effort: a channel expires by itself.
//   - It revokes the tokens of the grants whose connector implements connector.Revoker. It revokes
//     again on every call, which is harmless: a token that is revoked already counts as revoked.
//     While a revocation fails, it skips the account, unless the deadline has passed.
//   - It deletes the rows in one transaction. After the deadline that includes copies that are
//     left: their events stay in the target calendar.
//
// An account that another replica finished meanwhile counts as done. It makes calls to providers
// outside of any transaction. It needs Credentials and Connectors.
func (s *Service) FinishDeletions(ctx context.Context) error {
	if s.Credentials == nil {
		return errors.New("account: finishing deletions needs the credential store")
	}
	rows, err := sqlcgen.New(s.Pool).ListDeletingAccounts(ctx, finishBatch)
	if err != nil {
		return fmt.Errorf("list accounts that wait for their deletion: %w", err)
	}
	var errs []error
	for _, row := range rows {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		if err := s.finishOne(ctx, row.ID, row.DeletionRequestedAt); err != nil {
			errs = append(errs, fmt.Errorf("account %s: %w", row.ID, err))
		}
	}
	return errors.Join(errs...)
}

func (s *Service) finishOne(ctx context.Context, accountID uuid.UUID, requestedAt time.Time) error {
	overdue := !s.now().Before(requestedAt.Add(DeletionDeadline))
	org, err := sqlcgen.New(s.Pool).GetPersonalOrganizationOfAccount(ctx, accountID)
	hasOrg := err == nil
	if err != nil && !db.IsNoRows(err) {
		return fmt.Errorf("read organization: %w", err)
	}
	notRevoked := 0
	if hasOrg {
		var connections int64
		var grants []sqlcgen.CalendarGrant
		var channels []sqlcgen.ListPushChannelsOfOrganizationRow
		err := db.InOrgTx(ctx, s.Pool, org.ID, func(q *sqlcgen.Queries) error {
			var err error
			if connections, err = q.CountDeletionConnections(ctx, org.ID); err != nil {
				return fmt.Errorf("count connections: %w", err)
			}
			if grants, err = q.ListGrants(ctx, org.ID); err != nil {
				return fmt.Errorf("list grants: %w", err)
			}
			if channels, err = q.ListPushChannelsOfOrganization(ctx, org.ID); err != nil {
				return fmt.Errorf("list push channels: %w", err)
			}
			return nil
		})
		if err != nil {
			return err
		}
		if connections > 0 && !overdue {
			return nil
		}
		s.stopChannels(ctx, org.ID, grants, channels)
		notRevoked = s.revokeGrants(ctx, org.ID, grants)
		if notRevoked > 0 && !overdue {
			return nil
		}
	}
	mode := modeFinish
	if overdue {
		mode = modeForce
	}
	var r deleteResult
	for attempt := 1; attempt <= deleteAttempts; attempt++ {
		r, err = s.deleteOnce(ctx, accountID, mode)
		if err == nil || !isRetryable(err) {
			break
		}
	}
	switch {
	case errors.Is(err, ErrNotFound):
		return nil
	case errors.Is(err, errNotYet):
		return nil
	case err != nil:
		return err
	}
	s.logger().InfoContext(ctx, "account deleted", "account_id", accountID, "organization_id", r.orgID,
		"ended_shares", r.ended, "copies_left", r.copiesLeft, "grants_not_revoked", notRevoked)
	return nil
}

// usable returns the credential of a grant with an access token that is good for a while. The bool
// is false for a grant that has nothing to revoke: it is gone, or the person has to connect it
// again, so the provider has dropped the token already.
func (s *Service) usable(ctx context.Context, org uuid.UUID, grant sqlcgen.CalendarGrant, conn any) (connector.Credential, bool, error) {
	cred, err := s.Credentials.Credential(ctx, org, grant.ID)
	switch {
	case errors.Is(err, calendar.ErrNotFound), errors.Is(err, calendar.ErrGrantNeedsAttention):
		return connector.Credential{}, false, nil
	case err != nil:
		return connector.Credential{}, false, err
	}
	if auth, ok := conn.(connector.Authorizer); ok && !cred.Expiry.After(s.now().Add(refreshMargin)) {
		cred, err = s.Credentials.RefreshCredential(ctx, org, grant.ID, cred, auth.Refresh)
		switch {
		case errors.Is(err, calendar.ErrNotFound), errors.Is(err, calendar.ErrGrantNeedsAttention), connector.CodeOf(err) == connector.CodeReauthorize:
			return connector.Credential{}, false, nil
		case err != nil:
			return connector.Credential{}, false, err
		}
	}
	return cred, true, nil
}

// stopChannels stops the push channels at the provider. A failure is logged and does not stop
// the deletion.
func (s *Service) stopChannels(ctx context.Context, org uuid.UUID, grants []sqlcgen.CalendarGrant, channels []sqlcgen.ListPushChannelsOfOrganizationRow) {
	byID := map[uuid.UUID]sqlcgen.CalendarGrant{}
	for _, g := range grants {
		byID[g.ID] = g
	}
	for _, ch := range channels {
		grant, ok := byID[ch.GrantID]
		if !ok {
			continue
		}
		w, ok := s.Connectors[grant.Provider].(connector.Watcher)
		if !ok {
			continue
		}
		cred, ok, err := s.usable(ctx, org, grant, s.Connectors[grant.Provider])
		if err == nil && ok {
			err = w.StopChannel(ctx, cred, ch.ID.String(), ch.ProviderResourceID)
		}
		if err != nil {
			s.logger().WarnContext(ctx, "push channel not stopped", "channel_id", ch.ID, "grant_id", grant.ID, "code", codeOf(err))
		}
	}
}

// revokeGrants revokes the tokens of the grants and returns how many could not be revoked. A
// provider without a revoke call has nothing to do here: the person removes the access there.
func (s *Service) revokeGrants(ctx context.Context, org uuid.UUID, grants []sqlcgen.CalendarGrant) int {
	failed := 0
	for _, grant := range grants {
		conn, configured := s.Connectors[grant.Provider]
		if !configured {
			s.logger().WarnContext(ctx, "grant not revoked", "grant_id", grant.ID, "code", connector.CodeUnavailable)
			failed++
			continue
		}
		r, ok := conn.(connector.Revoker)
		if !ok {
			continue
		}
		if grant.Provider == "google" {
			var shared bool
			err := db.InOrgTx(ctx, s.Pool, org, func(q *sqlcgen.Queries) error {
				var err error
				shared, err = q.GrantUsedElsewhere(ctx, grant.ID)
				return err
			})
			if err != nil {
				s.logger().WarnContext(ctx, "grant not revoked", "grant_id", grant.ID, "code", codeOf(err))
				failed++
				continue
			}
			if shared {
				s.logger().InfoContext(ctx, "grant not revoked", "grant_id", grant.ID, "code", "used_elsewhere")
				continue
			}
		}
		cred, ok, err := s.usable(ctx, org, grant, nil)
		if err == nil && ok {
			err = r.Revoke(ctx, cred)
		}
		if err != nil {
			s.logger().WarnContext(ctx, "grant not revoked", "grant_id", grant.ID, "code", codeOf(err))
			failed++
		}
	}
	return failed
}

// codeOf is the code of a provider error, credential_unreadable for a credential that does not
// open, and unavailable for anything else. It never holds the text of an error.
func codeOf(err error) string {
	if c := connector.CodeOf(err); c != "" {
		return string(c)
	}
	if errors.Is(err, calendar.ErrCredentialUnreadable) {
		return "credential_unreadable"
	}
	return string(connector.CodeUnavailable)
}
