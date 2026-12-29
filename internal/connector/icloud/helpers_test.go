// SPDX-License-Identifier: Elastic-2.0

package icloud_test

import (
	"context"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/ostendorf-cloud/calbridge/internal/config"
	"github.com/ostendorf-cloud/calbridge/internal/connector"
	"github.com/ostendorf-cloud/calbridge/internal/connector/icloud"
)

// The credential of the fake server. The password is a sentinel: a test greps every error and
// log line for it.
const (
	testUser     = "anna@example.com"
	testPassword = "SENTINEL-app-password-7731"
)

var testNow = time.Date(2026, 12, 21, 12, 0, 0, 0, time.UTC)

func testCred() connector.Credential {
	return connector.Credential{Username: testUser, AccessToken: config.Secret(testPassword), Expiry: icloud.NoExpiry}
}

// seen is one request the fake server got.
type seen struct {
	Method string
	Path   string
	Kind   string // the report: sync-collection, calendar-query, calendar-multiget
	Header http.Header
	Body   string
}

type fakeCalendar struct {
	name, color, ctag, syncToken string
	privileges                   []string
	components                   []string
	// notCalendar makes the entry a plain collection.
	notCalendar bool
	// events by resource name, with their data and ETag.
	events map[string]fakeEvent
	// sync answers a sync-collection report: the status line of each changed resource, and the
	// new token. A resource with 404 is a deleted one. It is nil when the token is unknown.
	sync func(token string) *fakeSync
}

type fakeEvent struct {
	etag string
	data string
}

type fakeSync struct {
	token   string
	changed []string
	deleted []string
}

// fakeDAV is a small CalDAV server written by hand. The front serves discovery. The calendars
// live on the partition server, as at iCloud.
type fakeDAV struct {
	listBody  *string
	t         *testing.T
	front     *httptest.Server
	partition *httptest.Server

	mu       sync.Mutex
	requests []seen
	// failures by method and kind: the status the server answers with, and a Retry-After.
	failures  map[string][]int
	retry     string
	redirect  bool
	calendars map[string]*fakeCalendar
	// writes
	putStatus, deleteStatus int
	putETag                 string
	// waits are the pauses the provider asked for.
	waits []time.Duration
}

func newFake(t *testing.T) *fakeDAV {
	t.Helper()
	f := &fakeDAV{t: t, calendars: map[string]*fakeCalendar{}, failures: map[string][]int{}}
	f.front = httptest.NewServer(http.HandlerFunc(f.serveFront))
	f.partition = httptest.NewServer(http.HandlerFunc(f.servePartition))
	t.Cleanup(f.front.Close)
	t.Cleanup(f.partition.Close)
	return f
}

// provider returns a provider that talks to the fake. Both servers are on 127.0.0.1.
func (f *fakeDAV) provider() *icloud.Provider {
	p := icloud.New()
	p.BaseURL = f.front.URL
	p.AllowHost = func(h string) bool { return h == "127.0.0.1" }
	p.Sleep = func(_ context.Context, d time.Duration) error {
		f.mu.Lock()
		f.waits = append(f.waits, d)
		f.mu.Unlock()
		return nil
	}
	p.Jitter = func() float64 { return 0 }
	p.Now = func() time.Time { return testNow }
	return p
}

func (f *fakeDAV) record(r *http.Request) seen {
	body, _ := io.ReadAll(r.Body)
	s := seen{Method: r.Method, Path: r.URL.Path, Header: r.Header.Clone(), Body: string(body)}
	switch {
	case strings.Contains(s.Body, "sync-collection"):
		s.Kind = "sync-collection"
	case strings.Contains(s.Body, "calendar-query"):
		s.Kind = "calendar-query"
	case strings.Contains(s.Body, "calendar-multiget"):
		s.Kind = "calendar-multiget"
	}
	f.mu.Lock()
	f.requests = append(f.requests, s)
	f.mu.Unlock()
	return s
}

func (f *fakeDAV) all() []seen {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]seen(nil), f.requests...)
}

// reports counts the REPORT requests of a kind.
func (f *fakeDAV) reports(kind string) int {
	n := 0
	for _, s := range f.all() {
		if s.Method == "REPORT" && s.Kind == kind {
			n++
		}
	}
	return n
}

// fail makes the next PROPFIND requests answer with the statuses, in order. A zero is a request
// that is answered as usual.
func (f *fakeDAV) fail(statuses ...int) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.failures["PROPFIND "] = statuses
}

func (f *fakeDAV) nextFailure(s seen) int {
	f.mu.Lock()
	defer f.mu.Unlock()
	k := s.Method + " " + s.Kind
	if q := f.failures[k]; len(q) > 0 {
		f.failures[k] = q[1:]
		return q[0]
	}
	return 0
}

