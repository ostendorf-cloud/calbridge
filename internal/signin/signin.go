// SPDX-License-Identifier: Elastic-2.0

// Package signin integrates shared accounts with calbridge organizations.
package signin

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	accounts "github.com/ostendorf-cloud/accounts-go"

	"github.com/ostendorf-cloud/calbridge/internal/db"
	"github.com/ostendorf-cloud/calbridge/internal/db/sqlcgen"
)

// ErrUnauthenticated reports a missing or unusable session.
var ErrUnauthenticated = errors.New("signin: no valid session")

// Account holds the application context of an admitted person.
type Account struct {
	ID          uuid.UUID
	DisplayName string
	Locale      string
}

// Service keeps sign-ins and sessions.
type Service struct {
	Policy *pgxpool.Pool
	Shared *accounts.Service
	Pool   *pgxpool.Pool
}

func (s *Service) now() time.Time { return time.Now().UTC() }
func (s *Service) auditIdentity(ctx context.Context, tx pgx.Tx, accountID, identityID uuid.UUID, action string) error {
	q := sqlcgen.New(tx)
	org, err := q.GetPersonalOrganizationOfAccount(ctx, accountID)
	if err != nil {
		return fmt.Errorf("read personal organization: %w", err)
	}
	if err := db.SetOrganization(ctx, tx, org.ID); err != nil {
		return err
	}
	id, err := uuid.NewV7()
	if err != nil {
		return fmt.Errorf("make id: %w", err)
	}
	if err := q.InsertAuditEvent(ctx, sqlcgen.InsertAuditEventParams{
		ID: id, OrganizationID: org.ID, ActorAccountID: &accountID, Action: action,
		SubjectType: "identity", SubjectID: identityID, At: s.now(),
	}); err != nil {
		return fmt.Errorf("write audit entry: %w", err)
	}
	return nil
}

// Authenticate resolves a shared session and requires the personal membership.
func (s *Service) Authenticate(ctx context.Context, token string) (Account, error) {
	a, err := s.Shared.Current(ctx, token)
	if errors.Is(err, accounts.ErrUnauthorized) || errors.Is(err, accounts.ErrForbidden) {
		return Account{}, ErrUnauthenticated
	}
	if err != nil {
		return Account{}, fmt.Errorf("resolve account session: %w", err)
	}
	return applicationAccount(ctx, s.Pool, a.ID, false)
}

// Resolve membership under the same row security policy as calendar requests.
// During invitation redemption the new account is not committed yet.
func applicationAccount(ctx context.Context, pool *pgxpool.Pool, id uuid.UUID, allowNew bool) (Account, error) {
	var acc Account
	err := db.InReadTx(ctx, pool, func(tx pgx.Tx) error {
		q := sqlcgen.New(tx)
		person, err := q.GetAccount(ctx, id)
		if allowNew && db.IsNoRows(err) {
			var exists bool
			if err := tx.QueryRow(ctx, `SELECT EXISTS (SELECT FROM accounts_go.accounts WHERE id=$1)`, id).Scan(&exists); err != nil {
				return fmt.Errorf("check shared account: %w", err)
			}
			if !exists {
				return nil
			}
			return ErrUnauthenticated
		}
		if err != nil {
			return fmt.Errorf("read account: %w", err)
		}
		if person.State != "active" {
			return ErrUnauthenticated
		}
		org, err := q.GetPersonalOrganizationOfAccount(ctx, id)
		if err != nil {
			return fmt.Errorf("read personal organization: %w", err)
		}
		if err := db.SetOrganization(ctx, tx, org.ID); err != nil {
			return err
		}
		acc.ID, acc.Locale = id, person.Locale
		if err := tx.QueryRow(ctx, `SELECT coalesce(p.display_name,'') FROM public.organization_members m
 LEFT JOIN accounts_go.account_profiles p ON p.account_id=m.account_id
 WHERE m.organization_id=$1 AND m.account_id=$2 AND m.role='owner'`, org.ID, id).Scan(&acc.DisplayName); err != nil {
			return fmt.Errorf("read personal membership: %w", err)
		}
		return nil
	})
	if db.IsNoRows(err) {
		return Account{}, ErrUnauthenticated
	}
	if err != nil {
		return Account{}, fmt.Errorf("read account context: %w", err)
	}
	return acc, nil
}

// PersonalOrganizationID returns the ID of the personal organization of an account.
func (s *Service) PersonalOrganizationID(ctx context.Context, accountID uuid.UUID) (uuid.UUID, error) {
	row, err := sqlcgen.New(s.Pool).GetPersonalOrganizationOfAccount(ctx, accountID)
	if err != nil {
		return uuid.Nil, fmt.Errorf("read personal organization: %w", err)
	}
	return row.ID, nil
}
