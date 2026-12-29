// SPDX-License-Identifier: Elastic-2.0

package share_test

import (
	"errors"
	"testing"
	"time"

	"github.com/ostendorf-cloud/calbridge/internal/share"
)

func mustHide(t *testing.T, err error) {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
}

func expectPurge(t *testing.T, e *env, want int) {
	t.Helper()
	if n, err := e.Svc.Purge(t.Context()); err != nil || n != want {
		t.Fatalf("purge = %d, %v, want %d", n, err, want)
	}
}

func TestHideIsLocal(t *testing.T) {
	for _, receiverFirst := range []bool{false, true} {
		e := newEnv(t, defaultLimits)
		ctx := t.Context()
		a, b := e.person(t, "Anna", "en"), e.person(t, "Ben", "en")
		s := e.shared(t, a, b, share.LevelBusy)
		if err := e.Svc.Hide(ctx, a.Account, a.Org, s.ID); !errors.Is(err, share.ErrOpen) {
			t.Fatalf("accepted: %v", err)
		}
		mustHide(t, e.Svc.End(ctx, b.Account, b.Org, s.ID))
		if receiverFirst {
			a, b = b, a
		}
		beforeA, beforeB := len(e.audit(t, a)), len(e.audit(t, b))
		_, err := e.Owner.Exec(ctx, "UPDATE shares SET created_at=now()-interval '25 hours', ended_at=now()")
		mustHide(t, err)
		for range 2 {
			mustHide(t, e.Svc.Hide(ctx, a.Account, a.Org, s.ID))
		}
		expectPurge(t, e, 0)
		if rows, err := listAll(t, e.Svc, a.Account, a.Org); err != nil || len(rows) != 0 {
			t.Fatalf("hidden: %v %v", rows, err)
		}
		if rows, err := listAll(t, e.Svc, b.Account, b.Org); err != nil || len(rows) != 1 {
			t.Fatalf("other: %v %v", rows, err)
		}
		mustHide(t, e.Svc.HideAll(ctx, b.Account, b.Org))
		expectPurge(t, e, 1)
		if len(e.audit(t, a)) != beforeA || len(e.audit(t, b)) != beforeB {
			t.Fatal("audit changed")
		}
	}
}

func TestHideOffersAndPage(t *testing.T) {
	e := newEnv(t, defaultLimits)
	ctx := t.Context()
	a, b := e.person(t, "Anna", "en"), e.person(t, "Ben", "en")
	expired, _ := e.offer(t, a, "ben@example.org", share.LevelTitle)
	if err := e.Svc.Hide(ctx, a.Account, a.Org, expired.ID); !errors.Is(err, share.ErrOpen) {
		t.Fatalf("open: %v", err)
	}
	e.Time.Advance(defaultLimits.OfferTTL)
	mustHide(t, e.Svc.Hide(ctx, a.Account, a.Org, expired.ID))
	accepted := e.shared(t, a, b, share.LevelBusy)
	e.Time.Advance(time.Minute)
	withdrawn, _ := e.offer(t, a, "ben@example.org", share.LevelTitle)
	mustHide(t, e.Svc.End(ctx, a.Account, a.Org, withdrawn.ID))
	e.Time.Advance(time.Minute)
	open, _ := e.offer(t, a, "ben@example.org", share.LevelTitle)
	mustHide(t, e.Svc.HideAll(ctx, a.Account, a.Org))
	first, err := e.Svc.List(ctx, a.Account, a.Org, nil, 1)
	if err != nil || len(first.Shares) != 1 || first.Shares[0].ID != open.ID || first.Next == nil {
		t.Fatalf("first: %+v %v", first, err)
	}
	last, err := e.Svc.List(ctx, a.Account, a.Org, first.Next, 1)
	if err != nil || len(last.Shares) != 1 || last.Shares[0].ID != accepted.ID || last.Next != nil {
		t.Fatalf("last: %+v %v", last, err)
	}
	_, err = e.Owner.Exec(ctx, `UPDATE shares SET created_at=now()-interval '23 hours', expires_at=CASE WHEN id=$1 THEN now()-interval '1 hour' ELSE now()+interval '1 hour' END, ended_at=CASE WHEN state='ended' THEN now() END`, expired.ID)
	mustHide(t, err)
	expectPurge(t, e, 0)
	_, err = e.Owner.Exec(ctx, "UPDATE shares SET created_at=now()-interval '25 hours'")
	mustHide(t, err)
	expectPurge(t, e, 2)
}

func TestRetention(t *testing.T) {
	e := newEnv(t, defaultLimits)
	ctx := t.Context()
	a, b := e.person(t, "Anna", "en"), e.person(t, "Ben", "en")
	s := e.shared(t, a, b, share.LevelBusy)
	mustHide(t, e.Svc.End(ctx, a.Account, a.Org, s.ID))
	e.offer(t, a, "ben@example.org", share.LevelTitle)
	for i, age := range []time.Duration{share.Retention - time.Minute, share.Retention + time.Minute} {
		_, err := e.Owner.Exec(ctx, `UPDATE shares SET ended_at=CASE WHEN state='ended' THEN now()-$1*interval '1 second' END, expires_at=now()-$1*interval '1 second'`, age.Seconds())
		mustHide(t, err)
		expectPurge(t, e, i*2)
	}
}
