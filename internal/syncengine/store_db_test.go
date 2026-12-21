// SPDX-License-Identifier: Elastic-2.0

package syncengine_test

import (
	"errors"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/ostendorf-cloud/calbridge/internal/db"
	"github.com/ostendorf-cloud/calbridge/internal/db/dbtest"
	"github.com/ostendorf-cloud/calbridge/internal/db/sqlcgen"
	"github.com/ostendorf-cloud/calbridge/internal/syncengine"
)

func openPool(t *testing.T, url string) *pgxpool.Pool {
	t.Helper()
	pool, err := pgxpool.New(t.Context(), url)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(pool.Close)
	return pool
}

// dbEnv has two pools: owner makes the fixtures and checks as the owner of the tables, and the
// store uses the restricted role of the API, so row-level security applies.
type dbEnv struct {
	owner *pgxpool.Pool
	store *syncengine.PgStore
}

func newDBEnv(t *testing.T) *dbEnv {
	t.Helper()
	url := dbtest.NewMigrated(t)
	return &dbEnv{owner: openPool(t, url), store: &syncengine.PgStore{Pool: openPool(t, dbtest.APIURL(url))}}
}

// organization makes an organization the way a personal one is made: an account first.
func (e *dbEnv) organization(t *testing.T) uuid.UUID {
	t.Helper()
	account, org := uuid.New(), uuid.New()
	ctx := t.Context()
	if _, err := e.owner.Exec(ctx, `INSERT INTO accounts (id, display_name, locale, state, created_at, updated_at)
		VALUES ($1, 'Anna', 'en-US', 'active', now(), now())`, account); err != nil {
		t.Fatal(err)
	}
	if _, err := e.owner.Exec(ctx, `INSERT INTO organizations (id, name, kind, owner_account_id, created_at, updated_at)
		VALUES ($1, 'Anna', 'personal', $2, now(), now())`, org, account); err != nil {
		t.Fatal(err)
	}
	return org
}

func copyRow(org, conn uuid.UUID, key string) syncengine.Copy {
	return syncengine.Copy{ID: uuid.New(), OrganizationID: org, ConnectionID: conn, Key: key}
}

var dbNow = time.Date(2026, 12, 21, 10, 0, 0, 0, time.UTC)

func TestPgStoreInsertListAndSave(t *testing.T) {
	e := newDBEnv(t)
	org := e.organization(t)
	conn := e.connection(t, org)
	ctx := t.Context()

	for _, key := range []string{"b", "a", "c"} {
		if err := e.store.Insert(ctx, copyRow(org, conn, key), dbNow); err != nil {
			t.Fatalf("Insert %s: %v", key, err)
		}
	}
	rows, err := e.store.List(ctx, org, conn)
	if err != nil || len(rows) != 3 || rows[0].Key != "a" || rows[2].Key != "c" {
		t.Fatalf("List = %+v, %v: want the keys in order", rows, err)
	}
	if rows[0].State != syncengine.StateSynced || rows[0].TargetEventID != "" || rows[0].ContentHash != nil {
		t.Errorf("a new row = %+v", rows[0])
	}

	if err := e.store.SaveTarget(ctx, org, rows[0].ID, "event-1", []byte{1, 2, 3}, dbNow); err != nil {
		t.Fatalf("SaveTarget: %v", err)
	}
	rows, _ = e.store.List(ctx, org, conn)
	if rows[0].TargetEventID != "event-1" || string(rows[0].ContentHash) != "\x01\x02\x03" {
		t.Errorf("row = %+v", rows[0])
	}
	if err := e.store.SaveTarget(ctx, org, uuid.New(), "x", nil, dbNow); !errors.Is(err, syncengine.ErrCopyNotFound) {
		t.Errorf("SaveTarget of an unknown row = %v", err)
	}

	if err := e.store.Delete(ctx, org, rows[0].ID); err != nil {
		t.Fatalf("Delete: %v", err)
	}
	if rows, _ = e.store.List(ctx, org, conn); len(rows) != 2 {
		t.Errorf("rows after the delete = %d", len(rows))
	}
}

