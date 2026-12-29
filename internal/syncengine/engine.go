// SPDX-License-Identifier: Elastic-2.0

// Package syncengine writes a copy of every source event of a connection into its target
// calendar, keeps the copies in step and removes them again (decisions 0001 and 0014).
//
// The engine offers functions and runs nothing by itself: Pass for one connection, Sweep for the
// copies that waited too long, End and RemoveCopies for the end of a connection. A caller runs
// them, and never two of them for the same connection at the same time.
//
// Event content lives in memory for the length of a call. The store keeps IDs and a hash. Logs
// and errors carry IDs and codes only, never a title, a description or a location.
package syncengine

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"log/slog"
	"math/rand/v2"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/google/uuid"
	"golang.org/x/time/rate"

	"github.com/ostendorf-cloud/calbridge/internal/connector"
	"github.com/ostendorf-cloud/calbridge/internal/metrics"
)

// GracePeriod is how long a copy stays needs_attention before Sweep removes it (decision 0014).
const GracePeriod = 14 * 24 * time.Hour

// sweepPage is how many connections Sweep takes from the store at once.
const sweepPage = 100

// The codes of an Error. The other codes are the codes of the connector.
const (
	// CodeRateLimited means the provider kept asking to slow down. The pass stopped.
	CodeRateLimited connector.Code = "rate_limited"
	// CodeTargetNotOwned means the credential may not write the target calendar, for example a
	// Google calendar the person only has the role writer for.
	CodeTargetNotOwned connector.Code = "target_not_owned"
	// CodeWriteNotGranted means the target grant lacks the write scope: it is a reader. The
	// person must connect the account again and allow writing.
	CodeWriteNotGranted connector.Code = "write_not_granted"
	// CodeConnectionMissing means the connection of a copy is not there.
	CodeConnectionMissing connector.Code = "connection_missing"
)

// Side says which calendar of a connection an error is about.
type Side string

// The sides of a connection. An empty Side is neither.
const (
	SideSource Side = "source"
	SideTarget Side = "target"
)

// Error carries one code and never provider text.
type Error struct {
	Code connector.Code
	Side Side
	// cause is the error the code and the side come from, when there is one.
	cause error
}

// Error returns the code.
func (e *Error) Error() string { return "syncengine: " + string(e.Code) }

// Unwrap returns the cause.
func (e *Error) Unwrap() error { return e.cause }

// SideOf returns the calendar an error of the engine is about, or "".
func SideOf(err error) Side {
	var e *Error
	if errors.As(err, &e) {
		return e.Side
	}
	return ""
}

// onSide names the calendar of an error that has a code. An error without one stays as it is.
func onSide(side Side, err error) error {
	code := CodeOf(err)
	if code == "" {
		return err
	}
	return &Error{Code: code, Side: side, cause: err}
}

// CodeOf returns the code of an error of the engine or of a connector, or "" for any other
// error.
func CodeOf(err error) connector.Code {
	var e *Error
	if errors.As(err, &e) {
		return e.Code
	}
	return connector.CodeOf(err)
}

// Limits are the token bucket of each grant.
type Limits struct {
	// PerSecond is the rate of requests for each grant.
	PerSecond float64
	// Burst is how many requests a grant may make at once.
	Burst int
}

// DefaultLimits are the limits when none are set.
var DefaultLimits = Limits{PerSecond: 5, Burst: 10}

// Result counts what a pass wrote.
type Result struct {
	Created, Updated, Deleted int
	// Skipped leaves run state unchanged when sharing changes, the connection is paused or it ends and keeps
	// its copies.
	Skipped bool
}

// Engine writes copies. The zero value is not ready: set Connections, Providers and Store.
type Engine struct {
	Connections ConnectionSource
	Providers   Providers
	Store       Store
	// Limits is the token bucket of each grant. The default is DefaultLimits.
	Limits Limits
	Logger *slog.Logger
	// Metrics is optional.
	Metrics *metrics.Copies
	// Now is the clock. The default is time.Now.
	Now func() time.Time
	// Sleep waits for d or until ctx ends, and returns the error of ctx. The default waits for real.
	Sleep func(ctx context.Context, d time.Duration) error
	// Jitter returns a number in [0, 1). The default is math/rand.
	Jitter func() float64
	// NewID returns a new UUIDv7. The default is uuid.NewV7.
	NewID func() (uuid.UUID, error)

	mu       sync.Mutex
	limiters map[uuid.UUID]*rate.Limiter
}

