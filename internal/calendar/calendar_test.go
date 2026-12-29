// SPDX-License-Identifier: Elastic-2.0

package calendar_test

import (
	"bytes"
	"context"
	"errors"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/ostendorf-cloud/calbridge/internal/calendar"
	"github.com/ostendorf-cloud/calbridge/internal/config"
	"github.com/ostendorf-cloud/calbridge/internal/connector"
	"github.com/ostendorf-cloud/calbridge/internal/db/dbtest"
	"github.com/ostendorf-cloud/calbridge/internal/db/sqlcgen"
	"github.com/ostendorf-cloud/calbridge/internal/secretbox"
)

var testNow = time.Date(2026, 12, 20, 12, 0, 0, 0, time.UTC)

func ring(t *testing.T, keys map[string][]byte, current string) *secretbox.Keyring {
	t.Helper()
	k, err := secretbox.New(current, keys)
	if err != nil {
		t.Fatal(err)
	}
	return k
}

// oneKey is a ring with the one key "a".
func oneKey(t *testing.T) *secretbox.Keyring {
	t.Helper()
	return ring(t, map[string][]byte{"a": bytes.Repeat([]byte{1}, secretbox.KeySize)}, "a")
}

type person struct{ Account, Org uuid.UUID }

// env has two pools: Pool is the owner of the tables, for fixtures and checks, and API is the
// restricted role of the server, which the Store uses so that row-level security applies.
type env struct {
	Store *calendar.Store
	Pool  *pgxpool.Pool
	API   *pgxpool.Pool
}

func openPool(t *testing.T, url string) *pgxpool.Pool {
	t.Helper()
	cfg, err := pgxpool.ParseConfig(url)
	if err != nil {
		t.Fatal(err)
	}
	cfg.MaxConns = 10
	pool, err := pgxpool.NewWithConfig(t.Context(), cfg)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(pool.Close)
	return pool
}

// sealedBy counts the credentials and the sync tokens a key seals. It runs as the owner: the
// restricted role sees one organization only.
func (e *env) sealedBy(t *testing.T, keyID string) (credentials, tokens int64) {
	t.Helper()
	if err := e.Pool.QueryRow(t.Context(),
		`SELECT (SELECT count(*) FROM calendar_grants WHERE credential_key_id = $1),
		        (SELECT count(*) FROM calendar_sync_state WHERE sync_token_key_id = $1)`, keyID).Scan(&credentials, &tokens); err != nil {
		t.Fatal(err)
	}
	return credentials, tokens
}

func newEnv(t *testing.T, keys *secretbox.Keyring) *env {
	t.Helper()
	url := dbtest.NewMigrated(t)
	api := openPool(t, dbtest.APIURL(url))
	return &env{Pool: openPool(t, url), API: api, Store: &calendar.Store{Pool: api, Keys: keys, Now: func() time.Time { return testNow }}}
}

func (e *env) person(t *testing.T) person {
	t.Helper()
	p := person{Account: uuid.New(), Org: uuid.New()}
	if _, err := e.Pool.Exec(t.Context(), `INSERT INTO accounts (id, display_name, state, created_at, updated_at) VALUES ($1, 'A', 'active', $2, $2)`, p.Account, testNow); err != nil {
		t.Fatal(err)
	}
	if _, err := e.Pool.Exec(t.Context(), `INSERT INTO organizations (id, name, kind, owner_account_id, created_at, updated_at) VALUES ($1, 'A', 'personal', $2, $3, $3)`, p.Org, p.Account, testNow); err != nil {
		t.Fatal(err)
	}
	return p
}

func credential(access string) connector.Credential {
	return connector.Credential{
		AccessToken: config.Secret(access), RefreshToken: config.Secret("refresh-" + access),
		Expiry: testNow.Add(time.Hour), Scopes: []string{"calendar.readonly"},
	}
}

