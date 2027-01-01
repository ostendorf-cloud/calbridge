// SPDX-License-Identifier: Elastic-2.0

package connection_test

import (
	"bytes"
	"errors"
	"regexp"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/ostendorf-cloud/calbridge/internal/calendar"
	"github.com/ostendorf-cloud/calbridge/internal/config"
	"github.com/ostendorf-cloud/calbridge/internal/connection"
	"github.com/ostendorf-cloud/calbridge/internal/connector"
	"github.com/ostendorf-cloud/calbridge/internal/db/dbtest"
	"github.com/ostendorf-cloud/calbridge/internal/mail/mailtest"
	"github.com/ostendorf-cloud/calbridge/internal/projection"
	"github.com/ostendorf-cloud/calbridge/internal/secretbox"
	"github.com/ostendorf-cloud/calbridge/internal/share"
)

// reader is a connector whose grants may not write.
type reader struct{}

func (reader) CanWrite([]string) bool { return false }

var start = time.Date(2026, 12, 20, 12, 0, 0, 0, time.UTC)

type person struct{ account, org uuid.UUID }

type env struct {
	svc   *connection.Service
	owner *pgxpool.Pool
	store *calendar.Store
	now   time.Time
}

func openPool(t *testing.T, url string) *pgxpool.Pool {
	t.Helper()
	cfg, err := pgxpool.ParseConfig(url)
	if err != nil {
		t.Fatal(err)
	}
	cfg.MaxConns = 20
	pool, err := pgxpool.NewWithConfig(t.Context(), cfg)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(pool.Close)
	return pool
}

func newEnv(t *testing.T) *env {
	t.Helper()
	url := dbtest.NewMigrated(t)
	keys, err := secretbox.New("a", map[string][]byte{"a": bytes.Repeat([]byte{1}, secretbox.KeySize)})
	if err != nil {
		t.Fatal(err)
	}
	api := openPool(t, dbtest.APIURL(url))
	e := &env{owner: openPool(t, url), store: &calendar.Store{Pool: api, Keys: keys}, now: start}
	e.svc = &connection.Service{
		Pool: api, Now: func() time.Time { return e.now }, MaxPerOrganization: 20, Interval: 5 * time.Minute,
		Connectors: connection.Connectors{"google": struct{}{}, "microsoft": struct{}{}, "icloud": reader{}},
	}
	return e
}

func (e *env) exec(t *testing.T, sql string, args ...any) {
	t.Helper()
	if _, err := e.owner.Exec(t.Context(), sql, args...); err != nil {
		t.Fatal(err)
	}
}

func (e *env) person(t *testing.T) person {
	t.Helper()
	p := person{account: uuid.New(), org: uuid.New()}
	e.exec(t, `INSERT INTO accounts (id, display_name, state, created_at, updated_at) VALUES ($1, 'A', 'active', now(), now())`, p.account)
	e.exec(t, `INSERT INTO organizations (id, name, kind, owner_account_id, created_at, updated_at) VALUES ($1, 'A', 'personal', $2, now(), now())`, p.org, p.account)
	e.exec(t, `INSERT INTO organization_members (organization_id, account_id, role, created_at) VALUES ($1, $2, 'owner', now())`, p.org, p.account)
	return p
}

// calendar makes a grant of the provider with one calendar of the role. The account at the
// provider is new each time.
func (e *env) calendar(t *testing.T, p person, provider, providerCalendar, role string) uuid.UUID {
	t.Helper()
	grant, err := e.store.CreateGrant(t.Context(), p.org, p.account, provider, connector.Account{ID: uuid.NewString()},
		connector.Credential{AccessToken: config.Secret("a"), RefreshToken: "r", Expiry: time.Now().Add(time.Hour)})
	if err != nil {
		t.Fatal(err)
	}
	id := uuid.New()
	e.exec(t, `INSERT INTO calendars (id, organization_id, grant_id, provider_calendar_id, display_name, color, access_role, tracked, created_at)
		VALUES ($1, $2, $3, $4, 'C', '', $5, false, now())`, id, p.org, grant, providerCalendar, role)
	return id
}