func TestPgStoreListsMoreThanOnePage(t *testing.T) {
	e := newDBEnv(t)
	org := e.organization(t)
	conn := e.connection(t, org)
	for i := range 1203 {
		if err := e.store.Insert(t.Context(), copyRow(org, conn, "k"+time.Duration(i).String()), dbNow); err != nil {
			t.Fatal(err)
		}
	}
	rows, err := e.store.List(t.Context(), org, conn)
	if err != nil || len(rows) != 1203 {
		t.Fatalf("List = %d rows, %v", len(rows), err)
	}
}

func TestPgStoreKeyIsUniquePerConnection(t *testing.T) {
	e := newDBEnv(t)
	org := e.organization(t)
	conn := e.connection(t, org)
	ctx := t.Context()
	if err := e.store.Insert(ctx, copyRow(org, conn, "e1"), dbNow); err != nil {
		t.Fatal(err)
	}
	err := e.store.Insert(ctx, copyRow(org, conn, "e1"), dbNow)
	if !db.IsUniqueViolation(errors.Unwrap(err), "copies_source_key") && !db.IsUniqueViolation(err, "copies_source_key") {
		t.Errorf("second insert of the same key = %v, want a unique violation", err)
	}
	if err := e.store.Insert(ctx, copyRow(org, e.connection(t, org), "e1"), dbNow); err != nil {
		t.Errorf("the same key in another connection: %v", err)
	}
}

func TestStatesAndTheTimeOfNeedsAttention(t *testing.T) {
	e := newDBEnv(t)
	org := e.organization(t)
	conn := e.connection(t, org)
	ctx := t.Context()
	for _, key := range []string{"a", "b"} {
		if err := e.store.Insert(ctx, copyRow(org, conn, key), dbNow); err != nil {
			t.Fatal(err)
		}
	}

	n, err := e.store.SetState(ctx, org, conn, []syncengine.State{syncengine.StateSynced}, syncengine.StateNeedsAttention, dbNow)
	if err != nil || n != 2 {
		t.Fatalf("SetState = %d, %v", n, err)
	}
	rows, _ := e.store.List(ctx, org, conn)
	for _, r := range rows {
		if r.State != syncengine.StateNeedsAttention || r.NeedsAttentionSince == nil || !r.NeedsAttentionSince.Equal(dbNow) {
			t.Errorf("row = %+v", r)
		}
	}
	// A copy that already waits keeps its time.
	if n, err = e.store.SetState(ctx, org, conn, []syncengine.State{syncengine.StateSynced}, syncengine.StateNeedsAttention, dbNow.Add(time.Hour)); err != nil || n != 0 {
		t.Errorf("second SetState = %d, %v", n, err)
	}
	if n, err = e.store.SetState(ctx, org, conn, []syncengine.State{syncengine.StateNeedsAttention}, syncengine.StateSynced, dbNow); err != nil || n != 2 {
		t.Fatalf("back to synced = %d, %v", n, err)
	}
	rows, _ = e.store.List(ctx, org, conn)
	if rows[0].NeedsAttentionSince != nil {
		t.Errorf("a synced copy has a time: %+v", rows[0])
	}

	// The table refuses a state that does not fit the time, and an unknown state.
	bad := []string{
		`UPDATE copies SET state = 'needs_attention', needs_attention_since = NULL`,
		`UPDATE copies SET state = 'synced', needs_attention_since = now()`,
		`UPDATE copies SET state = 'gone'`,
		`UPDATE copies SET source_instance_key = ''`,
	}
	for _, stmt := range bad {
		if _, err := e.owner.Exec(ctx, stmt); err == nil {
			t.Errorf("%s was accepted", stmt)
		}
	}
}

