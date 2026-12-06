// Copyright 2026 Simon Ostendorf
// SPDX-License-Identifier: Elastic-2.0

package auth_test

import (
	"errors"
	"testing"

	"github.com/ostendorf-cloud/govue/account"

	"github.com/ostendorf-cloud/calbridge/internal/auth"
	"github.com/ostendorf-cloud/calbridge/internal/storage/storagetest"
)

// TestAccountStoreFindsOnlyActiveAccounts: the account page checks a
// password through this lookup, so a disabled or unknown account must
// look the same and never reach a password check.
func TestAccountStoreFindsOnlyActiveAccounts(t *testing.T) {
	t.Parallel()

	ctx := t.Context()
	store := storagetest.NewStore()
	accounts := auth.NewAccountStore(store)

	user := createUser(ctx, t, store, "person@example.com")

	hash := "a-stored-hash"
	user.PasswordHash = &hash
	store.SetUser(user)

	rec, err := accounts.FindByLogin(ctx, "person@example.com")
	if err != nil {
		t.Fatalf("FindByLogin() error = %v", err)
	}

	if rec.ID != user.ID.String() || rec.Login != user.Email || rec.PasswordHash != hash {
		t.Fatalf("record = %+v, want the account with its hash", rec)
	}

	if _, err := accounts.FindByLogin(ctx, "nobody@example.com"); !errors.Is(err, account.ErrNotFound) {
		t.Fatalf("unknown account error = %v, want account.ErrNotFound", err)
	}

	disableAccount(t, store, user.ID)

	if _, err := accounts.FindByLogin(ctx, "person@example.com"); !errors.Is(err, account.ErrNotFound) {
		t.Fatalf("disabled account error = %v, want account.ErrNotFound", err)
	}
}

// TestAccountStoreRefusesEveryWrite: Local owns every account write.
func TestAccountStoreRefusesEveryWrite(t *testing.T) {
	t.Parallel()

	ctx := t.Context()
	accounts := auth.NewAccountStore(storagetest.NewStore())

	writes := map[string]error{
		"Create": func() error {
			_, err := accounts.Create(ctx, account.Record{Login: "person@example.com"})

			return err
		}(),
		"AdvanceTOTPCounter": accounts.AdvanceTOTPCounter(ctx, "id", 1),
		"ConfirmTOTP":        accounts.ConfirmTOTP(ctx, "id", "secret", 1),
		"ReplaceTOTPSecret":  accounts.ReplaceTOTPSecret(ctx, "id", "secret"),
		"SetPasswordHash":    accounts.SetPasswordHash(ctx, "id", "old", "new"),
	}

	for name, err := range writes {
		if err == nil {
			t.Errorf("%s() error = nil, want a refusal", name)
		}
	}
}