func TestCreateGrantSealsTheCredential(t *testing.T) {
	e := newEnv(t, oneKey(t))
	p := e.person(t)

	id, err := e.Store.CreateGrant(t.Context(), p.Org, p.Account, "google", connector.Account{ID: "sub-1", Email: "anna@example.org"}, credential("ya29.secret-token"))
	if err != nil {
		t.Fatalf("CreateGrant: %v", err)
	}
	row, err := sqlcgen.New(e.Pool).GetGrant(t.Context(), sqlcgen.GetGrantParams{ID: id, OrganizationID: p.Org})
	if err != nil {
		t.Fatal(err)
	}
	for _, secret := range []string{"ya29.secret-token", "refresh-ya29.secret-token"} {
		if bytes.Contains(row.CredentialCiphertext, []byte(secret)) {
			t.Errorf("the ciphertext holds %q", secret)
		}
	}
	if row.CredentialKeyID != "a" || len(row.CredentialNonce) != 12 || row.Status != "ok" || row.StatusReason != nil {
		t.Errorf("row = key %q, nonce %d, status %q", row.CredentialKeyID, len(row.CredentialNonce), row.Status)
	}
	if row.ProviderEmail != "anna@example.org" || row.ProviderAccountID != "sub-1" || row.ConnectedByAccountID == nil || *row.ConnectedByAccountID != p.Account {
		t.Errorf("row = %+v", row)
	}

	// It opens with the right associated data and with no other.
	ring := e.Store.Keys
	plain, err := ring.Open(row.CredentialCiphertext, row.CredentialNonce, row.CredentialKeyID, secretbox.AAD(p.Org, id, secretbox.PurposeCredential))
	if err != nil || !bytes.Contains(plain, []byte("ya29.secret-token")) {
		t.Errorf("Open = %q, %v", plain, err)
	}
	for name, aad := range map[string][]byte{
		"other organization": secretbox.AAD(uuid.New(), id, secretbox.PurposeCredential),
		"other row":          secretbox.AAD(p.Org, uuid.New(), secretbox.PurposeCredential),
		"other purpose":      secretbox.AAD(p.Org, id, secretbox.PurposeSyncToken),
	} {
		if _, err := ring.Open(row.CredentialCiphertext, row.CredentialNonce, row.CredentialKeyID, aad); !errors.Is(err, secretbox.ErrOpen) {
			t.Errorf("%s: Open = %v", name, err)
		}
	}
}

func TestGetGrantIsPerOrganization(t *testing.T) {
	e := newEnv(t, oneKey(t))
	anna, ben := e.person(t), e.person(t)
	id, err := e.Store.CreateGrant(t.Context(), anna.Org, anna.Account, "google", connector.Account{ID: "sub-1", Email: "anna@example.org"}, credential("t"))
	if err != nil {
		t.Fatal(err)
	}
	got, err := e.Store.GetGrant(t.Context(), anna.Org, id)
	if err != nil || got.ID != id || got.Provider != "google" || got.Status != calendar.StatusOK || got.Email != "anna@example.org" {
		t.Errorf("GetGrant = %+v, %v", got, err)
	}
	if _, err := e.Store.GetGrant(t.Context(), ben.Org, id); !errors.Is(err, calendar.ErrNotFound) {
		t.Errorf("a grant of another organization: error = %v, want ErrNotFound", err)
	}
	if _, err := e.Store.GetGrant(t.Context(), anna.Org, uuid.New()); !errors.Is(err, calendar.ErrNotFound) {
		t.Errorf("an unknown grant: error = %v", err)
	}
}

