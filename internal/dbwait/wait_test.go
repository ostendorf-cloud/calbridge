// SPDX-License-Identifier: Elastic-2.0

package dbwait_test

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgconn"

	"github.com/ostendorf-cloud/calbridge/internal/dbwait"
)

var errRefused = errors.New("connection refused")

func fast(budget time.Duration) dbwait.Wait {
	return dbwait.Wait{Budget: budget, Initial: time.Millisecond, Max: 5 * time.Millisecond}
}

func TestSucceedsOnTheThirdAttempt(t *testing.T) {
	t.Parallel()

	calls := 0
	ping := func(context.Context) error {
		calls++
		if calls < 3 {
			return errRefused
		}
		return nil
	}
	if err := dbwait.For(t.Context(), ping, fast(5*time.Second)); err != nil {
		t.Fatalf("For = %v", err)
	}
	if calls != 3 {
		t.Errorf("calls = %d, want 3", calls)
	}
}

func TestGivesUpAfterTheBudget(t *testing.T) {
	t.Parallel()

	calls := 0
	ping := func(context.Context) error {
		calls++
		return errRefused
	}
	start := time.Now()
	err := dbwait.For(t.Context(), ping, fast(50*time.Millisecond))
	if !errors.Is(err, errRefused) {
		t.Fatalf("For = %v, want the last error", err)
	}
	if calls < 2 || time.Since(start) > 2*time.Second {
		t.Errorf("calls = %d after %s", calls, time.Since(start))
	}
}

func TestZeroBudgetTriesOnce(t *testing.T) {
	t.Parallel()

	calls := 0
	ping := func(context.Context) error {
		calls++
		return errRefused
	}
	if err := dbwait.For(t.Context(), ping, fast(0)); err == nil || calls != 1 {
		t.Errorf("err = %v, calls = %d, want an error after 1 call", err, calls)
	}
}

func TestStopsOnCancellation(t *testing.T) {
	t.Parallel()

	ctx, cancel := context.WithCancel(t.Context())
	ping := func(context.Context) error {
		cancel()
		return errRefused
	}
	start := time.Now()
	err := dbwait.For(ctx, ping, dbwait.Wait{Budget: time.Minute, Initial: time.Minute, Max: time.Minute})
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("For = %v, want context.Canceled", err)
	}
	if time.Since(start) > time.Second {
		t.Errorf("took %s to stop", time.Since(start))
	}
}

func TestStopsWhileSleeping(t *testing.T) {
	t.Parallel()

	ctx, cancel := context.WithTimeout(t.Context(), 20*time.Millisecond)
	defer cancel()
	ping := func(context.Context) error { return errRefused }
	start := time.Now()
	err := dbwait.For(ctx, ping, dbwait.Wait{Budget: time.Hour, Initial: time.Minute, Max: time.Minute})
	if !errors.Is(err, context.DeadlineExceeded) || time.Since(start) > time.Second {
		t.Errorf("For = %v after %s", err, time.Since(start))
	}
}

func TestDoesNotRetryAnAuthenticationError(t *testing.T) {
	t.Parallel()

	calls := 0
	authErr := &pgconn.PgError{Code: "28P01", Message: "password authentication failed"}
	ping := func(context.Context) error {
		calls++
		return authErr
	}
	err := dbwait.For(t.Context(), ping, fast(5*time.Second))
	if !errors.Is(err, authErr) || calls != 1 {
		t.Errorf("err = %v, calls = %d, want the error after 1 call", err, calls)
	}
}

func TestRetriesAStartingDatabase(t *testing.T) {
	t.Parallel()

	calls := 0
	ping := func(context.Context) error {
		calls++
		if calls == 1 {
			return &pgconn.PgError{Code: "57P03", Message: "the database system is starting up"}
		}
		return nil
	}
	if err := dbwait.For(t.Context(), ping, fast(5*time.Second)); err != nil || calls != 2 {
		t.Errorf("err = %v, calls = %d", err, calls)
	}
}
