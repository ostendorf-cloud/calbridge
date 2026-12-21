// SPDX-License-Identifier: Elastic-2.0

package signin

import (
	"context"
	"fmt"

	"github.com/google/uuid"

	"github.com/ostendorf-cloud/calbridge/internal/db/sqlcgen"
)

// UpdateProfile changes the display name and the language of an account. A nil field stays as
// it is. The caller checks the values.
func (s *Service) UpdateProfile(ctx context.Context, accountID uuid.UUID, displayName, locale *string) (Account, error) {
	row, err := sqlcgen.New(s.Pool).UpdateAccountProfile(ctx, sqlcgen.UpdateAccountProfileParams{
		ID: accountID, DisplayName: displayName, Locale: locale, Now: s.now(),
	})
	if err != nil {
		return Account{}, fmt.Errorf("update account: %w", err)
	}
	return Account{ID: row.ID, DisplayName: row.DisplayName, Locale: row.Locale}, nil
}
