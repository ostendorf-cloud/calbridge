// SPDX-License-Identifier: Elastic-2.0

package icloud_test

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/ostendorf-cloud/calbridge/internal/config"
	"github.com/ostendorf-cloud/calbridge/internal/connector"
	"github.com/ostendorf-cloud/calbridge/internal/connector/icloud"
)

const calPath = "/1234/calendars/home/"

func newHome(t *testing.T) (*fakeDAV, *fakeCalendar) {
	t.Helper()
	f := newFake(t)
	c := homeCalendar()
	f.calendars[calPath] = c
	return f, c
}

func TestConnect(t *testing.T) {
	for _, redirect := range []bool{false, true} {
		name := "partition host"
		if redirect {
			name = "partition host and a redirect"
		}
		t.Run(name, func(t *testing.T) {
			f, _ := newHome(t)
			f.redirect = redirect
			acc, cred, cals, err := f.provider().Connect(t.Context(), "  Anna@Example.com ", config.Secret(testPassword))
			if err != nil {
				t.Fatal(err)
			}
			if acc.ID != "/1234/principal/" || acc.Email != testUser {
				t.Errorf("account = %+v", acc)
			}
			if cred.Username != testUser || cred.AccessToken.Reveal() != testPassword || !cred.Expiry.Equal(icloud.NoExpiry) {
				t.Errorf("credential = %+v", cred)
			}
			if len(cals) != 1 || cals[0].ID != calPath {
				t.Fatalf("calendars = %+v", cals)
			}
			// The calendar list was asked at the partition host, which only discovery names.
			var onPartition bool
			for _, s := range f.all() {
				if s.Method == "PROPFIND" && s.Path == homePath && s.Header.Get("Depth") == "1" {
					onPartition = true
				}
			}
			if !onPartition {
				t.Error("the calendar home was not read")
			}
		})
	}
}

func TestConnectRefused(t *testing.T) {
	f, _ := newHome(t)
	_, _, _, err := f.provider().Connect(t.Context(), testUser, config.Secret("wrong"))
	if connector.CodeOf(err) != connector.CodeReauthorize {
		t.Fatalf("err = %v, want reauthorize", err)
	}
	for _, in := range []struct{ id, pw string }{{"", testPassword}, {"no-at-sign", testPassword}, {testUser, ""}} {
		if _, _, _, err := f.provider().Connect(t.Context(), in.id, config.Secret(in.pw)); connector.CodeOf(err) != connector.CodeReauthorize {
			t.Errorf("Connect(%q, %q): err = %v", in.id, in.pw, err)
		}
	}
}

func TestCalendars(t *testing.T) {
	f := newFake(t)
	home := homeCalendar()
	work := &fakeCalendar{
		name: "Work", color: "#0088FFFF", ctag: "c", syncToken: "t", components: []string{"VEVENT", "VTODO"},
		privileges: []string{"read", "write-content", "bind"},
	}
	shared := &fakeCalendar{name: "Family", color: "#00FF00FF", ctag: "c", syncToken: "t", privileges: []string{"read"}}
	tasks := &fakeCalendar{name: "Reminders", ctag: "c", syncToken: "t", components: []string{"VTODO"}, privileges: []string{"read", "write"}}
	inbox := &fakeCalendar{name: "inbox", notCalendar: true}
	// The default calendar is not the first the server lists.
	f.calendars["/1234/calendars/aaa-work/"] = work
	f.calendars["/1234/calendars/bbb-family/"] = shared
	f.calendars["/1234/calendars/tasks/"] = tasks
	f.calendars["/1234/calendars/inbox/"] = inbox
	f.calendars[calPath] = home

	cals, err := f.provider().Calendars(t.Context(), testCred())
	if err != nil {
		t.Fatal(err)
	}
	got := map[string]connector.Calendar{}
	for _, c := range cals {
		got[c.ID] = c
	}
	if len(cals) != 3 {
		t.Fatalf("calendars = %+v, want home, work and family only", cals)
	}
	if cals[0].ID != calPath {
		t.Errorf("first = %s, want the home calendar", cals[0].ID)
	}
	tests := []struct {
		id    string
		role  connector.Role
		name  string
		color string
	}{
		{calPath, connector.RoleOwner, "Home", "#FF2968"},
		{"/1234/calendars/aaa-work/", connector.RoleWriter, "Work", "#0088FF"},
		{"/1234/calendars/bbb-family/", connector.RoleReader, "Family", "#00FF00"},
	}
	for _, tc := range tests {
		c := got[tc.id]
		if c.Role != tc.role || c.Name != tc.name || c.Color != tc.color {
			t.Errorf("%s = %+v, want role %s, name %s, color %s", tc.id, c, tc.role, tc.name, tc.color)
		}
	}
}

