// SPDX-License-Identifier: Elastic-2.0

// Package poller reads every tracked calendar of every connected account on a fixed interval
// (decision 0002: polling is the floor). The unit of work is a grant. Replicas never pass one
// grant at the same time: the grant row is locked in a transaction that spans the pass.
//
// A pass keeps the credential fresh, stores the calendar list and, for each tracked calendar,
// the new sync token, the time, an error code and a count. Event values live in memory for the
// length of the pass. Nothing of an event is stored, logged or put in a metric.
package poller

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"time"

	"github.com/google/uuid"

	"github.com/ostendorf-cloud/calbridge/internal/calendar"
	"github.com/ostendorf-cloud/calbridge/internal/connector"
	"github.com/ostendorf-cloud/calbridge/internal/metrics"
)

const (
	// refreshMargin is how long before its expiry an access token is renewed.
	refreshMargin = 5 * time.Minute
	// DefaultPassTimeout is the longest a pass over one grant takes.
	DefaultPassTimeout = 2 * time.Minute

	resultOK         = "ok"
	resultUnreadable = calendar.ReasonCredentialUnreadable
	resultError      = "error"
)

// Provider is what the poller needs of a connector.
type Provider interface {
	connector.Authorizer
	connector.Reader
}

// Poller reads the calendars of the connected accounts.
type Poller struct {
	Store *calendar.Store
	// Providers by the name stored in a grant. A grant of another provider is left alone.
	Providers map[string]Provider
	// Interval is the time between two rounds, and how fresh a calendar has to be to wait.
	Interval time.Duration
	Logger   *slog.Logger
	// Metrics is optional.
	Metrics *metrics.Sync
	// Now is the clock. The default is time.Now.
	Now func() time.Time
	// PassTimeout bounds one grant. The default is DefaultPassTimeout.
	PassTimeout time.Duration
}

func (p *Poller) now() time.Time {
	if p.Now != nil {
		return p.Now().UTC()
	}
	return time.Now().UTC()
}

func (p *Poller) logger() *slog.Logger {
	if p.Logger != nil {
		return p.Logger
	}
	return slog.Default()
}

// Run reads at once and then every Interval until ctx ends. It returns nil then.
func (p *Poller) Run(ctx context.Context) error {
	if p.Interval <= 0 {
		return errors.New("poller: the interval must be positive")
	}
	if len(p.Providers) == 0 {
		return errors.New("poller: no provider is configured")
	}
	ticker := time.NewTicker(p.Interval)
	defer ticker.Stop()
	for {
		p.Tick(ctx)
		select {
		case <-ctx.Done():
			return nil
		case <-ticker.C:
		}
	}
}

// Tick passes every grant that is due once and returns. A grant that fails is not tried again in
// the same tick.
func (p *Poller) Tick(ctx context.Context) {
	providers := make([]string, 0, len(p.Providers))
	for name := range p.Providers {
		providers = append(providers, name)
	}
	opts := calendar.ClaimOptions{Providers: providers}
	for ctx.Err() == nil {
		// A calendar read in the last half interval is fresh. The ticks of one replica are an
		// Interval apart and the pass of the last tick ended a little after it began.
		opts.Now = p.now()
		opts.DueBefore = opts.Now.Add(-p.Interval / 2)
		opts.Slack = p.Interval / 2
		id, ok, err := p.passOne(ctx, opts)
		if (!ok && err == nil) || id == uuid.Nil {
			// Nothing is due, or the database failed before a grant was claimed. The next tick tries again.
			return
		}
		opts.Skip = append(opts.Skip, id)
	}
}

// passOne claims one grant and passes it. It returns the grant ID when there was one.
func (p *Poller) passOne(ctx context.Context, opts calendar.ClaimOptions) (id uuid.UUID, ok bool, err error) {
	var (
		org      uuid.UUID
		complete bool
		provider = "unknown"
		result   = resultError
		read     int
		started  = time.Now()
	)
	gid, claimed, err := p.Store.Claim(ctx, opts, func(ctx context.Context, w *calendar.Work) error {
		org = w.Grant().OrganizationID
		provider = w.Grant().Provider
		pctx, cancel := context.WithTimeout(ctx, p.passTimeout())
		defer cancel()
		var err error
		read, result, err = p.pass(pctx, w, &complete)
		return err
	})
	elapsed := time.Since(started)
	switch {
	case err != nil && ctx.Err() != nil:
		// The server is stopping. The transaction rolled back and the grant is due next time.
	case err != nil:
		p.Metrics.ObservePass(provider, resultError, elapsed)
		// The error holds no provider text: provider errors are codes, the rest is ours.
		p.logger().ErrorContext(ctx, "sync pass failed", "grant", gid, "provider", provider, "error", err)
	case claimed:
		if complete {
			n, cleanupErr := p.Store.RemoveGoneCalendars(ctx, org, gid)
			if cleanupErr != nil {
				p.logger().ErrorContext(ctx, "remove gone calendars", "grant", gid, "error", cleanupErr)
			} else if n > 0 {
				p.logger().InfoContext(ctx, "removed gone calendars", "grant", gid, "count", n)
			}
		}
		p.Metrics.ObservePass(provider, result, elapsed)
		p.logger().InfoContext(ctx, "sync pass", "grant", gid, "provider", provider,
			"calendars", read, "result", result, "duration_ms", elapsed.Milliseconds())
	}
	return gid, claimed || err != nil, err
}