func (e *Engine) now() time.Time {
	if e.Now != nil {
		return e.Now().UTC()
	}
	return time.Now().UTC()
}

func (e *Engine) logger() *slog.Logger {
	if e.Logger != nil {
		return e.Logger
	}
	return slog.Default()
}

func (e *Engine) jitter() float64 {
	if e.Jitter != nil {
		return e.Jitter()
	}
	return rand.Float64() //nolint:gosec // Jitter for a pause, not a secret.
}

func (e *Engine) sleep(ctx context.Context, d time.Duration) error {
	if e.Sleep != nil {
		return e.Sleep(ctx, d)
	}
	t := time.NewTimer(d)
	defer t.Stop()
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-t.C:
		return nil
	}
}

func (e *Engine) newID() (uuid.UUID, error) {
	if e.NewID != nil {
		return e.NewID()
	}
	return uuid.NewV7()
}

// Pass brings the copies of a connection in step with its source. A paused connection is left
// alone, and an ending one is ended.
//
// When the source calendar is gone, a grant is revoked or the target cannot be written, the
// copies become needs_attention, nothing is deleted, and the error has the code. The next
// pass that reads both calendars sets them back to synced. When a provider keeps asking to slow
// down, the pass stops with CodeRateLimited and changes no state.
func (e *Engine) Pass(ctx context.Context, connectionID uuid.UUID) (Result, error) {
	conn, err := e.Connections.Connection(ctx, connectionID)
	if err != nil {
		return Result{}, fmt.Errorf("load the connection: %w", err)
	}
	switch conn.State {
	case ConnectionPaused:
		return Result{Skipped: true}, nil
	case ConnectionEnding:
		if conn.KeepCopies {
			return Result{Skipped: true}, nil
		}
		_, err := e.End(ctx, connectionID)
		return Result{}, err
	case ConnectionActive:
	}
	res, err := e.pass(ctx, conn)
	if errors.Is(err, errShareChanged) {
		res.Skipped = true
		return res, nil
	}
	if err != nil {
		return res, e.fail(ctx, conn, err)
	}
	return res, nil
}

// fail turns the error of a pass into the error of the caller. A calendar or a credential that
// cannot be used makes the copies need attention.
func (e *Engine) fail(ctx context.Context, conn Connection, err error) error {
	code := CodeOf(err)
	if code == "" {
		return err
	}
	out := &Error{Code: code, Side: SideOf(err), cause: err}
	if !slices.Contains(attentionCodes, code) {
		e.logger().WarnContext(ctx, "copies pass stopped", "connection", conn.ID, "code", code)
		return out
	}
	if _, serr := e.Store.SetState(context.WithoutCancel(ctx), conn.OrganizationID, conn.ID,
		[]State{StateSynced}, StateNeedsAttention, e.now()); serr != nil {
		return fmt.Errorf("mark the copies: %w", errors.Join(out, serr))
	}
	e.logger().WarnContext(ctx, "copies need attention", "connection", conn.ID, "code", code)
	return out
}

// attentionCodes are the codes of a calendar or a credential that cannot be used: the copies
// need attention, and nothing is deleted. The other codes stop the pass and change no state.
var attentionCodes = []connector.Code{
	connector.CodeReauthorize, connector.CodeNotFound, connector.CodeForbidden, CodeTargetNotOwned,
	CodeWriteNotGranted,
}

// providers returns the providers of the two calendars of the connection.
func (e *Engine) providers(ctx context.Context, conn Connection) (src, tgt Provider, err error) {
	org := conn.OrganizationID
	if conn.ShareID != nil {
		org = conn.SourceOrganizationID
	}
	src, err = e.Providers.Provider(ctx, org, conn.Source.GrantID)
	if err != nil {
		return nil, nil, fmt.Errorf("provider of the source: %w", onSide(SideSource, err))
	}
	tgt, err = e.Providers.Provider(ctx, conn.OrganizationID, conn.Target.GrantID)
	if err != nil {
		return nil, nil, fmt.Errorf("provider of the target: %w", onSide(SideTarget, err))
	}
	return src, tgt, nil
}

func (e *Engine) list(ctx context.Context, cal Calendar, p Provider, now time.Time) ([]connector.Event, error) {
	var events []connector.Event
	err := e.call(ctx, cal, func() error {
		var err error
		events, err = p.ListWindow(ctx, cal.ID, now)
		return err
	})
	return events, err
}

