// SPDX-License-Identifier: Elastic-2.0

package httpserver_test

import (
	"bytes"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/ostendorf-cloud/calbridge/internal/api/gen"
	"github.com/ostendorf-cloud/calbridge/internal/calendar"
	"github.com/ostendorf-cloud/calbridge/internal/config"
	"github.com/ostendorf-cloud/calbridge/internal/connection"
	"github.com/ostendorf-cloud/calbridge/internal/connector"
	"github.com/ostendorf-cloud/calbridge/internal/httpserver"
	"github.com/ostendorf-cloud/calbridge/internal/secretbox"
)

type connectionEnv struct {
	*authEnv
	store *calendar.Store
}

func newConnectionEnv(t *testing.T) *connectionEnv {
	t.Helper()
	keys, err := secretbox.New("a", map[string][]byte{"a": bytes.Repeat([]byte{7}, secretbox.KeySize)})
	if err != nil {
		t.Fatal(err)
	}
	e := &connectionEnv{}
	writers := connection.Connectors{"microsoft": struct{}{}}
	e.authEnv = newAuthEnv(t, func(o *httpserver.Options) {
		e.store = &calendar.Store{Pool: o.SignIn.Pool, Keys: keys}
		o.Grants = &httpserver.Grants{Store: e.store, Organizations: o.SignIn, Writable: writers.Writable}
		o.Connections = &httpserver.Connections{
			Organizations: o.SignIn,
			Service:       &connection.Service{Pool: o.SignIn.Pool, MaxPerOrganization: 2, Connectors: writers, Interval: 5 * time.Minute},
		}
	})
	return e
}

// calendars connects a Microsoft account with a calendar for each role, and returns their IDs by
// name.
func (e *connectionEnv) calendars(t *testing.T, session *http.Cookie) map[string]uuid.UUID {
	t.Helper()
	me := decode[gen.Me](t, e.send(http.MethodGet, "/v1/me", "", session))
	grant, err := e.store.CreateGrant(t.Context(), me.PersonalOrganizationId, me.Id, "microsoft",
		connector.Account{ID: "acct-" + me.Id.String()},
		connector.Credential{AccessToken: config.Secret("a"), RefreshToken: "r", Expiry: time.Now().Add(time.Hour)})
	if err != nil {
		t.Fatal(err)
	}
	if err := e.store.SyncCalendars(t.Context(), me.PersonalOrganizationId, grant, []connector.Calendar{
		{ID: "one", Name: "one", Role: connector.RoleOwner},
		{ID: "two", Name: "two", Role: connector.RoleOwner},
		{ID: "three", Name: "three", Role: connector.RoleOwner},
		{ID: "read", Name: "read", Role: connector.RoleReader},
	}); err != nil {
		t.Fatal(err)
	}
	out := map[string]uuid.UUID{}
	for _, g := range decode[gen.GrantList](t, e.send(http.MethodGet, "/v1/grants", "", session)).Items {
		for _, c := range g.Calendars {
			out[c.Name] = c.Id
			if c.Writable != (c.Name != "read") {
				t.Errorf("writable of %s = %v", c.Name, c.Writable)
			}
		}
	}
	return out
}

func body(source, target uuid.UUID, rest string) string {
	return `{"source_calendar_id":"` + source.String() + `","target_calendar_id":"` + target.String() + `","level":"busy"` + rest + `}`
}

