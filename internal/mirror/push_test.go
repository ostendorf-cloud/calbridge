// Copyright 2026 Simon Ostendorf
// SPDX-License-Identifier: Elastic-2.0

package mirror_test

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"strings"
	stdsync "sync"
	"testing"
	"time"

	"github.com/ostendorf-cloud/calbridge/internal/mirror"
	"github.com/ostendorf-cloud/calbridge/internal/provider"
	"github.com/ostendorf-cloud/calbridge/internal/storage"
)

// pushCall is one Watch or Unwatch the service made.
type pushCall struct {
	op         string
	connection string
	calendarID string
}

// fakePusher records the channels the service opens and closes. A shared
// events log lets a test tell the order of a push call and a revocation.
type fakePusher struct {
	mu        stdsync.Mutex
	calls     []pushCall
	events    *eventLog
	watchErr  error
	unwatched error
}

func (f *fakePusher) Watch(_ context.Context, cred provider.Credential, calendarID string) error {
	return f.record("watch", cred, calendarID, f.watchErr)
}

func (f *fakePusher) Unwatch(_ context.Context, cred provider.Credential, calendarID string) error {
	return f.record("unwatch", cred, calendarID, f.unwatched)
}

func (f *fakePusher) record(op string, cred provider.Credential, calendarID string, err error) error {
	f.mu.Lock()
	defer f.mu.Unlock()

	connection := ""
	if c, ok := cred.(interface{ Connection() string }); ok {
		connection = c.Connection()
	}

	f.calls = append(f.calls, pushCall{op: op, connection: connection, calendarID: calendarID})

	if f.events != nil {
		f.events.add(op + ":" + calendarID)
	}

	return err
}

func (f *fakePusher) called(op string) []pushCall {
	f.mu.Lock()
	defer f.mu.Unlock()

	var found []pushCall

	for _, call := range f.calls {
		if call.op == op {
			found = append(found, call)
		}
	}

	return found
}

// eventLog is an ordered record shared by fakes.
type eventLog struct {
	mu     stdsync.Mutex
	events []string
}

func (l *eventLog) add(event string) {
	l.mu.Lock()
	defer l.mu.Unlock()

	l.events = append(l.events, event)
}

func (l *eventLog) all() []string {
	l.mu.Lock()
	defer l.mu.Unlock()

	return append([]string(nil), l.events...)
}

// pushable lets the world's connector declare push notifications.
func pushable(w *world) {
	w.provider.SetCapabilities(provider.Capabilities{
		CalendarCreation:  true,
		FloatingTimes:     true,
		PushNotifications: true,
	})
}

func newPushService(
	t *testing.T,
	w *world,
	engine *fakeEngine,
	pusher mirror.Pusher,
	logs *logBuffer,
) *mirror.Service {
	t.Helper()

	opts := mirror.Options{
		Store:    w.store,
		Engine:   engine,
		Binder:   newBinder(t, w),
		Interval: time.Hour,
		Pusher:   pusher,
	}

	if logs != nil {
		opts.Logger = slog.New(slog.NewTextHandler(logs, nil))
	}

	service, err := mirror.New(opts)
	if err != nil {
		t.Fatalf("mirror.New() error = %v", err)
	}

	return service
}

func TestService_Pass_Watch(t *testing.T) {
	t.Parallel()

	ctx := context.Background()

	t.Run("opens a channel for the source calendar of an edge", func(t *testing.T) {
		t.Parallel()

		w := newWorld(t)
		pushable(w)
		w.edge(ctx, t, w.own.ID, storage.DetailLevelFull)

		pusher := &fakePusher{}
		engine := newFakeEngine(w.store)

		newPushService(t, w, engine, pusher, nil).Pass(ctx)

		watched := pusher.called("watch")
		if len(watched) != 1 {
			t.Fatalf("watch calls = %+v, want one", watched)
		}

		if watched[0].calendarID != w.own.ExternalID {
			t.Errorf("watched %q, want the source calendar %q, not the target", watched[0].calendarID, w.own.ExternalID)
		}

		if watched[0].connection != w.granteeConnection.ID.String() {
			t.Errorf("watched with connection %q, want %q", watched[0].connection, w.granteeConnection.ID)
		}
	})

	t.Run("opens a channel again on every pass", func(t *testing.T) {
		t.Parallel()

		w := newWorld(t)
		pushable(w)
		w.edge(ctx, t, w.own.ID, storage.DetailLevelFull)

		pusher := &fakePusher{}
		service := newPushService(t, w, newFakeEngine(w.store), pusher, nil)

		service.Pass(ctx)
		service.Pass(ctx)

		if got := len(pusher.called("watch")); got != 2 {
			t.Errorf("watch calls = %d, want one per pass so a restart rebuilds the channels", got)
		}
	})

	t.Run("a provider without push gets no channel", func(t *testing.T) {
		t.Parallel()

		w := newWorld(t)
		w.edge(ctx, t, w.own.ID, storage.DetailLevelFull)

		pusher := &fakePusher{}
		engine := newFakeEngine(w.store)

		newPushService(t, w, engine, pusher, nil).Pass(ctx)

		if got := len(pusher.called("watch")); got != 0 {
			t.Errorf("watch calls = %d, want none", got)
		}

		if engine.reconciledCount() != 1 {
			t.Errorf("reconciled %d times, want the pass to run", engine.reconciledCount())
		}
	})

	t.Run("a service without a pusher still reconciles", func(t *testing.T) {
		t.Parallel()

		w := newWorld(t)
		pushable(w)
		w.edge(ctx, t, w.own.ID, storage.DetailLevelFull)

		engine := newFakeEngine(w.store)

		newPushService(t, w, engine, nil, nil).Pass(ctx)

		if engine.reconciledCount() != 1 {
			t.Errorf("reconciled %d times, want 1", engine.reconciledCount())
		}
	})

	t.Run("a failed watch is logged by reason and never fails the pass", func(t *testing.T) {
		t.Parallel()

		w := newWorld(t)
		pushable(w)
		w.edge(ctx, t, w.own.ID, storage.DetailLevelFull)

		pusher := &fakePusher{watchErr: fmt.Errorf("channel refused, token %s: %w", leakedText, provider.ErrCredentialRejected)}
		engine := newFakeEngine(w.store)

		var logs logBuffer

		newPushService(t, w, engine, pusher, &logs).Pass(ctx)

		if engine.reconciledCount() != 1 {
			t.Errorf("reconciled %d times, want the pass to run past a failed watch", engine.reconciledCount())
		}

		got := logs.String()
		if !strings.Contains(got, "reason=credential_refused") {
			t.Errorf("the log lacks the reason:\n%s", got)
		}

		if strings.Contains(got, leakedText) {
			t.Errorf("the log carries provider text:\n%s", got)
		}
	})
}

