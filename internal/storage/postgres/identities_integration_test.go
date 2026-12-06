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

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/ostendorf-cloud/calbridge/internal/storage"
	"github.com/ostendorf-cloud/calbridge/internal/storage/postgres"
)

// pgCheckViolation is the SQLSTATE a CHECK constraint refusal carries.
const pgCheckViolation = "23514"

func openIdentityStore(ctx context.Context, t *testing.T) (*pgxpool.Pool, *postgres.Store) {
	t.Helper()

	adminURL := requireDatabaseURL(t)

	adminPool, err := pgxpool.New(ctx, adminURL)
	if err != nil {
		t.Fatalf("open admin pool: %v", err)
	}
	t.Cleanup(adminPool.Close)

	return adminPool, restrictedStore(ctx, t, adminPool, adminURL)
}

func countRows(ctx context.Context, t *testing.T, adminPool *pgxpool.Pool, query string, args ...any) int {
	t.Helper()

	var count int
	if err := adminPool.QueryRow(ctx, query, args...).Scan(&count); err != nil {
		t.Fatalf("count rows: %v", err)
	}

	return count
}

// TestRegisterWithIdentityWritesBothRowsOrNeither holds down the
// all-or-nothing sign-up: a refused identity insert leaves no account
// behind that holds the address, and a taken address leaves no identity.
func TestRegisterWithIdentityWritesBothRowsOrNeither(t *testing.T) {
	ctx := context.Background()
	adminPool, store := openIdentityStore(ctx, t)

	email := "register-" + uuid.NewString() + "@example.com"
	subject := "subject-" + uuid.NewString()

	user, identity, err := store.Users().RegisterWithIdentity(ctx, storage.User{
		Email:  email,
		Status: storage.UserStatusActive,
	}, "keycloak", subject)
	if err != nil {
		t.Fatalf("RegisterWithIdentity() error = %v", err)
	}

	if identity.UserID != user.ID || identity.Provider != "keycloak" || identity.Subject != subject {
		t.Fatalf("RegisterWithIdentity() identity = %+v, want it bound to user %s", identity, user.ID)
	}

	// The same subject at the same provider for a new address: the
	// identity insert is refused and the users row must go with it.
	otherEmail := "register-other-" + uuid.NewString() + "@example.com"

	_, _, err = store.Users().RegisterWithIdentity(ctx, storage.User{
		Email:  otherEmail,
		Status: storage.UserStatusActive,
	}, "keycloak", subject)
	if !errors.Is(err, storage.ErrIdentityLinked) {
		t.Fatalf("RegisterWithIdentity() with a linked subject error = %v, want storage.ErrIdentityLinked", err)
	}

	if n := countRows(ctx, t, adminPool, `SELECT count(*) FROM users WHERE email = $1`, otherEmail); n != 0 {
		t.Fatalf("%d users rows hold the address of the refused sign-up, want 0", n)
	}

	// A taken address with a fresh subject: the users insert is refused
	// and no identity is written for it.
	freshSubject := "subject-" + uuid.NewString()

	_, _, err = store.Users().RegisterWithIdentity(ctx, storage.User{
		Email:  email,
		Status: storage.UserStatusActive,
	}, "keycloak", freshSubject)
	if !errors.Is(err, storage.ErrConflict) {
		t.Fatalf("RegisterWithIdentity() with a taken address error = %v, want storage.ErrConflict", err)
	}

	if n := countRows(ctx, t, adminPool, `SELECT count(*) FROM identities WHERE subject = $1`, freshSubject); n != 0 {
		t.Fatalf("%d identities rows hold the subject of the refused sign-up, want 0", n)
	}
}

