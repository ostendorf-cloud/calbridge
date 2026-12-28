// SPDX-License-Identifier: Elastic-2.0

// Package syncworker runs the sync engine on a fixed interval: every tick passes each active
// connection once, ends the connections that are ending, sweeps the copies that waited too long
// and then lets the deletion of accounts go on (Deletions): an account that is deleted ends its
// connections, and this worker removes their copies before the account goes. The unit of work is
// a connection. Replicas never pass one connection at the same time: its row is locked in a
// transaction that spans the pass, and the engine works in its own transactions meanwhile.
//
// Within one replica, Pass and Sweep never run at once. Across replicas, Pass is locked per
// connection and Sweep is not: it may touch a connection that another replica is passing. Both
// only move the copies that waited 14 days in needs_attention to removing and retry deletes, so
// the overlap is accepted. A connection is passed once per tick by each replica that runs a
// tick.
//
// The row that is locked is the one of the run state (decision 0015), so a person changes a
// connection without waiting for a pass. The same transaction saves when the pass ran and why
// it failed.
package syncworker

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/ostendorf-cloud/calbridge/internal/connector"
	"github.com/ostendorf-cloud/calbridge/internal/db"
	"github.com/ostendorf-cloud/calbridge/internal/db/sqlcgen"
	"github.com/ostendorf-cloud/calbridge/internal/syncengine"
)

// DefaultPassTimeout is the longest a pass over one connection takes.
const DefaultPassTimeout = 5 * time.Minute

// Worker passes the connections.
type Worker struct {
	Pool   *pgxpool.Pool
	Engine *syncengine.Engine
	// Interval is the time between two ticks.
	Interval time.Duration
	// PassTimeout bounds one connection. The default is DefaultPassTimeout.
	PassTimeout time.Duration
	Logger      *slog.Logger
	// Now is the clock. The default is time.Now.
	Now func() time.Time
	// Deletions finishes the deletion of the accounts that wait for it. It runs after the sweep
	// of each tick. It is optional.
	Deletions interface{ FinishDeletions(context.Context) error }
}

func (w *Worker) now() time.Time {
	if w.Now != nil {
		return w.Now().UTC()
	}
	return time.Now().UTC()
}

func (w *Worker) logger() *slog.Logger {
	if w.Logger != nil {
		return w.Logger
	}
	return slog.Default()
}

// Run ticks at once and then every Interval until ctx ends. It returns nil then.
func (w *Worker) Run(ctx context.Context) error {
	if w.Interval <= 0 {
		return errors.New("syncworker: the interval must be positive")
	}
	ticker := time.NewTicker(w.Interval)
	defer ticker.Stop()
	for {
		w.Tick(ctx)
		select {
		case <-ctx.Done():
			return nil
		case <-ticker.C:
		}
	}
}

// Tick passes every connection that is active or ending once, and then sweeps. A connection that
// fails is not tried again in the same tick, and the next one goes on. A database error ends
// the tick.
func (w *Worker) Tick(ctx context.Context) {
	var skip []uuid.UUID
	for ctx.Err() == nil {
		id, ok, err := w.passOne(ctx, skip)
		if err != nil {
			if ctx.Err() == nil {
				w.logger().ErrorContext(ctx, "sync worker database error", "type", fmt.Sprintf("%T", err))
			}
			break
		}
		if !ok {
			break
		}
		skip = append(skip, id)
	}
	if ctx.Err() != nil {
		return
	}
	if err := w.Engine.Sweep(ctx, w.now()); err != nil {
		w.logger().ErrorContext(ctx, "copies sweep failed", "code", syncengine.CodeOf(err))
	}
	if w.Deletions != nil && ctx.Err() == nil {
		if err := w.Deletions.FinishDeletions(ctx); err != nil {
			w.logger().ErrorContext(ctx, "account deletions failed", "type", fmt.Sprintf("%T", err))
		}
	}
}