func TestService_DeleteEdge_Unwatch(t *testing.T) {
	t.Parallel()

	ctx := context.Background()

	t.Run("stops the channel of the last edge that read a calendar", func(t *testing.T) {
		t.Parallel()

		w := newWorld(t)
		pushable(w)
		edge := w.edge(ctx, t, w.own.ID, storage.DetailLevelFull)

		pusher := &fakePusher{}
		service := newPushService(t, w, newFakeEngine(w.store), pusher, nil)

		if err := service.DeleteEdge(ctx, w.grantee, edge.ID); err != nil {
			t.Fatalf("DeleteEdge() error = %v", err)
		}

		stopped := pusher.called("unwatch")
		if len(stopped) != 1 || stopped[0].calendarID != w.own.ExternalID {
			t.Fatalf("unwatch calls = %+v, want one for %q", stopped, w.own.ExternalID)
		}
	})

	t.Run("keeps the channel while another edge reads the calendar", func(t *testing.T) {
		t.Parallel()

		w := newWorld(t)
		pushable(w)
		first := w.edge(ctx, t, w.own.ID, storage.DetailLevelFull)
		w.edge(ctx, t, w.own.ID, storage.DetailLevelBusyBlock)

		pusher := &fakePusher{}
		service := newPushService(t, w, newFakeEngine(w.store), pusher, nil)

		if err := service.DeleteEdge(ctx, w.grantee, first.ID); err != nil {
			t.Fatalf("DeleteEdge() error = %v", err)
		}

		if got := pusher.called("unwatch"); len(got) != 0 {
			t.Errorf("unwatch calls = %+v, want none while an edge still reads the calendar", got)
		}
	})

	t.Run("keeps the channel of a calendar shared with somebody", func(t *testing.T) {
		t.Parallel()

		w := newWorld(t)
		pushable(w)
		edge := w.edge(ctx, t, w.shared.ID, storage.DetailLevelFull)

		pusher := &fakePusher{}
		service := newPushService(t, w, newFakeEngine(w.store), pusher, nil)

		if err := service.DeleteEdge(ctx, w.grantee, edge.ID); err != nil {
			t.Fatalf("DeleteEdge() error = %v", err)
		}

		if got := pusher.called("unwatch"); len(got) != 0 {
			t.Errorf("unwatch calls = %+v, want none: the owner's connection holds the channel", got)
		}
	})

	t.Run("keeps the channel of a calendar the user granted", func(t *testing.T) {
		t.Parallel()

		w := newWorld(t)
		pushable(w)
		edge := w.edge(ctx, t, w.own.ID, storage.DetailLevelFull)

		err := w.store.WithUser(ctx, w.grantee, func(ctx context.Context) error {
			_, err := w.store.CalendarGrants().Create(ctx, storage.CalendarGrant{
				OwnerUserID:    w.grantee,
				GranteeUserID:  w.owner,
				CalendarID:     w.own.ID,
				MaxDetailLevel: storage.DetailLevelFull,
			})

			return err
		})
		if err != nil {
			t.Fatalf("create grant: %v", err)
		}

		pusher := &fakePusher{}
		service := newPushService(t, w, newFakeEngine(w.store), pusher, nil)

		if err := service.DeleteEdge(ctx, w.grantee, edge.ID); err != nil {
			t.Fatalf("DeleteEdge() error = %v", err)
		}

		if got := pusher.called("unwatch"); len(got) != 0 {
			t.Errorf("unwatch calls = %+v, want none while a grant names the calendar", got)
		}
	})

	t.Run("a failed unwatch never fails the delete", func(t *testing.T) {
		t.Parallel()

		w := newWorld(t)
		pushable(w)
		edge := w.edge(ctx, t, w.own.ID, storage.DetailLevelFull)

		pusher := &fakePusher{unwatched: errors.New("stop refused")}
		service := newPushService(t, w, newFakeEngine(w.store), pusher, nil)

		if err := service.DeleteEdge(ctx, w.grantee, edge.ID); err != nil {
			t.Fatalf("DeleteEdge() error = %v, want nil: the edge is gone either way", err)
		}

		if _, ok := w.store.Edge(edge.ID); ok {
			t.Error("the edge row is still stored")
		}
	})
}