// TestIdentityProviderNameFollowsTheConfiguredNameRule holds down the
// CHECK that replaced the fixed provider list. It accepts what govue's
// oidc.ValidName accepts and refuses the rest, including the name the
// callback path reserves.
func TestIdentityProviderNameFollowsTheConfiguredNameRule(t *testing.T) {
	ctx := context.Background()
	_, store := openIdentityStore(ctx, t)

	cases := []struct {
		name     string
		provider storage.IdentityProvider
		wantErr  bool
	}{
		{name: "well known name", provider: storage.IdentityProviderGoogle},
		{name: "any lowercase name", provider: "keycloak"},
		{name: "hyphenated name", provider: "corp-idp2"},
		{name: "thirty two characters", provider: storage.IdentityProvider("a" + strings.Repeat("b", 31))},
		{name: "thirty three characters", provider: storage.IdentityProvider("a" + strings.Repeat("b", 32)), wantErr: true},
		{name: "uppercase", provider: "Google", wantErr: true},
		{name: "leading digit", provider: "1idp", wantErr: true},
		{name: "trailing hyphen", provider: "idp-", wantErr: true},
		{name: "double hyphen", provider: "corp--idp", wantErr: true},
		{name: "empty", provider: "", wantErr: true},
		{name: "reserved callback", provider: "callback", wantErr: true},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			_, _, err := store.Users().RegisterWithIdentity(ctx, storage.User{
				Email:  "provider-name-" + uuid.NewString() + "@example.com",
				Status: storage.UserStatusActive,
			}, tc.provider, "subject-"+uuid.NewString())

			if !tc.wantErr {
				if err != nil {
					t.Fatalf("RegisterWithIdentity(%q) error = %v, want it accepted", tc.provider, err)
				}

				return
			}

			var pgErr *pgconn.PgError
			if !errors.As(err, &pgErr) || pgErr.Code != pgCheckViolation {
				t.Fatalf("RegisterWithIdentity(%q) error = %v, want a check violation", tc.provider, err)
			}
		})
	}
}

// TestUnlinkUnlessLastKeepsAWayToSignIn covers the refusals one at a
// time: the last identity of an account without a password stays, an id
// outside the scope is not found, and a password makes the last identity
// removable.
func TestUnlinkUnlessLastKeepsAWayToSignIn(t *testing.T) {
	ctx := context.Background()
	_, store := openIdentityStore(ctx, t)

	lone, loneIdentity, err := store.Users().RegisterWithIdentity(ctx, storage.User{
		Email:  "unlink-lone-" + uuid.NewString() + "@example.com",
		Status: storage.UserStatusActive,
	}, storage.IdentityProviderGoogle, "subject-"+uuid.NewString())
	if err != nil {
		t.Fatalf("register the passwordless user: %v", err)
	}

	if err := store.WithUser(ctx, lone.ID, func(ctx context.Context) error {
		return store.Identities().UnlinkUnlessLast(ctx, loneIdentity.ID)
	}); !errors.Is(err, storage.ErrLastSignInMethod) {
		t.Fatalf("UnlinkUnlessLast() of the last identity error = %v, want storage.ErrLastSignInMethod", err)
	}

	hash := "$argon2id$v=19$m=65536,t=3,p=4$c2FsdHNhbHRzYWx0c2FsdA$aGFzaGhhc2hoYXNoaGFzaGhhc2hoYXNoaGFzaGhhc2g"

	withPassword, passwordIdentity, err := store.Users().RegisterWithIdentity(ctx, storage.User{
		Email:        "unlink-password-" + uuid.NewString() + "@example.com",
		PasswordHash: &hash,
		Status:       storage.UserStatusActive,
	}, storage.IdentityProviderGoogle, "subject-"+uuid.NewString())
	if err != nil {
		t.Fatalf("register the user with a password: %v", err)
	}

	// Another user's identity id answers like one that does not exist.
	if err := store.WithUser(ctx, withPassword.ID, func(ctx context.Context) error {
		return store.Identities().UnlinkUnlessLast(ctx, loneIdentity.ID)
	}); !errors.Is(err, storage.ErrNotFound) {
		t.Fatalf("UnlinkUnlessLast() of a foreign identity error = %v, want storage.ErrNotFound", err)
	}

	if err := store.WithUser(ctx, withPassword.ID, func(ctx context.Context) error {
		return store.Identities().UnlinkUnlessLast(ctx, passwordIdentity.ID)
	}); err != nil {
		t.Fatalf("UnlinkUnlessLast() with a password left error = %v, want it removed", err)
	}
}

