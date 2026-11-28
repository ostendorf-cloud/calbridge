// Copyright 2026 Simon Ostendorf
// SPDX-License-Identifier: Elastic-2.0

package microsoft_test

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/ostendorf-cloud/calbridge/internal/provider"
	"github.com/ostendorf-cloud/calbridge/internal/provider/microsoft"
)

const (
	subscriptionsURL = apiHost + "/subscriptions"
	testHook         = "https://calbridge.example/api/v1/hooks/microsoft"
)

// sunk records what the watcher's sink was called with.
type sunk struct {
	mu    sync.Mutex
	calls []string
}

func (s *sunk) sink(connection, calendarID string) {
	s.mu.Lock()
	defer s.mu.Unlock()

	s.calls = append(s.calls, connection+"/"+calendarID)
}

func (s *sunk) got() []string {
	s.mu.Lock()
	defer s.mu.Unlock()

	return append([]string(nil), s.calls...)
}

// subscribed answers a subscription create with a fresh id each time.
func subscribed(clk *clock, lifetime time.Duration) func(call) answer {
	var n atomic.Int64

	return func(call) answer {
		body := fmt.Sprintf(`{"id":"sub-%d","expirationDateTime":%q}`, n.Add(1), clk.Now().Add(lifetime).UTC().Format(time.RFC3339))

		return answer{status: http.StatusCreated, body: body}
	}
}

type watchSetup struct {
	s    *fakeServer
	w    *microsoft.Watcher
	cred microsoft.Credential
	clk  *clock
	sunk *sunk
}

func newWatchSetup(t *testing.T) watchSetup {
	t.Helper()

	s := newFakeServer()
	clk := newClock()
	c, cred := newConnector(t, s, microsoft.WithClock(clk.Now))
	rec := &sunk{}

	w, err := microsoft.NewWatcher(c, testHook, rec.sink)
	if err != nil {
		t.Fatalf("new watcher: %v", err)
	}
	s.on(http.MethodPost, subscriptionsURL, subscribed(clk, 48*time.Hour))

	return watchSetup{s: s, w: w, cred: cred, clk: clk, sunk: rec}
}

// clientStateOf returns the clientState the nth subscription request sent.
func clientStateOf(t *testing.T, s *fakeServer, n int) string {
	t.Helper()

	var posts []call
	for _, c := range s.recorded() {
		if c.method == http.MethodPost && c.host+c.path == subscriptionsURL {
			posts = append(posts, c)
		}
	}
	if n >= len(posts) {
		t.Fatalf("only %d subscription requests were made", len(posts))
	}
	var body struct {
		ClientState string `json:"clientState"`
	}
	if err := json.Unmarshal([]byte(posts[n].body), &body); err != nil {
		t.Fatalf("decode subscription request: %v", err)
	}

	return body.ClientState
}

func TestNewWatcher_refusals(t *testing.T) {
	t.Parallel()

	c := microsoft.New()
	sink := func(string, string) {}

	tests := []struct {
		name    string
		conn    *microsoft.Connector
		address string
		sink    microsoft.Sink
		wantErr error
	}{
		{name: "plain http", conn: c, address: "http://calbridge.example/hook", sink: sink, wantErr: microsoft.ErrInsecureAddress},
		{name: "no host", conn: c, address: "https:///hook", sink: sink, wantErr: microsoft.ErrInsecureAddress},
		{name: "not a url", conn: c, address: "%%", sink: sink, wantErr: microsoft.ErrInsecureAddress},
		{name: "no connector", address: testHook, sink: sink, wantErr: microsoft.ErrNotConfigured},
		{name: "no sink", conn: c, address: testHook, wantErr: microsoft.ErrNotConfigured},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			if _, err := microsoft.NewWatcher(tt.conn, tt.address, tt.sink); !errors.Is(err, tt.wantErr) {
				t.Fatalf("error = %v, want %v", err, tt.wantErr)
			}
		})
	}
}

