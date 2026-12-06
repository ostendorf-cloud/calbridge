// Copyright 2026 Simon Ostendorf
// SPDX-License-Identifier: Elastic-2.0

package postgres

import (
	"context"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/ostendorf-cloud/calbridge/internal/storage"
	"github.com/ostendorf-cloud/calbridge/internal/storage/postgres/sqlcgen"
)

// apiTokenRepository satisfies storage.APITokenRepository. Create, List
// and Revoke require a context storage.UserScope.WithUser produced; see
// txFromContext. FindByHash runs against the pool: a request carries a
// token and no user, so no scope exists yet. It goes through
// api_tokens_find_by_hash, a SECURITY DEFINER function; see
// db/migrations.
type apiTokenRepository struct {
	pool *pgxpool.Pool
}

// Create implements storage.APITokenRepository.
func (r *apiTokenRepository) Create(
	ctx context.Context, token storage.APIToken, hash []byte,
) (storage.APIToken, error) {
	tx, err := txFromContext(ctx)
	if err != nil {
		return storage.APIToken{}, err
	}

	row, err := sqlcgen.New(tx).CreateAPIToken(ctx, sqlcgen.CreateAPITokenParams{
		UserID:    token.UserID,
		Name:      token.Name,
		Scope:     string(token.Scope),
		TokenHash: hash,
		ExpiresAt: toTimestamptz(token.ExpiresAt),
	})
	if err != nil {
		return storage.APIToken{}, mapWriteError(err)
	}

	return apiTokenFromRow(row), nil
}

// CreateWithinLimit implements storage.APITokenRepository. A row lock on
// the user makes the count and the insert one unit per user: a second
// call of the same user waits for the first to commit and then counts
// its token.
func (r *apiTokenRepository) CreateWithinLimit(
	ctx context.Context, token storage.APIToken, hash []byte, limit int, at time.Time,
) (storage.APIToken, error) {
	tx, err := txFromContext(ctx)
	if err != nil {
		return storage.APIToken{}, err
	}

	queries := sqlcgen.New(tx)

	if _, err := queries.LockUserForTokens(ctx); err != nil {
		return storage.APIToken{}, mapReadError(err)
	}

	live, err := queries.CountLiveAPITokens(ctx, toTimestamptz(at))
	if err != nil {
		return storage.APIToken{}, mapReadError(err)
	}

	if live >= int64(limit) {
		return storage.APIToken{}, storage.ErrLimitReached
	}

	return r.Create(ctx, token, hash)
}

// List implements storage.APITokenRepository.
func (r *apiTokenRepository) List(ctx context.Context) ([]storage.APIToken, error) {
	tx, err := txFromContext(ctx)
	if err != nil {
		return nil, err
	}

	rows, err := sqlcgen.New(tx).ListAPITokens(ctx)
	if err != nil {
		return nil, mapReadError(err)
	}

	tokens := make([]storage.APIToken, len(rows))
	for i, row := range rows {
		tokens[i] = apiTokenFromRow(sqlcgen.CreateAPITokenRow(row))
	}

	return tokens, nil
}

// Revoke implements storage.APITokenRepository.
func (r *apiTokenRepository) Revoke(ctx context.Context, id uuid.UUID, at time.Time) (storage.APIToken, error) {
	tx, err := txFromContext(ctx)
	if err != nil {
		return storage.APIToken{}, err
	}

	row, err := sqlcgen.New(tx).RevokeAPIToken(ctx, sqlcgen.RevokeAPITokenParams{
		ID:        id,
		RevokedAt: toTimestamptz(at),
	})
	if err != nil {
		return storage.APIToken{}, mapWriteError(err)
	}

	return apiTokenFromRow(sqlcgen.CreateAPITokenRow(row)), nil
}

// FindByHash implements storage.APITokenRepository.
func (r *apiTokenRepository) FindByHash(ctx context.Context, hash []byte) (storage.APIToken, error) {
	row, err := sqlcgen.New(r.pool).GetAPITokenByHash(ctx, hash)
	if err != nil {
		return storage.APIToken{}, mapReadError(err)
	}

	return apiTokenFromRow(sqlcgen.CreateAPITokenRow(row)), nil
}

func apiTokenFromRow(row sqlcgen.CreateAPITokenRow) storage.APIToken {
	token := storage.APIToken{
		ID:        row.ID,
		UserID:    row.UserID,
		Name:      row.Name,
		Scope:     storage.APITokenScope(row.Scope),
		ExpiresAt: timeFromTimestamptz(row.ExpiresAt),
		CreatedAt: timeFromTimestamptz(row.CreatedAt),
	}

	if row.RevokedAt.Valid {
		revokedAt := timeFromTimestamptz(row.RevokedAt)
		token.RevokedAt = &revokedAt
	}

	return token
}