// TestUnlinkUnlessLastLetsOneOfTwoConcurrentUnlinksThrough is the race
// the row lock exists for: an account without a password and two
// identities, each removed on its own connection at once. Without the
// lock both would count two and both would delete, leaving an account
// nobody can sign in to.
func TestUnlinkUnlessLastLetsOneOfTwoConcurrentUnlinksThrough(t *testing.T) {
	ctx := context.Background()
	adminPool, store := openIdentityStore(ctx, t)

	user, first, err := store.Users().RegisterWithIdentity(ctx, storage.User{
		Email:  "unlink-race-" + uuid.NewString() + "@example.com",
		Status: storage.UserStatusActive,
	}, storage.IdentityProviderGoogle, "subject-"+uuid.NewString())
	if err != nil {
		t.Fatalf("register the user: %v", err)
	}

	var second storage.Identity

	if err := store.WithUser(ctx, user.ID, func(ctx context.Context) error {
		var err error
		second, err = store.Identities().Create(ctx, storage.Identity{
			UserID:   user.ID,
			Provider: "keycloak",
			Subject:  "subject-" + uuid.NewString(),
		})

		return err
	}); err != nil {
		t.Fatalf("link the second identity: %v", err)
	}

	var (
		wg      sync.WaitGroup
		mu      sync.Mutex
		removed int
		refused int
		start   = make(chan struct{})
	)

	for _, id := range []uuid.UUID{first.ID, second.ID} {
		wg.Add(1)

		go func() {
			defer wg.Done()

			<-start

			err := store.WithUser(ctx, user.ID, func(ctx context.Context) error {
				return store.Identities().UnlinkUnlessLast(ctx, id)
			})

			mu.Lock()
			defer mu.Unlock()

			switch {
			case err == nil:
				removed++
			case errors.Is(err, storage.ErrLastSignInMethod):
				refused++
			default:
				t.Errorf("UnlinkUnlessLast() error = %v, want nil or storage.ErrLastSignInMethod", err)
			}
		}()
	}

	close(start)
	wg.Wait()

	if removed != 1 || refused != 1 {
		t.Fatalf("removed %d and refused %d of two concurrent unlinks, want exactly one of each", removed, refused)
	}

	if n := countRows(ctx, t, adminPool, `SELECT count(*) FROM identities WHERE user_id = $1`, user.ID); n != 1 {
		t.Fatalf("%d identities left on the account, want 1", n)
	}
}

// TestDeletingAUserRemovesItsIdentities holds down the one ON DELETE
// CASCADE in the schema. A users row removed by any path takes its
// identities with it, so no identity ever names a missing account.
func TestDeletingAUserRemovesItsIdentities(t *testing.T) {
	ctx := context.Background()
	adminPool, store := openIdentityStore(ctx, t)

	user, _, err := store.Users().RegisterWithIdentity(ctx, storage.User{
		Email:  "cascade-" + uuid.NewString() + "@example.com",
		Status: storage.UserStatusActive,
	}, storage.IdentityProviderGoogle, "subject-"+uuid.NewString())
	if err != nil {
		t.Fatalf("register the user: %v", err)
	}

	if _, err := adminPool.Exec(ctx, `DELETE FROM users WHERE id = $1`, user.ID); err != nil {
		t.Fatalf("delete the users row: %v", err)
	}

	if n := countRows(ctx, t, adminPool, `SELECT count(*) FROM identities WHERE user_id = $1`, user.ID); n != 0 {
		t.Fatalf("%d identities left after the users row went, want 0", n)
	}
}
