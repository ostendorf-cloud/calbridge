// SPDX-License-Identifier: Elastic-2.0

// Package dbwait retries the first contact with the database. A new pod may
// reach the database a moment late, for example while the network policy of
// the cluster adds its address.
package dbwait

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"strings"
	"time"

	"github.com/jackc/pgx/v5/pgconn"
)

// Wait is how a command waits for the database at start.
type Wait struct {
	// Budget is the total time to wait. Zero tries once.
	Budget time.Duration
	// Initial is the pause after the first failed attempt. It doubles each time.
	Initial time.Duration
	// Max caps the pause.
	Max time.Duration
	// Logger receives one line per failed attempt. Nil logs nothing.
	Logger *slog.Logger
}

// Default returns the wait with the standard backoff: 250 ms, doubling, capped at 5 s.
func Default(budget time.Duration, logger *slog.Logger) Wait {
	return Wait{Budget: budget, Initial: 250 * time.Millisecond, Max: 5 * time.Second, Logger: logger}
}

// For calls ping until it succeeds, fails with an error that a retry cannot
// fix, the budget is used up or the context ends.
func For(ctx context.Context, ping func(context.Context) error, w Wait) error {
	deadline := time.Now().Add(w.Budget)
	pause := w.Initial
	for attempt := 1; ; attempt++ {
		err := ping(ctx)
		if err == nil {
			return nil
		}
		if ctx.Err() != nil {
			return fmt.Errorf("wait for database: %w", ctx.Err())
		}
		if !retryable(err) {
			return err
		}
		if !time.Now().Add(pause).Before(deadline) {
			if w.Budget > 0 && w.Logger != nil {
				w.Logger.ErrorContext(ctx, "database not reachable, giving up",
					"attempts", attempt, "budget", w.Budget.String(), "error", err.Error())
			}
			return err
		}
		if w.Logger != nil {
			w.Logger.DebugContext(ctx, "database not reachable yet, retrying",
				"attempt", attempt, "retry_in", pause.String(), "error", err.Error())
		}
		timer := time.NewTimer(pause)
		select {
		case <-ctx.Done():
			timer.Stop()
			return fmt.Errorf("wait for database: %w", ctx.Err())
		case <-timer.C:
		}
		pause = min(pause*2, w.Max)
	}
}

// retryable reports whether a later attempt can succeed. A failed sign-in
// (SQLSTATE class 28) cannot.
func retryable(err error) bool {
	var pgErr *pgconn.PgError
	if errors.As(err, &pgErr) {
		return !strings.HasPrefix(pgErr.Code, "28")
	}
	return true
}