func TestCreateGrantAgainResetsTheGrant(t *testing.T) {
	e := newEnv(t, oneKey(t))
	p := e.person(t)
	acc := connector.Account{ID: "sub-1", Email: "anna@example.org"}
	id, err := e.Store.CreateGrant(t.Context(), p.Org, p.Account, "google", acc, credential("old"))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := e.Pool.Exec(t.Context(), `UPDATE calendar_grants SET status = 'needs_attention', status_reason = 'reauthorize' WHERE id = $1`, id); err != nil {
		t.Fatal(err)
	}

	acc.Email = "anna@new.example.org"
	again, err := e.Store.CreateGrant(t.Context(), p.Org, p.Account, "google", acc, credential("new"))
	if err != nil || again != id {
		t.Fatalf("CreateGrant again = %v, %v, want the same grant %v", again, err, id)
	}
	got, err := e.Store.GetGrant(t.Context(), p.Org, id)
	if err != nil || got.Status != calendar.StatusOK || got.StatusReason != "" || got.Email != "anna@new.example.org" {
		t.Errorf("GetGrant = %+v, %v", got, err)
	}
	// The new credential opens under the same row.
	var seen string
	if _, ok, err := e.Store.Claim(t.Context(), calendar.ClaimOptions{Providers: []string{"google"}, DueBefore: testNow}, func(_ context.Context, w *calendar.Work) error {
		c, err := w.Credential()
		seen = c.AccessToken.Reveal()
		return err
	}); err != nil || !ok || seen != "new" {
		t.Errorf("Claim = %v, %v, token %q", ok, err, seen)
	}
}

func TestCreateGrantRaces(t *testing.T) {
	e := newEnv(t, oneKey(t))
	p := e.person(t)
	const n = 8
	ids := make(chan uuid.UUID, n)
	errs := make(chan error, n)
	for range n {
		go func() {
			id, err := e.Store.CreateGrant(t.Context(), p.Org, p.Account, "google", connector.Account{ID: "sub-1"}, credential("t"))
			ids <- id
			errs <- err
		}()
	}
	first := uuid.Nil
	for range n {
		if err := <-errs; err != nil {
			t.Errorf("CreateGrant: %v", err)
		}
		if id := <-ids; first == uuid.Nil {
			first = id
		} else if id != uuid.Nil && id != first {
			t.Errorf("two grants for one account: %v and %v", first, id)
		}
	}
	var count int
	if err := e.Pool.QueryRow(t.Context(), `SELECT count(*) FROM calendar_grants`).Scan(&count); err != nil || count != 1 {
		t.Errorf("grants = %d, %v", count, err)
	}
}

func TestCreateGrantNeedsAnAccountID(t *testing.T) {
	e := newEnv(t, oneKey(t))
	p := e.person(t)
	if _, err := e.Store.CreateGrant(t.Context(), p.Org, p.Account, "google", connector.Account{}, credential("t")); err == nil {
		t.Error("a grant without an account ID was stored")
	}
	if _, err := e.Store.CreateGrant(t.Context(), p.Org, p.Account, "apple", connector.Account{ID: "x"}, credential("t")); err == nil {
		t.Error("a grant of an unknown provider was stored")
	}
}

func TestCredentialBoundToItsRow(t *testing.T) {
	e := newEnv(t, oneKey(t))
	p := e.person(t)
	ctx := t.Context()
	idA, _ := e.Store.CreateGrant(ctx, p.Org, p.Account, "google", connector.Account{ID: "a"}, credential("token-a"))
	idB, _ := e.Store.CreateGrant(ctx, p.Org, p.Account, "google", connector.Account{ID: "b"}, credential("token-b"))
	// Someone copies the ciphertext of A into B.
	if _, err := e.Pool.Exec(ctx, `UPDATE calendar_grants b SET credential_ciphertext = a.credential_ciphertext, credential_nonce = a.credential_nonce
		FROM calendar_grants a WHERE a.id = $1 AND b.id = $2`, idA, idB); err != nil {
		t.Fatal(err)
	}
	opened := map[uuid.UUID]error{}
	var skip []uuid.UUID
	for {
		id, ok, err := e.Store.Claim(ctx, calendar.ClaimOptions{Providers: []string{"google"}, Skip: skip, DueBefore: testNow}, func(_ context.Context, w *calendar.Work) error {
			_, err := w.Credential()
			opened[w.Grant().ID] = err
			return nil
		})
		if err != nil {
			t.Fatal(err)
		}
		if !ok {
			break
		}
		skip = append(skip, id)
	}
	if opened[idA] != nil || !errors.Is(opened[idB], calendar.ErrCredentialUnreadable) {
		t.Errorf("opened = %v", opened)
	}
}

