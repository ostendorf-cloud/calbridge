// SPDX-License-Identifier: Elastic-2.0

package poller_test

import (
	"context"
	"fmt"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/ostendorf-cloud/calbridge/internal/calendar"
	"github.com/ostendorf-cloud/calbridge/internal/connector"
	"github.com/ostendorf-cloud/calbridge/internal/poller"
)

func TestFirstPass(t *testing.T) {
	e := newEnv(t, ring(t, "a", "a"))
	f := newFake()
	f.changes = func(_ connector.Credential, _ string, cursor *connector.Cursor) (connector.Changes, error) {
		events := []connector.Event{{ID: "1"}, {ID: "2"}, {ID: "3", Canceled: true}}
		return connector.Changes{Events: events, Full: cursor == nil, Next: connector.Cursor{Window: connector.WindowAt(start), Token: "secret-sync-token"}}, nil
	}
	grant := e.grant(t, e.Store, "google", "sub-1", "access-1")

	e.poller(providers(f)).Tick(t.Context())

	st := e.states(t, grant)
	if len(st) != 3 {
		t.Fatalf("calendars = %v, want 3", st)
	}
	for id, s := range st {
		if s.Tracked != (id == "primary") {
			t.Errorf("calendar %q tracked = %t", id, s.Tracked)
		}
	}
	primary := st["primary"]
	if primary.LastSynced == nil || !primary.LastSynced.Equal(start) || primary.LastError != nil || primary.Events != 2 {
		t.Errorf("primary = %+v, want synced at start, no error, 2 events", primary)
	}
	if f.calls("primary") != 1 || f.calls("team") != 0 || f.calls("holidays") != 0 {
		t.Errorf("calls = primary %d, team %d, holidays %d", f.calls("primary"), f.calls("team"), f.calls("holidays"))
	}
	if primary.TokenKeyID == nil || *primary.TokenKeyID != "a" || strings.Contains(string(primary.TokenCipher), "secret-sync-token") || len(primary.TokenCipher) == 0 {
		t.Errorf("the sync token is not stored sealed: %+v", primary)
	}
	if got, err := e.Store.GetGrant(t.Context(), e.Org, grant); err != nil || got.Status != calendar.StatusOK {
		t.Errorf("grant = %+v, %v", got, err)
	}
	if f.refreshCount() != 0 {
		t.Errorf("refreshes = %d, the token was fresh", f.refreshCount())
	}
	logs := e.Logs.String()
	for _, want := range []string{`"msg":"sync pass"`, `"result":"ok"`, `"provider":"google"`, `"calendars":1`, grant.String()} {
		if !strings.Contains(logs, want) {
			t.Errorf("the log lacks %s:\n%s", want, logs)
		}
	}
	for _, leak := range []string{"access-1", "refresh-access-1", "secret-sync-token", "anna@example.org"} {
		if strings.Contains(logs, leak) {
			t.Errorf("the log holds %q", leak)
		}
	}
}

func TestSecondPassSendsTheStoredCursor(t *testing.T) {
	e := newEnv(t, ring(t, "a", "a"))
	f := newFake()
	next := connector.Cursor{Window: connector.WindowAt(start), Token: "token-1"}
	f.changes = func(_ connector.Credential, _ string, cursor *connector.Cursor) (connector.Changes, error) {
		if cursor == nil {
			return connector.Changes{Events: []connector.Event{{ID: "1"}, {ID: "2"}}, Full: true, Next: next}, nil
		}
		next = connector.Cursor{Window: next.Window, Token: "token-2"}
		return connector.Changes{Events: []connector.Event{{ID: "3"}, {ID: "4"}, {ID: "5"}}, Next: next}, nil
	}
	grant := e.grant(t, e.Store, "google", "sub-1", "access-1")
	p := e.poller(providers(f))

	p.Tick(t.Context())
	// Fresh: nothing is due before half an interval has passed.
	e.Clock.Advance(interval / 4)
	p.Tick(t.Context())
	if f.calls("primary") != 1 {
		t.Fatalf("calls after a quarter interval = %d, want 1", f.calls("primary"))
	}

	e.Clock.Advance(interval)
	p.Tick(t.Context())
	cursors := f.cursorsOf("primary")
	if len(cursors) != 2 || cursors[0] != nil || cursors[1] == nil {
		t.Fatalf("cursors = %v", cursors)
	}
	if cursors[1].Token != "token-1" || cursors[1].Window != connector.WindowAt(start) {
		t.Errorf("the second pass got %+v, want the stored cursor", cursors[1])
	}
	if s := e.states(t, grant)["primary"]; s.Events != 2 {
		t.Errorf("events_in_window = %d, an incremental pass leaves the count", s.Events)
	}

	// A third pass gets the token of the second.
	e.Clock.Advance(interval)
	p.Tick(t.Context())
	if c := f.cursorsOf("primary"); len(c) != 3 || c[2] == nil || c[2].Token != "token-2" {
		t.Errorf("cursors = %v", c)
	}
}

