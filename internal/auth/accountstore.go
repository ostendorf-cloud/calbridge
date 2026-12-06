// Copyright 2026 Simon Ostendorf
// SPDX-License-Identifier: Elastic-2.0

package auth

import (
	"context"
	"errors"
	"fmt"

	"github.com/ostendorf-cloud/govue/account"

	"github.com/ostendorf-cloud/calbridge/internal/storage"
)

// errAccountStoreReadOnly refuses every write through accountStore.
var errAccountStoreReadOnly = errors.New("auth: the account page store does not write accounts")

// accountStore is govue's account.Store over calbridge's users, for the
// account page alone. The page reads a password hash through it to check
// the current password and to say whether the account has one. Signup,
// login, TOTP and password changes stay in Local, so every write here is
// refused.
type accountStore struct {
	store Store
}

var _ account.Store = (*accountStore)(nil)

// NewAccountStore returns the account.Store the account page's
// account.Service reads through. It never writes.
func NewAccountStore(store Store) account.Store {
	return &accountStore{store: store}
}

// FindByLogin implements account.Store. A missing account and an account
// that is not active both answer account.ErrNotFound, so a disabled
// account never passes a password check. The record carries no TOTP
// secret: the page never reads one.
func (s *accountStore) FindByLogin(ctx context.Context, login string) (account.Record, error) {
	user, err := s.store.Users().FindByEmail(ctx, login)

	switch {
	case errors.Is(err, storage.ErrNotFound):
		return account.Record{}, account.ErrNotFound
	case err != nil:
		return account.Record{}, fmt.Errorf("auth: look up the account: %w", err)
	case user.Status != storage.UserStatusActive:
		return account.Record{}, account.ErrNotFound
	}

	rec := account.Record{ID: user.ID.String(), Login: user.Email}
	if user.PasswordHash != nil {
		rec.PasswordHash = *user.PasswordHash
	}

	return rec, nil
}

// Create implements account.Store and always refuses.
func (s *accountStore) Create(context.Context, account.Record) (account.Record, error) {
	return account.Record{}, errAccountStoreReadOnly
}

// AdvanceTOTPCounter implements account.Store and always refuses.
func (s *accountStore) AdvanceTOTPCounter(context.Context, string, int64) error {
	return errAccountStoreReadOnly
}

// ConfirmTOTP implements account.Store and always refuses.
func (s *accountStore) ConfirmTOTP(context.Context, string, string, int64) error {
	return errAccountStoreReadOnly
}

// ReplaceTOTPSecret implements account.Store and always refuses.
func (s *accountStore) ReplaceTOTPSecret(context.Context, string, string) error {
	return errAccountStoreReadOnly
}

// SetPasswordHash implements account.Store and always refuses.
func (s *accountStore) SetPasswordHash(context.Context, string, string, string) error {
	return errAccountStoreReadOnly
}
