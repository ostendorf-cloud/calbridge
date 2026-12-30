// SPDX-License-Identifier: Elastic-2.0

package syncworker_test

import (
	"context"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/ostendorf-cloud/calbridge/internal/connection"
	"github.com/ostendorf-cloud/calbridge/internal/share"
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

func sharedSource(t *testing.T, e *env) (*env, uuid.UUID, uuid.UUID, uuid.UUID) {
	t.Helper()
	ctx := t.Context()
	sender := &env{owner: e.owner, store: e.store, org: uuid.New(), account: uuid.New()}
	exec := func(query string, args ...any) {
		t.Helper()
		if _, err := e.owner.Exec(ctx, query, args...); err != nil {
			t.Fatal(err)
		}
	}
	exec(`INSERT INTO accounts (id, display_name, state, created_at, updated_at)
		VALUES ($1, 'Sender', 'active', now(), now())`, sender.account)
	exec(`INSERT INTO organizations (id, name, kind, owner_account_id, created_at, updated_at)
		VALUES ($1, 'Sender', 'personal', $2, now(), now())`, sender.org, sender.account)
	exec(`INSERT INTO organization_members (organization_id, account_id, role, created_at)
		VALUES ($1, $2, 'owner', now()), ($3, $4, 'owner', now())`, sender.org, sender.account, e.org, e.account)
	source, target := sender.calendar(t, "src"), e.calendar(t, "tgt")
	shareID, id := uuid.New(), uuid.New()
	exec(`INSERT INTO shares (id, from_organization_id, to_organization_id, to_email, level, state, token_hash,
		expires_at, proposed_by_account_id, accepted_by_account_id, accepted_at, created_at, updated_at, source_calendar_id)
		VALUES ($1, $2, $3, 'b@example.org', 'busy', 'accepted', $4, now() + interval '1 hour', $5, $6, now(), now(), now(), $7)`,
		shareID, sender.org, e.org, make([]byte, 32), sender.account, e.account, source)
	exec(`INSERT INTO connections (id, organization_id, source_calendar_id, target_calendar_id, level, state, created_at, updated_at, share_id)
		VALUES ($1, $2, $3, $4, 'busy', 'active', now(), now(), $5)`, id, e.org, source, target, shareID)
	exec(`INSERT INTO connection_sync_state (connection_id, organization_id, created_at, updated_at)
		VALUES ($1, $2, now(), now())`, id, e.org)
	return sender, shareID, id, source
}

func TestSharedPassAndRemovalWithoutSource(t *testing.T) {
	e := newEnv(t)
	ctx := t.Context()
	sender, shareID, id, source := sharedSource(t, e)
	e.fake.put("src", meeting("e1"))
	w := e.worker(time.Minute)
	w.Tick(ctx)
	if got := e.runState(t, id); got != (runState{Ran: true, Synced: true}) || e.fake.count("tgt") != 1 {
		t.Fatalf("shared pass = %+v, target events = %d", got, e.fake.count("tgt"))
	}
	if _, err := e.owner.Exec(ctx, `UPDATE calendars SET missing_since=now(),gone_at=now() WHERE id=$1`, source); err != nil {
		t.Fatal(err)
	}
	reads := e.fake.readsOf("src")
	w.Tick(ctx)
	if e.fake.readsOf("src") != reads || e.fake.count("tgt") != 1 || e.runState(t, id) != (runState{Ran: true, Synced: true}) {
		t.Fatal("gone source changed pass state or copies")
	}
	e.needsAttention(t, "src", "needs_attention")
	svc := &connection.Service{Pool: e.api, Interval: time.Minute}
	if err := svc.Delete(ctx, e.account, e.org, id, false); err != nil {
		t.Fatal(err)
	}
	w.Tick(ctx)
	if e.fake.readsOf("src") != reads || e.fake.count("tgt") != 0 || e.rows(t, "connections") != 0 {
		t.Fatal("removal read the source or left the copy or connection behind")
	}
	var released bool
	if err := e.owner.QueryRow(ctx, `SELECT source_calendar_id IS NULL AND state = 'ended' FROM shares WHERE id = $1`, shareID).Scan(&released); err != nil || !released {
		t.Fatalf("released = %v, error = %v", released, err)
	}
	shares := share.Service{Pool: e.api}
	if err := shares.Hide(ctx, e.account, e.org, shareID); err != nil {
		t.Fatal(err)
	}
	if err := shares.Hide(ctx, sender.account, sender.org, shareID); err != nil {
		t.Fatal(err)
	}
}

func TestGoneEndpointKeepsCopiesUntilEnd(t *testing.T) {
	for _, side := range []string{"src", "tgt"} {
		for _, keep := range []bool{false, true} {
			e := newEnv(t)
			ctx := t.Context()
			id := e.connection(t, "src", "tgt", "active")
			e.fake.put("src", meeting("e1"))
			w := e.worker(time.Minute)
			w.Tick(ctx)
			exec := func(query string, args ...any) {
				t.Helper()
				if _, err := e.owner.Exec(ctx, query, args...); err != nil {
					t.Fatal(err)
				}
			}
			exec(`UPDATE copies SET state='needs_attention', needs_attention_since=now()-interval '16 days'`)
			exec(`UPDATE calendars SET missing_since=now(),gone_at=now() WHERE provider_calendar_id=$1`, side)
			reads := e.fake.readsOf("src") + e.fake.readsOf("tgt")
			w.Tick(ctx)
			if e.fake.count("tgt") != 1 || e.fake.readsOf("src")+e.fake.readsOf("tgt") != reads || e.runState(t, id) != (runState{Ran: true, Synced: true}) {
				t.Fatalf("pass or sweep changed copies for %s", side)
			}
			exec(`UPDATE calendars SET missing_since=NULL,gone_at=NULL,returned_at=now() WHERE provider_calendar_id=$1`, side)
			e.needsAttention(t, "src", "needs_attention")
			w.Tick(ctx)
			if e.fake.count("tgt") != 1 {
				t.Fatal("first failure after return removed copies")
			}
			e.needsAttention(t, "src", "ok")
			w.Tick(ctx)
			var state string
			if err := e.owner.QueryRow(ctx, `SELECT state FROM copies WHERE connection_id=$1`, id).Scan(&state); err != nil || state != "synced" {
				t.Fatalf("return: %s %v", state, err)
			}
			exec(`UPDATE calendars SET missing_since=now(),gone_at=now() WHERE provider_calendar_id=$1`, side)
			exec(`UPDATE connections SET state='ending',keep_copies=$1 WHERE id=$2`, keep, id)
			w.Tick(ctx)
			if (e.fake.count("tgt") == 1) != keep || e.rows(t, "connections") != 0 {
				t.Fatalf("end with %s missing, keep=%v", side, keep)
			}
		}
	}
}
