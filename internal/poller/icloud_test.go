// SPDX-License-Identifier: Elastic-2.0

package poller_test

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/ostendorf-cloud/calbridge/internal/calendar"
	"github.com/ostendorf-cloud/calbridge/internal/config"
	"github.com/ostendorf-cloud/calbridge/internal/connector"
	"github.com/ostendorf-cloud/calbridge/internal/connector/icloud"
	"github.com/ostendorf-cloud/calbridge/internal/poller"
)

const icloudPassword = "SENTINEL-poller-password-4411"

// icloudFake is a CalDAV server with one calendar. While revoked is set it answers 401.
type icloudFake struct {
	mu      sync.Mutex
	revoked bool
	calls   int
}

func (f *icloudFake) setRevoked(v bool) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.revoked = v
}

func (f *icloudFake) handler(srv func() string) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		f.mu.Lock()
		f.calls++
		revoked := f.revoked
		f.mu.Unlock()
		if _, pw, ok := r.BasicAuth(); !ok || pw != icloudPassword || revoked {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		ms := func(body string) {
			w.WriteHeader(http.StatusMultiStatus)
			_, _ = w.Write([]byte(`<d:multistatus xmlns:d="DAV:" xmlns:c="urn:ietf:params:xml:ns:caldav" xmlns:cs="http://calendarserver.org/ns/">` + body + `</d:multistatus>`)) //nolint:gosec // A fake CalDAV server of a test: the body is built from the test data.
		}
		switch {
		case r.URL.Path == "/":
			ms(`<d:response><d:href>/</d:href><d:propstat><d:prop><d:current-user-principal><d:href>` + srv() + `/1/principal/</d:href></d:current-user-principal></d:prop><d:status>HTTP/1.1 200 OK</d:status></d:propstat></d:response>`)
		case r.URL.Path == "/1/principal/":
			ms(`<d:response><d:href>/1/principal/</d:href><d:propstat><d:prop><c:calendar-home-set><d:href>/1/calendars/</d:href></c:calendar-home-set></d:prop><d:status>HTTP/1.1 200 OK</d:status></d:propstat></d:response>`)
		case r.URL.Path == "/1/calendars/" && r.Method == "PROPFIND":
			ms(`<d:response><d:href>/1/calendars/home/</d:href><d:propstat><d:prop><d:displayname>Home</d:displayname><d:resourcetype><d:collection/><c:calendar/></d:resourcetype>` +
				`<c:supported-calendar-component-set><c:comp name="VEVENT"/></c:supported-calendar-component-set><d:current-user-privilege-set><d:privilege><d:all/></d:privilege></d:current-user-privilege-set></d:prop><d:status>HTTP/1.1 200 OK</d:status></d:propstat></d:response>`)
		case r.Method == "PROPFIND":
			ms(`<d:response><d:href>` + r.URL.Path + `</d:href><d:propstat><d:prop><cs:getctag>c1</cs:getctag><d:sync-token>t1</d:sync-token></d:prop><d:status>HTTP/1.1 200 OK</d:status></d:propstat></d:response>`)
		case r.Method == "REPORT":
			ms(`<d:response><d:href>/1/calendars/home/a.ics</d:href><d:propstat><d:prop><d:getetag>"1"</d:getetag><c:calendar-data>BEGIN:VCALENDAR
VERSION:2.0
BEGIN:VEVENT
UID:a
DTSTART:` + start.Add(48*time.Hour).Format("20060102T150405Z") + `
DTEND:` + start.Add(49*time.Hour).Format("20060102T150405Z") + `
SUMMARY:Dinner
END:VEVENT
END:VCALENDAR
</c:calendar-data></d:prop><d:status>HTTP/1.1 200 OK</d:status></d:propstat></d:response>`)
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}
}

func realICloud(srv *httptest.Server, now func() time.Time) *icloud.Provider {
	p := icloud.New()
	p.BaseURL = srv.URL
	p.AllowHost = func(h string) bool { return h == "127.0.0.1" }
	p.Sleep = func(context.Context, time.Duration) error { return nil }
	p.Now = now
	return p
}

func (e *env) icloudGrant(t *testing.T, password string, opts calendar.GrantOptions) uuid.UUID {
	t.Helper()
	g, err := e.Store.CreateGrantWith(t.Context(), e.Org, e.Acct, "icloud", connector.Account{ID: "/1/principal/", Email: "anna@icloud.example"},
		connector.Credential{Username: "anna@icloud.example", AccessToken: config.Secret(password), Expiry: icloud.NoExpiry, Scopes: []string{}}, opts)
	if err != nil {
		t.Fatal(err)
	}
	return g
}

// TestICloudRejectedPasswordNeedsAttention: a password iCloud rejects puts the grant into the
// reconnect state, the poller leaves it alone, and a replaced password lets it read again.
func TestICloudRejectedPasswordNeedsAttention(t *testing.T) {
	e := newEnv(t, ring(t, "a", "a"))
	fake := &icloudFake{}
	var srv *httptest.Server
	srv = httptest.NewServer(fake.handler(func() string { return srv.URL }))
	t.Cleanup(srv.Close)
	grant := e.icloudGrant(t, icloudPassword, calendar.GrantOptions{DefaultPollInterval: 15 * time.Minute})
	p := e.poller(map[string]poller.Provider{"icloud": realICloud(srv, e.Clock.Now)})

	// A first pass reads the calendar list and the one tracked calendar.
	p.Tick(t.Context())
	states := e.states(t, grant)
	if s, ok := states["/1/calendars/home/"]; !ok || !s.Tracked || s.LastSynced == nil || s.LastError != nil || s.Events != 1 || s.TokenKeyID == nil {
		t.Fatalf("states = %+v", states)
	}
	if got, _ := e.Store.GetGrant(t.Context(), e.Org, grant); got.Status != calendar.StatusOK {
		t.Fatalf("grant = %+v", got)
	}

	// The person revokes the password at Apple. The grant is due after its own interval.
	fake.setRevoked(true)
	e.Clock.Advance(15 * time.Minute)
	p.Tick(t.Context())
	got, err := e.Store.GetGrant(t.Context(), e.Org, grant)
	if err != nil || got.Status != calendar.StatusNeedsAttention || got.StatusReason != "reauthorize" {
		t.Fatalf("grant = %+v, %v", got, err)
	}
	if strings.Contains(e.Logs.String(), icloudPassword) || strings.Contains(e.dumpAll(t), icloudPassword) {
		t.Error("the password is in the log or in the database")
	}

	// It is not polled again until the person replaces the password.
	fake.mu.Lock()
	before := fake.calls
	fake.mu.Unlock()
	e.Clock.Advance(24 * time.Hour)
	p.Tick(t.Context())
	fake.mu.Lock()
	after := fake.calls
	fake.mu.Unlock()
	if after != before {
		t.Errorf("%d requests for a grant that needs attention", after-before)
	}

	fake.setRevoked(false)
	if err := e.Store.ReplaceCredential(t.Context(), e.Org, e.Acct, grant, connector.Account{ID: "/1/principal/", Email: "anna@icloud.example"},
		connector.Credential{Username: "anna@icloud.example", AccessToken: config.Secret(icloudPassword), Expiry: icloud.NoExpiry, Scopes: []string{}}); err != nil {
		t.Fatal(err)
	}
	e.Clock.Advance(interval)
	p.Tick(t.Context())
	states = e.states(t, grant)
	if s := states["/1/calendars/home/"]; s.LastSynced == nil || !s.LastSynced.Equal(e.Clock.Now()) || s.LastError != nil {
		t.Errorf("after the replace: %+v: the sync did not resume", s)
	}
}