func TestRefreshExpiredTokenIsStored(t *testing.T) {
	e := newEnv(t, ring(t, "a", "a"))
	f := newFake()
	grant := e.grant(t, e.Store, "google", "sub-1", "access-1")
	// The token expires in two minutes: inside the margin.
	e.Clock.Advance(time.Hour - 2*time.Minute)

	var seen []string
	f.changes = func(c connector.Credential, _ string, cursor *connector.Cursor) (connector.Changes, error) {
		seen = append(seen, c.AccessToken.Reveal())
		return connector.Changes{Full: cursor == nil, Next: connector.Cursor{Window: connector.WindowAt(start), Token: "t"}}, nil
	}
	e.poller(providers(f)).Tick(t.Context())

	if f.refreshCount() != 1 || len(seen) != 1 || seen[0] != "refreshed" {
		t.Errorf("refreshes = %d, tokens used = %v", f.refreshCount(), seen)
	}
	// The new credential is stored and opens.
	var token string
	if _, _, err := e.Store.Claim(t.Context(), calendar.ClaimOptions{Providers: []string{"google"}, DueBefore: e.Clock.Now().Add(24 * time.Hour)}, func(_ context.Context, w *calendar.Work) error {
		c, err := w.Credential()
		token = c.AccessToken.Reveal()
		return err
	}); err != nil || token != "refreshed" {
		t.Errorf("stored token = %q, %v", token, err)
	}
	_ = grant
}

func TestRefreshReauthorizeNeedsAttention(t *testing.T) {
	e := newEnv(t, ring(t, "a", "a"))
	f := newFake()
	f.refresh = func(connector.Credential) (connector.Credential, error) {
		return connector.Credential{}, codeErr(connector.CodeReauthorize)
	}
	grant := e.grant(t, e.Store, "google", "sub-1", "access-1")
	e.Clock.Advance(2 * time.Hour) // The access token is expired.
	p := e.poller(providers(f))

	p.Tick(t.Context())

	got, err := e.Store.GetGrant(t.Context(), e.Org, grant)
	if err != nil || got.Status != calendar.StatusNeedsAttention || got.StatusReason != "reauthorize" {
		t.Fatalf("grant = %+v, %v", got, err)
	}
	if f.calls("primary") != 0 {
		t.Error("a calendar was read with a dead credential")
	}
	// The next tick leaves it alone.
	e.Clock.Advance(time.Hour)
	p.Tick(t.Context())
	if f.refreshCount() != 1 {
		t.Errorf("refreshes = %d, want 1: the grant is skipped", f.refreshCount())
	}
	if !strings.Contains(e.Logs.String(), `"result":"reauthorize"`) {
		t.Errorf("the log lacks the result:\n%s", e.Logs.String())
	}
}

func TestReaderReauthorizeRefreshesOnceAndRepeats(t *testing.T) {
	e := newEnv(t, ring(t, "a", "a"))
	f := newFake()
	var mu sync.Mutex
	var tokens []string
	f.changes = func(c connector.Credential, _ string, cursor *connector.Cursor) (connector.Changes, error) {
		mu.Lock()
		defer mu.Unlock()
		tokens = append(tokens, c.AccessToken.Reveal())
		if c.AccessToken.Reveal() == "access-1" {
			return connector.Changes{}, codeErr(connector.CodeReauthorize)
		}
		return connector.Changes{Full: cursor == nil, Next: connector.Cursor{Window: connector.WindowAt(start), Token: "t"}}, nil
	}
	grant := e.grant(t, e.Store, "google", "sub-1", "access-1")

	e.poller(providers(f)).Tick(t.Context())

	if f.refreshCount() != 1 || strings.Join(tokens, ",") != "access-1,refreshed" {
		t.Errorf("refreshes = %d, tokens = %v", f.refreshCount(), tokens)
	}
	got, _ := e.Store.GetGrant(t.Context(), e.Org, grant)
	if got.Status != calendar.StatusOK {
		t.Errorf("grant = %+v", got)
	}
	if s := e.states(t, grant)["primary"]; s.LastSynced == nil {
		t.Error("the calendar was not stored after the repeat")
	}
}

