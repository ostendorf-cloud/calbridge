// SPDX-License-Identifier: Elastic-2.0

package push_test

import (
	"context"
	"sync"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/prometheus/client_golang/prometheus"
	"github.com/prometheus/client_golang/prometheus/testutil"

	"github.com/ostendorf-cloud/calbridge/internal/connector"
	"github.com/ostendorf-cloud/calbridge/internal/metrics"
	"github.com/ostendorf-cloud/calbridge/internal/push"
	"github.com/ostendorf-cloud/calbridge/internal/syncworker"
)

// countingPasser counts the runs of the trigger: each run asks for one connection first.
type countingPasser struct {
	mu    sync.Mutex
	calls int
	first chan struct{}
}

func (p *countingPasser) PassOne(context.Context, syncworker.ClaimFunc) (uuid.UUID, bool, error) {
	p.mu.Lock()
	p.calls++
	n := p.calls
	p.mu.Unlock()
	if n == 1 {
		close(p.first)
	}
	return uuid.Nil, false, nil
}

func (p *countingPasser) count() int {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.calls
}

func meeting(id string) connector.Event {
	start := time.Now().UTC().Truncate(time.Hour).Add(24 * time.Hour)
	return connector.Event{ID: id, Start: start, End: start.Add(time.Hour), Busy: connector.BusyBusy, Title: "Dinner with X"}
}

func TestTriggerPassesTheActiveConnectionsOfTheSource(t *testing.T) {
	e := newEnv(t)
	grant := e.grant(t, "main")
	src := e.calendar(t, grant, "src", true)
	otherSrc := e.calendar(t, grant, "other-src", true)
	pausedSrc := e.calendar(t, grant, "paused-src", true)
	t1 := e.calendar(t, grant, "t1", true)
	t2 := e.calendar(t, grant, "t2", true)
	t3 := e.calendar(t, grant, "t3", true)
	t4 := e.calendar(t, grant, "t4", true)
	e.connection(t, src, t1, "active")
	e.connection(t, src, t2, "active")
	e.connection(t, src, t3, "paused")
	e.connection(t, otherSrc, t4, "active")
	e.connection(t, pausedSrc, e.calendar(t, grant, "t5", true), "paused")
	e.prov.put("src", meeting("e1"))
	e.prov.put("other-src", meeting("e2"))
	e.prov.put("paused-src", meeting("e3"))

	tr := push.NewTrigger(e.passer(), push.QueueSize, nil, e.logger)
	if !tr.Enqueue(src) {
		t.Fatal("Enqueue = false")
	}
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	done := make(chan error, 1)
	go func() { done <- tr.Run(ctx) }()
	deadline := time.Now().Add(20 * time.Second)
	for e.prov.count("t1") == 0 || e.prov.count("t2") == 0 {
		if time.Now().After(deadline) {
			t.Fatal("the connections of the source were not passed")
		}
		time.Sleep(10 * time.Millisecond)
	}
	// The queue is empty and the run is over once the pending count is gone and a call returns.
	cancel()
	if err := <-done; err != nil {
		t.Fatal(err)
	}

	if e.prov.count("t1") != 1 || e.prov.count("t2") != 1 {
		t.Errorf("copies in the targets of the source = %d, %d, want 1 each", e.prov.count("t1"), e.prov.count("t2"))
	}
	for _, name := range []string{"t3", "t4", "t5"} {
		if n := e.prov.count(name); n != 0 {
			t.Errorf("%s got %d copies: a paused connection or another source was passed", name, n)
		}
	}
	e.prov.mu.Lock()
	defer e.prov.mu.Unlock()
	if e.prov.reads["other-src"] != 0 || e.prov.reads["paused-src"] != 0 {
		t.Errorf("reads = %v", e.prov.reads)
	}
}

func TestTriggerSkipsAConnectionThatIsBeingPassed(t *testing.T) {
	e := newEnv(t)
	grant := e.grant(t, "main")
	src := e.calendar(t, grant, "src", true)
	locked := e.connection(t, src, e.calendar(t, grant, "t1", true), "active")
	e.connection(t, src, e.calendar(t, grant, "t2", true), "active")
	e.prov.put("src", meeting("e1"))

	// Another replica holds the row of one connection.
	tx, err := e.owner.Begin(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = tx.Rollback(context.WithoutCancel(t.Context())) }()
	if _, err := tx.Exec(t.Context(), `SELECT connection_id FROM connection_sync_state WHERE connection_id = $1 FOR NO KEY UPDATE`, locked); err != nil {
		t.Fatal(err)
	}

	tr := push.NewTrigger(e.passer(), push.QueueSize, nil, e.logger)
	tr.Enqueue(src)
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	done := make(chan error, 1)
	go func() { done <- tr.Run(ctx) }()
	deadline := time.Now().Add(20 * time.Second)
	for e.prov.count("t2") == 0 {
		if time.Now().After(deadline) {
			t.Fatal("the free connection was not passed")
		}
		time.Sleep(10 * time.Millisecond)
	}
	cancel()
	if err := <-done; err != nil {
		t.Fatal(err)
	}
	if n := e.prov.count("t1"); n != 0 {
		t.Errorf("the locked connection was passed: %d copies", n)
	}
}