func (f *fakeDAV) authorized(w http.ResponseWriter, r *http.Request) bool {
	u, p, ok := r.BasicAuth()
	if !ok || u != testUser || p != testPassword {
		w.Header().Set("WWW-Authenticate", `Basic realm="iCloud"`)
		w.WriteHeader(http.StatusUnauthorized)
		return false
	}
	return true
}

func (f *fakeDAV) serveFront(w http.ResponseWriter, r *http.Request) {
	s := f.record(r)
	if !f.authorized(w, r) {
		return
	}
	if code := f.nextFailure(s); code != 0 {
		if f.retry != "" {
			w.Header().Set("Retry-After", f.retry)
		}
		w.WriteHeader(code)
		return
	}
	switch {
	case r.URL.Path == "/" && f.redirect:
		http.Redirect(w, r, "/entry/", http.StatusTemporaryRedirect)
	case r.URL.Path == "/" || r.URL.Path == "/entry/":
		multistatus(w, fmt.Sprintf(`<d:response><d:href>%s</d:href><d:propstat><d:prop><d:current-user-principal><d:href>%s/1234/principal/</d:href></d:current-user-principal></d:prop><d:status>HTTP/1.1 200 OK</d:status></d:propstat></d:response>`,
			r.URL.Path, f.partition.URL))
	default:
		http.NotFound(w, r)
	}
}

func (f *fakeDAV) servePartition(w http.ResponseWriter, r *http.Request) {
	s := f.record(r)
	if !f.authorized(w, r) {
		return
	}
	if code := f.nextFailure(s); code != 0 {
		if f.retry != "" {
			w.Header().Set("Retry-After", f.retry)
		}
		w.WriteHeader(code)
		return
	}
	switch r.Method {
	case "PROPFIND":
		f.propfind(w, r)
	case "REPORT":
		f.report(w, r, s)
	case http.MethodPut:
		status := f.putStatus
		if status == 0 {
			status = http.StatusCreated
		}
		if f.putETag != "" {
			w.Header().Set("ETag", f.putETag)
		}
		w.WriteHeader(status)
	case http.MethodDelete:
		status := f.deleteStatus
		if status == 0 {
			status = http.StatusNoContent
		}
		w.WriteHeader(status)
	default:
		w.WriteHeader(http.StatusMethodNotAllowed)
	}
}

func multistatus(w http.ResponseWriter, responses string) {
	w.Header().Set("Content-Type", "application/xml; charset=utf-8")
	w.WriteHeader(http.StatusMultiStatus)
	_, _ = io.WriteString(w, `<?xml version="1.0" encoding="UTF-8"?><d:multistatus xmlns:d="DAV:" xmlns:c="urn:ietf:params:xml:ns:caldav" xmlns:cs="http://calendarserver.org/ns/" xmlns:a="http://apple.com/ns/ical/">`+responses+`</d:multistatus>`) //nolint:gosec // A fake CalDAV server of a test: the body is built from the test data.
}

const homePath = "/1234/calendars/"

func (f *fakeDAV) propfind(w http.ResponseWriter, r *http.Request) {
	switch {
	case r.URL.Path == "/1234/principal/":
		multistatus(w, fmt.Sprintf(`<d:response><d:href>/1234/principal/</d:href><d:propstat><d:prop><c:calendar-home-set><d:href>%s%s</d:href></c:calendar-home-set></d:prop><d:status>HTTP/1.1 200 OK</d:status></d:propstat></d:response>`,
			f.partition.URL, homePath))
	case r.URL.Path == homePath && r.Header.Get("Depth") == "1":
		if f.listBody != nil {
			multistatus(w, *f.listBody)
			return
		}
		var b strings.Builder
		b.WriteString(`<d:response><d:href>` + homePath + `</d:href><d:propstat><d:prop><d:resourcetype><d:collection/></d:resourcetype></d:prop><d:status>HTTP/1.1 200 OK</d:status></d:propstat></d:response>`)
		for path, c := range f.calendars {
			b.WriteString(calendarResponse(path, c))
		}
		multistatus(w, b.String())
	default:
		c := f.calendars[r.URL.Path]
		if c == nil {
			http.NotFound(w, r)
			return
		}
		multistatus(w, fmt.Sprintf(`<d:response><d:href>%s</d:href><d:propstat><d:prop><cs:getctag>%s</cs:getctag><d:sync-token>%s</d:sync-token></d:prop><d:status>HTTP/1.1 200 OK</d:status></d:propstat></d:response>`,
			r.URL.Path, c.ctag, c.syncToken))
	}
}