func TestReaderReauthorizeTwiceNeedsAttention(t *testing.T) {
	e := newEnv(t, ring(t, "a", "a"))
	f := newFake()
	f.changes = func(connector.Credential, string, *connector.Cursor) (connector.Changes, error) {
		return connector.Changes{}, codeErr(connector.CodeReauthorize)
	}
	grant := e.grant(t, e.Store, "google", "sub-1", "access-1")

	e.poller(providers(f)).Tick(t.Context())

	got, _ := e.Store.GetGrant(t.Context(), e.Org, grant)
	if got.Status != calendar.StatusNeedsAttention || got.StatusReason != "reauthorize" || f.refreshCount() != 1 {
		t.Errorf("grant = %+v, refreshes = %d", got, f.refreshCount())
	}
}

func TestUnreadableCredentialDoesNotStopTheRound(t *testing.T) {
	e := newEnv(t, ring(t, "b", "b"))
	old := &calendar.Store{Pool: e.API, Keys: ring(t, "a", "a"), Now: e.Clock.Now}
	lost := e.grant(t, old, "google", "lost", "token-lost")
	kept := e.grant(t, e.Store, "google", "kept", "token-kept")
	f := newFake()

	e.poller(providers(f)).Tick(t.Context())

	got, err := e.Store.GetGrant(t.Context(), e.Org, lost)
	if err != nil || got.Status != calendar.StatusNeedsAttention || got.StatusReason != calendar.ReasonCredentialUnreadable {
		t.Errorf("lost grant = %+v, %v", got, err)
	}
	if s := e.states(t, kept)["primary"]; s.LastSynced == nil {
		t.Error("the grant with a readable credential was not synced")
	}
	if k, _ := e.Store.GetGrant(t.Context(), e.Org, kept); k.Status != calendar.StatusOK {
		t.Errorf("kept grant = %+v", k)
	}
	if !strings.Contains(e.Logs.String(), `"result":"credential_unreadable"`) {
		t.Errorf("log:\n%s", e.Logs.String())
	}
	if strings.Contains(e.Logs.String(), "token-lost") {
		t.Error("the log holds a token")
	}
}

func TestRotationMovesTheCredentialAndTheToken(t *testing.T) {
	both := ring(t, "b", "a", "b")
	e := newEnv(t, both)
	oldStore := &calendar.Store{Pool: e.API, Keys: ring(t, "a", "a"), Now: e.Clock.Now}
	// The old ring has key a as its first key, like the new ring: same bytes.
	if k := both.Current(); k != "b" {
		t.Fatalf("current = %q", k)
	}
	grant := e.grant(t, oldStore, "google", "sub-1", "access-1")
	if c, s := e.sealedBy(t, "a"); c != 1 || s != 0 {
		t.Fatalf("before: credentials %d, tokens %d", c, s)
	}

	e.poller(providers(newFake())).Tick(t.Context())

	got, err := e.Store.GetGrant(t.Context(), e.Org, grant)
	if err != nil || got.CredentialKeyID != "b" {
		t.Fatalf("grant = %+v, %v", got, err)
	}
	if c, s := e.sealedBy(t, "a"); c != 0 || s != 0 {
		t.Errorf("key a still seals %d credentials and %d tokens", c, s)
	}
	if c, s := e.sealedBy(t, "b"); c != 1 || s != 1 {
		t.Errorf("key b seals %d credentials and %d tokens", c, s)
	}
}

func TestTwoPollersPassEachGrantOnce(t *testing.T) {
	e := newEnv(t, ring(t, "a", "a"))
	const grants = 12
	f := newFake()
	f.calendars = func(c connector.Credential) ([]connector.Calendar, error) {
		return []connector.Calendar{{ID: "cal-" + c.AccessToken.Reveal(), Name: "x", Role: connector.RoleOwner}}, nil
	}
	f.changes = func(_ connector.Credential, _ string, cursor *connector.Cursor) (connector.Changes, error) {
		time.Sleep(20 * time.Millisecond) // Long enough for the pollers to meet.
		return connector.Changes{Full: cursor == nil, Next: connector.Cursor{Window: connector.WindowAt(start), Token: "t"}}, nil
	}
	for i := range grants {
		e.grant(t, e.Store, "google", fmt.Sprintf("sub-%d", i), fmt.Sprintf("tok-%d", i))
	}

	var wg sync.WaitGroup
	for range 2 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			e.poller(providers(f)).Tick(t.Context())
		}()
	}
	wg.Wait()

	for i := range grants {
		if n := f.calls(fmt.Sprintf("cal-tok-%d", i)); n != 1 {
			t.Errorf("grant %d was passed %d times, want once", i, n)
		}
	}
}

