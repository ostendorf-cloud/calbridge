// SPDX-License-Identifier: Elastic-2.0

package push

import (
	"context"
	"log/slog"
	"sync"

	"github.com/google/uuid"

	"github.com/ostendorf-cloud/calbridge/internal/db/sqlcgen"
	"github.com/ostendorf-cloud/calbridge/internal/metrics"
	"github.com/ostendorf-cloud/calbridge/internal/syncworker"
)

// QueueSize is how many calendars wait for a pass at most.
const QueueSize = 1000

// Passer passes one connection that claim locks. syncworker.Passer is one.
type Passer interface {
	PassOne(ctx context.Context, claim syncworker.ClaimFunc) (uuid.UUID, bool, error)
}

// Trigger passes the active connections of a calendar that a notification names. The queue is
// bounded and holds each calendar once, so a burst of notifications for one calendar coalesces
// into a run. A full queue drops the notification: polling catches up.
type Trigger struct {
	// Passer runs the passes. It is the one of the sync worker, with the same engine.
	Passer  Passer
	Metrics *metrics.Push
	Logger  *slog.Logger

	queue   chan uuid.UUID
	mu      sync.Mutex
	pending map[uuid.UUID]bool
}

// NewTrigger returns a Trigger with a queue of size slots.
func NewTrigger(p Passer, size int, m *metrics.Push, logger *slog.Logger) *Trigger {
	return &Trigger{
		Passer: p, Metrics: m, Logger: logger,
		queue: make(chan uuid.UUID, size), pending: map[uuid.UUID]bool{},
	}
}

func (t *Trigger) logger() *slog.Logger {
	if t.Logger != nil {
		return t.Logger
	}
	return slog.Default()
}

// Enqueue asks for a pass of the active connections that copy from the calendar. It never
// blocks. It reports false when the queue is full and the request is dropped. A calendar that
// waits already counts as queued.
func (t *Trigger) Enqueue(calendarID uuid.UUID) bool {
	t.mu.Lock()
	defer t.mu.Unlock()
	if t.pending[calendarID] {
		return true
	}
	select {
	case t.queue <- calendarID:
		t.pending[calendarID] = true
		return true
	default:
		return false
	}
}

// Run takes calendars from the queue until ctx ends. It returns nil then.
func (t *Trigger) Run(ctx context.Context) error {
	for {
		select {
		case <-ctx.Done():
			return nil
		case id := <-t.queue:
			// Forget the calendar before the pass: a notification that comes during it asks for
			// another one, because the pass may have read the calendar already.
			t.mu.Lock()
			delete(t.pending, id)
			t.mu.Unlock()
			t.run(ctx, id)
		}
	}
}

// run passes every active connection of the calendar once. A connection that is locked, because a
// pass is running, is skipped: that pass or the next tick of the sync worker reads the change.
func (t *Trigger) run(ctx context.Context, calendarID uuid.UUID) {
	var skip []uuid.UUID
	for ctx.Err() == nil {
		id, ok, err := t.Passer.PassOne(ctx, func(ctx context.Context, q *sqlcgen.Queries) (sqlcgen.Connection, error) {
			return q.ClaimSourceConnection(ctx, sqlcgen.ClaimSourceConnectionParams{
				CalendarID: calendarID, Skip: append([]uuid.UUID{}, skip...),
			})
		})
		if err != nil {
			if ctx.Err() == nil {
				syncworker.DatabaseLogger(t.logger(), err, calendarID).ErrorContext(ctx, "push trigger database error")
			}
			return
		}
		if !ok {
			return
		}
		skip = append(skip, id)
	}
}

// Pending returns how many calendars wait for a pass.
func (t *Trigger) Pending() int { return len(t.queue) }
