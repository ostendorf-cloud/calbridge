// SPDX-License-Identifier: Elastic-2.0

package push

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
	// refreshMargin is how long before its expiry an access token is renewed, as in the poller.
	refreshMargin = 5 * time.Minute
	// DefaultPassTimeout is the longest the work on one grant takes.
	DefaultPassTimeout = 2 * time.Minute

	resultOK = "ok"
)

// Provider is what the keeper needs of a connector.
type Provider interface {
	connector.Authorizer
	connector.Watcher
}

// Keeper opens, renews and stops the push channels of one provider. The unit of work is a grant,
// locked in a transaction like the poller does, so the poller, another replica and a second keeper
// never work on one grant at once.
//
// A calendar is watched when it is tracked and the source of an active connection. A channel is
// due when less than min(lifetime/2, 24h) of its life is left. A provider that can renews it in
// place. Otherwise it is replaced: the new channel is created and stored first, then the old one
// is stopped and deleted. The old row goes even when the stop fails: a stray channel sends
// notifications that are ignored, and it ends on its own. Microsoft refuses a new subscription for
// the calendar of a stray one, so that calendar is only polled until the stray one ends.
type Keeper struct {
	Store *calendar.Store
	// Name is the name of the provider as stored in a grant: Google or Microsoft.
	Name     string
	Provider Provider
	// Address is the public https address the provider calls, the API address plus its path.
	Address string
	// Interval is the time between two ticks.
	Interval time.Duration
	Logger   *slog.Logger
	// Metrics is optional.
	Metrics *metrics.Push
	// Now is the clock. The default is time.Now.
	Now func() time.Time
	// PassTimeout bounds the work on one grant. The default is DefaultPassTimeout.
	PassTimeout time.Duration
}

func (k *Keeper) now() time.Time {
	if k.Now != nil {
		return k.Now().UTC()
	}
	return time.Now().UTC()
}

func (k *Keeper) logger() *slog.Logger {
	if k.Logger != nil {
		return k.Logger
	}
	return slog.Default()
}

func (k *Keeper) passTimeout() time.Duration {
	if k.PassTimeout > 0 {
		return k.PassTimeout
	}
	return DefaultPassTimeout
}

// Run ticks at once and then every Interval until ctx ends. It returns nil then.
func (k *Keeper) Run(ctx context.Context) error {
	if k.Interval <= 0 {
		return errors.New("push: the interval must be positive")
	}
	if k.Name == "" || k.Provider == nil || k.Address == "" {
		return errors.New("push: the name, the provider and the address are required")
	}
	ticker := time.NewTicker(k.Interval)
	defer ticker.Stop()
	for {
		k.Tick(ctx)
		select {
		case <-ctx.Done():
			return nil
		case <-ticker.C:
		}
	}
}

// Tick works on every grant that has channel work once. A grant that fails is not tried again in
// the same tick.
func (k *Keeper) Tick(ctx context.Context) {
	opts := calendar.ChannelOptions{Provider: k.Name, Now: k.now()}
	for ctx.Err() == nil {
		id, claimed, err := k.workOne(ctx, opts)
		if err != nil && ctx.Err() == nil {
			// The error holds no provider text: provider errors are codes, the rest is ours.
			k.logger().ErrorContext(ctx, "push channel work failed", "grant", id, "error", err)
		}
		if (!claimed && err == nil) || id == uuid.Nil {
			return
		}
		opts.Skip = append(opts.Skip, id)
	}
}

func (k *Keeper) workOne(ctx context.Context, opts calendar.ChannelOptions) (uuid.UUID, bool, error) {
	var created, stopped int
	id, claimed, err := k.Store.ClaimForChannels(ctx, opts, func(ctx context.Context, w *calendar.Work) error {
		pctx, cancel := context.WithTimeout(ctx, k.passTimeout())
		defer cancel()
		var err error
		created, stopped, err = k.work(pctx, w)
		return err
	})
	if err == nil && claimed {
		k.logger().InfoContext(ctx, "push channels kept", "grant", id, "created", created, "stopped", stopped)
	}
	return id, claimed, err
}

// session is the credential of a grant during the work.
type session struct {
	w    *calendar.Work
	prov Provider
	cred connector.Credential
}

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