func (e *env) create(t *testing.T, p person, rules ...connection.RuleInput) connection.Connection {
	t.Helper()
	c, err := e.svc.Create(t.Context(), p.account, p.org, connection.Create{
		SourceCalendarID: e.calendar(t, p, "microsoft", "source", "owner"),
		TargetCalendarID: e.calendar(t, p, "microsoft", "target", "owner"),
		Level:            projection.LevelBusy, Rules: rules,
	})
	if err != nil {
		t.Fatalf("Create: %v", err)
	}
	return c
}

func skip(word string) connection.RuleInput {
	return connection.RuleInput{Match: projection.Match{TitleWord: word}, Action: projection.ActionSkip}
}

func TestCreate(t *testing.T) {
	e := newEnv(t)
	p, other := e.person(t), e.person(t)
	source := e.calendar(t, p, "google", "anna@example.org", "owner")
	target := e.calendar(t, p, "microsoft", "target", "writer")

	c, err := e.svc.Create(t.Context(), p.account, p.org, connection.Create{
		SourceCalendarID: source, TargetCalendarID: target, Level: projection.LevelTitle, Rules: []connection.RuleInput{skip("lunch")},
	})
	if err != nil {
		t.Fatalf("Create: %v", err)
	}
	if c.State != connection.StateActive || c.MaxLevel != projection.LevelTitle || len(c.Rules) != 1 ||
		c.NextRunAt == nil || !c.NextRunAt.Equal(start.Add(5*time.Minute)) {
		t.Errorf("created = %+v", c)
	}
	var tracked bool
	if err := e.owner.QueryRow(t.Context(), `SELECT tracked FROM calendars WHERE id = $1`, source).Scan(&tracked); err != nil || !tracked {
		t.Errorf("the source is not read: %v, %v", tracked, err)
	}

	spare := e.calendar(t, p, "microsoft", "spare", "owner")
	create := func(source, target uuid.UUID, level projection.Level) connection.Create {
		return connection.Create{SourceCalendarID: source, TargetCalendarID: target, Level: level}
	}
	invalid := func(field, reason string) *connection.InvalidError {
		return &connection.InvalidError{Field: field, Reason: reason}
	}
	for _, tt := range []struct {
		name    string
		in      connection.Create
		want    error
		invalid *connection.InvalidError
	}{
		{"an unknown source", create(uuid.New(), spare, "busy"), nil, invalid(connection.FieldSource, connection.ReasonInvalid)},
		{"an unknown target", create(spare, uuid.New(), "busy"), nil, invalid(connection.FieldTarget, connection.ReasonInvalid)},
		{"a source of another organization", create(e.calendar(t, other, "microsoft", "x", "owner"), spare, "busy"), nil, invalid(connection.FieldSource, connection.ReasonInvalid)},
		{"one calendar", create(spare, spare, "busy"), nil, invalid(connection.FieldTarget, connection.ReasonNotUnique)},
		{
			"one Google calendar through two accounts",
			create(source, e.calendar(t, p, "google", "anna@example.org", "owner"), "busy"), nil,
			invalid(connection.FieldTarget, connection.ReasonNotUnique),
		},
		{"an unknown level", create(source, spare, "all"), nil, invalid(connection.FieldLevel, connection.ReasonInvalid)},
		{"a reader", create(source, e.calendar(t, p, "microsoft", "r", "reader"), "busy"), connection.ErrTargetNotWritable, nil},
		{"a Google writer", create(source, e.calendar(t, p, "google", "w", "writer"), "busy"), connection.ErrTargetNotWritable, nil},
		{"a grant that may not write", create(source, e.calendar(t, p, "icloud", "i", "owner"), "busy"), connection.ErrTargetNotWritable, nil},
		{"the direction again", create(source, target, "busy"), connection.ErrExists, nil},
	} {
		_, err := e.svc.Create(t.Context(), p.account, p.org, tt.in)
		if tt.invalid != nil {
			var got *connection.InvalidError
			if !errors.As(err, &got) || *got != *tt.invalid {
				t.Errorf("%s: %v, want %v", tt.name, err, tt.invalid)
			}
			continue
		}
		if !errors.Is(err, tt.want) {
			t.Errorf("%s: %v, want %v", tt.name, err, tt.want)
		}
	}
	// The same ID at another provider is another calendar.
	if _, err := e.svc.Create(t.Context(), p.account, p.org,
		create(e.calendar(t, p, "microsoft", "Calendar", "owner"), e.calendar(t, p, "microsoft", "Calendar", "owner"), "busy")); err != nil {
		t.Errorf("two Microsoft calendars with one ID: %v", err)
	}
	// The direction stays taken while the connection ends.
	if err := e.svc.Delete(t.Context(), p.account, p.org, c.ID, false); err != nil {
		t.Fatal(err)
	}
	if _, err := e.svc.Create(t.Context(), p.account, p.org, create(source, target, "busy")); !errors.Is(err, connection.ErrExists) {
		t.Errorf("the direction of an ending connection: %v", err)
	}
}

