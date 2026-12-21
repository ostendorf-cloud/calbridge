// SPDX-License-Identifier: Elastic-2.0

package share_test

import (
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/ostendorf-cloud/calbridge/internal/db"
	"github.com/ostendorf-cloud/calbridge/internal/db/sqlcgen"
	"github.com/ostendorf-cloud/calbridge/internal/share"
)

// TestEndAllEndsOpenSharesOnly has one share of each kind for A: offered and accepted, received
// and accepted, an open offer, and one that is already ended. EndAll ends the first three, writes
// the entries of both sides where there are two, and leaves the ended share as it is.
func TestEndAllEndsOpenSharesOnly(t *testing.T) {
	e := newEnv(t, defaultLimits)
	a := e.person(t, "Anna", "en")
	b := e.person(t, "Ben", "en")
	c := e.person(t, "Cleo", "en")
	offered := e.shared(t, a, b, share.LevelBusy)
	received := e.shared(t, b, a, share.LevelTitle)
	open, _ := e.offer(t, a, "someone@example.org", share.LevelDetails)
	old := e.shared(t, a, c, share.LevelBusy)
	e.Time.Advance(time.Minute)
	if err := e.Svc.End(t.Context(), a.Account, a.Org, old.ID); err != nil {
		t.Fatal(err)
	}
	e.Time.Advance(time.Minute)
	var endedAtBefore time.Time
	if err := e.Owner.QueryRow(t.Context(), `SELECT ended_at FROM shares WHERE id = $1`, old.ID).Scan(&endedAtBefore); err != nil {
		t.Fatal(err)
	}
	auditOfB, auditOfC := len(e.audit(t, b)), len(e.audit(t, c))

	var n int
	err := db.InOrgTx(t.Context(), e.Svc.Pool, a.Org, func(q *sqlcgen.Queries) error {
		var err error
		n, err = share.EndAll(t.Context(), q, e.Time.Now(), a.Account, a.Org)
		return err
	})
	if err != nil || n != 3 {
		t.Fatalf("EndAll = %d, %v, want 3", n, err)
	}

	list, err := listShares(t, e.Svc, a.Account, a.Org)
	if err != nil {
		t.Fatal(err)
	}
	if len(list) != 4 {
		t.Fatalf("A has %d shares, want 4", len(list))
	}
	for _, s := range list {
		if s.State != share.StateEnded || s.EndedAt == nil {
			t.Errorf("share %v is %s, want ended", s.ID, s.State)
		}
	}
	var endedAt time.Time
	if err := e.Owner.QueryRow(t.Context(), `SELECT ended_at FROM shares WHERE id = $1`, old.ID).Scan(&endedAt); err != nil || !endedAt.Equal(endedAtBefore) {
		t.Errorf("the share that was ended before changed: %v, %v", endedAt, err)
	}

	// The entries: one for each side of an accepted share, one for the side of an open offer.
	endedRows := func(id interface{ String() string }) int {
		return count(t, e.Owner, `SELECT count(*) FROM audit_events WHERE subject_id = $1 AND action = 'share.ended'`, id.String())
	}
	if got := endedRows(offered.ID); got != 2 {
		t.Errorf("offered share: %d ended entries, want 2", got)
	}
	if got := endedRows(received.ID); got != 2 {
		t.Errorf("received share: %d ended entries, want 2", got)
	}
	if got := endedRows(open.ID); got != 1 {
		t.Errorf("open offer: %d ended entries, want 1", got)
	}
	if got := endedRows(old.ID); got != 2 {
		t.Errorf("the share that was ended before: %d ended entries, want the 2 of the first end", got)
	}
	if got := len(e.audit(t, b)); got != auditOfB+2 {
		t.Errorf("B has %d entries, want %d", got, auditOfB+2)
	}
	if got := len(e.audit(t, c)); got != auditOfC {
		t.Errorf("C has %d entries, want %d: its share was ended before", got, auditOfC)
	}
	// The actor of an entry is A, so B sees no account of the other side.
	for _, entry := range e.audit(t, b) {
		if entry.ActorAccountID != nil && *entry.ActorAccountID == a.Account {
			t.Errorf("B sees the account of A as actor: %+v", entry)
		}
	}

	// Nothing is left, so a second call ends nothing.
	err = db.InOrgTx(t.Context(), e.Svc.Pool, a.Org, func(q *sqlcgen.Queries) error {
		var err error
		n, err = share.EndAll(t.Context(), q, e.Time.Now(), a.Account, a.Org)
		return err
	})
	if err != nil || n != 0 {
		t.Errorf("second EndAll = %d, %v, want 0", n, err)
	}
}

// listShares returns the first page of the shares of an organization.
func listShares(t *testing.T, svc *share.Service, actor, org uuid.UUID) ([]share.Share, error) {
	t.Helper()
	page, err := svc.List(t.Context(), actor, org, nil, share.MaxAuditPage)
	return page.Shares, err
}
