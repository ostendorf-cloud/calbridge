// Copyright 2026 Simon Ostendorf
// SPDX-License-Identifier: Elastic-2.0

package google_test

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"strconv"
	"sync"
	"testing"
	"time"

	"github.com/ostendorf-cloud/calbridge/internal/provider/google"
)

const (
	watchURL   = eventsURL + "/watch"
	stopURL    = apiHost + "/channels/stop"
	testHook   = "https://calbridge.example/hooks/google"
	testNowStr = "2026-11-28T12:00:00Z"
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

// watchedAt answers events.watch with a resource id and an expiration.
func watchedAt(expires time.Time) func(call) answer {
	return reply(http.StatusOK, `{"kind":"api#channel","resourceId":"res-1","expiration":"`+
		strconv.FormatInt(expires.UnixMilli(), 10)+`"}`)
}

type watchSetup struct {
	s    *fakeServer
	w    *google.Watcher
	cred google.Credential
	now  *time.Time
	sunk *sunk
}

func newWatchSetup(t *testing.T) watchSetup {
	t.Helper()

	now, err := time.Parse(time.RFC3339, testNowStr)
	if err != nil {
		t.Fatalf("parse: %v", err)
	}
	s := newFakeServer()
	c, cred := newConnector(t, s, google.WithClock(func() time.Time { return now }))
	rec := &sunk{}

	w, err := google.NewWatcher(c, testHook, rec.sink)
	if err != nil {
		t.Fatalf("new watcher: %v", err)
	}
	s.on(http.MethodPost, watchURL, watchedAt(now.Add(7*24*time.Hour)))
	s.on(http.MethodPost, stopURL, reply(http.StatusNoContent, ``))

	return watchSetup{s: s, w: w, cred: cred, now: &now, sunk: rec}
}

// channelOf reads the id and token the watcher sent for the latest
// channel. A test learns them from the request, as Google does.
func channelOf(t *testing.T, s *fakeServer) (id, token string) {
	t.Helper()

	var body struct{ ID, Type, Address, Token string }
	if err := json.Unmarshal([]byte(s.last(t, http.MethodPost, watchURL).body), &body); err != nil {
		t.Fatalf("watch body: %v", err)
	}
	if body.Type != "web_hook" || body.Address != testHook {
		t.Errorf("watch body %+v", body)
	}

	return body.ID, body.Token
}

func TestNewWatcher_Refusals(t *testing.T) {
	t.Parallel()

	for _, address := range []string{"", "http://calbridge.example/hooks", "calbridge.example", "https://"} {
		if _, err := google.NewWatcher(google.New(), address, func(string, string) {}); !errors.Is(err, google.ErrInsecureAddress) {
			t.Errorf("%q: got %v, want ErrInsecureAddress", address, err)
		}
	}
	if _, err := google.NewWatcher(google.New(), testHook, nil); !errors.Is(err, google.ErrNotConfigured) {
		t.Errorf("nil sink: got %v, want ErrNotConfigured", err)
	}
}

func TestWatcher_Watch_OpensOneChannelPerCalendar(t *testing.T) {
	t.Parallel()

	ws := newWatchSetup(t)

	for range 2 {
		if err := ws.w.Watch(context.Background(), ws.cred, "alex@example.com"); err != nil {
			t.Fatalf("watch: %v", err)
		}
	}
	if n := ws.s.count(http.MethodPost, watchURL); n != 1 {
		t.Errorf("%d watch requests, want 1", n)
	}
	id, token := channelOf(t, ws.s)
	if id == "" || len(token) < 32 {
		t.Errorf("id %q token %q: both must be random and long", id, token)
	}
}

func TestWatcher_Watch_ConcurrentCallsLeaveOneChannel(t *testing.T) {
	t.Parallel()

	ws := newWatchSetup(t)

	// Both calls reach Google before either answer returns, so both open a
	// channel. The wait gives up after a while, which keeps the test valid
	// for an implementation that lets only one call reach Google.
	var arrived sync.WaitGroup
	arrived.Add(2)
	answerWatch := watchedAt(ws.now.Add(7 * 24 * time.Hour))
	ws.s.on(http.MethodPost, watchURL, func(c call) answer {
		arrived.Done()
		done := make(chan struct{})
		go func() { arrived.Wait(); close(done) }()
		select {
		case <-done:
		case <-time.After(500 * time.Millisecond):
		}

		return answerWatch(c)
	})

	var wg sync.WaitGroup
	errs := make([]error, 2)
	for i := range errs {
		wg.Add(1)
		go func() {
			defer wg.Done()
			errs[i] = ws.w.Watch(context.Background(), ws.cred, "alex@example.com")
		}()
	}
	wg.Wait()
	for _, err := range errs {
		if err != nil {
			t.Fatalf("watch: %v", err)
		}
	}

	opened := map[string]string{}
	stopped := map[string]bool{}
	for _, c := range ws.s.recorded() {
		target := c.host + c.path
		if c.method != http.MethodPost || (target != watchURL && target != stopURL) {
			continue
		}
		var body struct{ ID, Token string }
		if err := json.Unmarshal([]byte(c.body), &body); err != nil {
			t.Fatalf("body: %v", err)
		}
		if target == watchURL {
			opened[body.ID] = body.Token
		} else {
			stopped[body.ID] = true
		}
	}

	live := 0
	for id, token := range opened {
		err := ws.w.Notify(id, token, "1", "exists")
		switch {
		case stopped[id]:
			if !errors.Is(err, google.ErrUnknownChannel) {
				t.Errorf("a stopped channel still delivers: %v", err)
			}
		case err != nil:
			t.Errorf("the channel kept at Google is refused: %v", err)
		default:
			live++
		}
	}
	if live != 1 {
		t.Errorf("%d channels open and %d stopped, want exactly one left running", len(opened), len(stopped))
	}
}

func TestWatcher_Watch_GivesEachChannelItsOwnToken(t *testing.T) {
	t.Parallel()

	ws := newWatchSetup(t)
	if err := ws.w.Watch(context.Background(), ws.cred, "alex@example.com"); err != nil {
		t.Fatalf("watch: %v", err)
	}
	id1, token1 := channelOf(t, ws.s)

	ws.s.on(http.MethodPost, apiHost+"/calendars/other@example.com/events/watch", watchedAt(ws.now.Add(time.Hour)))
	if err := ws.w.Watch(context.Background(), ws.cred, "other@example.com"); err != nil {
		t.Fatalf("watch: %v", err)
	}
	var second struct{ ID, Token string }
	if err := json.Unmarshal([]byte(ws.s.last(t, http.MethodPost, apiHost+"/calendars/other@example.com/events/watch").body), &second); err != nil {
		t.Fatalf("body: %v", err)
	}
	if id1 == second.ID || token1 == second.Token {
		t.Error("two channels share an id or a token")
	}
}

func TestWatcher_Watch_Failures(t *testing.T) {
	t.Parallel()

	cases := []struct {
		name   string
		answer func(call) answer
		want   error
	}{
		{name: "an unreachable address", answer: reply(http.StatusBadRequest, `{"error":{"errors":[{"reason":"push.webhookUrlUnauthorized"}]}}`), want: google.ErrServer},
		{name: "a calendar that cannot be watched", answer: reply(http.StatusForbidden, `{"error":{"errors":[{"reason":"forbidden"}]}}`), want: google.ErrForbidden},
		{name: "an answer with no resource", answer: reply(http.StatusOK, `{}`), want: google.ErrServer},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			ws := newWatchSetup(t)
			ws.s.on(http.MethodPost, watchURL, tc.answer)

			if err := ws.w.Watch(context.Background(), ws.cred, "alex@example.com"); !errors.Is(err, tc.want) {
				t.Fatalf("got %v, want %v", err, tc.want)
			}
			// A failed watch left no channel to deliver to.
			if err := ws.w.Notify("anything", "x", "1", "exists"); !errors.Is(err, google.ErrUnknownChannel) {
				t.Errorf("notify: %v", err)
			}
		})
	}
}