func eventICS(uid, summary string) string {
	return ics("BEGIN:VEVENT", "UID:"+uid, "DTSTAMP:20261201T000000Z", "DTSTART:20261222T100000Z", "DTEND:20261222T110000Z", "SUMMARY:"+summary, "END:VEVENT")
}

func syncCursor(t *testing.T, ctag, token string, now time.Time) *connector.Cursor {
	t.Helper()
	doc, err := json.Marshal(map[string]string{"ctag": ctag, "sync_token": token})
	if err != nil {
		t.Fatal(err)
	}
	return &connector.Cursor{Window: connector.WindowAt(now), Token: string(doc)}
}

func TestChangesFull(t *testing.T) {
	tests := []struct {
		name   string
		cursor func(t *testing.T) *connector.Cursor
	}{
		{"no cursor", func(*testing.T) *connector.Cursor { return nil }},
		{"cursor without a sync token", func(t *testing.T) *connector.Cursor { return syncCursor(t, "ctag-0", "", testNow) }},
		{"window a week behind", func(t *testing.T) *connector.Cursor {
			return syncCursor(t, "ctag-0", "tok-0", testNow.Add(-10*24*time.Hour))
		}},
		{"unknown sync token", func(t *testing.T) *connector.Cursor { return syncCursor(t, "ctag-0", "tok-old", testNow) }},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			f, c := newHome(t)
			c.events["a.ics"] = fakeEvent{etag: `"1"`, data: eventICS("uid-a", "A")}
			c.events["b.ics"] = fakeEvent{etag: `"2"`, data: eventICS("uid-b", "B")}
			ch, err := f.provider().Changes(t.Context(), testCred(), calPath, tc.cursor(t), testNow)
			if err != nil {
				t.Fatal(err)
			}
			if !ch.Full || len(ch.Events) != 2 || len(ch.Removed) != 0 {
				t.Fatalf("changes = %+v", ch)
			}
			if f.reports("calendar-query") != 1 {
				t.Errorf("calendar-query reports = %d, want 1", f.reports("calendar-query"))
			}
			var tok struct {
				CTag      string `json:"ctag"`
				SyncToken string `json:"sync_token"`
			}
			if err := json.Unmarshal([]byte(ch.Next.Token), &tok); err != nil {
				t.Fatal(err)
			}
			if tok.CTag != "ctag-1" || tok.SyncToken != "tok-1" {
				t.Errorf("next token = %+v: want the ctag and the sync token the server holds now", tok)
			}
			if ch.Next.Window != connector.WindowAt(testNow) {
				t.Errorf("window = %+v", ch.Next.Window)
			}
			// The window of the query is the window of the connector.
			var q string
			for _, s := range f.all() {
				if s.Kind == "calendar-query" {
					q = s.Body
				}
			}
			w := connector.WindowAt(testNow)
			if !strings.Contains(q, `start="`+w.Start.Format("20060102T150405Z")+`"`) || !strings.Contains(q, `end="`+w.End.Format("20060102T150405Z")+`"`) {
				t.Errorf("the query does not hold the window: %s", q)
			}
		})
	}
}

func TestChangesUnchangedCTag(t *testing.T) {
	f, c := newHome(t)
	c.events["a.ics"] = fakeEvent{etag: `"1"`, data: eventICS("uid-a", "A")}
	cur := syncCursor(t, "ctag-1", "tok-1", testNow)
	ch, err := f.provider().Changes(t.Context(), testCred(), calPath, cur, testNow)
	if err != nil {
		t.Fatal(err)
	}
	if ch.Full || len(ch.Events) != 0 || len(ch.Removed) != 0 || ch.Next != *cur {
		t.Fatalf("changes = %+v, want nothing and the same cursor", ch)
	}
	if n := f.reports("sync-collection") + f.reports("calendar-query") + f.reports("calendar-multiget"); n != 0 {
		t.Errorf("%d reports for an unchanged ctag, want none", n)
	}
}