// byMarker indexes the events of a calendar by their marker. The events without a marker are
// not copies and are left out.
func byMarker(events []connector.Event) map[string]connector.Event {
	out := make(map[string]connector.Event, len(events))
	for _, ev := range events {
		if ev.Marker == "" {
			continue
		}
		if _, dup := out[ev.Marker]; !dup {
			out[ev.Marker] = ev
		}
	}
	return out
}

func (e *Engine) pass(ctx context.Context, conn Connection) (Result, error) {
	var res Result
	now := e.now()
	// The copies that are to go are removed first. This needs the target only, so it also works
	// while the source is gone, which is the usual reason for a sweep. A source event that is
	// still there gets a new copy below.
	if _, err := e.drain(ctx, conn); err != nil {
		return res, targetFailure(err)
	}

	if conn.Source.Gone || conn.Target.Gone {
		return Result{Skipped: true}, nil
	}
	srcProv, tgtProv, err := e.providers(ctx, conn)
	if err != nil {
		return res, err
	}

	if conn.ShareID != nil {
		if p, ok := tgtProv.(*ConnectorProvider); ok {
			p.beforeWrite = func(ctx context.Context) error { return e.authorize(ctx, conn) }
		}
	}
	source, err := e.list(ctx, conn.Source, srcProv, now)
	if err != nil {
		return res, onSide(SideSource, err)
	}
	targetEvents, err := e.list(ctx, conn.Target, tgtProv, now)
	if err != nil {
		return res, onSide(SideTarget, err)
	}
	live, err := e.Store.List(ctx, conn.OrganizationID, conn.ID)
	if err != nil {
		return res, err
	}
	target := byMarker(targetEvents)

	byKey := make(map[string]Copy, len(live))
	for _, row := range live {
		byKey[row.Key] = row
	}

	// A copy is never the source of another copy: an event with a marker is left out.
	// An event that has no copy is not seen: its row, if any, goes with the rows of gone sources.
	pc := conn.projection()
	var events []connector.Event
	want := map[string]connector.Copy{}
	seen := map[string]bool{}
	dup := map[string]bool{}
	for _, ev := range source {
		if ev.Marker != "" || ev.Canceled || ev.ID == "" || dup[Key(ev)] {
			continue
		}
		dup[Key(ev)] = true
		c, ok := Map(pc, ev)
		if !ok {
			continue
		}
		seen[Key(ev)] = true
		want[Key(ev)] = c
		events = append(events, ev)
	}
	slices.SortFunc(events, func(a, b connector.Event) int { return strings.Compare(Key(a), Key(b)) })

	for _, ev := range events {
		row, ok := byKey[Key(ev)]
		if !ok {
			id, err := e.newID()
			if err != nil {
				return res, fmt.Errorf("new copy ID: %w", err)
			}
			row = Copy{ID: id, OrganizationID: conn.OrganizationID, ConnectionID: conn.ID, Key: Key(ev), State: StateSynced}
			// The row comes first. A create that is not saved is found again by its marker.
			if err := e.Store.Insert(ctx, row, now); err != nil {
				return res, err
			}
			byKey[row.Key] = row
		}
		created, updated, err := e.write(ctx, conn, tgtProv, row, want[Key(ev)], target, now)
		if err != nil {
			return res, targetFailure(err)
		}
		if created {
			res.Created++
		}
		if updated {
			res.Updated++
		}
	}

	// A row whose source is gone: a deleted event, an occurrence that left the window, or a series
	// that moved.
	for _, row := range live {
		if seen[row.Key] {
			continue
		}
		if err := e.remove(ctx, conn, tgtProv, row, target); err != nil {
			return res, targetFailure(err)
		}
		res.Deleted++
	}
	// Every read and write worked: a copy that waited for this is fine again. This comes last,
	// so a target that refuses writes does not start the grace period again on every pass.
	if _, err := e.Store.SetState(ctx, conn.OrganizationID, conn.ID, []State{StateNeedsAttention}, StateSynced, now); err != nil {
		return res, fmt.Errorf("mark the copies synced: %w", err)
	}
	return res, nil
}

// targetFailure names the target as the calendar of an error, and gives its refusal its own
// code. A write that is forbidden means the credential may not write there.
func targetFailure(err error) error {
	if connector.CodeOf(err) == connector.CodeForbidden {
		return &Error{Code: CodeTargetNotOwned, Side: SideTarget, cause: err}
	}
	return onSide(SideTarget, err)
}