func TestSaveCredentialSealsWithTheCurrentKey(t *testing.T) {
	old := ring(t, map[string][]byte{"a": bytes.Repeat([]byte{1}, 32)}, "a")
	e := newEnv(t, old)
	p := e.person(t)
	ctx := t.Context()
	id, err := e.Store.CreateGrant(ctx, p.Org, p.Account, "google", connector.Account{ID: "s"}, credential("t"))
	if err != nil {
		t.Fatal(err)
	}

	e.Store.Keys = ring(t, map[string][]byte{"a": bytes.Repeat([]byte{1}, 32), "b": bytes.Repeat([]byte{2}, 32)}, "b")
	var wasCurrent, nowCurrent bool
	_, ok, err := e.Store.Claim(ctx, calendar.ClaimOptions{Providers: []string{"google"}, DueBefore: testNow}, func(ctx context.Context, w *calendar.Work) error {
		wasCurrent = w.KeyIsCurrent()
		c, err := w.Credential()
		if err != nil {
			return err
		}
		if err := w.SaveCredential(ctx, c); err != nil {
			return err
		}
		nowCurrent = w.KeyIsCurrent()
		return nil
	})
	if err != nil || !ok || wasCurrent || !nowCurrent {
		t.Fatalf("Claim = %v, %v, was current %t, now current %t", ok, err, wasCurrent, nowCurrent)
	}
	g, err := e.Store.GetGrant(ctx, p.Org, id)
	if err != nil || g.CredentialKeyID != "b" {
		t.Errorf("grant = %+v, %v", g, err)
	}
	if credentials, tokens := e.sealedBy(t, "a"); credentials != 0 || tokens != 0 {
		t.Errorf("key a seals %d, %d", credentials, tokens)
	}
	if credentials, _ := e.sealedBy(t, "b"); credentials != 1 {
		t.Errorf("key b seals %d credentials", credentials)
	}
}

func TestCredentialOutsideAClaim(t *testing.T) {
	e := newEnv(t, oneKey(t))
	p, other := e.person(t), e.person(t)
	ctx := t.Context()
	id, err := e.Store.CreateGrant(ctx, p.Org, p.Account, "google", connector.Account{ID: "sub-1"}, credential("tok-1"))
	if err != nil {
		t.Fatal(err)
	}

	got, err := e.Store.Credential(ctx, p.Org, id)
	if err != nil || got.AccessToken.Reveal() != "tok-1" || got.RefreshToken.Reveal() != "refresh-tok-1" {
		t.Errorf("Credential = %+v, %v", got, err)
	}
	if _, err := e.Store.Credential(ctx, other.Org, id); !errors.Is(err, calendar.ErrNotFound) {
		t.Errorf("as another organization = %v, want ErrNotFound", err)
	}
	if _, err := e.Store.Credential(ctx, p.Org, uuid.New()); !errors.Is(err, calendar.ErrNotFound) {
		t.Errorf("an unknown grant = %v, want ErrNotFound", err)
	}

	// A credential that does not open.
	if _, err := e.Pool.Exec(ctx, `UPDATE calendar_grants SET credential_key_id = 'gone' WHERE id = $1`, id); err != nil {
		t.Fatal(err)
	}
	if _, err := e.Store.Credential(ctx, p.Org, id); !errors.Is(err, calendar.ErrCredentialUnreadable) {
		t.Errorf("an unreadable credential = %v", err)
	}

	if _, err := e.Pool.Exec(ctx, `UPDATE calendar_grants SET status = 'needs_attention', status_reason = 'reauthorize' WHERE id = $1`, id); err != nil {
		t.Fatal(err)
	}
	if _, err := e.Store.Credential(ctx, p.Org, id); !errors.Is(err, calendar.ErrGrantNeedsAttention) {
		t.Errorf("a grant that needs attention = %v", err)
	}
}