func TestChangesSyncCollection(t *testing.T) {
	f, c := newHome(t)
	c.ctag, c.syncToken = "ctag-2", "tok-2"
	c.events["new.ics"] = fakeEvent{etag: `"9"`, data: eventICS("uid-new", "New")}
	c.events["series.ics"] = fakeEvent{etag: `"8"`, data: ics(
		"BEGIN:VEVENT", "UID:uid-series", "DTSTAMP:20261201T000000Z", "DTSTART:20261222T100000Z", "DTEND:20261222T110000Z",
		"RRULE:FREQ=WEEKLY;COUNT=2", "SUMMARY:Series", "END:VEVENT")}
	c.sync = func(token string) *fakeSync {
		if token != "tok-1" {
			return nil
		}
		return &fakeSync{token: "tok-2", changed: []string{"new.ics", "series.ics"}, deleted: []string{"old.ics"}}
	}
	cur := syncCursor(t, "ctag-1", "tok-1", testNow)
	ch, err := f.provider().Changes(t.Context(), testCred(), calPath, cur, testNow)
	if err != nil {
		t.Fatal(err)
	}
	if ch.Full {
		t.Fatal("Full is set for an incremental pass")
	}
	if len(ch.Events) != 3 {
		t.Errorf("events = %d, want the new event and 2 occurrences", len(ch.Events))
	}
	ids := map[string]bool{}
	for _, e := range ch.Events {
		ids[e.ID] = true
		if e.SeriesID != calPath+"new.ics" && e.SeriesID != calPath+"series.ics" {
			t.Errorf("series ID = %q", e.SeriesID)
		}
	}
	if !ids[calPath+"new.ics"] || !ids[calPath+"series.ics#2026-12-22T10:00:00Z"] || !ids[calPath+"series.ics#2026-12-29T10:00:00Z"] {
		t.Errorf("event IDs = %v", ids)
	}
	removed := map[string]bool{}
	for _, r := range ch.Removed {
		removed[r] = true
	}
	if len(removed) != 3 || !removed[calPath+"old.ics"] || !removed[calPath+"series.ics"] || !removed[calPath+"new.ics"] {
		t.Errorf("removed = %v: want the deleted resource and every changed resource", ch.Removed)
	}
	if f.reports("calendar-query") != 0 || f.reports("calendar-multiget") != 1 {
		t.Error("an incremental pass reads the changed resources with one multiget and no query")
	}
	var tok struct {
		CTag      string `json:"ctag"`
		SyncToken string `json:"sync_token"`
	}
	if err := json.Unmarshal([]byte(ch.Next.Token), &tok); err != nil || tok.CTag != "ctag-2" || tok.SyncToken != "tok-2" {
		t.Errorf("next token = %+v, %v", tok, err)
	}
}

// A series that is edited into a single event, and an object that no longer reads, must not leave
// their old occurrences with the caller: the path of each is in Removed.
func TestChangesSeriesBecomesSingleEvent(t *testing.T) {
	f, c := newHome(t)
	c.ctag = "ctag-2"
	c.events["was-series.ics"] = fakeEvent{etag: `"2"`, data: eventICS("uid-s", "Single now")}
	c.events["broken.ics"] = fakeEvent{etag: `"3"`, data: "this is not iCalendar"}
	c.sync = func(string) *fakeSync {
		return &fakeSync{token: "tok-2", changed: []string{"was-series.ics", "broken.ics"}}
	}
	ch, err := f.provider().Changes(t.Context(), testCred(), calPath, syncCursor(t, "ctag-1", "tok-1", testNow), testNow)
	if err != nil {
		t.Fatal(err)
	}
	if len(ch.Events) != 1 || ch.Events[0].ID != calPath+"was-series.ics" {
		t.Errorf("events = %+v, want the one single event", ch.Events)
	}
	removed := map[string]bool{}
	for _, r := range ch.Removed {
		removed[r] = true
	}
	if len(removed) != 2 || !removed[calPath+"was-series.ics"] || !removed[calPath+"broken.ics"] {
		t.Errorf("removed = %v: want both changed paths, so the old occurrences are dropped", ch.Removed)
	}
}

