// SPDX-License-Identifier: Elastic-2.0

package push_test

import (
	"bytes"
	"context"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/ostendorf-cloud/calbridge/internal/connector"
	"github.com/ostendorf-cloud/calbridge/internal/push"
)

func TestKeeperWatchesOnlyWatchableCalendars(t *testing.T) {
	e := newEnv(t)
	grant := e.grant(t, "main")
	active := e.calendar(t, grant, "active-source", true)
	paused := e.calendar(t, grant, "paused-source", true)
	ending := e.calendar(t, grant, "ending-source", true)
	unconnected := e.calendar(t, grant, "no-connection", true)
	untracked := e.calendar(t, grant, "untracked-source", false)
	target := e.calendar(t, grant, "target", true)
	e.connection(t, active, target, "active")
	e.connection(t, paused, target, "paused")
	e.connection(t, ending, target, "ending")
	e.connection(t, untracked, target, "active")
	_ = unconnected

	// A grant that needs attention is left alone, and so is one of Microsoft.
	other := e.grant(t, "attention")
	e.connection(t, e.calendar(t, other, "attention-source", true), target, "active")
	if _, err := e.owner.Exec(t.Context(), `UPDATE calendar_grants SET status = 'needs_attention', status_reason = 'reauthorize' WHERE id = $1`, other); err != nil {
		t.Fatal(err)
	}

	k := e.keeper()
	k.Tick(t.Context())

	watches := e.prov.watched()
	if len(watches) != 1 || watches[0].calendar != "active-source" {
		t.Fatalf("watched = %+v, want the active source only", watches)
	}
	w := watches[0]
	if w.channel.Address != address || w.channel.ID == "" || w.channel.Token == "" {
		t.Errorf("channel = %+v", w.channel)
	}
	rows := e.channels(t)
	if len(rows) != 1 {
		t.Fatalf("channels = %d, want 1", len(rows))
	}
	r := rows[0]
	if r.ID.String() != w.channel.ID || r.CalendarID != active || r.ResourceID != "resource-1" {
		t.Errorf("row = %+v", r)
	}
	if !bytes.Equal(r.TokenHash, push.HashToken(w.channel.Token)) || bytes.Contains(r.TokenHash, []byte(w.channel.Token)) {
		t.Error("the row does not hold the hash of the token sent to Google")
	}
	if !r.ExpiresAt.Equal(t0.Add(7*24*time.Hour)) || !r.RenewAt.Equal(t0.Add(6*24*time.Hour)) {
		t.Errorf("expires %v, renew %v", r.ExpiresAt, r.RenewAt)
	}
	if strings.Contains(e.logs.String(), w.channel.Token) {
		t.Errorf("the token shows in the log:\n%s", e.logs.String())
	}

	// A second tick has nothing to do.
	k.Tick(t.Context())
	if got := len(e.prov.watched()); got != 1 {
		t.Errorf("watch calls after the second tick = %d, want 1", got)
	}
	if got := len(e.prov.stopped()); got != 0 {
		t.Errorf("stop calls = %d, want 0", got)
	}
}

func TestKeeperStopsTheChannelOfACalendarThatIsNotWatchedAnyMore(t *testing.T) {
	e := newEnv(t)
	grant := e.grant(t, "main")
	src := e.calendar(t, grant, "src", true)
	conn := e.connection(t, src, e.calendar(t, grant, "tgt", true), "active")
	k := e.keeper()
	k.Tick(t.Context())
	rows := e.channels(t)
	if len(rows) != 1 {
		t.Fatalf("channels = %d, want 1", len(rows))
	}

	e.setState(t, conn, "paused")
	k.Tick(t.Context())

	stops := e.prov.stopped()
	if len(stops) != 1 || stops[0].channel != rows[0].ID.String() || stops[0].resource != "resource-1" {
		t.Errorf("stops = %+v, want the channel %v", stops, rows[0].ID)
	}
	if n := len(e.channels(t)); n != 0 {
		t.Errorf("channels left = %d, want 0", n)
	}

	// Active again: a new channel.
	e.setState(t, conn, "active")
	k.Tick(t.Context())
	if n := len(e.channels(t)); n != 1 {
		t.Errorf("channels after the connection is active again = %d, want 1", n)
	}
}