func TestLimitHoldsForParallelCreates(t *testing.T) {
	e := newEnv(t)
	e.svc.MaxPerOrganization = 3
	p := e.person(t)
	target := e.calendar(t, p, "microsoft", "target", "owner")
	var sources []uuid.UUID
	for range 8 {
		sources = append(sources, e.calendar(t, p, "microsoft", "source", "owner"))
	}
	var (
		wg   sync.WaitGroup
		errs = make([]error, len(sources))
	)
	for i, source := range sources {
		wg.Go(func() {
			_, errs[i] = e.svc.Create(t.Context(), p.account, p.org, connection.Create{
				SourceCalendarID: source, TargetCalendarID: target, Level: projection.LevelBusy,
			})
		})
	}
	wg.Wait()
	made := 0
	for _, err := range errs {
		switch {
		case err == nil:
			made++
		case !errors.Is(err, connection.ErrLimit):
			t.Errorf("Create: %v", err)
		}
	}
	if made != 3 {
		t.Errorf("made %d connections, want 3", made)
	}
}

func TestAnotherOrganizationFindsNothing(t *testing.T) {
	e := newEnv(t)
	p, other := e.person(t), e.person(t)
	c := e.create(t, p)
	// Neither through their own organization nor as a stranger in the one of p.
	for _, org := range []uuid.UUID{other.org, p.org} {
		if _, err := e.svc.Get(t.Context(), other.account, org, c.ID); !errors.Is(err, connection.ErrNotFound) {
			t.Errorf("Get: %v", err)
		}
		if _, err := e.svc.Pause(t.Context(), other.account, org, c.ID); !errors.Is(err, connection.ErrNotFound) {
			t.Errorf("Pause: %v", err)
		}
		if err := e.svc.Delete(t.Context(), other.account, org, c.ID, true); !errors.Is(err, connection.ErrNotFound) {
			t.Errorf("Delete: %v", err)
		}
	}
	page, err := e.svc.List(t.Context(), other.account, other.org, nil, 0)
	if err != nil || len(page.Connections) != 0 {
		t.Errorf("List = %v, %v", page, err)
	}
}