func TestRefreshCredential(t *testing.T) {
	keys := ring(t, map[string][]byte{"a": bytes.Repeat([]byte{1}, secretbox.KeySize), "b": bytes.Repeat([]byte{2}, secretbox.KeySize)}, "a")
	e := newEnv(t, keys)
	p := e.person(t)
	ctx := t.Context()
	id, err := e.Store.CreateGrant(ctx, p.Org, p.Account, "google", connector.Account{ID: "sub-1"}, credential("old"))
	if err != nil {
		t.Fatal(err)
	}
	stale, _ := e.Store.Credential(ctx, p.Org, id)
	calls := 0
	refresh := func(_ context.Context, c connector.Credential) (connector.Credential, error) {
		calls++
		if c.RefreshToken.Reveal() != "refresh-old" {
			t.Errorf("refresh got the token %q", c.RefreshToken.Reveal())
		}
		return connector.Credential{AccessToken: "new", RefreshToken: "rotated", Expiry: testNow.Add(2 * time.Hour)}, nil
	}

	// A new key seals the stored credential, and the scopes stay.
	e.Store.Keys = ring(t, map[string][]byte{"a": bytes.Repeat([]byte{1}, secretbox.KeySize), "b": bytes.Repeat([]byte{2}, secretbox.KeySize)}, "b")
	got, err := e.Store.RefreshCredential(ctx, p.Org, id, stale, refresh)
	if err != nil || got.AccessToken.Reveal() != "new" || calls != 1 {
		t.Fatalf("RefreshCredential = %+v, %v after %d calls", got, err, calls)
	}
	stored, err := e.Store.Credential(ctx, p.Org, id)
	if err != nil || stored.AccessToken.Reveal() != "new" || stored.RefreshToken.Reveal() != "rotated" {
		t.Errorf("stored = %+v, %v", stored, err)
	}
	if grant, _ := e.Store.GetGrant(ctx, p.Org, id); grant.CredentialKeyID != "b" || len(grant.Scopes) != 1 || grant.Scopes[0] != "calendar.readonly" {
		t.Errorf("grant = %+v, want key b and the scopes kept", grant)
	}

	// The stored token differs from stale: another caller renewed, so refresh is not called again.
	got, err = e.Store.RefreshCredential(ctx, p.Org, id, stale, refresh)
	if err != nil || got.AccessToken.Reveal() != "new" || calls != 1 {
		t.Errorf("second RefreshCredential = %+v, %v after %d calls, want the stored credential and no call", got, err, calls)
	}

	// An error that is no reauthorize passes on and changes nothing.
	boom := errors.New("boom")
	if _, err := e.Store.RefreshCredential(ctx, p.Org, id, stored, func(context.Context, connector.Credential) (connector.Credential, error) {
		return connector.Credential{}, boom
	}); !errors.Is(err, boom) {
		t.Errorf("a failing refresh = %v", err)
	}
	if grant, _ := e.Store.GetGrant(ctx, p.Org, id); grant.Status != calendar.StatusOK {
		t.Errorf("status = %q after a failing refresh", grant.Status)
	}

	// CodeReauthorize sets the grant to needs_attention.
	_, err = e.Store.RefreshCredential(ctx, p.Org, id, stored, func(context.Context, connector.Credential) (connector.Credential, error) {
		return connector.Credential{}, &connector.Error{Code: connector.CodeReauthorize}
	})
	if connector.CodeOf(err) != connector.CodeReauthorize {
		t.Errorf("a revoked refresh = %v", err)
	}
	if grant, _ := e.Store.GetGrant(ctx, p.Org, id); grant.Status != calendar.StatusNeedsAttention || grant.StatusReason != "reauthorize" {
		t.Errorf("grant = %+v, want needs_attention with reauthorize", grant)
	}
	if _, err := e.Store.RefreshCredential(ctx, p.Org, id, stored, refresh); !errors.Is(err, calendar.ErrGrantNeedsAttention) {
		t.Errorf("refresh of a grant that needs attention = %v", err)
	}
	if _, err := e.Store.RefreshCredential(ctx, p.Org, uuid.New(), stored, refresh); !errors.Is(err, calendar.ErrNotFound) {
		t.Errorf("refresh of an unknown grant = %v", err)
	}
}