func TestConnectionsOverHTTP(t *testing.T) {
	t.Parallel()
	e := newConnectionEnv(t)
	anna := e.person(t, "sub-anna", "anna@example.org", "Anna Muster")
	ben := e.person(t, "sub-ben", "ben@example.org", "Ben Beispiel")
	cals := e.calendars(t, anna)

	rec := e.send(http.MethodPost, "/v1/connections", body(cals["one"], cals["two"], `,"rules":[{"match":{"title_word":"lunch"},"action":"skip"}]`), anna)
	if rec.Code != http.StatusCreated {
		t.Fatalf("create: %d %s", rec.Code, rec.Body)
	}
	made := decode[gen.ConnectionDetail](t, rec)
	if made.State != gen.Active || made.MaxLevel != gen.ConnectionLevel("busy") || made.KeepCopies ||
		len(made.Rules) != 1 || made.Status.NextRunAt == nil || made.Status.LastRunAt != nil || made.Status.Error != nil {
		t.Errorf("created = %+v", made)
	}
	path := "/v1/connections/" + made.Id.String()

	for name, tt := range map[string]struct {
		body   string
		status int
		code   gen.ErrorCode
	}{
		"the direction again": {body(cals["one"], cals["two"], ""), http.StatusConflict, gen.ErrorCodeConnectionExists},
		"a read only target":  {body(cals["one"], cals["read"], ""), http.StatusConflict, gen.ErrorCodeTargetNotWritable},
		"one calendar":        {body(cals["one"], cals["one"], ""), http.StatusBadRequest, gen.ErrorCodeValidationFailed},
		"an unknown calendar": {body(cals["one"], uuid.New(), ""), http.StatusBadRequest, gen.ErrorCodeValidationFailed},
		"an unknown field":    {body(cals["two"], cals["one"], `,"state":"paused"`), http.StatusBadRequest, gen.ErrorCodeValidationFailed},
	} {
		rec := e.send(http.MethodPost, "/v1/connections", tt.body, anna)
		if rec.Code != tt.status {
			t.Errorf("%s: %d %s", name, rec.Code, rec.Body)
			continue
		}
		if p := readProblem(t, rec); p.Code != tt.code {
			t.Errorf("%s: code = %s", name, p.Code)
		}
	}
	if rec := e.send(http.MethodPost, "/v1/connections", body(cals["two"], cals["three"], ""), anna); rec.Code != http.StatusCreated {
		t.Fatalf("second: %d %s", rec.Code, rec.Body)
	}
	rec = e.send(http.MethodPost, "/v1/connections", body(cals["three"], cals["one"], ""), anna)
	if rec.Code != http.StatusTooManyRequests || readProblem(t, rec).Code != gen.ErrorCodeConnectionLimitReached {
		t.Errorf("over the limit: %d %s", rec.Code, rec.Body)
	}

	first := decode[gen.ConnectionPage](t, e.send(http.MethodGet, "/v1/connections?limit=1", "", anna))
	if len(first.Items) != 1 || first.Items[0].Id != made.Id || first.NextCursor == nil {
		t.Fatalf("first page = %+v", first)
	}
	next := decode[gen.ConnectionPage](t, e.send(http.MethodGet, "/v1/connections?limit=1&cursor="+*first.NextCursor, "", anna))
	if len(next.Items) != 1 || next.Items[0].Id == made.Id || next.NextCursor != nil {
		t.Errorf("second page = %+v", next)
	}

	// Another person finds nothing.
	for _, tt := range []struct{ method, path, body string }{
		{http.MethodGet, path, ""},
		{http.MethodPatch, path, `{"level":"title"}`},
		{http.MethodPost, path + "/pause", ""},
		{http.MethodPost, path + "/resume", ""},
		{http.MethodDelete, path + "?copies=remove", ""},
	} {
		if rec := e.send(tt.method, tt.path, tt.body, ben); rec.Code != http.StatusNotFound {
			t.Errorf("%s %s of another person: %d %s", tt.method, tt.path, rec.Code, rec.Body)
		}
	}

	changed := decode[gen.ConnectionDetail](t, e.send(http.MethodPatch, path, `{"level":"title","max_level":"details"}`, anna))
	if changed.Level != gen.ConnectionLevel("title") || changed.MaxLevel != gen.ConnectionLevel("details") || len(changed.Rules) != 1 {
		t.Errorf("changed = %+v", changed)
	}
	rec = e.send(http.MethodPatch, path, `{"level":"details","max_level":"busy"}`, anna)
	if rec.Code != http.StatusBadRequest {
		t.Errorf("a highest level below the level: %d %s", rec.Code, rec.Body)
	}

	for range 2 {
		got := decode[gen.ConnectionDetail](t, e.send(http.MethodPost, path+"/pause", "", anna))
		if got.State != gen.Paused || got.Status.NextRunAt != nil {
			t.Errorf("paused = %+v", got)
		}
	}
	if got := decode[gen.ConnectionDetail](t, e.send(http.MethodPost, path+"/resume", "", anna)); got.State != gen.Active {
		t.Errorf("resumed = %+v", got)
	}

	if rec := e.send(http.MethodDelete, path, "", anna); rec.Code != http.StatusBadRequest {
		t.Errorf("delete without a choice: %d %s", rec.Code, rec.Body)
	}
	for _, tt := range []struct {
		copies string
		keep   bool
	}{{"remove", false}, {"keep", true}, {"remove", true}} {
		if rec := e.send(http.MethodDelete, path+"?copies="+tt.copies, "", anna); rec.Code != http.StatusAccepted {
			t.Fatalf("delete %s: %d %s", tt.copies, rec.Code, rec.Body)
		}
		got := decode[gen.ConnectionDetail](t, e.send(http.MethodGet, path, "", anna))
		if got.State != gen.Ending || got.KeepCopies != tt.keep {
			t.Errorf("after delete %s: state %s, keep %v", tt.copies, got.State, got.KeepCopies)
		}
	}
	for _, verb := range []string{"/pause", "/resume"} {
		rec := e.send(http.MethodPost, path+verb, "", anna)
		if rec.Code != http.StatusConflict || readProblem(t, rec).Code != gen.ErrorCodeInvalidState {
			t.Errorf("%s while ending: %d %s", verb, rec.Code, rec.Body)
		}
	}
}