func TestRuleIDs(t *testing.T) {
	e := newEnv(t)
	p := e.person(t)
	c := e.create(t, p, skip("lunch"), skip("private"))
	kept := c.Rules[1].ID

	rules := []connection.RuleInput{{ID: &kept, Match: projection.Match{TitleWord: "dentist"}, Action: projection.ActionSkip}, skip("new")}
	got, err := e.svc.Update(t.Context(), p.account, p.org, c.ID, connection.Update{Rules: &rules})
	if err != nil {
		t.Fatalf("Update: %v", err)
	}
	if len(got.Rules) != 2 || got.Rules[0].ID != kept || got.Rules[0].Match.TitleWord != "dentist" || got.Rules[1].ID == c.Rules[0].ID {
		t.Errorf("rules = %+v", got.Rules)
	}

	unknown := c.Rules[0].ID // It was removed above.
	for name, in := range map[string][]connection.RuleInput{
		"an unknown ID": {{ID: &unknown, Match: projection.Match{AllDay: true}, Action: projection.ActionSkip}},
		"one ID twice": {
			{ID: &kept, Match: projection.Match{AllDay: true}, Action: projection.ActionSkip},
			{ID: &kept, Match: projection.Match{Weekend: true}, Action: projection.ActionSkip},
		},
		"a raise above the highest level": {{Match: projection.Match{TitleWord: "x"}, Action: projection.ActionDetails}},
	} {
		var invalid *connection.InvalidError
		if _, err := e.svc.Update(t.Context(), p.account, p.org, c.ID, connection.Update{Rules: &in}); !errors.As(err, &invalid) || invalid.Field != connection.FieldRules {
			t.Errorf("%s: %v", name, err)
		}
	}
}

func TestLevelAboveTheStoredHighestLevel(t *testing.T) {
	e := newEnv(t)
	p := e.person(t)
	c := e.create(t, p)
	title, details := projection.LevelTitle, projection.LevelDetails
	if _, err := e.svc.Update(t.Context(), p.account, p.org, c.ID, connection.Update{MaxLevel: &title}); err != nil {
		t.Fatal(err)
	}
	var invalid *connection.InvalidError
	if _, err := e.svc.Update(t.Context(), p.account, p.org, c.ID, connection.Update{Level: &details}); !errors.As(err, &invalid) || invalid.Field != connection.FieldMaxLevel {
		t.Errorf("Update = %v, want an error on max_level", err)
	}
}

func TestResumeStartsTheGracePeriodAgain(t *testing.T) {
	e := newEnv(t)
	p := e.person(t)
	c := e.create(t, p)
	e.exec(t, `INSERT INTO copies (id, organization_id, connection_id, source_instance_key, state, needs_attention_since, created_at, updated_at)
		VALUES ($1, $2, $3, 'e', 'needs_attention', $4, $4, $4)`, uuid.New(), p.org, c.ID, start.Add(-30*24*time.Hour))
	since := func() time.Time {
		var at time.Time
		if err := e.owner.QueryRow(t.Context(), `SELECT needs_attention_since FROM copies WHERE connection_id = $1`, c.ID).Scan(&at); err != nil {
			t.Fatal(err)
		}
		return at
	}
	// Resuming an active connection changes nothing.
	if _, err := e.svc.Resume(t.Context(), p.account, p.org, c.ID); err != nil {
		t.Fatal(err)
	}
	if got := since(); !got.Equal(start.Add(-30 * 24 * time.Hour)) {
		t.Errorf("since = %v after a resume of an active connection", got)
	}
	paused, err := e.svc.Pause(t.Context(), p.account, p.org, c.ID)
	if err != nil || paused.State != connection.StatePaused || paused.NextRunAt != nil || paused.CopiesNeedsAttention != 1 {
		t.Fatalf("Pause = %+v, %v", paused, err)
	}
	e.now = start.Add(time.Hour)
	if _, err := e.svc.Resume(t.Context(), p.account, p.org, c.ID); err != nil {
		t.Fatal(err)
	}
	if got := since(); !got.Equal(e.now) {
		t.Errorf("since = %v after the resume, want %v", got, e.now)
	}
}