func TestChangesChangedResourceGone(t *testing.T) {
	f, c := newHome(t)
	c.ctag = "ctag-2"
	// The report names a resource, and the multiget no longer finds it.
	c.sync = func(string) *fakeSync { return &fakeSync{token: "tok-2", changed: []string{"vanished.ics"}} }
	ch, err := f.provider().Changes(t.Context(), testCred(), calPath, syncCursor(t, "ctag-1", "tok-1", testNow), testNow)
	if err != nil {
		t.Fatal(err)
	}
	if len(ch.Removed) != 1 || ch.Removed[0] != calPath+"vanished.ics" {
		t.Errorf("removed = %v", ch.Removed)
	}
}

func TestChangesExpiredToken(t *testing.T) {
	f, c := newHome(t)
	c.ctag, c.syncToken = "ctag-3", "tok-3"
	c.events["a.ics"] = fakeEvent{etag: `"1"`, data: eventICS("uid-a", "A")}
	c.sync = func(string) *fakeSync { return nil } // valid-sync-token precondition
	ch, err := f.provider().Changes(t.Context(), testCred(), calPath, syncCursor(t, "ctag-1", "tok-1", testNow), testNow)
	if err != nil {
		t.Fatal(err)
	}
	if !ch.Full || len(ch.Events) != 1 {
		t.Fatalf("changes = %+v, want a full pass", ch)
	}
	if f.reports("sync-collection") != 1 || f.reports("calendar-query") != 1 {
		t.Error("want the rejected sync report and then one query")
	}
	var tok struct {
		CTag      string `json:"ctag"`
		SyncToken string `json:"sync_token"`
	}
	if err := json.Unmarshal([]byte(ch.Next.Token), &tok); err != nil || tok.SyncToken != "tok-3" || tok.CTag != "ctag-3" {
		t.Errorf("next token = %+v, %v: want the new token", tok, err)
	}
}

func TestChangesErrors(t *testing.T) {
	tests := []struct {
		name   string
		setup  func(f *fakeDAV, c *fakeCalendar)
		cred   func() connector.Credential
		code   connector.Code
		retry  time.Duration
		waited int
	}{
		{"wrong password", func(*fakeDAV, *fakeCalendar) {}, func() connector.Credential {
			c := testCred()
			c.AccessToken = config.Secret("revoked")
			return c
		}, connector.CodeReauthorize, 0, 0},
		{"403 on the calendar", func(f *fakeDAV, c *fakeCalendar) {
			c.sync = nil
			delete(f.calendars, calPath)
			f.calendars[calPath] = c
			f.fail(0, 0, 403)
		}, testCred, connector.CodeForbidden, 0, 0},
		{"429 with Retry-After", func(f *fakeDAV, _ *fakeCalendar) {
			f.retry = "7"
			f.fail(429, 429, 429, 429)
		}, testCred, connector.CodeThrottled, 7 * time.Second, 3},
		{"503 backs off", func(f *fakeDAV, _ *fakeCalendar) { f.fail(503, 503, 503, 503) }, testCred, connector.CodeUnavailable, 0, 3},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			f, c := newHome(t)
			tc.setup(f, c)
			_, err := f.provider().Changes(t.Context(), tc.cred(), calPath, nil, testNow)
			if connector.CodeOf(err) != tc.code {
				t.Fatalf("err = %v, want %s", err, tc.code)
			}
			var ce *connector.Error
			if errors.As(err, &ce) && ce.RetryAfter != tc.retry {
				t.Errorf("RetryAfter = %v, want %v", ce.RetryAfter, tc.retry)
			}
			if len(f.waits) != tc.waited {
				t.Errorf("waits = %v, want %d pauses", f.waits, tc.waited)
			}
			if tc.retry > 0 {
				for _, w := range f.waits {
					if w != tc.retry {
						t.Errorf("waited %v, want the Retry-After of %v", w, tc.retry)
					}
				}
			}
		})
	}
}