func TestGoneCalendarsOverHTTP(t *testing.T) {
	e := newConnectionEnv(t)
	session := e.person(t, "sub", "a@example.org", "A")
	c := e.calendars(t, session)
	rec := e.send(http.MethodPost, "/v1/connections", body(c["one"], c["two"], ""), session)
	if rec.Code != http.StatusCreated {
		t.Fatal(rec.Body)
	}
	path := "/v1/connections/" + decode[gen.ConnectionDetail](t, rec).Id.String()
	var grant uuid.UUID
	if err := e.owner(t).QueryRow(t.Context(), `UPDATE calendars SET missing_since=now(),gone_at=now() WHERE id=$1 RETURNING grant_id`, c["one"]).Scan(&grant); err != nil {
		t.Fatal(err)
	}
	for _, r := range []*httptest.ResponseRecorder{
		e.send(http.MethodPost, "/v1/connections", body(c["one"], c["three"], ""), session),
		e.send(http.MethodPost, "/v1/connections", body(c["three"], c["one"], ""), session),
		e.send(http.MethodPatch, "/v1/grants/"+grant.String()+"/calendars/"+c["one"].String(), `{"tracked":true}`, session),
	} {
		if r.Code != 409 || readProblem(t, r).Code != gen.ErrorCodeCalendarGone {
			t.Fatalf("%d: %s", r.Code, r.Body)
		}
	}
	for _, state := range []string{"active", "paused"} {
		if state == "paused" {
			if r := e.send(http.MethodPost, path+"/pause", "", session); r.Code != 200 {
				t.Fatal(r.Body)
			}
		}
		view := decode[gen.ConnectionDetail](t, e.send(http.MethodGet, path, "", session))
		if string(view.State) != state || view.Status.NextRunAt != nil || view.Status.Error == nil || view.Status.Error.Code != "calendar_gone" {
			t.Fatalf("view: %+v", view)
		}
	}
}

func TestGoneShareOverHTTP(t *testing.T) {
	e := newConnectionEnv(t)
	sender := e.person(t, "sender", "sender@example.org", "Sender")
	receiver := e.person(t, "receiver", "receiver@example.org", "Receiver")
	source := e.calendars(t, sender)["one"]
	target := e.calendars(t, receiver)["two"]
	owner := e.owner(t)
	mark := func(gone bool) {
		t.Helper()
		if _, err := owner.Exec(t.Context(), `UPDATE calendars SET display_name='Private source', missing_since=CASE WHEN $2 THEN now() END,gone_at=CASE WHEN $2 THEN now() END WHERE id=$1`, source, gone); err != nil {
			t.Fatal(err)
		}
	}
	conflict := func(r *httptest.ResponseRecorder) {
		t.Helper()
		if r.Code != http.StatusConflict || readProblem(t, r).Code != gen.ErrorCodeCalendarGone {
			t.Fatalf("expected calendar_gone, got %d: %s", r.Code, r.Body)
		}
	}
	mark(true)
	const offer = `{"email":"receiver@example.org","level":"busy"`
	field := `"source_calendar_id":"` + source.String() + `"}`
	conflict(e.send(http.MethodPost, "/v1/shares", offer+","+field, sender))
	rec := e.send(http.MethodPost, "/v1/shares", offer+"}", sender)
	if rec.Code != http.StatusCreated {
		t.Fatal(rec.Body)
	}
	id := decode[gen.Share](t, rec).Id.String()
	conflict(e.send(http.MethodPatch, "/v1/shares/"+id, "{"+field, sender))
	mark(false)
	if r := e.send(http.MethodPatch, "/v1/shares/"+id, "{"+field, sender); r.Code != http.StatusOK {
		t.Fatal(r.Body)
	}
	mark(true)
	messages := e.mail.Messages()
	if len(messages) != 1 {
		t.Fatal("expected one offer")
	}
	match := linkToken.FindStringSubmatch(messages[0].Text)
	if len(match) != 2 {
		t.Fatal("missing offer link")
	}
	accepted := e.send(http.MethodPost, "/v1/shares/accept", `{"token":"`+match[1]+`"}`, receiver)
	if accepted.Code != http.StatusOK || bytes.Contains(accepted.Body.Bytes(), []byte(source.String())) || bytes.Contains(accepted.Body.Bytes(), []byte("Private source")) {
		t.Fatal("acceptance failed or exposed the source")
	}
	if s := decode[gen.Share](t, accepted); !s.SourceGone || !s.Trouble || s.ErrorCode == nil || *s.ErrorCode != "calendar_gone" {
		t.Fatalf("share status: %+v", s)
	}
	conflict(e.send(http.MethodPost, "/v1/connections", `{"share_id":"`+id+`","target_calendar_id":"`+target.String()+`"}`, receiver))
}
