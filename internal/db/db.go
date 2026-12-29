// SPDX-License-Identifier: Elastic-2.0

// Package db opens the connection pool of PostgreSQL and applies the migrations.
package db

import (
	"context"
	"database/sql"
	"embed"
	"errors"
	"fmt"
	"io/fs"
	"log/slog"

	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/jackc/pgx/v5/stdlib"
	"github.com/pressly/goose/v3"
	"github.com/pressly/goose/v3/lock"

	"github.com/ostendorf-cloud/calbridge/internal/dbwait"
)

// The directory holds the SQL files. The older ones start with a running number,
// new ones with a UTC timestamp: YYYYMMDDHHMMSS_name.sql.
//
//go:embed migrations
var migrationFiles embed.FS

// Option changes how Connect and Migrate reach the database.
type Option func(*dbwait.Wait)

// WithWait makes Connect and Migrate retry the first ping.
func WithWait(w dbwait.Wait) Option { return func(o *dbwait.Wait) { *o = w } }

// Connect opens a pool and checks that the database answers. The URL is a
// secret. pgx hides the password in its errors.
func Connect(ctx context.Context, url string, opts ...Option) (*pgxpool.Pool, error) {
	var wait dbwait.Wait
	for _, o := range opts {
		o(&wait)
	}
	cfg, err := pgxpool.ParseConfig(url)
	if err != nil {
		return nil, fmt.Errorf("parse database URL: %w", err)
	}
	pool, err := pgxpool.NewWithConfig(ctx, cfg)
	if err != nil {
		return nil, fmt.Errorf("open database pool: %w", err)
	}
	if err := dbwait.For(ctx, pool.Ping, wait); err != nil {
		pool.Close()
		return nil, fmt.Errorf("ping database: %w", err)
	}
	return pool, nil
}

// Migrate applies every migration that is not applied yet. Two processes
// that migrate at once take turns through an advisory lock.
func Migrate(ctx context.Context, url string, logger *slog.Logger, opts ...Option) error {
	return migrate(ctx, url, logger, false, opts...)
}

// Install prepares an upgrade without importing any existing installation.
// Only the job which actually applied public version one can initialize a fresh database.
func Install(ctx context.Context, url string, logger *slog.Logger, opts ...Option) error {
	return migrate(ctx, url, logger, true, opts...)
}

func migrate(ctx context.Context, url string, logger *slog.Logger, install bool, opts ...Option) error {
	var wait dbwait.Wait
	for _, o := range opts {
		o(&wait)
	}
	cfg, err := pgxpool.ParseConfig(url)
	if err != nil {
		return fmt.Errorf("parse database URL: %w", err)
	}
	conn := sql.OpenDB(stdlib.GetConnector(*cfg.ConnConfig))
	defer func() { _ = conn.Close() }()

	if err := dbwait.For(ctx, conn.PingContext, wait); err != nil {
		return fmt.Errorf("ping database: %w", err)
	}

	files, err := fs.Sub(migrationFiles, "migrations")
	if err != nil {
		return fmt.Errorf("open embedded migrations: %w", err)
	}
	locker, err := lock.NewPostgresSessionLocker()
	if err != nil {
		return fmt.Errorf("create migration lock: %w", err)
	}
	// Branches merge in another order than their versions, so a database can
	// have a higher version than a migration that is new to it.
	provider, err := goose.NewProvider(goose.DialectPostgres, conn, files, goose.WithSessionLocker(locker),
		goose.WithAllowOutofOrder(true))
	if errors.Is(err, goose.ErrNoMigrations) {
		logger.InfoContext(ctx, "migrations done", "applied", 0)
		return nil
	}
	if err != nil {
		return fmt.Errorf("create migration provider: %w", err)
	}
	results, err := provider.Up(ctx)
	if err != nil {
		return fmt.Errorf("apply migrations: %w", err)
	}
	fresh := false
	for _, r := range results {
		fresh = fresh || r.Source.Version == 1
		logger.InfoContext(ctx, "migration applied", "version", r.Source.Version, "file", r.Source.Path,
			"duration_ms", r.Duration.Milliseconds())
	}
	if err := prepareAccounts(ctx, conn, cfg); err != nil {
		return err
	}
	if install && fresh {
		return ImportAccounts(ctx, url, "")
	}
	logger.InfoContext(ctx, "migrations done", "applied", len(results))
	return nil
}

// Migrations returns the embedded migration files, for a test that moves down and up again.
func Migrations() (fs.FS, error) {
	files, err := fs.Sub(migrationFiles, "migrations")
	if err != nil {
		return nil, fmt.Errorf("open embedded migrations: %w", err)
	}
	return files, nil
}