func TestEndingAcceptsOnlyKeep(t *testing.T) {
	e := newEnv(t)
	p := e.person(t)
	c := e.create(t, p)
	for _, step := range []struct{ keep, want bool }{{false, false}, {false, false}, {true, true}, {false, true}} {
		if err := e.svc.Delete(t.Context(), p.account, p.org, c.ID, step.keep); err != nil {
			t.Fatalf("Delete: %v", err)
		}
		got, err := e.svc.Get(t.Context(), p.account, p.org, c.ID)
		if err != nil || got.State != connection.StateEnding || got.KeepCopies != step.want {
			t.Errorf("after keep=%v: %+v, %v", step.keep, got, err)
		}
	}
	level := projection.LevelTitle
	if _, err := e.svc.Update(t.Context(), p.account, p.org, c.ID, connection.Update{Level: &level}); !errors.Is(err, connection.ErrEnding) {
		t.Errorf("Update: %v", err)
	}
	if _, err := e.svc.Pause(t.Context(), p.account, p.org, c.ID); !errors.Is(err, connection.ErrEnding) {
		t.Errorf("Pause: %v", err)
	}
	if _, err := e.svc.Resume(t.Context(), p.account, p.org, c.ID); !errors.Is(err, connection.ErrEnding) {
		t.Errorf("Resume: %v", err)
	}
}

