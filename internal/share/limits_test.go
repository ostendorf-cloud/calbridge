// SPDX-License-Identifier: Elastic-2.0

package share_test

import (
	"errors"
	"sync"
	"testing"
	"time"

	"github.com/ostendorf-cloud/calbridge/internal/config"
	"github.com/ostendorf-cloud/calbridge/internal/share"
)

func limitOf(t *testing.T, err error) string {
	t.Helper()
	var le *share.LimitError
	if !errors.As(err, &le) {
		t.Fatalf("error = %v, want a *LimitError", err)
	}
	if !errors.Is(err, share.ErrLimit) {
		t.Fatalf("%v is not ErrLimit", err)
	}
	return le.Limit
}

func TestOpenOffersStopAtTheLimit(t *testing.T) {
	e := newEnv(t, config.ShareLimits{MaxOpenOffers: 2, MaxAccepted: 20, MaxOffersPerDay: 50, OfferTTL: 24 * time.Hour})
	a := e.person(t, "Anna", "en")
	first, _ := e.offer(t, a, "b1@example.org", share.LevelBusy)
	e.offer(t, a, "b2@example.org", share.LevelBusy)

	_, err := e.Svc.Offer(t.Context(), a.Account, a.Org, "b3@example.org", share.LevelBusy)
	if got := limitOf(t, err); got != share.LimitOpenOffers {
		t.Errorf("limit = %q", got)
	}
	if n := len(e.Mail.Messages()); n != 2 {
		t.Errorf("%d mails, want 2: a refused offer sends none", n)
	}
	// Ending an offer frees a place.
	if err := e.Svc.End(t.Context(), a.Account, a.Org, first.ID); err != nil {
		t.Fatal(err)
	}
	e.offer(t, a, "b3@example.org", share.LevelBusy)
	// An expired offer does not count.
	e.Time.Advance(25 * time.Hour)
	e.offer(t, a, "b4@example.org", share.LevelBusy)
	e.offer(t, a, "b5@example.org", share.LevelBusy)
}

func TestAcceptedSharesStopAtTheLimit(t *testing.T) {
	e := newEnv(t, config.ShareLimits{MaxOpenOffers: 10, MaxAccepted: 2, MaxOffersPerDay: 50, OfferTTL: 24 * time.Hour})
	a := e.person(t, "Anna", "en")
	b := e.person(t, "Ben", "en")
	c := e.person(t, "Cleo", "en")
	d := e.person(t, "Dora", "en")
	e.shared(t, a, b, share.LevelBusy)
	e.shared(t, a, c, share.LevelBusy)

	// The offering side is at the limit.
	_, err := e.Svc.Offer(t.Context(), a.Account, a.Org, "dora@example.org", share.LevelBusy)
	if got := limitOf(t, err); got != share.LimitAccepted {
		t.Errorf("Offer: limit = %q", got)
	}
	// The accepting side is at the limit: B has one share, and takes a second and a third from D.
	e.shared(t, d, b, share.LevelBusy)
	_, token := e.offer(t, d, "ben@example.org", share.LevelBusy)
	_, err = e.Svc.Accept(t.Context(), b.Account, token)
	if got := limitOf(t, err); got != share.LimitAccepted {
		t.Errorf("Accept: limit = %q", got)
	}
	if n := count(t, e.Owner, `SELECT count(*) FROM shares WHERE state = 'accepted'`); n != 3 {
		t.Errorf("%d accepted shares, want 3", n)
	}
	// After one ends, the accept works. The token was not used up.
	list, _ := listAll(t, e.Svc, b.Account, b.Org)
	if err := e.Svc.End(t.Context(), b.Account, b.Org, list[len(list)-1].ID); err != nil {
		t.Fatal(err)
	}
	if _, err := e.Svc.Accept(t.Context(), b.Account, token); err != nil {
		t.Errorf("Accept after an end: %v", err)
	}
}