func TestKeeperRenewsAtTheMarginBeforeTheEnd(t *testing.T) {
	tests := []struct {
		name     string
		lifetime time.Duration
		margin   time.Duration
	}{
		{"a week: a day before the end", 7 * 24 * time.Hour, 24 * time.Hour},
		{"thirty hours: half of it", 30 * time.Hour, 15 * time.Hour},
		{"two hours: half of it", 2 * time.Hour, time.Hour},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			e := newEnv(t)
			e.prov.lifetime = tt.lifetime
			e.source(t, "src")
			k := e.keeper()
			k.Tick(t.Context())
			first := e.channels(t)
			if len(first) != 1 {
				t.Fatalf("channels = %d, want 1", len(first))
			}
			expires := t0.Add(tt.lifetime)

			// A minute before the margin: nothing happens.
			e.clock.set(expires.Add(-tt.margin - time.Minute))
			k.Tick(t.Context())
			if got := len(e.prov.watched()); got != 1 {
				t.Fatalf("watch calls a minute early = %d, want 1", got)
			}
			if got := e.channels(t); len(got) != 1 || got[0].ID != first[0].ID {
				t.Fatalf("channels a minute early = %+v", got)
			}

			// At the margin: a new channel, and the old one is stopped and gone.
			e.clock.set(expires.Add(-tt.margin))
			k.Tick(t.Context())
			if got := len(e.prov.watched()); got != 2 {
				t.Fatalf("watch calls at the margin = %d, want 2", got)
			}
			now := e.channels(t)
			if len(now) != 1 || now[0].ID == first[0].ID || bytes.Equal(now[0].TokenHash, first[0].TokenHash) {
				t.Fatalf("channels after the renewal = %+v, want one with a new ID and a new hash", now)
			}
			stops := e.prov.stopped()
			if len(stops) != 1 || stops[0].channel != first[0].ID.String() || stops[0].resource != first[0].ResourceID {
				t.Errorf("stops = %+v", stops)
			}
			// The new channel is for the same calendar and is not due again.
			if now[0].CalendarID != first[0].CalendarID || !now[0].RenewAt.After(e.clock.now()) {
				t.Errorf("new channel = %+v", now[0])
			}
		})
	}
}

func TestKeeperReplacesAnExpiredChannel(t *testing.T) {
	e := newEnv(t)
	src := e.source(t, "src")
	old := e.channel(t, src, "old-token", "old-resource", t0.Add(-time.Hour))
	c := &push.Channels{Pool: e.api, Now: e.clock.now}
	n := push.Notification{ChannelID: old.String(), Token: "old-token", ResourceID: "old-resource"}
	if _, _, ok, err := c.Verify(t.Context(), n); err != nil || ok {
		t.Fatalf("Verify of the expired channel: ok = %v, %v", ok, err)
	}

	e.keeper().Tick(t.Context())

	rows := e.channels(t)
	if len(rows) != 1 || rows[0].ID == old || bytes.Equal(rows[0].TokenHash, push.HashToken("old-token")) {
		t.Fatalf("channels = %+v, want one new channel", rows)
	}
	if stops := e.prov.stopped(); len(stops) != 1 || stops[0] != (stopCall{channel: old.String(), resource: "old-resource"}) {
		t.Errorf("stops = %+v, want the old channel", stops)
	}
	if _, _, ok, err := c.Verify(t.Context(), n); err != nil || ok {
		t.Errorf("the old channel still verifies: %v, %v", ok, err)
	}
}

func TestKeeperDeletesTheOldRowWhenTheStopFails(t *testing.T) {
	e := newEnv(t)
	src := e.source(t, "src")
	old := e.channel(t, src, "tok", "res", t0.Add(-time.Hour))
	e.prov.stopErr = connector.CodeUnavailable

	e.keeper().Tick(t.Context())

	rows := e.channels(t)
	if len(rows) != 1 || rows[0].ID == old {
		t.Fatalf("channels = %+v, want only the new channel", rows)
	}
	if got := len(e.prov.stopped()); got != 1 {
		t.Errorf("stop calls = %d, want 1", got)
	}
	if status, _ := e.grantStatus(t, e.grantOf(t, src)); status != "ok" {
		t.Errorf("grant status = %q, want ok", status)
	}
}