func TestBackoffGrows(t *testing.T) {
	f, _ := newHome(t)
	f.fail(503, 503, 503, 503)
	_, err := f.provider().Calendars(t.Context(), testCred())
	if connector.CodeOf(err) != connector.CodeUnavailable {
		t.Fatalf("err = %v", err)
	}
	want := []time.Duration{time.Second, 2 * time.Second, 4 * time.Second}
	if len(f.waits) != len(want) {
		t.Fatalf("waits = %v", f.waits)
	}
	for i, w := range want {
		if f.waits[i] != w {
			t.Errorf("wait %d = %v, want %v", i, f.waits[i], w)
		}
	}
}

func TestStatusFailureDoesNotChangeTheGrant(t *testing.T) {
	// 429 and 503 are codes of the pass. Only 401 is reauthorize.
	f, _ := newHome(t)
	f.fail(429, 429, 429, 429)
	_, err := f.provider().Calendars(t.Context(), testCred())
	if connector.CodeOf(err) == connector.CodeReauthorize {
		t.Fatal("429 must not ask the person to reconnect")
	}
}

func TestRefreshAsksToReconnect(t *testing.T) {
	_, err := icloud.New().Refresh(t.Context(), testCred())
	if connector.CodeOf(err) != connector.CodeReauthorize {
		t.Fatalf("err = %v", err)
	}
}

func testCopy() connector.Copy {
	return connector.Copy{
		Start: testNow, End: testNow.Add(time.Hour), TimeZone: "Europe/Berlin", Busy: connector.BusyBusy,
		Title: "Planning", Location: "Room 7", Description: "Bring the numbers",
	}
}

func TestWrites(t *testing.T) {
	f, _ := newHome(t)
	p := f.provider()
	var w connector.Writer = p

	id, err := w.Create(t.Context(), testCred(), calPath, "copy-1", testCopy())
	if err != nil || id != calPath+"copy-1.ics" {
		t.Fatalf("create: %q, %v", id, err)
	}
	if err := w.Update(t.Context(), testCred(), calPath, id, "copy-1", testCopy()); err != nil {
		t.Fatal(err)
	}
	if err := w.Delete(t.Context(), testCred(), calPath, id); err != nil {
		t.Fatal(err)
	}

	var puts, deletes []seen
	for _, s := range f.all() {
		switch s.Method {
		case http.MethodPut:
			puts = append(puts, s)
		case http.MethodDelete:
			deletes = append(deletes, s)
		}
	}
	if len(puts) != 2 || len(deletes) != 1 {
		t.Fatalf("puts %d, deletes %d", len(puts), len(deletes))
	}
	if puts[0].Path != calPath+"copy-1.ics" || deletes[0].Path != calPath+"copy-1.ics" {
		t.Errorf("paths = %s, %s", puts[0].Path, deletes[0].Path)
	}
	if puts[0].Header.Get("If-None-Match") != "" || puts[0].Header.Get("If-Match") != "" {
		t.Errorf("a create is unconditional: %v", puts[0].Header)
	}
	if puts[1].Header.Get("If-Match") != "*" {
		t.Errorf("an update must find the resource: %v", puts[1].Header)
	}
	for _, h := range []string{"X-CALBRIDGE-COPY-ID:copy-1", "UID:copy-1", "SUMMARY:Planning", "LOCATION:Room 7", "DESCRIPTION:Bring the numbers", "TRANSP:OPAQUE", "DTSTART:20261221T120000Z"} {
		if !strings.Contains(puts[0].Body, h) {
			t.Errorf("the body lacks %q:\n%s", h, puts[0].Body)
		}
	}
	for _, forbidden := range []string{"ATTENDEE", "ORGANIZER", "VALARM", "RRULE", "URL"} {
		if strings.Contains(puts[0].Body, forbidden) {
			t.Errorf("the body holds %s", forbidden)
		}
	}
	if ct := puts[0].Header.Get("Content-Type"); !strings.HasPrefix(ct, "text/calendar") {
		t.Errorf("content type = %q", ct)
	}

	// What Create wrote, the Reader gives back with the same ID and the marker.
	f2, c := newHome(t)
	c.ctag = "ctag-2"
	c.events["copy-1.ics"] = fakeEvent{etag: `"1"`, data: puts[0].Body}
	ch, err := f2.provider().Changes(t.Context(), testCred(), calPath, nil, testNow)
	if err != nil {
		t.Fatal(err)
	}
	if len(ch.Events) != 1 || ch.Events[0].ID != id || ch.Events[0].Marker != "copy-1" || ch.Events[0].Title != "Planning" {
		t.Errorf("read back: %+v, want the ID %q and the marker", ch.Events, id)
	}
}

