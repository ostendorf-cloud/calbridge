// Copyright 2026 Simon Ostendorf
// SPDX-License-Identifier: Elastic-2.0

//go:build integration

package postgres_test

import (
	"context"
	"errors"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/ostendorf-cloud/calbridge/internal/storage"
)

// pgForeignKeyViolation is the SQLSTATE a foreign key refusal carries.
const pgForeignKeyViolation = "23503"

// tokenHash returns a 32 byte value that looks like a SHA-256 digest and
// is unique per call, so two tests never collide on the unique column.
func tokenHash() []byte {
	id := uuid.New()

	return append(id[:], id[:]...)
}

func newTokenUser(ctx context.Context, t *testing.T, store storage.UserRepository, label string) storage.User {
	t.Helper()

	user, err := store.Create(ctx, storage.User{
		Email:  label + "-" + uuid.NewString() + "@example.com",
		Status: storage.UserStatusActive,
	})
	if err != nil {
		t.Fatalf("create the %s user: %v", label, err)
	}

	return user
}

// TestAnAPITokenIsReachableByItsHashAloneAndByItsOwnerOtherwise holds
// down the two ways a token is read. The lookup by hash runs before any
// scope exists, through a SECURITY DEFINER function. Every other method
// is bounded by the scope like every other repository, and a row of
// somebody else answers like a row that does not exist.
func TestAnAPITokenIsReachableByItsHashAloneAndByItsOwnerOtherwise(t *testing.T) {
	adminURL := requireDatabaseURL(t)

	ctx := context.Background()

	adminPool, err := pgxpool.New(ctx, adminURL)
	if err != nil {
		t.Fatalf("open admin pool: %v", err)
	}
	t.Cleanup(adminPool.Close)

	store := restrictedStore(ctx, t, adminPool, adminURL)
	owner := newTokenUser(ctx, t, store.Users(), "owner")
	other := newTokenUser(ctx, t, store.Users(), "other")
	hash := tokenHash()

	var created storage.APIToken

	if err := store.WithUser(ctx, owner.ID, func(ctx context.Context) error {
		var err error

		created, err = store.APITokens().Create(ctx, storage.APIToken{
			UserID:    owner.ID,
			Name:      "a reader",
			Scope:     storage.APITokenScopeRead,
			ExpiresAt: time.Now().UTC().Add(24 * time.Hour),
		}, hash)

		return err
	}); err != nil {
		t.Fatalf("create the token: %v", err)
	}

	t.Run("the lookup by hash needs no scope", func(t *testing.T) {
		found, err := store.APITokens().FindByHash(ctx, hash)
		if err != nil {
			t.Fatalf("FindByHash() error = %v", err)
		}

		if found.ID != created.ID || found.UserID != owner.ID || found.Scope != storage.APITokenScopeRead {
			t.Fatalf("FindByHash() = %+v, want the token created above", found)
		}
	})

	t.Run("an unknown hash is not found", func(t *testing.T) {
		if _, err := store.APITokens().FindByHash(ctx, tokenHash()); !errors.Is(err, storage.ErrNotFound) {
			t.Fatalf("FindByHash() error = %v, want storage.ErrNotFound", err)
		}
	})

	t.Run("another user lists nothing and revokes nothing", func(t *testing.T) {
		if err := store.WithUser(ctx, other.ID, func(ctx context.Context) error {
			tokens, err := store.APITokens().List(ctx)
			if err != nil {
				return err
			}

			if len(tokens) != 0 {
				t.Errorf("List() = %+v, want nothing of somebody else's", tokens)
			}

			if _, err := store.APITokens().Revoke(ctx, created.ID, time.Now().UTC()); !errors.Is(err, storage.ErrNotFound) {
				t.Errorf("Revoke() of a foreign token error = %v, want storage.ErrNotFound", err)
			}

			if _, err := store.APITokens().Revoke(ctx, uuid.New(), time.Now().UTC()); !errors.Is(err, storage.ErrNotFound) {
				t.Errorf("Revoke() of a missing token error = %v, want storage.ErrNotFound", err)
			}

			return nil
		}); err != nil {
			t.Fatalf("scope as the other user: %v", err)
		}
	})

	t.Run("the owner revokes once and the hash still finds the row", func(t *testing.T) {
		revokedAt := time.Now().UTC().Truncate(time.Second)

		if err := store.WithUser(ctx, owner.ID, func(ctx context.Context) error {
			revoked, err := store.APITokens().Revoke(ctx, created.ID, revokedAt)
			if err != nil {
				return err
			}

			if revoked.RevokedAt == nil || !revoked.RevokedAt.Equal(revokedAt) {
				t.Errorf("Revoke() RevokedAt = %v, want %v", revoked.RevokedAt, revokedAt)
			}

			if _, err := store.APITokens().Revoke(ctx, created.ID, revokedAt.Add(time.Hour)); !errors.Is(err, storage.ErrNotFound) {
				t.Errorf("second Revoke() error = %v, want storage.ErrNotFound", err)
			}

			return nil
		}); err != nil {
			t.Fatalf("revoke the token: %v", err)
		}

		found, err := store.APITokens().FindByHash(ctx, hash)
		if err != nil {
			t.Fatalf("FindByHash() after revoke error = %v", err)
		}

		if found.Usable(time.Now().UTC()) {
			t.Errorf("a revoked token reports itself usable: %+v", found)
		}

		if found.RevokedAt == nil || !found.RevokedAt.Equal(revokedAt) {
			t.Errorf("RevokedAt = %v, want the first revocation time %v", found.RevokedAt, revokedAt)
		}
	})

	t.Run("a bad scope or a short hash is refused by the table", func(t *testing.T) {
		if err := store.WithUser(ctx, owner.ID, func(ctx context.Context) error {
			if _, err := store.APITokens().Create(ctx, storage.APIToken{
				UserID: owner.ID, Name: "a name", Scope: "admin", ExpiresAt: time.Now().UTC().Add(time.Hour),
			}, tokenHash()); err == nil {
				t.Error("Create() with an unknown scope succeeded")
			}

			return errors.New("roll back")
		}); err == nil {
			t.Fatal("WithUser returned nil for a rolled back transaction")
		}

		if err := store.WithUser(ctx, owner.ID, func(ctx context.Context) error {
			if _, err := store.APITokens().Create(ctx, storage.APIToken{
				UserID: owner.ID, Name: "a name", Scope: storage.APITokenScopeRead, ExpiresAt: time.Now().UTC().Add(time.Hour),
			}, []byte("short")); err == nil {
				t.Error("Create() with a hash that is not 32 bytes succeeded")
			}

			return errors.New("roll back")
		}); err == nil {
			t.Fatal("WithUser returned nil for a rolled back transaction")
		}
	})
}