func TestWatcher_Watch_createsOneSubscriptionPerCalendar(t *testing.T) {
	t.Parallel()

	ws := newWatchSetup(t)
	ctx := context.Background()

	for range 2 {
		if err := ws.w.Watch(ctx, ws.cred, primaryID); err != nil {
			t.Fatalf("watch: %v", err)
		}
	}
	if n := ws.s.count(http.MethodPost, subscriptionsURL); n != 1 {
		t.Errorf("%d subscriptions were created, want 1", n)
	}
	if err := ws.w.Watch(ctx, ws.cred, holidaysID); err != nil {
		t.Fatalf("watch second calendar: %v", err)
	}
	if n := ws.s.count(http.MethodPost, subscriptionsURL); n != 2 {
		t.Errorf("%d subscriptions were created, want 2", n)
	}

	req := ws.s.recorded()
	var body map[string]any
	for _, c := range req {
		if c.method == http.MethodPost && c.host+c.path == subscriptionsURL {
			if err := json.Unmarshal([]byte(c.body), &body); err != nil {
				t.Fatalf("decode: %v", err)
			}

			break
		}
	}
	if body["notificationUrl"] != testHook {
		t.Errorf("notificationUrl = %v, want %s", body["notificationUrl"], testHook)
	}
	if body["resource"] != "/me/calendars/"+primaryID+"/events" {
		t.Errorf("resource = %v, want the calendar's events", body["resource"])
	}
	if body["changeType"] != "created,updated,deleted" {
		t.Errorf("changeType = %v", body["changeType"])
	}
	if body["expirationDateTime"] != "2026-11-30T09:00:00Z" {
		t.Errorf("expirationDateTime = %v, want 48 hours after the clock", body["expirationDateTime"])
	}
}

func TestWatcher_Watch_concurrentCallsLeaveOneSubscription(t *testing.T) {
	t.Parallel()

	ws := newWatchSetup(t)
	ws.s.on(http.MethodDelete, subscriptionsURL+"/sub-1", reply(http.StatusNoContent, ``))
	ws.s.on(http.MethodDelete, subscriptionsURL+"/sub-2", reply(http.StatusNoContent, ``))
	ws.s.on(http.MethodDelete, subscriptionsURL+"/sub-3", reply(http.StatusNoContent, ``))
	ws.s.on(http.MethodDelete, subscriptionsURL+"/sub-4", reply(http.StatusNoContent, ``))

	var wg sync.WaitGroup
	for range 4 {
		wg.Add(1)
		go func() {
			defer wg.Done()

			if err := ws.w.Watch(context.Background(), ws.cred, primaryID); err != nil {
				t.Errorf("watch: %v", err)
			}
		}()
	}
	wg.Wait()

	created := ws.s.count(http.MethodPost, subscriptionsURL)
	deleted := 0
	for i := 1; i <= created; i++ {
		deleted += ws.s.count(http.MethodDelete, fmt.Sprintf("%s/sub-%d", subscriptionsURL, i))
	}
	if created-deleted != 1 {
		t.Errorf("%d created and %d deleted, want exactly one left", created, deleted)
	}
}

func TestWatcher_Watch_givesEachSubscriptionItsOwnClientState(t *testing.T) {
	t.Parallel()

	ws := newWatchSetup(t)
	ctx := context.Background()
	if err := ws.w.Watch(ctx, ws.cred, primaryID); err != nil {
		t.Fatalf("watch: %v", err)
	}
	if err := ws.w.Watch(ctx, ws.cred, holidaysID); err != nil {
		t.Fatalf("watch: %v", err)
	}

	a, b := clientStateOf(t, ws.s, 0), clientStateOf(t, ws.s, 1)
	if a == b || len(a) < 32 || len(b) < 32 {
		t.Errorf("client states %q and %q are not distinct and long", a, b)
	}
	if len(a) > 128 {
		t.Errorf("client state is %d bytes, Graph accepts at most 128", len(a))
	}
}

func TestWatcher_Watch_failures(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name     string
		calendar string
		answer   func(call) answer
		wantErr  error
	}{
		{name: "calendar not found", calendar: primaryID, answer: reply(http.StatusNotFound, `{"error":{"code":"ErrorItemNotFound"}}`), wantErr: provider.ErrUnknownCalendar},
		{name: "forbidden", calendar: primaryID, answer: reply(http.StatusForbidden, `{"error":{"code":"ErrorAccessDenied"}}`), wantErr: microsoft.ErrForbidden},
		{name: "validation of the address failed", calendar: primaryID, answer: reply(http.StatusBadRequest, `{"error":{"code":"ValidationError"}}`), wantErr: microsoft.ErrServer},
		{name: "answer names no id", calendar: primaryID, answer: reply(http.StatusCreated, `{}`), wantErr: microsoft.ErrServer},
		{name: "no calendar id", wantErr: provider.ErrUnknownCalendar},
		{name: "id that would change the resource", calendar: "a/../b", wantErr: provider.ErrUnknownCalendar},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			ws := newWatchSetup(t)
			if tt.answer != nil {
				ws.s.on(http.MethodPost, subscriptionsURL, tt.answer)
			}

			err := ws.w.Watch(context.Background(), ws.cred, tt.calendar)
			if !errors.Is(err, tt.wantErr) {
				t.Fatalf("error = %v, want %v", err, tt.wantErr)
			}
			if tt.answer == nil && ws.s.count(http.MethodPost, subscriptionsURL) != 0 {
				t.Error("a refused calendar id reached Graph")
			}
		})
	}
}

