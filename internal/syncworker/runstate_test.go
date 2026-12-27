// SPDX-License-Identifier: Elastic-2.0

package syncworker_test

import (
	"context"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/ostendorf-cloud/calbridge/internal/connection"
)

type runState struct {
	Ran, Synced bool
	Code, Side  string
}

func (e *env) runState(t *testing.T, id uuid.UUID) runState {
	t.Helper()
	var s runState
	if err := e.owner.QueryRow(t.Context(), `SELECT last_run_at IS NOT NULL, last_synced_at IS NOT NULL,
		coalesce(last_error_code, ''), coalesce(last_error_side, '') FROM connection_sync_state WHERE connection_id = $1`, id).
		Scan(&s.Ran, &s.Synced, &s.Code, &s.Side); err != nil {
		t.Fatal(err)
	}
	return s
}

func (e *env) needsAttention(t *testing.T, providerCalendar, status string) {
	t.Helper()
	if _, err := e.owner.Exec(t.Context(), `UPDATE calendar_grants SET status = $2, status_reason = CASE WHEN $2 = 'ok' THEN NULL ELSE 'reauthorize' END
		WHERE id = (SELECT grant_id FROM calendars WHERE provider_calendar_id = $1)`, providerCalendar, status); err != nil {
		t.Fatal(err)
	}
}

func TestRunState(t *testing.T) {
	e := newEnv(t)
	e.fake.put("src", meeting("e1"))
	id := e.connection(t, "src", "tgt", "active")
	w := e.worker(time.Minute)

	w.Tick(t.Context())
	if got, want := e.runState(t, id), (runState{Ran: true, Synced: true}); got != want {
		t.Errorf("after success = %+v, want %+v", got, want)
	}
	// A failure keeps the time of the last success.
	e.needsAttention(t, "tgt", "needs_attention")
	w.Tick(t.Context())
	if got, want := e.runState(t, id), (runState{Ran: true, Synced: true, Code: "reauthorize", Side: "target"}); got != want {
		t.Errorf("after a failure = %+v, want %+v", got, want)
	}
	e.needsAttention(t, "tgt", "ok")
	w.Tick(t.Context())
	if got, want := e.runState(t, id), (runState{Ran: true, Synced: true}); got != want {
		t.Errorf("after the next success = %+v, want %+v", got, want)
	}
}

func TestAPassThatRunsIntoItsTimeLimitIsUnfinished(t *testing.T) {
	e := newEnv(t)
	id := e.connection(t, "src", "tgt", "active")
	e.fake.gate["src"] = make(chan struct{})
	w := e.worker(time.Minute)
	w.PassTimeout = time.Second

	w.Tick(t.Context())

	if got, want := e.runState(t, id), (runState{Ran: true, Code: "unfinished"}); got != want {
		t.Errorf("run state = %+v, want %+v", got, want)
	}
}

func TestAPassThatTheServerStopsSavesNothing(t *testing.T) {
	e := newEnv(t)
	id := e.connection(t, "src", "tgt", "active")
	e.fake.gate["src"] = make(chan struct{})
	ctx, cancel := context.WithCancel(t.Context())
	done := make(chan struct{})
	go func() {
		defer close(done)
		e.worker(time.Minute).Tick(ctx)
	}()
	select {
	case <-e.fake.entered:
	case <-time.After(10 * time.Second):
		t.Fatal("the pass did not start")
	}
	cancel()
	<-done

	if got := e.runState(t, id); got != (runState{}) {
		t.Errorf("run state = %+v, want none", got)
	}
}

func TestKeepForgetsTheCopiesWithoutACall(t *testing.T) {
	e := newEnv(t)
	e.fake.put("src", meeting("e1"))
	id := e.connection(t, "src", "tgt", "active")
	w := e.worker(time.Minute)
	w.Tick(t.Context())
	if _, err := e.owner.Exec(t.Context(), `UPDATE connections SET state = 'ending', keep_copies = true WHERE id = $1`, id); err != nil {
		t.Fatal(err)
	}
	// Neither account works any more, and none is needed.
	e.needsAttention(t, "src", "needs_attention")
	e.needsAttention(t, "tgt", "needs_attention")
	reads := e.fake.readsOf("src") + e.fake.readsOf("tgt")

	w.Tick(t.Context())

	if n := e.fake.count("tgt"); n != 1 {
		t.Errorf("events in the target = %d, want the copy to stay", n)
	}
	if got := e.fake.readsOf("src") + e.fake.readsOf("tgt"); got != reads {
		t.Errorf("reads = %d, want %d: keep calls no provider", got, reads)
	}
	for _, table := range []string{"connections", "copies", "connection_sync_state"} {
		if n := e.rows(t, table); n != 0 {
			t.Errorf("%s = %d, want none", table, n)
		}
	}
}

// A pass holds the row of the run state, not the one of the connection, so a person does not
// wait for it (decision 0015).
func TestAChangeDoesNotWaitForARunningPass(t *testing.T) {
	e := newEnv(t)
	if _, err := e.owner.Exec(t.Context(), `INSERT INTO organization_members (organization_id, account_id, role, created_at)
		VALUES ($1, $2, 'owner', now())`, e.org, e.account); err != nil {
		t.Fatal(err)
	}
	e.fake.put("src", meeting("e1"))
	id := e.connection(t, "src", "tgt", "active")
	release := make(chan struct{})
	e.fake.gate["src"] = release
	done := make(chan struct{})
	go func() {
		defer close(done)
		e.worker(time.Minute).Tick(context.WithoutCancel(t.Context()))
	}()
	select {
	case <-e.fake.entered:
	case <-time.After(10 * time.Second):
		t.Fatal("the pass did not start")
	}

	svc := &connection.Service{Pool: e.api, Interval: time.Minute}
	ctx, cancel := context.WithTimeout(t.Context(), time.Second)
	defer cancel()
	if _, err := svc.Pause(ctx, e.account, e.org, id); err != nil {
		t.Errorf("Pause during a pass: %v", err)
	}
	if err := svc.Delete(ctx, e.account, e.org, id, true); err != nil {
		t.Errorf("Delete during a pass: %v", err)
	}
	close(release)
	<-done

	// The next tick ends it.
	e.worker(time.Minute).Tick(t.Context())
	if n := e.rows(t, "connections"); n != 0 {
		t.Errorf("connections = %d, want none", n)
	}
}