// TestMintingHoldsTheLiveTokenCapTogether starts several mints of one
// user at the same moment. CreateWithinLimit counts and inserts in one
// transaction, so exactly the limit succeeds and the rest report
// storage.ErrLimitReached. A revoked token and an expired one do not
// count, and another user's tokens do not either.
func TestMintingHoldsTheLiveTokenCapTogether(t *testing.T) {
	adminURL := requireDatabaseURL(t)

	ctx := context.Background()

	adminPool, err := pgxpool.New(ctx, adminURL)
	if err != nil {
		t.Fatalf("open admin pool: %v", err)
	}
	t.Cleanup(adminPool.Close)

	store := restrictedStore(ctx, t, adminPool, adminURL)
	owner := newTokenUser(ctx, t, store.Users(), "owner")
	other := newTokenUser(ctx, t, store.Users(), "other")

	const (
		limit    = 3
		attempts = 12
	)

	now := time.Now().UTC()

	mint := func(user storage.User, expiresAt time.Time) (storage.APIToken, error) {
		var token storage.APIToken

		err := store.WithUser(ctx, user.ID, func(ctx context.Context) error {
			var err error

			token, err = store.APITokens().CreateWithinLimit(ctx, storage.APIToken{
				UserID:    user.ID,
				Name:      "an agent",
				Scope:     storage.APITokenScopeRead,
				ExpiresAt: expiresAt,
			}, tokenHash(), limit, now)

			return err
		})

		return token, err
	}

	// One expired token and one revoked token sit below the limit and
	// must not count against it.
	if _, err := mint(owner, now.Add(-time.Hour)); err != nil {
		t.Fatalf("store an expired token: %v", err)
	}

	revoked, err := mint(owner, now.Add(time.Hour))
	if err != nil {
		t.Fatalf("store a token to revoke: %v", err)
	}

	if err := store.WithUser(ctx, owner.ID, func(ctx context.Context) error {
		_, err := store.APITokens().Revoke(ctx, revoked.ID, now)

		return err
	}); err != nil {
		t.Fatalf("revoke the token: %v", err)
	}

	// Another user at the limit does not change the owner's count.
	for range limit {
		if _, err := mint(other, now.Add(time.Hour)); err != nil {
			t.Fatalf("store a token of the other user: %v", err)
		}
	}

	results := make(chan error, attempts)

	var wg sync.WaitGroup

	for range attempts {
		wg.Add(1)

		go func() {
			defer wg.Done()

			_, err := mint(owner, now.Add(time.Hour))
			results <- err
		}()
	}

	wg.Wait()
	close(results)

	created, refused := 0, 0

	for err := range results {
		switch {
		case err == nil:
			created++
		case errors.Is(err, storage.ErrLimitReached):
			refused++
		default:
			t.Errorf("CreateWithinLimit() error = %v, want nil or storage.ErrLimitReached", err)
		}
	}

	if created != limit || refused != attempts-limit {
		t.Fatalf("created %d and refused %d, want %d and %d", created, refused, limit, attempts-limit)
	}

	if err := store.WithUser(ctx, owner.ID, func(ctx context.Context) error {
		tokens, err := store.APITokens().List(ctx)
		if err != nil {
			return err
		}

		live := 0

		for _, token := range tokens {
			if token.Usable(now) {
				live++
			}
		}

		if live != limit {
			t.Errorf("%d usable tokens stored, want %d", live, limit)
		}

		return nil
	}); err != nil {
		t.Fatalf("list the tokens: %v", err)
	}
}

