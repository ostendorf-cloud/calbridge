// SPDX-License-Identifier: Elastic-2.0

package calendar_test

import (
	"bytes"
	"errors"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/ostendorf-cloud/calbridge/internal/calendar"
	"github.com/ostendorf-cloud/calbridge/internal/connector"
)

func TestConnectAttemptIsSingleUse(t *testing.T) {
	e := newEnv(t, oneKey(t))
	p := e.person(t)

	st, err := e.Store.StartConnect(t.Context(), "microsoft", p.Account)
	if err != nil {
		t.Fatal(err)
	}
	if st.BrowserToken == "" || st.State == "" || st.Verifier == "" || st.BrowserToken == st.State {
		t.Fatalf("started = %+v", st)
	}
	got, err := e.Store.TakeConnect(t.Context(), "microsoft", st.BrowserToken, st.State)
	if err != nil || got.AccountID != p.Account || got.Verifier != st.Verifier {
		t.Fatalf("TakeConnect = %+v, %v", got, err)
	}
	if _, err := e.Store.TakeConnect(t.Context(), "microsoft", st.BrowserToken, st.State); !errors.Is(err, calendar.ErrAttempt) {
		t.Errorf("second take = %v, want ErrAttempt", err)
	}
}

func TestConnectAttemptMismatches(t *testing.T) {
	other, err := (&calendar.Store{}).StartConnect(t.Context(), "icloud", uuid.New())
	if err == nil {
		t.Errorf("StartConnect(icloud) = %+v, want an error", other)
	}

	tests := []struct {
		name string
		take func(st calendar.Started) (provider, browser, state string)
		wait time.Duration
	}{
		{"wrong state", func(st calendar.Started) (string, string, string) {
			return "microsoft", st.BrowserToken, st.BrowserToken
		}, 0},
		{"garbled state", func(st calendar.Started) (string, string, string) { return "microsoft", st.BrowserToken, "x" }, 0},
		{"other provider", func(st calendar.Started) (string, string, string) { return "google", st.BrowserToken, st.State }, 0},
		{"other browser", func(st calendar.Started) (string, string, string) { return "microsoft", st.State, st.State }, 0},
		{"expired", func(st calendar.Started) (string, string, string) { return "microsoft", st.BrowserToken, st.State }, calendar.ConnectAttemptLifetime},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			e := newEnv(t, oneKey(t))
			p := e.person(t)
			st, err := e.Store.StartConnect(t.Context(), "microsoft", p.Account)
			if err != nil {
				t.Fatal(err)
			}
			now := testNow.Add(tt.wait)
			e.Store.Now = func() time.Time { return now }
			provider, browser, state := tt.take(st)
			if _, err := e.Store.TakeConnect(t.Context(), provider, browser, state); !errors.Is(err, calendar.ErrAttempt) {
				t.Errorf("TakeConnect = %v, want ErrAttempt", err)
			}
			// A failed try uses the attempt up.
			if _, err := e.Store.TakeConnect(t.Context(), "microsoft", st.BrowserToken, st.State); tt.name != "other browser" && !errors.Is(err, calendar.ErrAttempt) {
				t.Errorf("take after a mismatch = %v, want ErrAttempt", err)
			}
		})
	}
}

func TestStartConnectDeletesOverAttempts(t *testing.T) {
	e := newEnv(t, oneKey(t))
	p := e.person(t)
	if _, err := e.Store.StartConnect(t.Context(), "microsoft", p.Account); err != nil {
		t.Fatal(err)
	}
	e.Store.Now = func() time.Time { return testNow.Add(time.Hour) }
	if _, err := e.Store.StartConnect(t.Context(), "microsoft", p.Account); err != nil {
		t.Fatal(err)
	}
	var n int
	if err := e.Pool.QueryRow(t.Context(), `SELECT count(*) FROM connect_attempts`).Scan(&n); err != nil || n != 1 {
		t.Errorf("rows = %d, %v; want 1", n, err)
	}
}

// grantWithCalendars connects a grant with two calendars, the first tracked.
func grantWithCalendars(t *testing.T, e *env, p person, subject string) (uuid.UUID, []calendar.ListedCalendar) {
	t.Helper()
	id, err := e.Store.CreateGrant(t.Context(), p.Org, p.Account, "microsoft", connector.Account{ID: subject, Email: subject + "@example.org"}, credential("tok-"+subject))
	if err != nil {
		t.Fatal(err)
	}
	if err := e.Store.SyncCalendars(t.Context(), p.Org, id, []connector.Calendar{
		{ID: "c1", Name: "One", Color: "#112233", Role: connector.RoleOwner},
		{ID: "c2", Name: "Two", Color: "#445566", Role: connector.RoleReader},
	}); err != nil {
		t.Fatal(err)
	}
	v, err := e.Store.GetGrantView(t.Context(), p.Org, id)
	if err != nil || len(v.Calendars) != 2 {
		t.Fatalf("view = %+v, %v", v, err)
	}
	return id, v.Calendars
}