func TestWatcher_Notify(t *testing.T) {
	t.Parallel()

	ws := newWatchSetup(t)
	if err := ws.w.Watch(context.Background(), ws.cred, "alex@example.com"); err != nil {
		t.Fatalf("watch: %v", err)
	}
	id, token := channelOf(t, ws.s)

	steps := []struct {
		name     string
		id       string
		token    string
		number   string
		state    string
		want     error
		wantSunk int
	}{
		{name: "the sync message confirms the channel", id: id, token: token, number: "1", state: "sync", wantSunk: 0},
		{name: "a change", id: id, token: token, number: "2", state: "exists", wantSunk: 1},
		{name: "the same message again", id: id, token: token, number: "2", state: "exists", want: google.ErrReplayedNotification, wantSunk: 1},
		{name: "an older message", id: id, token: token, number: "1", state: "exists", want: google.ErrReplayedNotification, wantSunk: 1},
		{name: "a wrong token", id: id, token: "guess", number: "9", state: "exists", want: google.ErrBadChannelToken, wantSunk: 1},
		{name: "an empty token", id: id, token: "", number: "9", state: "exists", want: google.ErrBadChannelToken, wantSunk: 1},
		{name: "an unknown channel", id: "other", token: token, number: "9", state: "exists", want: google.ErrUnknownChannel, wantSunk: 1},
		{name: "no message number", id: id, token: token, number: "", state: "exists", want: google.ErrReplayedNotification, wantSunk: 1},
		{name: "a gap is fine, a lost message is repaired by the loop", id: id, token: token, number: "7", state: "exists", wantSunk: 2},
		{name: "a deletion", id: id, token: token, number: "8", state: "not_exists", wantSunk: 3},
	}

	for _, step := range steps {
		err := ws.w.Notify(step.id, step.token, step.number, step.state)
		if !errors.Is(err, step.want) {
			t.Errorf("%s: got %v, want %v", step.name, err, step.want)
		}
		if got := ws.sunk.got(); len(got) != step.wantSunk {
			t.Errorf("%s: sink called %d times, want %d", step.name, len(got), step.wantSunk)
		}
	}
	if got := ws.sunk.got(); got[0] != "conn-1/alex@example.com" {
		t.Errorf("sink got %q", got[0])
	}
}