// passOne claims the next connection that is active or ending and passes or ends it. It reports
// false when none is left. The error is one of the database: the outcome of the pass is logged.
func (w *Worker) passOne(ctx context.Context, skip []uuid.UUID) (uuid.UUID, bool, error) {
	p := Passer{Pool: w.Pool, Engine: w.Engine, PassTimeout: w.PassTimeout, Logger: w.Logger, Now: w.Now}
	return p.PassOne(ctx, func(ctx context.Context, q *sqlcgen.Queries) (sqlcgen.Connection, error) {
		return q.ClaimConnection(ctx, append([]uuid.UUID{}, skip...))
	})
}

// ClaimFunc locks the next connection to pass in the transaction of q. It returns pgx.ErrNoRows
// when none is left.
type ClaimFunc func(ctx context.Context, q *sqlcgen.Queries) (sqlcgen.Connection, error)

// Passer passes one claimed connection. The sync worker and the push trigger share it, so both
// lock, time and log a pass the same way.
type Passer struct {
	Pool   *pgxpool.Pool
	Engine *syncengine.Engine
	// PassTimeout bounds one connection. The default is DefaultPassTimeout.
	PassTimeout time.Duration
	Logger      *slog.Logger
	// Now is the clock. The default is time.Now.
	Now func() time.Time
}

func (p *Passer) now() time.Time {
	if p.Now != nil {
		return p.Now().UTC()
	}
	return time.Now().UTC()
}

func (p *Passer) logger() *slog.Logger {
	if p.Logger != nil {
		return p.Logger
	}
	return slog.Default()
}

func (p *Passer) passTimeout() time.Duration {
	if p.PassTimeout > 0 {
		return p.PassTimeout
	}
	return DefaultPassTimeout
}

// PassOne claims a connection with claim and passes or ends it, in one transaction that holds the
// lock of the row. It reports false when claim found none. The error is one of the database: the
// outcome of the pass is logged.
func (p *Passer) PassOne(ctx context.Context, claim ClaimFunc) (uuid.UUID, bool, error) {
	tx, err := p.Pool.Begin(ctx)
	if err != nil {
		return uuid.Nil, false, fmt.Errorf("begin transaction: %w", err)
	}
	rollback := func() { _ = tx.Rollback(context.WithoutCancel(ctx)) }
	q := sqlcgen.New(tx)
	row, err := claim(ctx, q)
	if errors.Is(err, pgx.ErrNoRows) {
		rollback()
		return uuid.Nil, false, nil
	}
	if err != nil {
		rollback()
		return uuid.Nil, false, fmt.Errorf("claim a connection: %w", err)
	}
	// From here on the policies bind every statement to the organization of the connection.
	if err := db.SetOrganization(ctx, tx, row.OrganizationID); err != nil {
		rollback()
		return row.ID, false, err
	}

	ending := row.State == string(syncengine.ConnectionEnding)
	// The events stay in the target: forget them and the connection, and call no provider.
	if ending && row.KeepCopies {
		if err := forget(ctx, q, row); err != nil {
			rollback()
			return row.ID, false, err
		}
		if err := tx.Commit(ctx); err != nil {
			return row.ID, false, fmt.Errorf("commit transaction: %w", err)
		}
		p.logger().InfoContext(ctx, "copies kept, connection removed", "connection", row.ID)
		return row.ID, true, nil
	}

	runAt, started := p.now(), time.Now()
	pctx, cancel := context.WithTimeout(ctx, p.passTimeout())
	var (
		res       syncengine.Result
		passErr   error
		remaining bool
	)
	if ending {
		remaining, passErr = p.Engine.End(pctx, row.ID)
	} else {
		res, passErr = p.Engine.Pass(pctx, row.ID)
	}
	timedOut := errors.Is(pctx.Err(), context.DeadlineExceeded) || errors.Is(passErr, context.DeadlineExceeded)
	cancel()

	if passErr != nil && ctx.Err() != nil {
		// The server is stopping: nothing is saved, and the connection is due next time.
		rollback()
		return row.ID, true, nil
	}
	switch {
	case ending && passErr == nil && !remaining:
		// Take the share lock only after provider I/O, before deleting the connection.
		if row.ShareID != nil {
			if _, err := q.LockShareForOrganization(ctx, sqlcgen.LockShareForOrganizationParams{
				ID: *row.ShareID, OrganizationID: row.OrganizationID,
			}); err != nil {
				rollback()
				return row.ID, false, fmt.Errorf("lock ended share: %w", err)
			}
		}
		// The key of the copies refuses this while copies remain.
		if _, err := q.DeleteEndedConnection(ctx, sqlcgen.DeleteEndedConnectionParams{
			ID: row.ID, OrganizationID: row.OrganizationID,
		}); err != nil {
			rollback()
			return row.ID, false, fmt.Errorf("delete the ended connection: %w", err)
		}
		if row.ShareID != nil {
			if err := q.ApplyShare(ctx, sqlcgen.ApplyShareParams{ID: *row.ShareID, OrganizationID: row.OrganizationID}); err != nil {
				rollback()
				return row.ID, false, fmt.Errorf("release shared source: %w", err)
			}
		}
	case !res.Skipped:
		code, side := outcome(passErr, timedOut)
		if err := q.SaveConnectionRunState(ctx, sqlcgen.SaveConnectionRunStateParams{
			ConnectionID: row.ID, OrganizationID: row.OrganizationID, RunAt: runAt,
			ErrorCode: code, ErrorSide: side, Now: p.now(),
		}); err != nil {
			rollback()
			return row.ID, false, fmt.Errorf("save the run state: %w", err)
		}
	}
	if err := tx.Commit(ctx); err != nil {
		return row.ID, false, fmt.Errorf("commit transaction: %w", err)
	}
	p.log(ctx, row, res, remaining, passErr, time.Since(started))
	return row.ID, true, nil
}

