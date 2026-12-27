// SPDX-License-Identifier: Elastic-2.0

package syncengine

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/google/uuid"
	"golang.org/x/time/rate"

	"github.com/ostendorf-cloud/calbridge/internal/connector"
)

const (
	// maxAttempts is how often a call is made when the provider says to slow down.
	maxAttempts = 5
	// baseBackoff is the first pause when the provider names none.
	baseBackoff = time.Second
	// maxRetryWait is the longest pause the engine waits inside a pass. A provider that asks for
	// more ends the pass at once with CodeRateLimited, and the next pass tries again.
	maxRetryWait = time.Minute
)

// limiter returns the token bucket of a grant.
func (e *Engine) limiter(grantID uuid.UUID) *rate.Limiter {
	e.mu.Lock()
	defer e.mu.Unlock()
	if e.limiters == nil {
		e.limiters = map[uuid.UUID]*rate.Limiter{}
	}
	l, ok := e.limiters[grantID]
	if !ok {
		limits := e.Limits
		if limits.PerSecond <= 0 || limits.Burst <= 0 {
			limits = DefaultLimits
		}
		l = rate.NewLimiter(rate.Limit(limits.PerSecond), limits.Burst)
		e.limiters[grantID] = l
	}
	return l
}

// call makes one provider call under the bucket of the grant. When the provider says to slow
// down, it waits for Retry-After, or backs off from one second with jitter, and calls again, at
// most maxAttempts times. Then it gives up with CodeRateLimited. Any other error is returned
// as it is.
func (e *Engine) call(ctx context.Context, cal Calendar, fn func() error) error {
	lim := e.limiter(cal.GrantID)
	for attempt := 0; ; attempt++ {
		if err := lim.Wait(ctx); err != nil {
			// The limiter refuses a wait that would end after the deadline, before the context
			// is done. It is the time limit of the caller all the same.
			if _, limited := ctx.Deadline(); limited && ctx.Err() == nil {
				err = errors.Join(context.DeadlineExceeded, err)
			}
			return fmt.Errorf("wait for the rate limit: %w", err)
		}
		err := fn()
		var ce *connector.Error
		if !errors.As(err, &ce) || ce.Code != connector.CodeThrottled {
			return err
		}
		e.Metrics.ObserveRateLimited(cal.Provider)
		if attempt+1 >= maxAttempts {
			return &Error{Code: CodeRateLimited}
		}
		wait := ce.RetryAfter
		if wait <= 0 {
			backoff := baseBackoff << attempt
			wait = backoff/2 + time.Duration(e.jitter()*float64(backoff/2))
		}
		if wait > maxRetryWait {
			return &Error{Code: CodeRateLimited}
		}
		if err := e.sleep(ctx, wait); err != nil {
			return fmt.Errorf("wait to retry: %w", err)
		}
	}
}