// write creates or updates the copy of one source event.
func (e *Engine) write(ctx context.Context, conn Connection, p Provider, row Copy, want connector.Copy,
	target map[string]connector.Event, now time.Time,
) (created, updated bool, err error) {
	wantHash := ContentHash(row.ID, want)
	existing, found := target[row.ID.String()]

	if found {
		if bytes.Equal(ContentHash(row.ID, copyOf(existing)), wantHash) {
			// The target is as it should be. Save what the row misses, for example the ID of a
			// copy whose save failed.
			if row.TargetEventID != existing.ID || !bytes.Equal(row.ContentHash, wantHash) {
				return false, false, e.Store.SaveTarget(ctx, row.OrganizationID, row.ID, existing.ID, wantHash, now)
			}
			return false, false, nil
		}
		// A change of the source, or a hand edit in the target: the copy is overwritten.
		err := e.write1(ctx, conn, "update", func() error {
			return p.Update(ctx, conn.Target.ID, existing.ID, row.ID.String(), want)
		})
		switch {
		case err == nil:
			return false, true, e.Store.SaveTarget(ctx, row.OrganizationID, row.ID, existing.ID, wantHash, now)
		case connector.CodeOf(err) != connector.CodeNotFound:
			return false, false, err
		}
		// The event is gone since the listing: create it again.
	}

	var id string
	err = e.write1(ctx, conn, "create", func() error {
		var err error
		id, err = p.Create(ctx, conn.Target.ID, row.ID.String(), want)
		return err
	})
	if err != nil {
		return false, false, err
	}
	return true, false, e.Store.SaveTarget(ctx, row.OrganizationID, row.ID, id, wantHash, now)
}

var errShareChanged = errors.New("shared connection changed during pass")

// authorize reads the share again after a wait or a credential refresh.
func (e *Engine) authorize(ctx context.Context, conn Connection) error {
	current, err := e.Connections.Connection(ctx, conn.ID)
	if err != nil {
		return err
	}
	if current.ShareID == nil || *current.ShareID != *conn.ShareID || current.State != ConnectionActive || current.Level != conn.Level ||
		current.SourceOrganizationID != conn.SourceOrganizationID || current.OrganizationID != conn.OrganizationID || current.Source != conn.Source || current.Target != conn.Target {
		return errShareChanged
	}
	return nil
}

// write1 makes one write to the target and counts it.
func (e *Engine) write1(ctx context.Context, conn Connection, op string, fn func() error) error {
	err := e.call(ctx, conn.Target, func() error {
		if conn.ShareID != nil && op != "delete" {
			if err := e.authorize(ctx, conn); err != nil {
				return err
			}
		}
		return fn()
	})
	result := "ok"
	if err != nil {
		result = string(CodeOf(err))
		if result == "" {
			result = "error"
		}
	}
	e.Metrics.ObserveWrite(conn.Target.Provider, op, result)
	return err
}

// remove deletes the target event of a copy and then its row. An event that is gone counts as
// deleted. A copy that has no target ID is looked up by its marker in target.
func (e *Engine) remove(ctx context.Context, conn Connection, p Provider, row Copy, target map[string]connector.Event) error {
	id := row.TargetEventID
	if id == "" {
		if ev, ok := target[row.ID.String()]; ok {
			id = ev.ID
		}
	}
	if id != "" {
		err := e.write1(ctx, conn, "delete", func() error { return p.Delete(ctx, conn.Target.ID, id) })
		if err != nil && connector.CodeOf(err) != connector.CodeNotFound {
			return err
		}
	}
	return e.Store.Delete(ctx, row.OrganizationID, row.ID)
}

// RemoveCopies is the action of a person: every copy of the connection is removed. It reports
// whether copies remain, which a later Pass, Sweep or End removes.
func (e *Engine) RemoveCopies(ctx context.Context, connectionID uuid.UUID) (remaining bool, err error) {
	return e.End(ctx, connectionID)
}

