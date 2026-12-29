// SPDX-License-Identifier: Elastic-2.0

// Package legacy creates pre-import data for upgrade and deletion tests.
package legacy

import (
	"context"
	"crypto/sha256"
	"fmt"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/ostendorf-cloud/calbridge/internal/db"
	"github.com/ostendorf-cloud/calbridge/internal/db/sqlcgen"
)

// Redeemed is what a redemption created.
type Redeemed struct {
	AccountID      uuid.UUID
	OrganizationID uuid.UUID
}

// Owner creates a pre-import account with a redeemed invitation.
func Owner(ctx context.Context, pool *pgxpool.Pool, now time.Time, email, displayName, note string) (Redeemed, error) {
	var result Redeemed
	err := db.InPgxTx(ctx, pool, func(tx pgx.Tx) error {
		q := sqlcgen.New(tx)
		invID, err := uuid.NewV7()
		if err != nil {
			return err
		}
		hash := sha256.Sum256(invID[:])
		if _, err = q.InsertInvitation(ctx, sqlcgen.InsertInvitationParams{ID: invID, TokenHash: hash[:], Email: email, Note: note, ExpiresAt: now.Add(time.Hour), Now: now}); err != nil {
			return err
		}
		accountID, err := uuid.NewV7()
		if err != nil {
			return fmt.Errorf("make id: %w", err)
		}
		orgID, err := uuid.NewV7()
		if err != nil {
			return fmt.Errorf("make id: %w", err)
		}
		if _, err := q.InsertAccount(ctx, sqlcgen.InsertAccountParams{
			ID: accountID, DisplayName: displayName, Locale: "en", Now: now,
		}); err != nil {
			return fmt.Errorf("insert account: %w", err)
		}
		if _, err := q.InsertPersonalOrganization(ctx, sqlcgen.InsertPersonalOrganizationParams{
			ID: orgID, Name: displayName, OwnerAccountID: &accountID, Now: now,
		}); err != nil {
			return fmt.Errorf("insert organization: %w", err)
		}
		// The policy of the member table needs the organization, which exists only now.
		if err := db.SetOrganization(ctx, tx, orgID); err != nil {
			return err
		}
		if err := q.InsertOrganizationMember(ctx, sqlcgen.InsertOrganizationMemberParams{
			OrganizationID: orgID, AccountID: accountID, Role: "owner", Now: now,
		}); err != nil {
			return fmt.Errorf("insert membership: %w", err)
		}
		if err := q.MarkInvitationUsed(ctx, sqlcgen.MarkInvitationUsedParams{ID: invID, AccountID: &accountID, Now: now}); err != nil {
			return fmt.Errorf("mark invitation used: %w", err)
		}
		result = Redeemed{AccountID: accountID, OrganizationID: orgID}
		return nil
	})
	return result, err
}