func TestSweepQuery(t *testing.T) {
	e := newDBEnv(t)
	orgA, orgB := e.organization(t), e.organization(t)
	connA, connB, connFresh := e.connection(t, orgA), e.connection(t, orgB), e.connection(t, orgA)
	ctx := t.Context()
	for _, c := range []struct {
		org, conn uuid.UUID
		key       string
		since     time.Time
	}{
		{orgA, connA, "old1", dbNow.Add(-15 * 24 * time.Hour)},
		{orgA, connA, "old2", dbNow.Add(-20 * 24 * time.Hour)},
		{orgB, connB, "old3", dbNow.Add(-14 * 24 * time.Hour)},
		{orgA, connFresh, "new", dbNow.Add(-13 * 24 * time.Hour)},
	} {
		if err := e.store.Insert(ctx, copyRow(c.org, c.conn, c.key), dbNow); err != nil {
			t.Fatal(err)
		}
		if _, err := e.store.SetState(ctx, c.org, c.conn, []syncengine.State{syncengine.StateSynced}, syncengine.StateNeedsAttention, c.since); err != nil {
			t.Fatal(err)
		}
	}
	// A copy that is synced never shows.
	if err := e.store.Insert(ctx, copyRow(orgA, e.connection(t, orgA), "synced"), dbNow); err != nil {
		t.Fatal(err)
	}

	before := dbNow.Add(-syncengine.GracePeriod)
	refs, err := e.store.ExpiredConnections(ctx, before, 10)
	if err != nil {
		t.Fatalf("ExpiredConnections: %v", err)
	}
	want := map[syncengine.ConnectionRef]bool{{OrganizationID: orgA, ConnectionID: connA}: true, {OrganizationID: orgB, ConnectionID: connB}: true}
	if len(refs) != 2 || !want[refs[0]] || !want[refs[1]] || refs[0] == refs[1] {
		t.Errorf("refs = %+v, want one for each connection with an expired copy", refs)
	}
	if refs, _ = e.store.ExpiredConnections(ctx, before, 1); len(refs) != 1 {
		t.Errorf("a limit of 1 gave %d", len(refs))
	}

	n, err := e.store.ExpireToRemoving(ctx, orgA, connA, before, dbNow)
	if err != nil || n != 2 {
		t.Fatalf("ExpireToRemoving = %d, %v", n, err)
	}
	if n, _ = e.store.ExpireToRemoving(ctx, orgA, connFresh, before, dbNow); n != 0 {
		t.Errorf("a copy of day 13 expired")
	}
	rows, _ := e.store.List(ctx, orgA, connA)
	for _, r := range rows {
		if r.State != syncengine.StateRemoving || r.NeedsAttentionSince != nil {
			t.Errorf("row = %+v", r)
		}
	}
	if refs, _ = e.store.ExpiredConnections(ctx, before, 10); len(refs) != 1 || refs[0].ConnectionID != connB {
		t.Errorf("refs after the move = %+v", refs)
	}
}

func TestAnotherOrganizationSeesNothing(t *testing.T) {
	e := newDBEnv(t)
	orgA, orgB := e.organization(t), e.organization(t)
	conn := e.connection(t, orgA)
	ctx := t.Context()
	row := copyRow(orgA, conn, "e1")
	if err := e.store.Insert(ctx, row, dbNow); err != nil {
		t.Fatal(err)
	}

	if rows, err := e.store.List(ctx, orgB, conn); err != nil || len(rows) != 0 {
		t.Errorf("List as another organization = %+v, %v", rows, err)
	}
	if err := e.store.SaveTarget(ctx, orgB, row.ID, "stolen", nil, dbNow); !errors.Is(err, syncengine.ErrCopyNotFound) {
		t.Errorf("SaveTarget as another organization = %v", err)
	}
	if n, err := e.store.SetState(ctx, orgB, conn, []syncengine.State{syncengine.StateSynced}, syncengine.StateRemoving, dbNow); err != nil || n != 0 {
		t.Errorf("SetState as another organization = %d, %v", n, err)
	}
	if err := e.store.Delete(ctx, orgB, row.ID); err != nil {
		t.Errorf("Delete as another organization: %v", err)
	}
	rows, _ := e.store.List(ctx, orgA, conn)
	if len(rows) != 1 || rows[0].State != syncengine.StateSynced || rows[0].TargetEventID != "" {
		t.Errorf("the row changed: %+v", rows)
	}

	// A write for one organization with the rows of another fails the policy.
	err := db.InOrgTx(ctx, e.store.Pool, orgB, func(q *sqlcgen.Queries) error {
		return q.InsertCopy(ctx, sqlcgen.InsertCopyParams{ID: uuid.New(), OrganizationID: orgA, ConnectionID: conn, SourceInstanceKey: "x", Now: dbNow})
	})
	if err == nil {
		t.Error("the policy let organization B insert a row of organization A")
	}
	// And the restricted role sees no row without an organization.
	var n int
	if err := e.store.Pool.QueryRow(ctx, `SELECT count(*) FROM copies`).Scan(&n); err != nil || n != 0 {
		t.Errorf("count without an organization = %d, %v", n, err)
	}
}