func TestThrottledCalendarKeepsTheGrantOk(t *testing.T) {
	e := newEnv(t, ring(t, "a", "a"))
	f := newFake()
	var mu sync.Mutex
	failing := true
	f.changes = func(_ connector.Credential, id string, cursor *connector.Cursor) (connector.Changes, error) {
		mu.Lock()
		defer mu.Unlock()
		if id == "primary" && failing {
			return connector.Changes{}, &connector.Error{Code: connector.CodeThrottled, RetryAfter: time.Minute}
		}
		return connector.Changes{Full: cursor == nil, Next: connector.Cursor{Window: connector.WindowAt(start), Token: "t-" + id}}, nil
	}
	grant := e.grant(t, e.Store, "google", "sub-1", "access-1")
	p := e.poller(providers(f))
	p.Tick(t.Context()) // The first pass reads the list and the default calendar.
	if _, err := e.Pool.Exec(t.Context(), `UPDATE calendars SET tracked = true WHERE grant_id = $1 AND provider_calendar_id = 'team'`, grant); err != nil {
		t.Fatal(err)
	}
	e.Clock.Advance(interval)
	p.Tick(t.Context())

	st := e.states(t, grant)
	if st["primary"].LastError == nil || *st["primary"].LastError != "throttled" {
		t.Errorf("primary = %+v, want last_error_code throttled", st["primary"])
	}
	if st["team"].LastSynced == nil || st["team"].LastError != nil {
		t.Errorf("team = %+v, want synced", st["team"])
	}
	if g, _ := e.Store.GetGrant(t.Context(), e.Org, grant); g.Status != calendar.StatusOK {
		t.Errorf("grant = %+v", g)
	}
	if !strings.Contains(e.Logs.String(), `"result":"throttled"`) {
		t.Errorf("log:\n%s", e.Logs.String())
	}

	// A good pass clears the code.
	mu.Lock()
	failing = false
	mu.Unlock()
	e.Clock.Advance(interval)
	p.Tick(t.Context())
	if s := e.states(t, grant)["primary"]; s.LastError != nil || s.LastSynced == nil {
		t.Errorf("primary after a good pass = %+v", s)
	}
}

func TestOtherCodesStayOnTheCalendar(t *testing.T) {
	for _, code := range []connector.Code{connector.CodeForbidden, connector.CodeNotFound, connector.CodeUnavailable, connector.CodeInvalidResponse} {
		t.Run(string(code), func(t *testing.T) {
			e := newEnv(t, ring(t, "a", "a"))
			f := newFake()
			f.changes = func(connector.Credential, string, *connector.Cursor) (connector.Changes, error) {
				return connector.Changes{}, codeErr(code)
			}
			grant := e.grant(t, e.Store, "google", "sub-1", "access-1")
			e.poller(providers(f)).Tick(t.Context())
			s := e.states(t, grant)["primary"]
			if s.LastError == nil || *s.LastError != string(code) || s.LastSynced != nil {
				t.Errorf("primary = %+v", s)
			}
			if g, _ := e.Store.GetGrant(t.Context(), e.Org, grant); g.Status != calendar.StatusOK {
				t.Errorf("grant = %+v", g)
			}
		})
	}
}

func TestCalendarListFailureStillReadsTheKnownCalendars(t *testing.T) {
	e := newEnv(t, ring(t, "a", "a"))
	f := newFake()
	grant := e.grant(t, e.Store, "google", "sub-1", "access-1")
	p := e.poller(providers(f))
	p.Tick(t.Context())

	f.mu.Lock()
	f.calendars = func(connector.Credential) ([]connector.Calendar, error) {
		return nil, codeErr(connector.CodeUnavailable)
	}
	f.mu.Unlock()
	e.Clock.Advance(interval)
	p.Tick(t.Context())
	if f.calls("primary") != 2 {
		t.Errorf("primary was read %d times, want 2", f.calls("primary"))
	}
	if g, _ := e.Store.GetGrant(t.Context(), e.Org, grant); g.Status != calendar.StatusOK {
		t.Errorf("grant = %+v", g)
	}
	if !strings.Contains(e.Logs.String(), `"result":"unavailable"`) {
		t.Errorf("log:\n%s", e.Logs.String())
	}
}

