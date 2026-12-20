// SPDX-License-Identifier: Elastic-2.0

package db

import (
	"context"
	"errors"
	"fmt"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/ostendorf-cloud/calbridge/internal/db/sqlcgen"
)

// InTx runs fn in one transaction. It commits when fn returns nil and rolls
// back otherwise.
func InTx(ctx context.Context, pool *pgxpool.Pool, fn func(q *sqlcgen.Queries) error) error {
	return InTxWith(ctx, pool, func(tx pgx.Tx) error { return fn(sqlcgen.New(tx)) })
}

// SetOrganization sets the organization that row-level security checks for the rest of the
// transaction. The setting ends with the transaction, so a pooled connection never keeps it.
func SetOrganization(ctx context.Context, tx pgx.Tx, orgID uuid.UUID) error {
	if _, err := tx.Exec(ctx, "SELECT set_config('app.organization_id', $1, true)", orgID.String()); err != nil {
		return fmt.Errorf("set organization: %w", err)
	}
	return nil
}

// InOrgTx is InTx for work of one organization: it sets the organization first, so the policies
// of the tables match the rows of that organization.
func InOrgTx(ctx context.Context, pool *pgxpool.Pool, orgID uuid.UUID, fn func(q *sqlcgen.Queries) error) error {
	return InTxWith(ctx, pool, func(tx pgx.Tx) error {
		if err := SetOrganization(ctx, tx, orgID); err != nil {
			return err
		}
		return fn(sqlcgen.New(tx))
	})
}

// InTxWith is InTx for a function that needs the transaction itself, for example to call
// SetOrganization once it knows the organization.
func InTxWith(ctx context.Context, pool *pgxpool.Pool, fn func(tx pgx.Tx) error) error {
	tx, err := pool.Begin(ctx)
	if err != nil {
		return fmt.Errorf("begin transaction: %w", err)
	}
	if err := fn(tx); err != nil {
		_ = tx.Rollback(context.WithoutCancel(ctx))
		return err
	}
	if err := tx.Commit(ctx); err != nil {
		return fmt.Errorf("commit transaction: %w", err)
	}
	return nil
}

// IsNoRows reports whether a query found no row.
func IsNoRows(err error) bool { return errors.Is(err, pgx.ErrNoRows) }

// IsUniqueViolation reports whether err breaks the named unique constraint.
func IsUniqueViolation(err error, constraint string) bool {
	var pgErr *pgconn.PgError
	return errors.As(err, &pgErr) && pgErr.Code == "23505" && pgErr.ConstraintName == constraint
}