func TestKeeperAnswersToTheCodesOfGoogle(t *testing.T) {
	tests := []struct {
		name       string
		code       connector.Code
		wantStatus string
		wantReason string
		wantTries  int
	}{
		// A rejected token is refreshed once and tried again, and then the person has to act.
		{"reauthorize", connector.CodeReauthorize, "needs_attention", "reauthorize", 2},
		{"throttled", connector.CodeThrottled, "ok", "", 1},
		{"forbidden", connector.CodeForbidden, "ok", "", 1},
		{"unavailable", connector.CodeUnavailable, "ok", "", 1},
		{"invalid response", connector.CodeInvalidResponse, "ok", "", 1},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			e := newEnv(t)
			src := e.source(t, "src")
			e.prov.watchErr = tt.code
			e.keeper().Tick(t.Context())

			status, reason := e.grantStatus(t, e.grantOf(t, src))
			if status != tt.wantStatus || reason != tt.wantReason {
				t.Errorf("grant = %q, %q, want %q, %q", status, reason, tt.wantStatus, tt.wantReason)
			}
			if got := len(e.prov.watched()); got != tt.wantTries {
				t.Errorf("watch calls = %d, want %d", got, tt.wantTries)
			}
			if got := len(e.channels(t)); got != 0 {
				t.Errorf("channels = %d, want none", got)
			}

			// The next tick tries again, unless the grant needs the person.
			e.prov.watchErr = ""
			e.keeper().Tick(t.Context())
			want := 1
			if tt.wantStatus != "ok" {
				want = 0
			}
			if got := len(e.channels(t)); got != want {
				t.Errorf("channels after the next tick = %d, want %d", got, want)
			}
		})
	}
}

func TestKeeperRefreshesAnExpiredAccessToken(t *testing.T) {
	e := newEnv(t)
	e.source(t, "src")
	e.clock.set(t0.Add(2 * time.Hour)) // the credential of the grant ended an hour ago
	e.keeper().Tick(t.Context())
	if e.prov.refresh != 1 {
		t.Errorf("refreshes = %d, want 1", e.prov.refresh)
	}
	if got := len(e.channels(t)); got != 1 {
		t.Errorf("channels = %d, want 1", got)
	}
}

func TestTwoKeepersMakeOneChannel(t *testing.T) {
	e := newEnv(t)
	e.source(t, "src")
	e.prov.gate = make(chan struct{})

	first := e.keeper()
	var wg sync.WaitGroup
	wg.Go(func() { first.Tick(t.Context()) })
	// The first keeper holds the grant and waits in the call to Google.
	<-e.prov.entered

	// The second one finds the grant locked and does nothing.
	e.keeper().Tick(t.Context())
	if got := len(e.prov.watched()); got != 0 {
		t.Fatalf("the second keeper called Google %d times", got)
	}

	close(e.prov.gate)
	wg.Wait()
	if got := len(e.prov.watched()); got != 1 {
		t.Errorf("watch calls = %d, want 1", got)
	}
	if got := len(e.channels(t)); got != 1 {
		t.Errorf("channels = %d, want 1", got)
	}

	// A third tick sees the stored channel.
	e.keeper().Tick(t.Context())
	if got := len(e.prov.watched()); got != 1 {
		t.Errorf("watch calls after another tick = %d, want 1", got)
	}
}

func TestKeeperRunNeedsItsSettings(t *testing.T) {
	t.Parallel()

	for name, k := range map[string]*push.Keeper{
		"no interval": {Provider: newFakeProvider(time.Now), Address: address},
		"no provider": {Interval: time.Minute, Address: address},
		"no address":  {Interval: time.Minute, Provider: newFakeProvider(time.Now)},
	} {
		if err := k.Run(t.Context()); err == nil {
			t.Errorf("%s: Run succeeded", name)
		}
	}
}

func TestKeeperRunStopsWithItsContext(t *testing.T) {
	e := newEnv(t)
	e.source(t, "src")
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	done := make(chan error, 1)
	go func() { done <- e.keeper().Run(ctx) }()
	// The first tick runs at once.
	deadline := time.Now().Add(10 * time.Second)
	for len(e.prov.watched()) == 0 {
		if time.Now().After(deadline) {
			t.Fatal("the first tick did not run")
		}
		time.Sleep(5 * time.Millisecond)
	}
	cancel()
	if err := <-done; err != nil {
		t.Errorf("Run = %v", err)
	}
}

func TestKeeperStopsGoneCalendar(t *testing.T) {
	e := newEnv(t)
	grant := e.grant(t, "main")
	src := e.calendar(t, grant, "src", true)
	e.connection(t, src, e.calendar(t, grant, "tgt", true), "active")
	k := e.keeper()
	k.Tick(t.Context())
	if _, err := e.owner.Exec(t.Context(), `UPDATE calendars SET missing_since=now(),gone_at=now() WHERE id=$1`, src); err != nil {
		t.Fatal(err)
	}
	k.Tick(t.Context())
	k.Tick(t.Context())
	if len(e.channels(t)) != 0 || len(e.prov.stopped()) != 1 {
		t.Fatal("channel still active")
	}
}