// TestTheAuditLogIsAppendOnlyAndTiedToTheUsersOwnToken holds down the
// three properties docs/calbridge-mcp.md states: a row names a token of
// the same user, no role can update a row, and a row rolls back with the
// change it describes.
func TestTheAuditLogIsAppendOnlyAndTiedToTheUsersOwnToken(t *testing.T) {
	adminURL := requireDatabaseURL(t)

	ctx := context.Background()

	adminPool, err := pgxpool.New(ctx, adminURL)
	if err != nil {
		t.Fatalf("open admin pool: %v", err)
	}
	t.Cleanup(adminPool.Close)

	store := restrictedStore(ctx, t, adminPool, adminURL)
	owner := newTokenUser(ctx, t, store.Users(), "owner")
	other := newTokenUser(ctx, t, store.Users(), "other")

	createToken := func(user storage.User) storage.APIToken {
		var token storage.APIToken

		if err := store.WithUser(ctx, user.ID, func(ctx context.Context) error {
			var err error

			token, err = store.APITokens().Create(ctx, storage.APIToken{
				UserID:    user.ID,
				Name:      "an agent",
				Scope:     storage.APITokenScopeWrite,
				ExpiresAt: time.Now().UTC().Add(time.Hour),
			}, tokenHash())

			return err
		}); err != nil {
			t.Fatalf("create the token: %v", err)
		}

		return token
	}

	ownersToken := createToken(owner)
	othersToken := createToken(other)

	subject := uuid.New()

	var recorded storage.MCPAuditEntry

	if err := store.WithUser(ctx, owner.ID, func(ctx context.Context) error {
		var err error

		recorded, err = store.MCPAudit().Record(ctx, storage.MCPAuditEntry{
			UserID:    owner.ID,
			TokenID:   ownersToken.ID,
			Action:    storage.MCPAuditActionCreateGrant,
			SubjectID: subject,
		})

		return err
	}); err != nil {
		t.Fatalf("record an audit entry: %v", err)
	}

	t.Run("the owner reads the row and another user does not", func(t *testing.T) {
		if err := store.WithUser(ctx, owner.ID, func(ctx context.Context) error {
			entries, err := store.MCPAudit().List(ctx)
			if err != nil {
				return err
			}

			if len(entries) != 1 || entries[0].ID != recorded.ID || entries[0].TokenID != ownersToken.ID ||
				entries[0].Action != storage.MCPAuditActionCreateGrant || entries[0].SubjectID != subject {
				t.Errorf("List() = %+v, want the recorded entry", entries)
			}

			return nil
		}); err != nil {
			t.Fatalf("list as the owner: %v", err)
		}

		if err := store.WithUser(ctx, other.ID, func(ctx context.Context) error {
			entries, err := store.MCPAudit().List(ctx)
			if err != nil {
				return err
			}

			if len(entries) != 0 {
				t.Errorf("List() = %+v, want nothing of somebody else's", entries)
			}

			return nil
		}); err != nil {
			t.Fatalf("list as the other user: %v", err)
		}
	})

	t.Run("a row cannot name another user's token", func(t *testing.T) {
		err := store.WithUser(ctx, owner.ID, func(ctx context.Context) error {
			_, err := store.MCPAudit().Record(ctx, storage.MCPAuditEntry{
				UserID:    owner.ID,
				TokenID:   othersToken.ID,
				Action:    storage.MCPAuditActionCreateEdge,
				SubjectID: uuid.New(),
			})

			return err
		})

		var pgErr *pgconn.PgError
		if !errors.As(err, &pgErr) || pgErr.Code != pgForeignKeyViolation {
			t.Fatalf("Record() with a foreign token error = %v, want SQLSTATE %s", err, pgForeignKeyViolation)
		}
	})

	t.Run("an update is refused for a role that holds every privilege", func(t *testing.T) {
		// The admin connection is a superuser and holds UPDATE, so the
		// only thing that can refuse here is the trigger.
		_, err := adminPool.Exec(ctx, `UPDATE mcp_audit_log SET action = 'update_edge' WHERE id = $1`, recorded.ID)

		var pgErr *pgconn.PgError
		if !errors.As(err, &pgErr) {
			t.Fatalf("UPDATE error = %v, want a Postgres error", err)
		}

		if pgErr.Code != pgInsufficientPrivilege || !strings.Contains(pgErr.Message, "append-only") {
			t.Fatalf("UPDATE refused with SQLSTATE %s (%q), want %s from the append-only trigger",
				pgErr.Code, pgErr.Message, pgInsufficientPrivilege)
		}
	})

	t.Run("a row rolls back with the change it describes", func(t *testing.T) {
		rollback := errors.New("the change failed after the audit row")

		err := store.WithUser(ctx, owner.ID, func(ctx context.Context) error {
			if _, err := store.MCPAudit().Record(ctx, storage.MCPAuditEntry{
				UserID:    owner.ID,
				TokenID:   ownersToken.ID,
				Action:    storage.MCPAuditActionUpdateEdge,
				SubjectID: uuid.New(),
			}); err != nil {
				return err
			}

			return rollback
		})
		if !errors.Is(err, rollback) {
			t.Fatalf("WithUser error = %v, want the failure the function returned", err)
		}

		var count int
		if err := adminPool.QueryRow(ctx,
			`SELECT count(*) FROM mcp_audit_log WHERE user_id = $1`, owner.ID).Scan(&count); err != nil {
			t.Fatalf("count the audit rows: %v", err)
		}

		if count != 1 {
			t.Fatalf("audit rows after a rolled back change = %d, want only the one committed earlier", count)
		}
	})
}