func TestKnownCalendarKeepsItsTrackedFlag(t *testing.T) {
	e := newEnv(t, ring(t, "a", "a"))
	f := newFake()
	grant := e.grant(t, e.Store, "google", "sub-1", "access-1")
	p := e.poller(providers(f))
	p.Tick(t.Context())
	if _, err := e.Pool.Exec(t.Context(), `UPDATE calendars SET tracked = (provider_calendar_id = 'team')`); err != nil {
		t.Fatal(err)
	}
	f.mu.Lock()
	f.calendars = func(connector.Credential) ([]connector.Calendar, error) {
		return []connector.Calendar{{ID: "primary", Name: "Renamed", Color: "#fff", Role: connector.RoleReader}}, nil
	}
	f.mu.Unlock()
	e.Clock.Advance(interval)
	p.Tick(t.Context())

	var tracked bool
	var name, role string
	if err := e.Pool.QueryRow(t.Context(), `SELECT tracked, display_name, access_role FROM calendars WHERE grant_id = $1 AND provider_calendar_id = 'primary'`, grant).Scan(&tracked, &name, &role); err != nil {
		t.Fatal(err)
	}
	if tracked || name != "Renamed" || role != "reader" {
		t.Errorf("tracked = %t, name = %q, role = %q", tracked, name, role)
	}
	if n := len(e.states(t, grant)); n != 3 {
		t.Errorf("calendars = %d: a calendar that left the list stays", n)
	}
}

func TestUnreadableSyncTokenGetsAFullPass(t *testing.T) {
	e := newEnv(t, ring(t, "a", "a"))
	f := newFake()
	grant := e.grant(t, e.Store, "google", "sub-1", "access-1")
	p := e.poller(providers(f))
	p.Tick(t.Context())
	// The token is changed in the database.
	if _, err := e.Pool.Exec(t.Context(), `UPDATE calendar_sync_state SET sync_token_ciphertext = '\x00010203'`); err != nil {
		t.Fatal(err)
	}
	e.Clock.Advance(interval)
	p.Tick(t.Context())
	if c := f.cursorsOf("primary"); len(c) != 2 || c[1] != nil {
		t.Errorf("cursors = %v, want a pass without a cursor", c)
	}
	if g, _ := e.Store.GetGrant(t.Context(), e.Org, grant); g.Status != calendar.StatusOK {
		t.Errorf("grant = %+v", g)
	}
}

func TestOtherProvidersAreLeftAlone(t *testing.T) {
	e := newEnv(t, ring(t, "a", "a"))
	f := newFake()
	e.grant(t, e.Store, "microsoft", "sub-1", "access-1")
	e.poller(providers(f)).Tick(t.Context())
	if f.calls("primary") != 0 || strings.Contains(e.Logs.String(), "sync pass") {
		t.Errorf("a grant of a provider that is off was passed:\n%s", e.Logs.String())
	}
}

func TestNoContentIsStoredOrLogged(t *testing.T) {
	const marker = "MARKER-7f3a9c-never-store-this"
	e := newEnv(t, ring(t, "a", "a"))
	f := newFake()
	f.changes = func(_ connector.Credential, _ string, cursor *connector.Cursor) (connector.Changes, error) {
		return connector.Changes{
			Events: []connector.Event{{
				ID: "e1", Title: "Title " + marker, Location: "Location " + marker, Description: "Description " + marker,
				Marker: "copy-id", Start: start, End: start.Add(time.Hour),
			}},
			Full: cursor == nil,
			Next: connector.Cursor{Window: connector.WindowAt(start), Token: "t"},
		}, nil
	}
	e.grant(t, e.Store, "google", "sub-1", "access-1")
	p := e.poller(providers(f))
	p.Tick(t.Context())
	e.Clock.Advance(interval)
	p.Tick(t.Context())

	if dump := e.dumpAll(t); strings.Contains(dump, marker) || !strings.Contains(dump, "calendar_sync_state") {
		t.Errorf("a table holds event content, or the dump is empty:\n%s", dump)
	}
	if strings.Contains(e.Logs.String(), marker) || !strings.Contains(e.Logs.String(), "sync pass") {
		t.Errorf("the log holds event content, or is empty:\n%s", e.Logs.String())
	}
}