func TestGoneCalendarLifetime(t *testing.T) {
	e := newEnv(t, oneKey(t))
	p := e.person(t)
	ctx := t.Context()
	grant, err := e.Store.CreateGrant(ctx, p.Org, p.Account, "google", connector.Account{ID: "sub"}, credential("a"))
	if err != nil {
		t.Fatal(err)
	}
	list := []connector.Calendar{{ID: "hidden", Hidden: true, Role: connector.RoleReader}, {ID: "one", Name: "One", Role: connector.RoleOwner}, {ID: "two", Name: "Two", Role: connector.RoleOwner}}
	reconnect := func(items []connector.Calendar) {
		t.Helper()
		if err := e.Store.SyncCalendars(ctx, p.Org, grant, items); err != nil {
			t.Fatal(err)
		}
	}
	reconnect(list)
	view, err := e.Store.GetGrantView(ctx, p.Org, grant)
	if err != nil || len(view.Calendars) != 2 || !view.Calendars[0].Tracked {
		t.Fatalf("first connect: %+v %v", view, err)
	}
	one, two := view.Calendars[0].ID, view.Calendars[1].ID
	exec := func(sql string, args ...any) {
		t.Helper()
		if _, err := e.Pool.Exec(ctx, sql, args...); err != nil {
			t.Fatal(err)
		}
	}
	exec(`INSERT INTO connections (id, organization_id,source_calendar_id,target_calendar_id,level,state,created_at,updated_at)
 VALUES ($1,$2,$3,$4,'busy','active',now(),now())`, uuid.New(), p.Org, one, two)
	miss := func(before time.Time, want int) {
		t.Helper()
		_, ok, err := e.Store.Claim(ctx, calendar.ClaimOptions{Providers: []string{"google"}, Now: testNow, DueBefore: testNow}, func(ctx context.Context, w *calendar.Work) error {
			if err := w.SyncCalendars(ctx, nil, before); err != nil {
				return err
			}
			tracked, err := w.TrackedCalendars(ctx)
			if len(tracked) != want {
				t.Errorf("tracked after miss: %d want %d", len(tracked), want)
			}
			return err
		})
		if !ok || err != nil {
			t.Fatalf("claim %v %v", ok, err)
		}
	}
	reconnect(nil)
	miss(testNow, 1)
	miss(testNow.Add(-time.Minute), 1)
	reconnect(list)
	miss(testNow, 1)
	miss(testNow, 0)
	if err := e.Store.SetTracked(ctx, p.Org, grant, one, true); !errors.Is(err, calendar.ErrGone) {
		t.Fatalf("track: %v", err)
	}
	cleanup := func(want int) {
		t.Helper()
		if n, err := e.Store.RemoveGoneCalendars(ctx, p.Org, grant); err != nil || n != want {
			t.Fatalf("removed %d, want %d: %v", n, want, err)
		}
	}
	cleanup(0)
	list[1].Hidden = true
	reconnect(list)
	back, err := e.Store.GetGrantView(ctx, p.Org, grant)
	if err != nil || len(back.Calendars) != 2 || back.Calendars[0].ID != one || !back.Calendars[0].Tracked || back.Calendars[0].Gone {
		t.Fatalf("return: %+v %v", back, err)
	}
	miss(testNow, 1)
	miss(testNow, 0)
	exec(`DELETE FROM connections WHERE organization_id=$1`, p.Org)
	exec(`INSERT INTO shares (id,from_organization_id,to_email,level,state,token_hash,expires_at,proposed_by_account_id,created_at,updated_at,source_calendar_id)
 VALUES ($1,$2,'test@example.org','busy','proposed',$3,$4,$5,$6,$6,$7)`, uuid.New(), p.Org, make([]byte, 32), testNow.Add(time.Hour), p.Account, testNow, one)
	cleanup(1)
	e.Store.Now = func() time.Time { return testNow.Add(2 * time.Hour) }
	cleanup(1)
}