func TestWatcher_Watch_checksTheCredential(t *testing.T) {
	t.Parallel()

	ws := newWatchSetup(t)
	if err := ws.w.Watch(context.Background(), nil, primaryID); !errors.Is(err, provider.ErrCredentialMissing) {
		t.Errorf("watch: error = %v, want ErrCredentialMissing", err)
	}
	if err := ws.w.Unwatch(context.Background(), nil, primaryID); !errors.Is(err, provider.ErrCredentialMissing) {
		t.Errorf("unwatch: error = %v, want ErrCredentialMissing", err)
	}
}

func TestWatcher_Notify(t *testing.T) {
	t.Parallel()

	ws := newWatchSetup(t)
	if err := ws.w.Watch(context.Background(), ws.cred, primaryID); err != nil {
		t.Fatalf("watch: %v", err)
	}
	state := clientStateOf(t, ws.s, 0)

	tests := []struct {
		name    string
		id      string
		state   string
		wantErr error
		wantRun bool
	}{
		{name: "accepted", id: "sub-1", state: state, wantRun: true},
		{name: "accepted again", id: "sub-1", state: state, wantRun: true},
		{name: "wrong client state", id: "sub-1", state: "guess", wantErr: microsoft.ErrBadClientState},
		{name: "empty client state", id: "sub-1", wantErr: microsoft.ErrBadClientState},
		{name: "prefix of the client state", id: "sub-1", state: state[:len(state)-1], wantErr: microsoft.ErrBadClientState},
		{name: "unknown subscription", id: "sub-9", state: state, wantErr: microsoft.ErrUnknownSubscription},
		{name: "empty subscription", state: state, wantErr: microsoft.ErrUnknownSubscription},
	}

	for _, tt := range tests {
		before := len(ws.sunk.got())
		err := ws.w.Notify(tt.id, tt.state)
		if !errors.Is(err, tt.wantErr) {
			t.Errorf("%s: error = %v, want %v", tt.name, err, tt.wantErr)
		}
		if ran := len(ws.sunk.got()) > before; ran != tt.wantRun {
			t.Errorf("%s: sink called = %v, want %v", tt.name, ran, tt.wantRun)
		}
	}

	if got := ws.sunk.got(); len(got) == 0 || got[0] != "conn-1/"+primaryID {
		t.Errorf("sink calls = %v, want the connection and the calendar", got)
	}
}

func TestWatcher_Unwatch(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name   string
		answer func(call) answer
	}{
		{name: "deleted", answer: reply(http.StatusNoContent, ``)},
		{name: "graph forgot it", answer: reply(http.StatusNotFound, `{"error":{"code":"ErrorItemNotFound"}}`)},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			ws := newWatchSetup(t)
			ws.s.on(http.MethodDelete, subscriptionsURL+"/sub-1", tt.answer)
			ctx := context.Background()
			if err := ws.w.Watch(ctx, ws.cred, primaryID); err != nil {
				t.Fatalf("watch: %v", err)
			}
			state := clientStateOf(t, ws.s, 0)

			if err := ws.w.Unwatch(ctx, ws.cred, primaryID); err != nil {
				t.Fatalf("unwatch: %v", err)
			}
			if n := ws.s.count(http.MethodDelete, subscriptionsURL+"/sub-1"); n != 1 {
				t.Errorf("%d delete requests, want 1", n)
			}
			if err := ws.w.Notify("sub-1", state); !errors.Is(err, microsoft.ErrUnknownSubscription) {
				t.Errorf("notify after unwatch: error = %v, want ErrUnknownSubscription", err)
			}
			if err := ws.w.Unwatch(ctx, ws.cred, primaryID); err != nil {
				t.Errorf("unwatch of an unwatched calendar: %v", err)
			}
			if n := ws.s.count(http.MethodDelete, subscriptionsURL+"/sub-1"); n != 1 {
				t.Errorf("a second unwatch sent another delete, %d in all", n)
			}
		})
	}
}

