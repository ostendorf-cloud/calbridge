// SPDX-License-Identifier: Elastic-2.0

package signin

import (
	"context"
	"fmt"

	"github.com/google/uuid"

	"github.com/ostendorf-cloud/calbridge/internal/db/sqlcgen"
)

// UpdateProfile changes the account language when supplied.
func (s *Service) UpdateProfile(ctx context.Context, accountID uuid.UUID, locale *string) (Account, error) {
	row, err := sqlcgen.New(s.Pool).UpdateAccountProfile(ctx, sqlcgen.UpdateAccountProfileParams{
		ID: accountID, Locale: locale, Now: s.now(),
	})
	if err != nil {
		return Account{}, fmt.Errorf("update account: %w", err)
	}
	return Account{ID: row.ID, Locale: row.Locale}, nil
}