func TestRunStopsWithTheContext(t *testing.T) {
	e := newEnv(t, ring(t, "a", "a"))
	f := newFake()
	e.grant(t, e.Store, "google", "sub-1", "access-1")
	p := e.poller(providers(f))
	ctx, cancel := ctxWithCancel(t)
	done := make(chan error, 1)
	go func() { done <- p.Run(ctx) }()
	deadline := time.Now().Add(10 * time.Second)
	for f.calls("primary") == 0 && time.Now().Before(deadline) {
		time.Sleep(10 * time.Millisecond)
	}
	cancel()
	select {
	case err := <-done:
		if err != nil {
			t.Errorf("Run = %v", err)
		}
	case <-time.After(10 * time.Second):
		t.Fatal("Run did not stop")
	}
	if f.calls("primary") == 0 {
		t.Error("Run did not pass the grant at start")
	}
}

func TestRunNeedsAnIntervalAndProviders(t *testing.T) {
	e := newEnv(t, ring(t, "a", "a"))
	p := e.poller(providers(newFake()))
	p.Interval = 0
	if err := p.Run(t.Context()); err == nil {
		t.Error("Run without an interval succeeded")
	}
	p = e.poller(nil)
	if err := p.Run(t.Context()); err == nil {
		t.Error("Run without a provider succeeded")
	}
}

func TestMissingCalendars(t *testing.T) {
	for _, provider := range []string{"google", "microsoft", "icloud"} {
		t.Run(provider, func(t *testing.T) {
			e := newEnv(t, ring(t, "a", "a"))
			f := newFake()
			ctx := t.Context()
			grant := e.grant(t, e.Store, provider, "sub", "access")
			p := e.poller(map[string]poller.Provider{provider: f})
			tick := func() { e.Clock.Advance(interval); p.Tick(ctx) }
			p.Tick(ctx)
			original := f.calendars
			var failure error
			list := []connector.Calendar{{ID: "new", Name: "New", Role: connector.RoleOwner}, {ID: "team", Name: "Team", Role: connector.RoleOwner, Hidden: true}, {ID: "unknown", Hidden: true}}
			f.calendars = func(connector.Credential) ([]connector.Calendar, error) { return list, failure }
			tick()
			if rows := e.states(t, grant); len(rows) != 4 || !rows["primary"].Tracked || rows["new"].Tracked {
				t.Fatalf("first miss: %v", rows)
			}
			if err := e.Store.SyncCalendars(ctx, e.Org, grant, nil); err != nil {
				t.Fatal(err)
			}
			failure = codeErr(connector.CodeUnavailable)
			tick()
			if len(e.states(t, grant)) != 4 {
				t.Fatal("failed list counted")
			}
			failure = nil
			tick()
			if rows := e.states(t, grant); len(rows) != 2 || rows["team"].Calendar == "" || rows["new"].Tracked || f.calls("primary") != 3 {
				t.Fatalf("second miss: %v, reads %d", rows, f.calls("primary"))
			}
			list = nil
			tick()
			if len(e.states(t, grant)) != 2 {
				t.Fatal("first empty list removed calendars")
			}
			tick()
			if len(e.states(t, grant)) != 0 {
				t.Fatal("second empty list kept calendars")
			}
			f.calendars = original
			p.Tick(ctx)
			if len(e.states(t, grant)) != 0 {
				t.Fatal("polled early")
			}
			tick()
			if !e.states(t, grant)["primary"].Tracked {
				t.Fatal("empty grant not polled")
			}
		})
	}
}

func TestThrottledListWithNoTrackedCalendars(t *testing.T) {
	e := newEnv(t, ring(t, "a", "a"))
	ctx := t.Context()
	grant := e.grant(t, e.Store, "google", "sub", "access")
	if err := e.Store.SetPollInterval(ctx, e.Org, grant, 3*interval); err != nil {
		t.Fatal(err)
	}
	f := newFake()
	calls := 0
	f.calendars = func(connector.Credential) ([]connector.Calendar, error) {
		calls++
		return nil, codeErr(connector.CodeThrottled)
	}
	p := e.poller(providers(f))
	for _, want := range []int{1, 1, 1, 2} {
		p.Tick(ctx)
		if calls != want {
			t.Fatalf("list attempts: %d want %d", calls, want)
		}
		e.Clock.Advance(interval)
	}
}