func calendarResponse(path string, c *fakeCalendar) string {
	var rt, comps, privs string
	if c.notCalendar {
		rt = `<d:collection/>`
	} else {
		rt = `<d:collection/><c:calendar/>`
	}
	for _, n := range c.components {
		comps += fmt.Sprintf(`<c:comp name="%s"/>`, n)
	}
	for _, p := range c.privileges {
		privs += fmt.Sprintf(`<d:privilege><d:%s/></d:privilege>`, p)
	}
	return fmt.Sprintf(`<d:response><d:href>%s</d:href><d:propstat><d:prop><d:displayname>%s</d:displayname><a:calendar-color>%s</a:calendar-color><d:resourcetype>%s</d:resourcetype><c:supported-calendar-component-set>%s</c:supported-calendar-component-set><cs:getctag>%s</cs:getctag><d:sync-token>%s</d:sync-token><d:current-user-privilege-set>%s</d:current-user-privilege-set></d:prop><d:status>HTTP/1.1 200 OK</d:status></d:propstat></d:response>`,
		path, c.name, c.color, rt, comps, c.ctag, c.syncToken, privs)
}

func (f *fakeDAV) report(w http.ResponseWriter, r *http.Request, s seen) {
	c := f.calendars[r.URL.Path]
	if c == nil {
		http.NotFound(w, r)
		return
	}
	switch s.Kind {
	case "sync-collection":
		token := between(s.Body, "<d:sync-token>", "</d:sync-token>")
		res := (*fakeSync)(nil)
		if c.sync != nil {
			res = c.sync(token)
		}
		if res == nil {
			w.WriteHeader(http.StatusForbidden)
			_, _ = io.WriteString(w, `<?xml version="1.0"?><d:error xmlns:d="DAV:"><d:valid-sync-token/></d:error>`)
			return
		}
		var b strings.Builder
		for _, n := range res.changed {
			fmt.Fprintf(&b, `<d:response><d:href>%s%s</d:href><d:propstat><d:prop><d:getetag>"x"</d:getetag></d:prop><d:status>HTTP/1.1 200 OK</d:status></d:propstat></d:response>`, r.URL.Path, n)
		}
		for _, n := range res.deleted {
			fmt.Fprintf(&b, `<d:response><d:href>%s%s</d:href><d:status>HTTP/1.1 404 Not Found</d:status></d:response>`, r.URL.Path, n)
		}
		b.WriteString(`<d:sync-token>` + res.token + `</d:sync-token>`)
		multistatus(w, b.String())
	case "calendar-query":
		var b strings.Builder
		for name, e := range c.events {
			b.WriteString(eventResponse(r.URL.Path+name, e))
		}
		multistatus(w, b.String())
	case "calendar-multiget":
		var b strings.Builder
		for _, part := range strings.Split(s.Body, "<d:href>")[1:] {
			href, _, _ := strings.Cut(part, "</d:href>")
			if e, ok := c.events[strings.TrimPrefix(href, r.URL.Path)]; ok {
				b.WriteString(eventResponse(href, e))
			} else {
				fmt.Fprintf(&b, `<d:response><d:href>%s</d:href><d:status>HTTP/1.1 404 Not Found</d:status></d:response>`, href)
			}
		}
		multistatus(w, b.String())
	default:
		w.WriteHeader(http.StatusBadRequest)
	}
}

func eventResponse(href string, e fakeEvent) string {
	return fmt.Sprintf(`<d:response><d:href>%s</d:href><d:propstat><d:prop><d:getetag>%s</d:getetag><c:calendar-data><![CDATA[%s]]></c:calendar-data></d:prop><d:status>HTTP/1.1 200 OK</d:status></d:propstat></d:response>`,
		href, e.etag, e.data)
}

func between(s, a, b string) string {
	i := strings.Index(s, a)
	if i < 0 {
		return ""
	}
	s = s[i+len(a):]
	j := strings.Index(s, b)
	if j < 0 {
		return ""
	}
	return s[:j]
}

// ics builds a calendar object of lines.
func ics(lines ...string) string {
	return "BEGIN:VCALENDAR\r\nVERSION:2.0\r\nPRODID:-//test//EN\r\n" + strings.Join(lines, "\r\n") + "\r\nEND:VCALENDAR\r\n"
}

// homeCalendar is a calendar the account owns.
func homeCalendar() *fakeCalendar {
	return &fakeCalendar{
		name: "Home", color: "#FF2968FF", ctag: "ctag-1", syncToken: "tok-1",
		privileges: []string{"read", "write", "write-properties", "bind", "unbind"},
		components: []string{"VEVENT"}, events: map[string]fakeEvent{},
	}
}