// call runs a request. When the provider rejects the access token it refreshes once and repeats.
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

// work brings the channels of one grant in line with its calendars. A code of the provider is
// logged and the next tick tries again, except reauthorize, which sets the grant to
// needs_attention. An error that is no code, such as the database, rolls the transaction back.
func (k *Keeper) work(ctx context.Context, w *calendar.Work) (created, stopped int, err error) {
	cred, err := w.Credential()
	if errors.Is(err, calendar.ErrCredentialUnreadable) {
		return 0, 0, w.NeedsAttention(ctx, calendar.ReasonCredentialUnreadable)
	}
	if err != nil {
		return 0, 0, err
	}
	s := &session{w: w, prov: k.Provider, cred: cred}
	if !cred.Expiry.After(k.now().Add(refreshMargin)) {
		if err := s.refresh(ctx); err != nil {
			return 0, 0, k.fail(ctx, w, "refresh", err)
		}
	}

	watchable, err := w.WatchableCalendars(ctx)
	if err != nil {
		return 0, 0, err
	}
	channels, err := w.Channels(ctx)
	if err != nil {
		return 0, 0, err
	}
	now := k.now()
	byCalendar := map[uuid.UUID][]calendar.Channel{}
	for _, ch := range channels {
		byCalendar[ch.CalendarID] = append(byCalendar[ch.CalendarID], ch)
	}

	// A channel of a calendar that is not watched any more is stopped.
	watched := map[uuid.UUID]bool{}
	for _, c := range watchable {
		watched[c.ID] = true
	}
	for _, ch := range channels {
		if watched[ch.CalendarID] {
			continue
		}
		err := k.stop(ctx, s, ch)
		stopped++
		if err != nil {
			return created, stopped, k.fail(ctx, w, "stop", err)
		}
	}

	for _, c := range watchable {
		var current, old []calendar.Channel
		for _, ch := range byCalendar[c.ID] {
			if ch.RenewAt.After(now) {
				current = append(current, ch)
			} else {
				old = append(old, ch)
			}
		}
		// More than one channel that is not due should not happen. Keep the newest.
		if len(current) > 1 {
			old = append(old, current[:len(current)-1]...)
			current = current[len(current)-1:]
		}
		if len(current) == 0 && len(old) > 0 {
			newest := old[len(old)-1]
			err := k.renew(ctx, s, newest)
			switch code := connector.CodeOf(err); {
			case errors.Is(err, connector.ErrNoRenewal):
				// The new channel below replaces the old ones.
			case err == nil:
				current, old = []calendar.Channel{newest}, old[:len(old)-1]
			case code == connector.CodeNotFound:
				// The channel is gone. Delete the row and make a new one below.
				if err := w.RemoveChannel(ctx, newest.ID); err != nil {
					return created, stopped, err
				}
				old = old[:len(old)-1]
			case code == "" || code == connector.CodeReauthorize:
				return created, stopped, k.fail(ctx, w, "renew", err)
			default:
				// The channel stays. Microsoft refuses a second one, so the next tick renews it.
				k.logger().WarnContext(ctx, "push channel call failed", "grant", w.Grant().ID, "op", "renew", "code", code)
				continue
			}
		}
		if len(current) == 0 {
			if err := k.create(ctx, s, c); err != nil {
				if connector.CodeOf(err) == "" {
					return created, stopped, err
				}
				if connector.CodeOf(err) == connector.CodeReauthorize {
					return created, stopped, k.fail(ctx, w, "create", err)
				}
				// Another calendar may still work. The next tick tries this one again.
				continue
			}
			created++
		}
		for _, ch := range old {
			err := k.stop(ctx, s, ch)
			stopped++
			if err != nil {
				return created, stopped, k.fail(ctx, w, "stop", err)
			}
		}
	}
	return created, stopped, nil
}

// fail ends the work on an error. A grant the provider no longer lets in needs the person. Any
// other code leaves the grant ok. An error without a code is returned and rolls back.
func (k *Keeper) fail(ctx context.Context, w *calendar.Work, op string, err error) error {
	code := connector.CodeOf(err)
	if code == "" {
		return err
	}
	if code == connector.CodeReauthorize {
		k.logger().WarnContext(ctx, "push channels need the person to connect again", "grant", w.Grant().ID, "op", op)
		return w.NeedsAttention(ctx, string(code))
	}
	k.logger().WarnContext(ctx, "push channel call failed", "grant", w.Grant().ID, "op", op, "code", code)
	return nil
}