func (p *Poller) passTimeout() time.Duration {
	if p.PassTimeout > 0 {
		return p.PassTimeout
	}
	return DefaultPassTimeout
}

// session is the credential of a grant during a pass.
type session struct {
	w    *calendar.Work
	prov Provider
	cred connector.Credential
}

// refresh renews the access token and stores the new credential sealed with the current key.
func (s *session) refresh(ctx context.Context) error {
	fresh, err := s.prov.Refresh(ctx, s.cred)
	if err != nil {
		return err
	}
	if err := s.w.SaveCredential(ctx, fresh); err != nil {
		return err
	}
	s.cred = fresh
	return nil
}

// call runs a read. When the provider rejects the access token it refreshes once and repeats.
func call[T any](ctx context.Context, s *session, f func(connector.Credential) (T, error)) (T, error) {
	v, err := f(s.cred)
	if connector.CodeOf(err) != connector.CodeReauthorize {
		return v, err
	}
	if err := s.refresh(ctx); err != nil {
		var zero T
		return zero, err
	}
	return f(s.cred)
}

// pass reads one grant. The result is ok or a code. An error is one the poller cannot put in a
// code, such as the database, and rolls the transaction back.
func (p *Poller) pass(ctx context.Context, w *calendar.Work, complete *bool) (read int, result string, err error) {
	prov, ok := p.Providers[w.Grant().Provider]
	if !ok {
		return 0, resultError, fmt.Errorf("no provider %q", w.Grant().Provider)
	}
	cred, err := w.Credential()
	if errors.Is(err, calendar.ErrCredentialUnreadable) {
		// The key is gone or the row was changed. Go on with the next grant.
		return 0, resultUnreadable, w.NeedsAttention(ctx, calendar.ReasonCredentialUnreadable)
	}
	if err != nil {
		return 0, resultError, err
	}
	s := &session{w: w, prov: prov, cred: cred}

	switch {
	case !cred.Expiry.After(p.now().Add(refreshMargin)):
		if err := s.refresh(ctx); err != nil {
			return p.stop(ctx, w, 0, err)
		}
	case !w.KeyIsCurrent():
		// Rotation: the credential moves to the current key.
		if err := w.SaveCredential(ctx, cred); err != nil {
			return 0, resultError, err
		}
	}

	result = resultOK
	remember := func(err error) {
		if result == resultOK {
			result = string(connector.CodeOf(err))
		}
	}

	calendars, err := call(ctx, s, func(c connector.Credential) ([]connector.Calendar, error) { return prov.Calendars(ctx, c) })
	switch code := connector.CodeOf(err); {
	case err == nil:
		if err := w.SyncCalendars(ctx, calendars, p.now().Add(-p.Interval/2)); err != nil {
			return 0, resultError, err
		}
	case code == connector.CodeReauthorize:
		return p.stop(ctx, w, 0, err)
	case code != "":
		// The stored calendars are still read.
		remember(err)
	default:
		return 0, resultError, err
	}

	*complete = err == nil
	if err := w.CalendarsPolled(ctx); err != nil {
		return 0, resultError, err
	}
	tracked, err := w.TrackedCalendars(ctx)
	if err != nil {
		return 0, resultError, err
	}
	for _, t := range tracked {
		read++
		changes, err := call(ctx, s, func(c connector.Credential) (connector.Changes, error) {
			return prov.Changes(ctx, c, t.ProviderCalendarID, t.Cursor, p.now())
		})
		switch code := connector.CodeOf(err); {
		case err == nil:
			var count *int
			if changes.Full {
				n := 0
				for _, e := range changes.Events {
					if !e.Canceled {
						n++
					}
				}
				count = &n
			}
			if err := w.SaveSync(ctx, t.ID, changes.Next, count); err != nil {
				return read, resultError, err
			}
		case code == connector.CodeReauthorize:
			return p.stop(ctx, w, read, err)
		case code != "":
			remember(err)
			if err := w.SaveSyncError(ctx, t.ID, code); err != nil {
				return read, resultError, err
			}
		default:
			return read, resultError, err
		}
	}
	return read, result, nil
}

// stop ends a pass on an error of the provider. A grant the provider no longer lets in needs
// the person. Any other code leaves the grant ok, and the next tick tries again.
func (p *Poller) stop(ctx context.Context, w *calendar.Work, read int, err error) (int, string, error) {
	code := connector.CodeOf(err)
	if code == "" {
		return read, resultError, err
	}
	if code == connector.CodeReauthorize {
		return read, string(code), w.NeedsAttention(ctx, string(code))
	}
	return read, string(code), nil
}