func TestTriggerCoalescesABurst(t *testing.T) {
	t.Parallel()

	p := &countingPasser{first: make(chan struct{})}
	tr := push.NewTrigger(p, push.QueueSize, nil, nil)
	cal := uuid.New()
	for range 10 {
		if !tr.Enqueue(cal) {
			t.Fatal("Enqueue = false")
		}
	}
	if got := tr.Pending(); got != 1 {
		t.Fatalf("pending = %d, want 1", got)
	}
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	done := make(chan error, 1)
	go func() { done <- tr.Run(ctx) }()
	<-p.first
	cancel()
	if err := <-done; err != nil {
		t.Fatal(err)
	}
	if got := p.count(); got > 2 {
		t.Errorf("runs = %d, want at most 2", got)
	}
}

func TestTriggerDropsWhenTheQueueIsFull(t *testing.T) {
	t.Parallel()

	tr := push.NewTrigger(&countingPasser{first: make(chan struct{})}, 2, nil, nil)
	a, b, c := uuid.New(), uuid.New(), uuid.New()
	if !tr.Enqueue(a) || !tr.Enqueue(b) {
		t.Fatal("the first two did not fit")
	}
	if tr.Enqueue(c) {
		t.Error("a third calendar fit into a queue of two")
	}
	// A calendar that waits already is not a new entry.
	if !tr.Enqueue(a) {
		t.Error("a queued calendar was dropped")
	}
	if got := tr.Pending(); got != 2 {
		t.Errorf("pending = %d, want 2", got)
	}
}

func newReceiver(t *testing.T, e *env, queue int) (*push.Receiver, *push.Trigger, *prometheus.Registry) {
	t.Helper()
	reg := prometheus.NewRegistry()
	pm, err := metrics.RegisterPush(reg)
	if err != nil {
		t.Fatal(err)
	}
	tr := push.NewTrigger(&countingPasser{first: make(chan struct{})}, queue, pm, e.logger)
	return &push.Receiver{
		Channels: &push.Channels{Pool: e.api, Now: e.clock.now}, Trigger: tr, Metrics: pm, Logger: e.logger,
	}, tr, reg
}

func notifications(t *testing.T, reg *prometheus.Registry, result string) float64 {
	t.Helper()
	families, err := reg.Gather()
	if err != nil {
		t.Fatal(err)
	}
	for _, f := range families {
		if f.GetName() != "calbridge_push_notifications_total" {
			continue
		}
		for _, m := range f.GetMetric() {
			if m.GetLabel()[0].GetValue() == result {
				return m.GetCounter().GetValue()
			}
		}
	}
	return -1
}

func TestReceiverEnqueuesOnlyAValidNotification(t *testing.T) {
	e := newEnv(t)
	cal := e.source(t, "src")
	id := e.channel(t, cal, "tok", "res", t0.Add(time.Hour))
	expired := e.channel(t, cal, "tok", "res", t0.Add(-time.Hour))
	r, tr, reg := newReceiver(t, e, push.QueueSize)

	forged := []push.Notification{
		{ChannelID: id.String(), Token: "forged", ResourceID: "res", State: "exists"},
		{ChannelID: id.String(), Token: "tok", ResourceID: "other", State: "exists"},
		{ChannelID: expired.String(), Token: "tok", ResourceID: "res", State: "exists"},
		{ChannelID: uuid.NewString(), Token: "tok", ResourceID: "res", State: "exists"},
		{ChannelID: "garbage", Token: "tok", ResourceID: "res", State: "exists"},
	}
	for _, n := range forged {
		r.Receive(t.Context(), n)
	}
	if got := tr.Pending(); got != 0 {
		t.Fatalf("pending after %d forged notifications = %d, want 0", len(forged), got)
	}
	if got := notifications(t, reg, metrics.PushIgnored); got != float64(len(forged)) {
		t.Errorf("ignored = %v, want %d", got, len(forged))
	}

	r.Receive(t.Context(), push.Notification{ChannelID: id.String(), Token: "tok", ResourceID: "res", State: "exists"})
	if got := tr.Pending(); got != 1 {
		t.Errorf("pending after a valid notification = %d, want 1", got)
	}
	if got := notifications(t, reg, metrics.PushAccepted); got != 1 {
		t.Errorf("accepted = %v, want 1", got)
	}
}

func TestReceiverCountsADroppedNotification(t *testing.T) {
	e := newEnv(t)
	a := e.channel(t, e.source(t, "a"), "tok", "res", t0.Add(time.Hour))
	b := e.channel(t, e.source(t, "b"), "tok", "res", t0.Add(time.Hour))
	r, tr, reg := newReceiver(t, e, 1)

	r.Receive(t.Context(), push.Notification{ChannelID: a.String(), Token: "tok", ResourceID: "res", State: "exists"})
	r.Receive(t.Context(), push.Notification{ChannelID: b.String(), Token: "tok", ResourceID: "res", State: "exists"})

	if got := tr.Pending(); got != 1 {
		t.Errorf("pending = %d, want 1", got)
	}
	if notifications(t, reg, metrics.PushAccepted) != 1 || notifications(t, reg, metrics.PushDropped) != 1 {
		t.Errorf("accepted = %v, dropped = %v, want 1 and 1",
			notifications(t, reg, metrics.PushAccepted), notifications(t, reg, metrics.PushDropped))
	}
	if n, err := testutil.GatherAndCount(reg, "calbridge_push_notifications_total"); err != nil || n != 4 {
		t.Errorf("series = %d, %v, want 4", n, err)
	}
}