func TestWatcher_Notify_ARefusedNotificationDoesNotAdvanceTheReplayGuard(t *testing.T) {
	t.Parallel()

	ws := newWatchSetup(t)
	if err := ws.w.Watch(context.Background(), ws.cred, "alex@example.com"); err != nil {
		t.Fatalf("watch: %v", err)
	}
	id, token := channelOf(t, ws.s)

	// A forger with a high number and no token must not burn the numbers
	// Google sends next.
	if err := ws.w.Notify(id, "forged", "1000", "exists"); !errors.Is(err, google.ErrBadChannelToken) {
		t.Fatalf("forged: %v", err)
	}
	if err := ws.w.Notify(id, token, "2", "exists"); err != nil {
		t.Fatalf("genuine: %v", err)
	}
}

func TestWatcher_Unwatch(t *testing.T) {
	t.Parallel()

	ws := newWatchSetup(t)
	if err := ws.w.Watch(context.Background(), ws.cred, "alex@example.com"); err != nil {
		t.Fatalf("watch: %v", err)
	}
	id, token := channelOf(t, ws.s)

	if err := ws.w.Unwatch(context.Background(), ws.cred, "alex@example.com"); err != nil {
		t.Fatalf("unwatch: %v", err)
	}

	var stopped struct{ ID, ResourceID string }
	if err := json.Unmarshal([]byte(ws.s.last(t, http.MethodPost, stopURL).body), &stopped); err != nil {
		t.Fatalf("stop body: %v", err)
	}
	if stopped.ID != id || stopped.ResourceID != "res-1" {
		t.Errorf("stop body %+v", stopped)
	}
	if err := ws.w.Notify(id, token, "5", "exists"); !errors.Is(err, google.ErrUnknownChannel) {
		t.Errorf("a notification after the teardown: got %v", err)
	}

	// A second teardown has nothing to stop.
	if err := ws.w.Unwatch(context.Background(), ws.cred, "alex@example.com"); err != nil {
		t.Errorf("second unwatch: %v", err)
	}
	if n := ws.s.count(http.MethodPost, stopURL); n != 1 {
		t.Errorf("%d stop requests, want 1", n)
	}
}

func TestWatcher_Unwatch_StopsAcceptingEvenWhenGoogleRefusesTheStop(t *testing.T) {
	t.Parallel()

	ws := newWatchSetup(t)
	if err := ws.w.Watch(context.Background(), ws.cred, "alex@example.com"); err != nil {
		t.Fatalf("watch: %v", err)
	}
	id, token := channelOf(t, ws.s)
	ws.s.on(http.MethodPost, stopURL, reply(http.StatusInternalServerError, ``))

	if err := ws.w.Unwatch(context.Background(), ws.cred, "alex@example.com"); !errors.Is(err, google.ErrServer) {
		t.Fatalf("got %v, want ErrServer", err)
	}
	if err := ws.w.Notify(id, token, "5", "exists"); !errors.Is(err, google.ErrUnknownChannel) {
		t.Errorf("notify: %v", err)
	}
}

func TestWatcher_Unwatch_ToleratesAChannelGoogleForgot(t *testing.T) {
	t.Parallel()

	ws := newWatchSetup(t)
	if err := ws.w.Watch(context.Background(), ws.cred, "alex@example.com"); err != nil {
		t.Fatalf("watch: %v", err)
	}
	ws.s.on(http.MethodPost, stopURL, reply(http.StatusNotFound, `{}`))

	if err := ws.w.Unwatch(context.Background(), ws.cred, "alex@example.com"); err != nil {
		t.Fatalf("got %v", err)
	}
}