// create opens a channel for the calendar and stores it. The error of the provider is a code.
func (k *Keeper) create(ctx context.Context, s *session, c calendar.Watchable) error {
	id, err := uuid.NewV7()
	if err != nil {
		return fmt.Errorf("make a channel ID: %w", err)
	}
	token := NewToken()
	ch := connector.Channel{ID: id.String(), Token: token, Address: k.Address}
	res, err := call(ctx, s, func(cred connector.Credential) (connector.WatchResult, error) {
		return k.Provider.Watch(ctx, cred, c.ProviderCalendarID, ch)
	})
	if err == nil && !res.Expires.After(k.now()) {
		err = &connector.Error{Code: connector.CodeInvalidResponse}
	}
	if err != nil {
		k.Metrics.ObserveChannelOperation("create", opResult(err))
		return err
	}
	k.Metrics.ObserveChannelOperation("create", resultOK)
	now := k.now()
	if err := s.w.AddChannel(ctx, calendar.NewChannel{
		ID: id, CalendarID: c.ID, ResourceID: res.ResourceID, TokenHash: HashToken(token),
		ExpiresAt: res.Expires, RenewAt: RenewAt(now, res.Expires),
	}); err != nil {
		return err
	}
	k.logger().InfoContext(ctx, "push channel created", "channel", id, "calendar", c.ID, "expires_at", res.Expires)
	return nil
}

// renew moves the end of a channel in place. The error of the provider is a code, or
// connector.ErrNoRenewal when the provider cannot renew.
func (k *Keeper) renew(ctx context.Context, s *session, ch calendar.Channel) error {
	res, err := call(ctx, s, func(cred connector.Credential) (connector.WatchResult, error) {
		return k.Provider.RenewChannel(ctx, cred, ch.ID.String(), ch.ResourceID)
	})
	if errors.Is(err, connector.ErrNoRenewal) {
		return err
	}
	if err == nil && !res.Expires.After(k.now()) {
		err = &connector.Error{Code: connector.CodeInvalidResponse}
	}
	k.Metrics.ObserveChannelOperation("renew", opResult(err))
	if err != nil {
		return err
	}
	if err := s.w.RenewChannel(ctx, ch.ID, res.Expires, RenewAt(k.now(), res.Expires)); err != nil {
		return err
	}
	k.logger().InfoContext(ctx, "push channel renewed", "channel", ch.ID, "calendar", ch.CalendarID, "expires_at", res.Expires)
	return nil
}

// stop ends a channel at the provider and deletes its row, even when the stop failed: a stray
// channel sends notifications that are ignored, and it expires on its own. Until then Microsoft
// refuses a new subscription for its calendar, see Keeper. The error is an error of the database,
// or the code reauthorize, which ends the work on the grant. Any other code is logged.
func (k *Keeper) stop(ctx context.Context, s *session, ch calendar.Channel) error {
	_, err := call(ctx, s, func(cred connector.Credential) (struct{}, error) {
		return struct{}{}, k.Provider.StopChannel(ctx, cred, ch.ID.String(), ch.ResourceID)
	})
	k.Metrics.ObserveChannelOperation("stop", opResult(err))
	if err != nil && connector.CodeOf(err) == "" {
		return err
	}
	if rmErr := s.w.RemoveChannel(ctx, ch.ID); rmErr != nil {
		return rmErr
	}
	if err == nil {
		k.logger().InfoContext(ctx, "push channel stopped", "channel", ch.ID, "calendar", ch.CalendarID)
		return nil
	}
	k.logger().WarnContext(ctx, "push channel stop failed, the row is deleted", "channel", ch.ID, "code", connector.CodeOf(err))
	if connector.CodeOf(err) == connector.CodeReauthorize {
		return err
	}
	return nil
}

func opResult(err error) string {
	if err == nil {
		return resultOK
	}
	if c := connector.CodeOf(err); c != "" {
		return string(c)
	}
	return "error"
}