func TestWriteErrors(t *testing.T) {
	f, _ := newHome(t)
	p := f.provider()
	id := calPath + "c1.ics"
	for _, tc := range []struct {
		name   string
		status int
		code   connector.Code
	}{
		{"unauthorized", http.StatusUnauthorized, connector.CodeReauthorize},
		{"forbidden", http.StatusForbidden, connector.CodeForbidden},
		{"calendar gone", http.StatusNotFound, connector.CodeNotFound},
		{"unavailable", http.StatusServiceUnavailable, connector.CodeUnavailable},
	} {
		f.putStatus = tc.status
		if _, err := p.Create(t.Context(), testCred(), calPath, "c1", testCopy()); connector.CodeOf(err) != tc.code {
			t.Errorf("create %s: err = %v, want %s", tc.name, err, tc.code)
		}
	}
	// An update with If-Match: * that finds no resource answers 412: the copy is gone.
	f.putStatus = http.StatusPreconditionFailed
	if err := p.Update(t.Context(), testCred(), calPath, id, "c1", testCopy()); connector.CodeOf(err) != connector.CodeNotFound {
		t.Errorf("update 412: err = %v", err)
	}
	f.putStatus = http.StatusForbidden
	if err := p.Update(t.Context(), testCred(), calPath, id, "c1", testCopy()); connector.CodeOf(err) != connector.CodeForbidden {
		t.Errorf("update 403: err = %v", err)
	}
	f.putStatus = 0
	f.deleteStatus = http.StatusNotFound
	if err := p.Delete(t.Context(), testCred(), calPath, id); err != nil {
		t.Errorf("delete of a copy that is gone: %v", err)
	}
	f.deleteStatus = http.StatusForbidden
	if err := p.Delete(t.Context(), testCred(), calPath, id); connector.CodeOf(err) != connector.CodeForbidden {
		t.Errorf("delete 403: err = %v", err)
	}
	f.deleteStatus = 0
	for _, bad := range []string{"", "../x", "a/b", "a b", strings.Repeat("a", 65)} {
		if _, err := p.Create(t.Context(), testCred(), calPath, bad, testCopy()); err == nil {
			t.Errorf("copy ID %q accepted", bad)
		}
	}
	for _, cal := range []string{"relative", "//evil.example/x/", "/x/?q=1"} {
		if _, err := p.Create(t.Context(), testCred(), cal, "c1", testCopy()); err == nil {
			t.Errorf("calendar %q accepted", cal)
		}
	}
	// An event that is not the copy is no resource to write or delete.
	if err := p.Update(t.Context(), testCred(), calPath, calPath+"other.ics", "c1", testCopy()); err == nil {
		t.Error("update of another resource")
	}
	if err := p.Delete(t.Context(), testCred(), calPath, "/9/elsewhere/x.ics"); err == nil {
		t.Error("delete outside the calendar")
	}
	for _, e := range f.all() {
		if e.Method == http.MethodPut && strings.Contains(e.Path, "..") {
			t.Errorf("request to %s", e.Path)
		}
	}
}

func TestCredentialStaysWithAllowedHosts(t *testing.T) {
	f, _ := newHome(t)
	p := f.provider()
	p.AllowHost = func(string) bool { return false }
	_, err := p.Calendars(t.Context(), testCred())
	if connector.CodeOf(err) != connector.CodeInvalidResponse {
		t.Fatalf("err = %v, want invalid_response", err)
	}
	if n := len(f.all()); n != 0 {
		t.Errorf("%d requests went out to a host that is not allowed", n)
	}
}

// roundTripFunc is a transport that answers by itself.
type roundTripFunc func(*http.Request) (*http.Response, error)

func (f roundTripFunc) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