func TestOffersOfADayStopAtTheLimit(t *testing.T) {
	e := newEnv(t, config.ShareLimits{MaxOpenOffers: 50, MaxAccepted: 20, MaxOffersPerDay: 5, OfferTTL: 24 * time.Hour})
	a := e.person(t, "Anna", "en")
	b := e.person(t, "Ben", "en")
	var now time.Time
	if err := e.Owner.QueryRow(t.Context(), "SELECT now()").Scan(&now); err != nil {
		t.Fatal(err)
	}
	e.Time.Advance(now.Sub(e.Time.Now()))
	for i := range 5 {
		s, _ := e.offer(t, a, "ben@example.org", share.LevelBusy)
		// Ending offers does not give them back: the limit counts what was sent.
		if err := e.Svc.End(t.Context(), a.Account, a.Org, s.ID); err != nil {
			t.Fatalf("End %d: %v", i, err)
		}
		mustHide(t, e.Svc.Hide(t.Context(), a.Account, a.Org, s.ID))
		expectPurge(t, e, 0)
		e.Time.Advance(time.Hour)
	}
	_, err := e.Svc.Offer(t.Context(), a.Account, a.Org, "ben@example.org", share.LevelBusy)
	if got := limitOf(t, err); got != share.LimitOffersPerDay {
		t.Errorf("limit = %q", got)
	}
	// Another organization has its own count.
	e.offer(t, b, "anna@example.org", share.LevelBusy)
	// 24 hours after the first offer, a place is free again.
	e.Time.Advance(19*time.Hour + time.Second)
	e.offer(t, a, "ben@example.org", share.LevelBusy)
}

func TestParallelOffersCannotPassTheLimit(t *testing.T) {
	const limit = 5
	e := newEnv(t, config.ShareLimits{MaxOpenOffers: limit, MaxAccepted: 20, MaxOffersPerDay: 50, OfferTTL: 24 * time.Hour})
	a := e.person(t, "Anna", "en")

	var wg sync.WaitGroup
	results := make([]error, concurrentCallers)
	for i := range concurrentCallers {
		wg.Go(func() {
			_, results[i] = e.Svc.Offer(t.Context(), a.Account, a.Org, "ben@example.org", share.LevelBusy)
		})
	}
	wg.Wait()

	var ok, limited int
	for _, err := range results {
		switch {
		case err == nil:
			ok++
		case errors.Is(err, share.ErrLimit):
			limited++
		default:
			t.Errorf("unexpected error: %v", err)
		}
	}
	if ok != limit || limited != concurrentCallers-limit {
		t.Errorf("%d offers made and %d refused, want %d and %d", ok, limited, limit, concurrentCallers-limit)
	}
	if n := count(t, e.Owner, `SELECT count(*) FROM shares`); n != limit {
		t.Errorf("%d shares stored, want %d", n, limit)
	}
	if n := len(e.Mail.Messages()); n != limit {
		t.Errorf("%d mails, want %d", n, limit)
	}
}

func TestParallelAcceptsOfOneTokenWorkOnce(t *testing.T) {
	e := newEnv(t, defaultLimits)
	a := e.person(t, "Anna", "en")
	b := e.person(t, "Ben", "en")
	c := e.person(t, "Cleo", "en")
	_, token := e.offer(t, a, "ben@example.org", share.LevelBusy)

	var wg sync.WaitGroup
	results := make([]error, concurrentCallers)
	for i := range concurrentCallers {
		who := b
		if i%2 == 1 {
			who = c
		}
		wg.Go(func() {
			_, results[i] = e.Svc.Accept(t.Context(), who.Account, token)
		})
	}
	wg.Wait()
	var ok int
	for _, err := range results {
		switch {
		case err == nil:
			ok++
		case errors.Is(err, share.ErrInvalid):
		default:
			t.Errorf("unexpected error: %v", err)
		}
	}
	if ok != 1 {
		t.Errorf("%d accepts worked, want 1", ok)
	}
	if n := count(t, e.Owner, `SELECT count(*) FROM audit_events WHERE action = 'share.accepted'`); n != 2 {
		t.Errorf("%d accept audit rows, want 2", n)
	}
}