// End removes every copy of the connection: it sets them to removing and deletes the target
// events and the rows. A delete that fails leaves the row in removing, so the next call
// tries again. It reports whether copies remain, so the caller can remove the connection once
// none do. A connection that keeps its copies is left alone: its copies remain.
func (e *Engine) End(ctx context.Context, connectionID uuid.UUID) (remaining bool, err error) {
	conn, err := e.Connections.Connection(ctx, connectionID)
	if err != nil {
		return false, fmt.Errorf("load the connection: %w", err)
	}
	if conn.KeepCopies {
		return true, nil
	}
	if _, err := e.Store.SetState(ctx, conn.OrganizationID, conn.ID,
		[]State{StateSynced, StateNeedsAttention}, StateRemoving, e.now()); err != nil {
		return false, fmt.Errorf("mark the copies removing: %w", err)
	}
	remaining, err = e.drain(ctx, conn)
	return remaining, targetFailure(err)
}

// drain deletes the copies of the connection that are removing.
func (e *Engine) drain(ctx context.Context, conn Connection) (remaining bool, err error) {
	rows, err := e.Store.List(ctx, conn.OrganizationID, conn.ID)
	if err != nil {
		return false, err
	}
	var removing []Copy
	for _, row := range rows {
		if row.State == StateRemoving {
			removing = append(removing, row)
		}
	}
	remaining = len(rows) > len(removing)
	if len(removing) == 0 {
		return remaining, nil
	}
	p, err := e.Providers.Provider(ctx, conn.OrganizationID, conn.Target.GrantID)
	if err != nil {
		return true, fmt.Errorf("provider of the target: %w", err)
	}
	// A copy whose target ID was never saved is found by its marker.
	var target map[string]connector.Event
	if slices.ContainsFunc(removing, func(c Copy) bool { return c.TargetEventID == "" }) {
		events, err := e.list(ctx, conn.Target, p, e.now())
		switch {
		case err == nil:
			target = byMarker(events)
		case connector.CodeOf(err) == connector.CodeNotFound:
			// The calendar is gone, and its events with it.
		default:
			return true, err
		}
	}
	var first error
	for _, row := range removing {
		if err := e.remove(ctx, conn, p, row, target); err != nil {
			if first == nil {
				first = err
			}
			if CodeOf(err) == CodeRateLimited || ctx.Err() != nil {
				// Stop: the provider asks for a pause, or the caller is gone. The rest stays removing.
				break
			}
		}
	}
	if first != nil {
		// What is left: the copies that failed and the ones not tried.
		after, err := e.Store.List(ctx, conn.OrganizationID, conn.ID)
		if err != nil {
			return true, errors.Join(first, err)
		}
		return len(after) > 0, first
	}
	return remaining, nil
}

// Sweep sets the copies that have been needs_attention for longer than GracePeriod to
// removing and deletes them. A delete that fails leaves its copy in removing. Sweep goes on with
// the other connections and returns the errors joined.
func (e *Engine) Sweep(ctx context.Context, now time.Time) error {
	before := now.Add(-GracePeriod)
	var errs []error
	done := map[ConnectionRef]bool{}
	for {
		refs, err := e.Store.ExpiredConnections(ctx, before, sweepPage)
		if err != nil {
			return errors.Join(append(errs, err)...)
		}
		progress := false
		for _, ref := range refs {
			if done[ref] {
				continue
			}
			done[ref] = true
			progress = true
			if err := e.sweepConnection(ctx, ref, before, now); err != nil {
				errs = append(errs, err)
			}
		}
		if !progress || ctx.Err() != nil {
			return errors.Join(errs...)
		}
	}
}

func (e *Engine) sweepConnection(ctx context.Context, ref ConnectionRef, before, now time.Time) error {
	conn, connErr := e.Connections.Connection(ctx, ref.ConnectionID)
	// An endpoint can disappear or the connection can pause after the sweep selected it.
	if connErr == nil && (conn.State == ConnectionPaused || conn.KeepCopies || conn.Source.Gone || conn.Target.Gone) {
		return nil
	}
	n, err := e.Store.ExpireToRemoving(ctx, ref.OrganizationID, ref.ConnectionID, before, now)
	if err != nil {
		return err
	}
	if n == 0 {
		return nil
	}
	if errors.Is(connErr, ErrConnectionNotFound) {
		e.logger().WarnContext(ctx, "copies without a connection", "connection", ref.ConnectionID)
		return &Error{Code: CodeConnectionMissing}
	}
	if connErr != nil {
		return fmt.Errorf("load the connection: %w", connErr)
	}
	_, err = e.drain(ctx, conn)
	return targetFailure(err)
}