func TestDefaultHostRule(t *testing.T) {
	tests := []struct {
		name      string
		principal string
		wantErr   bool
	}{
		{"partition host", "https://p12-caldav.icloud.com/1/principal/", false},
		{"same host", "/1/principal/", false},
		{"other host", "https://evil.example/1/principal/", true},
		{"look-alike suffix", "https://caldav.icloud.com.evil.example/1/principal/", true},
		{"other scheme", "http://p12-caldav.icloud.com/1/principal/", true},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			var hosts []string
			p := icloud.New()
			p.HTTP = &http.Client{Transport: roundTripFunc(func(r *http.Request) (*http.Response, error) {
				hosts = append(hosts, r.URL.Host)
				body := `<d:multistatus xmlns:d="DAV:" xmlns:c="urn:ietf:params:xml:ns:caldav"><d:response><d:href>/</d:href><d:propstat><d:prop>` +
					`<d:current-user-principal><d:href>` + tc.principal + `</d:href></d:current-user-principal>` +
					`<c:calendar-home-set><d:href>/1/calendars/</d:href></c:calendar-home-set><d:resourcetype/></d:prop><d:status>HTTP/1.1 200 OK</d:status></d:propstat></d:response></d:multistatus>`
				return &http.Response{StatusCode: 207, Header: http.Header{}, Body: io.NopCloser(strings.NewReader(body))}, nil
			})}
			_, err := p.Calendars(t.Context(), testCred())
			for _, h := range hosts {
				if h != "caldav.icloud.com" && h != "p12-caldav.icloud.com" {
					t.Errorf("a request went to %s", h)
				}
			}
			if tc.wantErr && connector.CodeOf(err) != connector.CodeInvalidResponse {
				t.Errorf("err = %v, want invalid_response", err)
			}
			if !tc.wantErr && err != nil {
				t.Errorf("err = %v", err)
			}
		})
	}
}

func TestNoSecretInErrors(t *testing.T) {
	f, c := newHome(t)
	c.sync = func(string) *fakeSync { return nil }
	p := f.provider()

	var texts []string
	record := func(err error) {
		if err != nil {
			texts = append(texts, err.Error())
		}
	}
	for _, status := range []int{401, 403, 404, 409, 429, 500, 503} {
		f.fail(status, status, status, status)
		_, err := p.Calendars(t.Context(), testCred())
		record(err)
		f.fail(0, 0, status, status, status, status)
		_, err = p.Changes(t.Context(), testCred(), calPath, nil, testNow)
		record(err)
	}
	bad := testCred()
	bad.AccessToken = config.Secret(testPassword + "-wrong")
	_, err := p.Calendars(t.Context(), bad)
	record(err)
	_, _, _, err = p.Connect(t.Context(), testUser, config.Secret(testPassword+"-wrong"))
	record(err)
	// A transport error: the address and the credential stay out of the text.
	dead := icloud.New()
	dead.BaseURL = "http://127.0.0.1:1"
	dead.AllowHost = func(string) bool { return true }
	_, _, _, err = dead.Connect(t.Context(), testUser, config.Secret(testPassword))
	record(err)
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	_, err = p.Calendars(ctx, testCred())
	record(err)

	if len(texts) == 0 {
		t.Fatal("no error was recorded")
	}
	for _, s := range texts {
		for _, bad := range []string{testPassword, "Authorization", "Basic ", "127.0.0.1", "SENTINEL"} {
			if strings.Contains(s, bad) {
				t.Errorf("error %q holds %q", s, bad)
			}
		}
	}
}

func TestCalendarListCompleteness(t *testing.T) {
	const start = `<d:response><d:href>/home/</d:href>`
	const resource = `<d:propstat><d:prop><d:resourcetype/></d:prop>`
	const ok = `<d:status>HTTP/1.1 200 OK</d:status></d:propstat>`
	const failed = `<d:status>HTTP/1.1 404 Not Found</d:status>`
	for _, tc := range []struct {
		name, body string
		valid      bool
	}{
		{"empty", "", false},
		{"no href", "<d:response>" + resource + ok + "</d:response>", false},
		{"failed response", start + failed + resource + ok + "</d:response>", false},
		{"failed type", start + resource + failed + "</d:propstat></d:response>", false},
		{"failed color", start + resource + ok + "<d:propstat><d:prop><a:calendar-color/></d:prop>" + failed + "</d:propstat></d:response>", true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := newFake(t)
			f.listBody = &tc.body
			got, err := f.provider().Calendars(t.Context(), testCred())
			if len(got) != 0 || (tc.valid && err != nil) || (!tc.valid && connector.CodeOf(err) != connector.CodeInvalidResponse) {
				t.Fatalf("got %v, %v", got, err)
			}
		})
	}
}