func TestWatcher_Unwatch_stopsAcceptingEvenWhenGraphRefusesTheDelete(t *testing.T) {
	t.Parallel()

	ws := newWatchSetup(t)
	ws.s.on(http.MethodDelete, subscriptionsURL+"/sub-1", reply(http.StatusInternalServerError, `{}`))
	ctx := context.Background()
	if err := ws.w.Watch(ctx, ws.cred, primaryID); err != nil {
		t.Fatalf("watch: %v", err)
	}
	state := clientStateOf(t, ws.s, 0)

	if err := ws.w.Unwatch(ctx, ws.cred, primaryID); !errors.Is(err, microsoft.ErrServer) {
		t.Fatalf("unwatch: error = %v, want ErrServer", err)
	}
	if err := ws.w.Notify("sub-1", state); !errors.Is(err, microsoft.ErrUnknownSubscription) {
		t.Errorf("notify: error = %v, want ErrUnknownSubscription", err)
	}
}

func TestWatcher_RenewDue(t *testing.T) {
	t.Parallel()

	ws := newWatchSetup(t)
	ctx := context.Background()
	patch := subscriptionsURL + "/sub-1"
	ws.s.on(http.MethodPatch, patch, func(call) answer {
		body := fmt.Sprintf(`{"id":"sub-1","expirationDateTime":%q}`, ws.clk.Now().Add(48*time.Hour).UTC().Format(time.RFC3339))

		return answer{status: http.StatusOK, body: body}
	})
	if err := ws.w.Watch(ctx, ws.cred, primaryID); err != nil {
		t.Fatalf("watch: %v", err)
	}
	state := clientStateOf(t, ws.s, 0)

	if err := ws.w.RenewDue(ctx, 12*time.Hour); err != nil {
		t.Fatalf("renew early: %v", err)
	}
	if n := ws.s.count(http.MethodPatch, patch); n != 0 {
		t.Fatalf("%d renewals before the margin, want none", n)
	}

	ws.clk.advance(40 * time.Hour)
	if err := ws.w.RenewDue(ctx, 12*time.Hour); err != nil {
		t.Fatalf("renew: %v", err)
	}
	req := ws.s.last(t, http.MethodPatch, patch)
	var body map[string]any
	if err := json.Unmarshal([]byte(req.body), &body); err != nil {
		t.Fatalf("decode: %v", err)
	}
	if body["expirationDateTime"] != "2026-12-02T01:00:00Z" {
		t.Errorf("expirationDateTime = %v, want 48 hours after the clock", body["expirationDateTime"])
	}
	if err := ws.w.Notify("sub-1", state); err != nil {
		t.Errorf("notify after a renewal: %v", err)
	}

	// The renewal moved the expiry, so the subscription is not due again.
	if err := ws.w.RenewDue(ctx, 12*time.Hour); err != nil {
		t.Fatalf("renew again: %v", err)
	}
	if n := ws.s.count(http.MethodPatch, patch); n != 1 {
		t.Errorf("%d renewals, want 1", n)
	}
}

func TestWatcher_RenewDue_aSubscriptionGraphLostIsCreatedAgain(t *testing.T) {
	t.Parallel()

	ws := newWatchSetup(t)
	ctx := context.Background()
	ws.s.on(http.MethodPatch, subscriptionsURL+"/sub-1", reply(http.StatusNotFound, `{"error":{"code":"ResourceNotFound"}}`))
	if err := ws.w.Watch(ctx, ws.cred, primaryID); err != nil {
		t.Fatalf("watch: %v", err)
	}
	old := clientStateOf(t, ws.s, 0)

	ws.clk.advance(47 * time.Hour)
	if err := ws.w.RenewDue(ctx, time.Hour); err != nil {
		t.Fatalf("renew: %v", err)
	}
	if n := ws.s.count(http.MethodPost, subscriptionsURL); n != 2 {
		t.Fatalf("%d subscriptions created, want a second one", n)
	}

	fresh := clientStateOf(t, ws.s, 1)
	if err := ws.w.Notify("sub-2", fresh); err != nil {
		t.Errorf("notify on the new subscription: %v", err)
	}
	if err := ws.w.Notify("sub-1", old); !errors.Is(err, microsoft.ErrUnknownSubscription) {
		t.Errorf("notify on the lost subscription: error = %v, want ErrUnknownSubscription", err)
	}
}

