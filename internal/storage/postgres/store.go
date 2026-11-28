// Copyright 2026 Simon Ostendorf
// SPDX-License-Identifier: Elastic-2.0

// Package postgres is the only implementation of the repository
// interfaces internal/storage defines. Nothing outside this package
// imports pgx or the generated sqlc code directly.
package postgres

import (
	"context"
	"fmt"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/ostendorf-cloud/calbridge/internal/storage"
	"github.com/ostendorf-cloud/calbridge/internal/storage/postgres/sqlcgen"
)

// Store wires a connection pool, an encryptor and the user-scoping
// mechanism into every repository. Store satisfies storage.UserScope
// itself; its named methods return the repository interfaces.
type Store struct {
	pool      *pgxpool.Pool
	encryptor *encryptor
}

// NewPool opens a pgxpool.Pool against connString and verifies it can
// reach the database before returning. ctx bounds only this initial
// connection attempt, not the pool's later lifetime.
//
// connString is expected to already be a fully formed connection string.
// cmd/calbridge's production path does not call this: see
// NewPoolWithCredentials for why a single string embedding the real
// database password is never constructed there. NewPool remains for
// callers, today only tests, that already have a complete, non-secret
// connection string (a fixed, documented-fake test password) to pass.
func NewPool(ctx context.Context, connString string) (*pgxpool.Pool, error) {
	pool, err := pgxpool.New(ctx, connString)
	if err != nil {
		return nil, fmt.Errorf("open pool: %w", err)
	}

	if err := pool.Ping(ctx); err != nil {
		pool.Close()

		return nil, fmt.Errorf("ping: %w", err)
	}

	return pool, nil
}

// NewPoolWithCredentials opens a pool the same way NewPool does, but
// never constructs a single string embedding the password: user and
// password are set directly on the parsed pgxpool.Config's ConnConfig, so
// no error path that might echo the connection string (pgx's own
// redaction is documented as best-effort, not something to rely on) can
// ever carry the real secret. This is the production call path
// (internal/config's real secret); NewPool's existing test callers use a
// fixed, documented-fake test password and don't need this.
func NewPoolWithCredentials(ctx context.Context, databaseURL, user, password string) (*pgxpool.Pool, error) {
	cfg, err := pgxpool.ParseConfig(databaseURL)
	if err != nil {
		return nil, fmt.Errorf("parse pool config: %w", err)
	}

	cfg.ConnConfig.User = user
	cfg.ConnConfig.Password = password

	pool, err := pgxpool.NewWithConfig(ctx, cfg)
	if err != nil {
		return nil, fmt.Errorf("open pool: %w", err)
	}

	if err := pool.Ping(ctx); err != nil {
		pool.Close()

		return nil, fmt.Errorf("ping: %w", err)
	}

	return pool, nil
}

// NewStore wires an already-open pool and an encryption key into a
// Store. Most callers reach this through NewPool or
// NewPoolWithCredentials; a test that shares one pool across several
// stores, or across a restricted and an administrative role, calls it
// directly. key is the raw encryption key connections.credentials and
// event_mapping.encrypted_details are encrypted and decrypted with; see
// newEncryptor for its length requirement.
func NewStore(pool *pgxpool.Pool, key []byte) (*Store, error) {
	enc, err := newEncryptor(key)
	if err != nil {
		return nil, fmt.Errorf("storage: %w", err)
	}

	return &Store{pool: pool, encryptor: enc}, nil
}

// Close releases the underlying pool.
func (s *Store) Close() {
	s.pool.Close()
}

// Users returns the user repository. FindByEmail is not user-scoped;
// FindByID and Update require a context WithUser produced, like every
// other repository, and Create scopes a transaction of its own to the
// user it creates; see storage.UserRepository.
func (s *Store) Users() storage.UserRepository {
	return &userRepository{pool: s.pool, scope: s}
}

// Identities returns the identity repository. Every method on it except
// FindByProviderSubject requires a context WithUser produced; see
// storage.IdentityRepository.
func (s *Store) Identities() storage.IdentityRepository {
	return &identityRepository{pool: s.pool}
}

// Connections returns the connection repository. Every method on it
// requires a context WithUser produced; see storage.ConnectionRepository.
func (s *Store) Connections() storage.ConnectionRepository {
	return &connectionRepository{encryptor: s.encryptor}
}

// Calendars returns the calendar repository. Every method on it requires
// a context WithUser produced; see storage.CalendarRepository.
func (s *Store) Calendars() storage.CalendarRepository {
	return &calendarRepository{}
}

// Edges returns the edge repository. Every method on it requires a
// context WithUser produced; see storage.EdgeRepository.
func (s *Store) Edges() storage.EdgeRepository {
	return &edgeRepository{}
}

// CalendarGrants returns the calendar grant repository. Every method on
// it requires a context WithUser produced; see
// storage.CalendarGrantRepository.
func (s *Store) CalendarGrants() storage.CalendarGrantRepository {
	return &calendarGrantRepository{}
}

// Sharing returns the sharing repository: the reads that cross from one
// user to another. ListCalendarsSharedWithMe and ListGrantCounterparties
// require a context WithUser produced; FindUserIDByEmail deliberately
// does not. See storage.SharingRepository.
func (s *Store) Sharing() storage.SharingRepository {
	return &sharingRepository{pool: s.pool}
}

// APITokens returns the API token repository. Create, List and Revoke
// require a context WithUser produced. FindByHash deliberately does not;
// see storage.APITokenRepository.
func (s *Store) APITokens() storage.APITokenRepository {
	return &apiTokenRepository{pool: s.pool}
}

// MCPAudit returns the MCP audit log repository. Every method on it
// requires a context WithUser produced; see storage.MCPAuditRepository.
func (s *Store) MCPAudit() storage.MCPAuditRepository {
	return &mcpAuditRepository{}
}

// EventMappings returns the event mapping repository. Every method on it
// requires a context WithUser produced; see
// storage.EventMappingRepository.
func (s *Store) EventMappings() storage.EventMappingRepository {
	return &eventMappingRepository{encryptor: s.encryptor}
}

// ListEdgeOwners returns the id of every user who owns at least one edge.
// It runs outside any user scope, through edge_owners, a SECURITY DEFINER
// function that returns ids and nothing else; see db/migrations. It is
// what lets a scheduled pass learn whose edges to run before it can scope
// to any of them.
func (s *Store) ListEdgeOwners(ctx context.Context) ([]uuid.UUID, error) {
	ids, err := sqlcgen.New(s.pool).ListEdgeOwners(ctx)
	if err != nil {
		return nil, mapReadError(err)
	}

	return ids, nil
}