// connect makes a connection between two calendars, as the owner of the tables.
func connect(t *testing.T, e *env, p person, source, target uuid.UUID) {
	t.Helper()
	if _, err := e.Pool.Exec(t.Context(), `INSERT INTO connections (id, organization_id, source_calendar_id, target_calendar_id, level, state, created_at, updated_at)
		VALUES ($1, $2, $3, $4, 'busy', 'active', $5, $5)`, uuid.New(), p.Org, source, target, testNow); err != nil {
		t.Fatal(err)
	}
}

func TestSetTracked(t *testing.T) {
	e := newEnv(t, oneKey(t))
	p := e.person(t)
	grant, cals := grantWithCalendars(t, e, p, "a")
	first, second := cals[0], cals[1]
	if !first.Tracked || second.Tracked {
		t.Fatalf("tracked = %v, %v; want the first only", first.Tracked, second.Tracked)
	}

	if err := e.Store.SetTracked(t.Context(), p.Org, grant, second.ID, true); err != nil {
		t.Fatalf("track: %v", err)
	}
	if err := e.Store.SetTracked(t.Context(), p.Org, grant, first.ID, false); err != nil {
		t.Fatalf("untrack: %v", err)
	}
	v, _ := e.Store.GetGrantView(t.Context(), p.Org, grant)
	if v.Calendars[0].Tracked || !v.Calendars[1].Tracked {
		t.Errorf("tracked = %v, %v", v.Calendars[0].Tracked, v.Calendars[1].Tracked)
	}
	// Setting it again is fine.
	if err := e.Store.SetTracked(t.Context(), p.Org, grant, second.ID, true); err != nil {
		t.Errorf("again: %v", err)
	}
}

func TestSetTrackedNotFound(t *testing.T) {
	e := newEnv(t, oneKey(t))
	p, q := e.person(t), e.person(t)
	grant, cals := grantWithCalendars(t, e, p, "a")
	otherGrant, _ := grantWithCalendars(t, e, q, "b")

	for name, call := range map[string]func() error{
		"other organization": func() error { return e.Store.SetTracked(t.Context(), q.Org, grant, cals[1].ID, true) },
		"other grant":        func() error { return e.Store.SetTracked(t.Context(), p.Org, otherGrant, cals[1].ID, true) },
		"unknown calendar":   func() error { return e.Store.SetTracked(t.Context(), p.Org, grant, uuid.New(), true) },
		"unknown, untrack":   func() error { return e.Store.SetTracked(t.Context(), p.Org, grant, uuid.New(), false) },
	} {
		if err := call(); !errors.Is(err, calendar.ErrNotFound) {
			t.Errorf("%s: %v, want ErrNotFound", name, err)
		}
	}
	v, _ := e.Store.GetGrantView(t.Context(), p.Org, grant)
	if !v.Calendars[0].Tracked || v.Calendars[1].Tracked {
		t.Errorf("a refused call changed the calendars: %+v", v.Calendars)
	}
}

func TestSetTrackedInUse(t *testing.T) {
	e := newEnv(t, oneKey(t))
	p := e.person(t)
	grantA, a := grantWithCalendars(t, e, p, "a")
	_, b := grantWithCalendars(t, e, p, "b")
	connect(t, e, p, a[0].ID, b[0].ID)

	for name, c := range map[string]uuid.UUID{"source": a[0].ID, "target": b[0].ID} {
		grant := grantA
		if name == "target" {
			grant = mustGrantOf(t, e, b[0].ID)
		}
		if err := e.Store.SetTracked(t.Context(), p.Org, grant, c, false); !errors.Is(err, calendar.ErrInUse) {
			t.Errorf("%s: untrack = %v, want ErrInUse", name, err)
		}
		// Tracking a calendar in use is fine, and so is untracking one that is not.
		if err := e.Store.SetTracked(t.Context(), p.Org, grant, c, true); err != nil {
			t.Errorf("%s: track = %v", name, err)
		}
	}
	if err := e.Store.SetTracked(t.Context(), p.Org, grantA, a[1].ID, false); err != nil {
		t.Errorf("untrack a free calendar: %v", err)
	}
}