// forget removes the mapping of an ending connection and then the connection.
func forget(ctx context.Context, q *sqlcgen.Queries, row sqlcgen.Connection) error {
	if _, err := q.DeleteCopiesOfConnection(ctx, sqlcgen.DeleteCopiesOfConnectionParams{
		OrganizationID: row.OrganizationID, ConnectionID: row.ID,
	}); err != nil {
		return fmt.Errorf("forget the copies: %w", err)
	}
	if _, err := q.DeleteEndedConnection(ctx, sqlcgen.DeleteEndedConnectionParams{
		ID: row.ID, OrganizationID: row.OrganizationID,
	}); err != nil {
		return fmt.Errorf("delete the ended connection: %w", err)
	}
	return nil
}

// outcome is what is stored of a pass: nil and nil when it worked, else the code of the closed
// list of decision 0015 and the calendar it is about. The time limit comes first: a pass that
// ran into it goes on at the next tick, whatever error the call it broke off gave.
func outcome(err error, timedOut bool) (code, side *string) {
	if err == nil {
		return nil, nil
	}
	c := "internal"
	if timedOut {
		c = "unfinished"
		return &c, nil
	}
	switch got := syncengine.CodeOf(err); got {
	case connector.CodeReauthorize, connector.CodeForbidden, connector.CodeNotFound,
		connector.CodeUnavailable, connector.CodeInvalidResponse, syncengine.CodeTargetNotOwned,
		syncengine.CodeWriteNotGranted, syncengine.CodeRateLimited:
		c = string(got)
	case connector.CodeThrottled:
		c = string(syncengine.CodeRateLimited)
	}
	if s := string(syncengine.SideOf(err)); s != "" {
		side = &s
	}
	return &c, side
}

func (p *Passer) log(ctx context.Context, row sqlcgen.Connection, res syncengine.Result, remaining bool, err error, took time.Duration) {
	if err != nil {
		p.logger().ErrorContext(ctx, "copies pass failed", "connection", row.ID, "state", row.State,
			"code", syncengine.CodeOf(err), "duration_ms", took.Milliseconds())
		return
	}
	if row.State == string(syncengine.ConnectionEnding) {
		p.logger().InfoContext(ctx, "copies removed", "connection", row.ID, "remaining", remaining,
			"duration_ms", took.Milliseconds())
		return
	}
	p.logger().InfoContext(ctx, "copies passed", "connection", row.ID, "created", res.Created,
		"updated", res.Updated, "deleted", res.Deleted, "duration_ms", took.Milliseconds())
}