func TestWatcher_RenewDue_aFailedRenewalKeepsTheSubscription(t *testing.T) {
	t.Parallel()

	ws := newWatchSetup(t)
	ctx := context.Background()
	ws.s.on(http.MethodPatch, subscriptionsURL+"/sub-1", reply(http.StatusServiceUnavailable, `{}`))
	if err := ws.w.Watch(ctx, ws.cred, primaryID); err != nil {
		t.Fatalf("watch: %v", err)
	}
	state := clientStateOf(t, ws.s, 0)

	ws.clk.advance(47 * time.Hour)
	if err := ws.w.RenewDue(ctx, time.Hour); err == nil {
		t.Fatal("renew reported no error for a refused renewal")
	}
	if err := ws.w.Notify("sub-1", state); err != nil {
		t.Errorf("notify after a failed renewal: %v", err)
	}
	if n := ws.s.count(http.MethodPost, subscriptionsURL); n != 1 {
		t.Errorf("%d subscriptions created, a failed renewal must not open another", n)
	}
}

func TestWatcher_RenewDue_continuesPastAFailure(t *testing.T) {
	t.Parallel()

	ws := newWatchSetup(t)
	ctx := context.Background()
	ws.s.on(http.MethodPatch, subscriptionsURL+"/sub-1", reply(http.StatusInternalServerError, `{}`))
	ws.s.on(http.MethodPatch, subscriptionsURL+"/sub-2", reply(http.StatusOK, `{"id":"sub-2"}`))
	if err := ws.w.Watch(ctx, ws.cred, primaryID); err != nil {
		t.Fatalf("watch: %v", err)
	}
	if err := ws.w.Watch(ctx, ws.cred, holidaysID); err != nil {
		t.Fatalf("watch: %v", err)
	}

	ws.clk.advance(47 * time.Hour)
	err := ws.w.RenewDue(ctx, time.Hour)
	if !errors.Is(err, microsoft.ErrServer) {
		t.Fatalf("renew: error = %v, want ErrServer", err)
	}
	if n := ws.s.count(http.MethodPatch, subscriptionsURL+"/sub-2"); n != 1 {
		t.Errorf("the second subscription was renewed %d times, want 1", n)
	}
}

func TestWatcher_Run_renewsUntilTheContextEnds(t *testing.T) {
	t.Parallel()

	ws := newWatchSetup(t)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	renewed := make(chan struct{}, 8)
	ws.s.on(http.MethodPatch, subscriptionsURL+"/sub-1", func(call) answer {
		select {
		case renewed <- struct{}{}:
		default:
		}

		return answer{status: http.StatusInternalServerError, body: `{}`}
	})
	if err := ws.w.Watch(ctx, ws.cred, primaryID); err != nil {
		t.Fatalf("watch: %v", err)
	}
	ws.clk.advance(47 * time.Hour)

	var failures atomic.Int64
	done := make(chan struct{})
	go func() {
		defer close(done)

		ws.w.Run(ctx, 5*time.Millisecond, time.Hour, func(error) { failures.Add(1) })
	}()

	select {
	case <-renewed:
	case <-time.After(5 * time.Second):
		t.Fatal("the loop never renewed")
	}
	cancel()
	select {
	case <-done:
	case <-time.After(5 * time.Second):
		t.Fatal("the loop did not end with its context")
	}
	if failures.Load() == 0 {
		t.Error("a failed renewal was not reported to onError")
	}
}

func TestWatcher_Watch_clampsTheExpiryToWhatGraphGranted(t *testing.T) {
	t.Parallel()

	ws := newWatchSetup(t)
	ctx := context.Background()
	ws.s.on(http.MethodPost, subscriptionsURL, subscribed(ws.clk, 2*time.Hour))
	ws.s.on(http.MethodPatch, subscriptionsURL+"/sub-1", reply(http.StatusOK, `{"id":"sub-1"}`))
	if err := ws.w.Watch(ctx, ws.cred, primaryID); err != nil {
		t.Fatalf("watch: %v", err)
	}

	// Graph granted two hours, so a margin of three hours finds it due at once.
	if err := ws.w.RenewDue(ctx, 3*time.Hour); err != nil {
		t.Fatalf("renew: %v", err)
	}
	if n := ws.s.count(http.MethodPatch, subscriptionsURL+"/sub-1"); n != 1 {
		t.Errorf("%d renewals, want 1: the granted expiry was not used", n)
	}
}