func mustGrantOf(t *testing.T, e *env, calendarID uuid.UUID) uuid.UUID {
	t.Helper()
	var g uuid.UUID
	if err := e.Pool.QueryRow(t.Context(), `SELECT grant_id FROM calendars WHERE id = $1`, calendarID).Scan(&g); err != nil {
		t.Fatal(err)
	}
	return g
}

func TestDeleteGrant(t *testing.T) {
	e := newEnv(t, oneKey(t))
	p := e.person(t)
	grant, cals := grantWithCalendars(t, e, p, "a")
	keep, _ := grantWithCalendars(t, e, p, "b")
	if _, err := e.Pool.Exec(t.Context(), `INSERT INTO calendar_sync_state (calendar_id, organization_id, last_error_code) VALUES ($1, $2, 'throttled')`, cals[0].ID, p.Org); err != nil {
		t.Fatal(err)
	}

	if err := e.Store.DeleteGrant(t.Context(), p.Org, grant); err != nil {
		t.Fatalf("DeleteGrant: %v", err)
	}
	var grants, calendars, states int
	if err := e.Pool.QueryRow(t.Context(), `SELECT (SELECT count(*) FROM calendar_grants WHERE id = $1),
		(SELECT count(*) FROM calendars WHERE grant_id = $1), (SELECT count(*) FROM calendar_sync_state WHERE calendar_id = ANY($2))`,
		grant, []uuid.UUID{cals[0].ID, cals[1].ID}).Scan(&grants, &calendars, &states); err != nil {
		t.Fatal(err)
	}
	if grants+calendars+states != 0 {
		t.Errorf("left over: %d grants, %d calendars, %d states", grants, calendars, states)
	}
	if _, err := e.Store.GetGrantView(t.Context(), p.Org, keep); err != nil {
		t.Errorf("the other grant: %v", err)
	}
	if err := e.Store.DeleteGrant(t.Context(), p.Org, grant); !errors.Is(err, calendar.ErrNotFound) {
		t.Errorf("again = %v, want ErrNotFound", err)
	}
}

func TestDeleteGrantOtherOrganization(t *testing.T) {
	e := newEnv(t, oneKey(t))
	p, q := e.person(t), e.person(t)
	grant, _ := grantWithCalendars(t, e, p, "a")
	if err := e.Store.DeleteGrant(t.Context(), q.Org, grant); !errors.Is(err, calendar.ErrNotFound) {
		t.Errorf("DeleteGrant = %v, want ErrNotFound", err)
	}
	if _, err := e.Store.GetGrantView(t.Context(), p.Org, grant); err != nil {
		t.Errorf("the grant is gone: %v", err)
	}
}

func TestDeleteGrantInUse(t *testing.T) {
	e := newEnv(t, oneKey(t))
	p := e.person(t)
	grantA, a := grantWithCalendars(t, e, p, "a")
	grantB, b := grantWithCalendars(t, e, p, "b")
	connect(t, e, p, a[0].ID, b[1].ID)

	for name, g := range map[string]uuid.UUID{"source": grantA, "target": grantB} {
		if err := e.Store.DeleteGrant(t.Context(), p.Org, g); !errors.Is(err, calendar.ErrInUse) {
			t.Errorf("%s: DeleteGrant = %v, want ErrInUse", name, err)
		}
		if _, err := e.Store.GetGrantView(t.Context(), p.Org, g); err != nil {
			t.Errorf("%s: the grant is gone: %v", name, err)
		}
	}
}

func TestDeleteGrantWithPushChannel(t *testing.T) {
	e := newEnv(t, oneKey(t))
	p := e.person(t)
	grant, cals := grantWithCalendars(t, e, p, "a")
	if _, err := e.Pool.Exec(t.Context(), `INSERT INTO push_channels (id, organization_id, calendar_id, provider, provider_resource_id, token_hash, expires_at, renew_at, created_at)
		VALUES ($1, $2, $3, 'google', 'res-1', $4, $5, $5, $5)`, uuid.New(), p.Org, cals[0].ID, bytes.Repeat([]byte{1}, 32), testNow.Add(time.Hour)); err != nil {
		t.Fatal(err)
	}
	if err := e.Store.DeleteGrant(t.Context(), p.Org, grant); err != nil {
		t.Fatalf("DeleteGrant: %v", err)
	}
	var n int
	if err := e.Pool.QueryRow(t.Context(), `SELECT count(*) FROM push_channels`).Scan(&n); err != nil || n != 0 {
		t.Errorf("push channels left = %d, %v", n, err)
	}
}