func TestSharedCalendar(t *testing.T) {
	e := newEnv(t)
	a, b, c := e.person(t), e.person(t), e.person(t)
	ctx := t.Context()
	source := e.calendar(t, a, "google", "source", "reader")
	target := e.calendar(t, b, "microsoft", "target", "owner")
	recorder := &mailtest.Recorder{}
	shares := share.Service{Pool: e.svc.Pool, Now: e.svc.Now, Mail: recorder, AppURL: "https://app.example.org", Limits: config.ShareLimits{MaxOpenOffers: 10, MaxAccepted: 10, MaxOffersPerDay: 10, OfferTTL: time.Hour}}
	offered, err := shares.Offer(ctx, a.account, a.org, "b@example.org", share.LevelDetails)
	if err != nil {
		t.Fatal(err)
	}
	match := regexp.MustCompile(`/shares/accept#([A-Za-z0-9_-]{43})`).FindStringSubmatch(recorder.Messages()[0].Text)
	if len(match) != 2 {
		t.Fatal("missing acceptance link")
	}
	if _, err := shares.Accept(ctx, b.account, match[1]); err != nil {
		t.Fatal(err)
	}
	input := connection.Create{ShareID: &offered.ID, TargetCalendarID: target}
	if _, err := e.svc.Create(ctx, b.account, b.org, input); !errors.Is(err, connection.ErrUnavailable) {
		t.Fatalf("unbound: %v", err)
	}
	if _, err := shares.Change(ctx, a.account, a.org, offered.ID, nil, &source); !errors.Is(err, share.ErrNotFound) {
		t.Fatalf("untracked: %v", err)
	}
	gone := func() {
		e.exec(t, `UPDATE calendars SET tracked=true, missing_since=now(),gone_at=now() WHERE id=$1`, source)
	}
	back := func() { e.exec(t, `UPDATE calendars SET missing_since=NULL,gone_at=NULL WHERE id=$1`, source) }
	gone()
	if _, err := shares.Change(ctx, a.account, a.org, offered.ID, nil, &source); !errors.Is(err, calendar.ErrGone) {
		t.Fatalf("bind gone: %v", err)
	}
	if _, err := shares.OfferSource(ctx, a.account, a.org, "c@example.org", share.LevelBusy, &source); !errors.Is(err, calendar.ErrGone) {
		t.Fatalf("offer gone: %v", err)
	}
	back()
	if _, err := shares.Change(ctx, a.account, a.org, offered.ID, nil, &source); err != nil {
		t.Fatal(err)
	}
	if _, err := e.svc.Create(ctx, c.account, c.org, input); !errors.Is(err, connection.ErrNotFound) {
		t.Fatalf("stranger: %v", err)
	}
	if _, err := shares.Change(ctx, a.account, a.org, offered.ID, nil, &source); !errors.Is(err, share.ErrBound) {
		t.Fatalf("second binding: %v", err)
	}
	same := input
	same.TargetCalendarID = e.calendar(t, b, "google", "source", "owner")
	var invalid *connection.InvalidError
	if _, err := e.svc.Create(ctx, b.account, b.org, same); !errors.As(err, &invalid) || invalid.Reason != connection.ReasonNotUnique {
		t.Fatalf("same calendar: %v", err)
	}
	readOnly := input
	readOnly.TargetCalendarID = e.calendar(t, b, "microsoft", "other", "reader")
	if _, err := e.svc.Create(ctx, b.account, b.org, readOnly); !errors.Is(err, connection.ErrTargetNotWritable) {
		t.Fatalf("reader: %v", err)
	}
	gone()
	if _, err := e.svc.Create(ctx, b.account, b.org, input); !errors.Is(err, calendar.ErrGone) {
		t.Fatalf("connect gone: %v", err)
	}
	back()
	got := createSharedOnce(t, e, b, input)
	gone()
	for _, p := range []person{a, b} {
		page, err := shares.List(ctx, p.account, p.org, nil, 10)
		if err != nil || len(page.Shares) != 1 || !page.Shares[0].SourceGone || !page.Shares[0].Trouble || page.Shares[0].ErrorCode != "calendar_gone" || (p.org == b.org && page.Shares[0].SourceCalendarID != nil) {
			t.Fatalf("gone share: %+v, %v", page, err)
		}
	}
	if v, err := e.svc.Get(ctx, b.account, b.org, got.ID); err != nil || !v.Trouble || v.ErrorSide != "source" || v.ErrorCode != "calendar_gone" || v.SourceCalendarID != uuid.Nil || v.NextRunAt != nil {
		t.Fatalf("gone connection: %+v, %v", v, err)
	}
	if got.ShareLabel != "A" || got.SourceCalendarID != uuid.Nil || got.ShareID == nil || *got.ShareID != offered.ID {
		t.Fatalf("create = %+v", got)
	}
	if _, err := e.svc.Pause(ctx, b.account, b.org, got.ID); !errors.As(err, &invalid) {
		t.Fatalf("pause: %v", err)
	}
	if _, err := e.svc.Resume(ctx, b.account, b.org, got.ID); !errors.As(err, &invalid) {
		t.Fatalf("resume: %v", err)
	}
	level := projection.LevelDetails
	if _, err := e.svc.Update(ctx, b.account, b.org, got.ID, connection.Update{Level: &level}); !errors.As(err, &invalid) {
		t.Fatalf("edit: %v", err)
	}
	if err := e.svc.Delete(ctx, b.account, b.org, got.ID, true); !errors.As(err, &invalid) {
		t.Fatalf("keep: %v", err)
	}
	var grant uuid.UUID
	if err := e.owner.QueryRow(ctx, `SELECT grant_id FROM calendars WHERE id=$1`, source).Scan(&grant); err != nil {
		t.Fatal(err)
	}
	if err := e.store.SetTracked(ctx, a.org, grant, source, false); !errors.Is(err, calendar.ErrInUse) {
		t.Fatalf("untrack: %v", err)
	}
	if err := e.store.DeleteGrant(ctx, a.org, grant); !errors.Is(err, calendar.ErrInUse) {
		t.Fatalf("delete grant: %v", err)
	}
	for _, org := range []uuid.UUID{a.org, b.org} {
		var n int
		if err := e.owner.QueryRow(ctx, `SELECT count(*) FROM audit_events WHERE organization_id=$1 AND subject_id=$2 AND action IN ('share.bound','share.connected')`, org, offered.ID).Scan(&n); err != nil || n != 2 {
			t.Fatalf("audit: %d, %v", n, err)
		}
	}
	e.exec(t, `INSERT INTO copies (id, organization_id, connection_id, source_instance_key, state, created_at, updated_at)
 VALUES ($1,$2,$3,'meeting','synced',$4,$4)`, uuid.New(), b.org, got.ID, e.now)
	if _, err := shares.ChangeLevel(ctx, a.account, a.org, offered.ID, share.LevelBusy); err != nil {
		t.Fatal(err)
	}
	var state string
	if err := e.owner.QueryRow(ctx, `SELECT state FROM copies WHERE connection_id=$1`, got.ID).Scan(&state); err != nil || state != "removing" {
		t.Fatalf("downgrade queue: %s, %v", state, err)
	}
	if view, err := e.svc.Get(ctx, b.account, b.org, got.ID); err != nil || view.Level != "busy" {
		t.Fatalf("downgrade = %+v, %v", view, err)
	}
	if err := e.svc.Delete(ctx, b.account, b.org, got.ID, false); err != nil {
		t.Fatal(err)
	}
	if err := shares.End(ctx, a.account, a.org, offered.ID); err != nil {
		t.Fatal(err)
	}
	e.exec(t, "UPDATE shares SET ended_at=now()-interval '91 days' WHERE id=$1", offered.ID)
	if n, err := shares.Purge(ctx); err != nil || n != 0 {
		t.Fatalf("purge: %d %v", n, err)
	}
	for _, p := range []person{a, b} {
		if err := shares.HideAll(ctx, p.account, p.org); err != nil {
			t.Fatal(err)
		}
		if err := shares.Hide(ctx, p.account, p.org, offered.ID); !errors.Is(err, share.ErrEnding) {
			t.Fatalf("hide ending: %v", err)
		}
	}
	if view, err := e.svc.Get(ctx, b.account, b.org, got.ID); err != nil || view.State != "ending" || view.ErrorCode == "calendar_gone" {
		t.Fatalf("end = %+v, %v", view, err)
	}
}