func TestWatcher_RenewDue(t *testing.T) {
	t.Parallel()

	ws := newWatchSetup(t)
	if err := ws.w.Watch(context.Background(), ws.cred, "alex@example.com"); err != nil {
		t.Fatalf("watch: %v", err)
	}
	oldID, oldToken := channelOf(t, ws.s)

	// Seven days out, nothing is due inside a day's margin.
	if err := ws.w.RenewDue(context.Background(), 24*time.Hour); err != nil {
		t.Fatalf("renew: %v", err)
	}
	if n := ws.s.count(http.MethodPost, watchURL); n != 1 {
		t.Fatalf("%d watch requests before the expiry neared, want 1", n)
	}

	*ws.now = ws.now.Add(6*24*time.Hour + 2*time.Hour)
	if err := ws.w.RenewDue(context.Background(), 24*time.Hour); err != nil {
		t.Fatalf("renew: %v", err)
	}

	if n := ws.s.count(http.MethodPost, watchURL); n != 2 {
		t.Fatalf("%d watch requests, want a second channel", n)
	}
	newID, newToken := channelOf(t, ws.s)
	if newID == oldID || newToken == oldToken {
		t.Error("the renewed channel reuses the old id or token")
	}

	// The new channel opened before the old one stopped.
	order := []string{}
	for _, rec := range ws.s.recorded() {
		switch rec.host + rec.path {
		case watchURL:
			order = append(order, "watch")
		case stopURL:
			order = append(order, "stop")
		}
	}
	if len(order) != 3 || order[1] != "watch" || order[2] != "stop" {
		t.Errorf("request order %v, want the new channel before the stop", order)
	}

	var stopped struct{ ID string }
	if err := json.Unmarshal([]byte(ws.s.last(t, http.MethodPost, stopURL).body), &stopped); err != nil {
		t.Fatalf("stop body: %v", err)
	}
	if stopped.ID != oldID {
		t.Errorf("stopped %q, want the old channel %q", stopped.ID, oldID)
	}

	if err := ws.w.Notify(oldID, oldToken, "3", "exists"); !errors.Is(err, google.ErrUnknownChannel) {
		t.Errorf("the old channel still delivers: %v", err)
	}
	if err := ws.w.Notify(newID, newToken, "1", "exists"); err != nil {
		t.Errorf("the new channel does not deliver: %v", err)
	}
}

func TestWatcher_RenewDue_AFailedRenewalKeepsTheOldChannel(t *testing.T) {
	t.Parallel()

	ws := newWatchSetup(t)
	if err := ws.w.Watch(context.Background(), ws.cred, "alex@example.com"); err != nil {
		t.Fatalf("watch: %v", err)
	}
	id, token := channelOf(t, ws.s)

	*ws.now = ws.now.Add(7*24*time.Hour - time.Minute)
	ws.s.on(http.MethodPost, watchURL, reply(http.StatusServiceUnavailable, ``))

	if err := ws.w.RenewDue(context.Background(), time.Hour); !errors.Is(err, google.ErrServer) {
		t.Fatalf("got %v, want ErrServer", err)
	}
	if n := ws.s.count(http.MethodPost, stopURL); n != 0 {
		t.Errorf("%d stop requests: the old channel was stopped without a replacement", n)
	}
	if err := ws.w.Notify(id, token, "2", "exists"); err != nil {
		t.Errorf("the old channel stopped delivering: %v", err)
	}

	// The next try, with Google back, succeeds.
	ws.s.on(http.MethodPost, watchURL, watchedAt(ws.now.Add(7*24*time.Hour)))
	if err := ws.w.RenewDue(context.Background(), time.Hour); err != nil {
		t.Fatalf("second renewal: %v", err)
	}
}

func TestWatcher_Run_RenewsUntilTheContextEnds(t *testing.T) {
	t.Parallel()

	ws := newWatchSetup(t)
	if err := ws.w.Watch(context.Background(), ws.cred, "alex@example.com"); err != nil {
		t.Fatalf("watch: %v", err)
	}
	// A margin wider than the lifetime makes every tick renew.
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() {
		defer close(done)
		ws.w.Run(ctx, 5*time.Millisecond, 30*24*time.Hour, nil)
	}()

	deadline := time.After(5 * time.Second)
	for ws.s.count(http.MethodPost, watchURL) < 3 {
		select {
		case <-deadline:
			cancel()
			t.Fatal("the loop did not renew")
		case <-time.After(5 * time.Millisecond):
		}
	}
	cancel()
	<-done
}