func createSharedOnce(t *testing.T, e *env, receiver person, in connection.Create) connection.Connection {
	t.Helper()
	var wg sync.WaitGroup
	var made [2]connection.Connection
	var errs [2]error
	for i := range made {
		wg.Go(func() { made[i], errs[i] = e.svc.Create(t.Context(), receiver.account, receiver.org, in) })
	}
	wg.Wait()
	for i, err := range errs {
		if err == nil && errors.Is(errs[1-i], connection.ErrExists) {
			return made[i]
		}
	}
	t.Fatalf("parallel creates: %v", errs)
	return connection.Connection{}
}

func TestExpiredOfferReleasesSource(t *testing.T) {
	e := newEnv(t)
	a := e.person(t)
	ctx := t.Context()
	source := e.calendar(t, a, "google", "source", "reader")
	var grant uuid.UUID
	if err := e.owner.QueryRow(ctx, `SELECT grant_id FROM calendars WHERE id=$1`, source).Scan(&grant); err != nil {
		t.Fatal(err)
	}
	e.store.Now = e.svc.Now
	if err := e.store.SetTracked(ctx, a.org, grant, source, true); err != nil {
		t.Fatal(err)
	}
	e.exec(t, `UPDATE calendars SET display_name='<Team> & Co' WHERE id=$1`, source)
	recorder := &mailtest.Recorder{}
	svc := share.Service{Pool: e.svc.Pool, Now: e.svc.Now, Mail: recorder, AppURL: "https://app.example.org", Limits: config.ShareLimits{MaxOpenOffers: 5, MaxAccepted: 5, MaxOffersPerDay: 5, OfferTTL: time.Hour}}
	offered, err := svc.OfferSource(ctx, a.account, a.org, "b@example.org", share.LevelBusy, &source)
	if err != nil || !offered.Bound {
		t.Fatalf("offer: %v", err)
	}
	msg := recorder.Messages()[0]
	if !strings.Contains(msg.Text, "<Team> & Co") || !strings.Contains(msg.HTML, "&lt;Team&gt; &amp; Co") || strings.Contains(msg.Subject, "Team") || strings.Contains(msg.Subject+msg.Text+msg.HTML, source.String()) {
		t.Fatal("incorrect calendar name or exposed source ID")
	}
	if err := e.store.DeleteGrant(ctx, a.org, grant); !errors.Is(err, calendar.ErrInUse) {
		t.Fatalf("live offer: %v", err)
	}
	e.now = e.now.Add(time.Hour)
	if err := e.store.DeleteGrant(ctx, a.org, grant); err != nil {
		t.Fatalf("expired offer: %v", err)
	}
}
