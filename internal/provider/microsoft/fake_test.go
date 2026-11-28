// Copyright 2026 Simon Ostendorf
// SPDX-License-Identifier: Elastic-2.0

package microsoft_test

import (
	"io"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/ostendorf-cloud/calbridge/internal/provider/microsoft"
)

// The tests in this package replay responses instead of talking to
// Microsoft. The connector's HTTP surface is one interface, so the replay
// sits there: no listener is opened and no request leaves the process.
//
// The bodies under testdata are written to the shapes the Microsoft Graph
// and identity platform reference pages document. No live account produced
// them, so a difference between those pages and a real tenant is not caught
// here. No token, refresh token or client secret appears in any of them:
// every credential in this package is an obvious placeholder.

const (
	testRefresh      = "test-refresh-token-not-a-secret"
	testRotated      = "test-rotated-refresh-token-not-a-secret"
	testAccessToken  = "test-access-token-not-a-secret"
	testClientID     = "00000000-0000-4000-8000-000000000000"
	testClientSecret = "test-client-secret-not-a-secret"
	testRedirect     = "https://calbridge.example/oauth/microsoft/callback"
)

// call is one request the connector made.
type call struct {
	method string
	host   string
	path   string
	query  url.Values
	header http.Header
	body   string
}

// answer is one canned response.
type answer struct {
	status int
	header http.Header
	body   string
}

// reply answers with a status and a JSON body.
func reply(status int, body string) func(call) answer {
	return func(call) answer { return answer{status: status, body: body} }
}

// replyWith answers with a status, a header and a JSON body.
func replyWith(status int, header http.Header, body string) func(call) answer {
	return func(call) answer { return answer{status: status, header: header, body: body} }
}

// fixture answers 200 with the named file under testdata.
func fixture(t *testing.T, name string) func(call) answer {
	t.Helper()

	raw, err := os.ReadFile(filepath.Join("testdata", name))
	if err != nil {
		t.Fatalf("read fixture %s: %v", name, err)
	}

	return reply(http.StatusOK, string(raw))
}

// sequence answers each request with the next function, and keeps
// answering with the last one.
func sequence(fns ...func(call) answer) func(call) answer {
	var mu sync.Mutex
	i := 0

	return func(c call) answer {
		mu.Lock()
		fn := fns[min(i, len(fns)-1)]
		i++
		mu.Unlock()

		return fn(c)
	}
}

// fakeServer answers a request from a table keyed by method, host and
// escaped path.
type fakeServer struct {
	mu     sync.Mutex
	routes map[string]func(call) answer
	calls  []call
}

func newFakeServer() *fakeServer {
	return &fakeServer{routes: map[string]func(call) answer{}}
}

// on registers the answer to one method and URL without its query.
func (s *fakeServer) on(method, rawURL string, fn func(call) answer) {
	s.mu.Lock()
	defer s.mu.Unlock()

	s.routes[method+" "+rawURL] = fn
}

// Do answers one request from the table.
func (s *fakeServer) Do(req *http.Request) (*http.Response, error) {
	body := ""
	if req.Body != nil {
		read, err := io.ReadAll(req.Body)
		if err != nil {
			return nil, err
		}
		body = string(read)
	}

	c := call{
		method: req.Method,
		host:   req.URL.Host,
		path:   req.URL.EscapedPath(),
		query:  req.URL.Query(),
		header: req.Header.Clone(),
		body:   body,
	}

	s.mu.Lock()
	s.calls = append(s.calls, c)
	fn, ok := s.routes[req.Method+" "+req.URL.Host+c.path]
	s.mu.Unlock()

	a := answer{status: http.StatusNotFound, body: `{"error":{"code":"ErrorItemNotFound","message":"not found"}}`}
	if ok {
		a = fn(c)
	}

	header := http.Header{"Content-Type": []string{"application/json"}}
	for k, v := range a.header {
		header[k] = v
	}

	return &http.Response{
		StatusCode: a.status,
		Header:     header,
		Body:       io.NopCloser(strings.NewReader(a.body)),
		Request:    req,
	}, nil
}

// recorded returns the requests made so far.
func (s *fakeServer) recorded() []call {
	s.mu.Lock()
	defer s.mu.Unlock()

	return append([]call(nil), s.calls...)
}

// count returns how many requests of one method went to one URL.
func (s *fakeServer) count(method, rawURL string) int {
	n := 0
	for _, c := range s.recorded() {
		if c.method == method && c.host+c.path == rawURL {
			n++
		}
	}

	return n
}

// last returns the most recent request to one URL, and fails the test
// where none was made.
func (s *fakeServer) last(t *testing.T, method, rawURL string) call {
	t.Helper()

	calls := s.recorded()
	for i := len(calls) - 1; i >= 0; i-- {
		if calls[i].method == method && calls[i].host+calls[i].path == rawURL {
			return calls[i]
		}
	}
	t.Fatalf("no %s request to %s was made", method, rawURL)

	return call{}
}

const (
	tokenEndpoint = "login.microsoftonline.com/organizations/oauth2/v2.0/token"
	apiHost       = "graph.microsoft.com/v1.0"
)

// tokenGrant is the answer a successful token request comes back as.
func tokenGrant(scope, refresh string) func(call) answer {
	body := `{"access_token":"` + testAccessToken + `","expires_in":3599,"scope":"` + scope + `","token_type":"Bearer"`
	if refresh != "" {
		body += `,"refresh_token":"` + refresh + `"`
	}

	return reply(http.StatusOK, body+"}")
}

// grantedScope is what the platform names for a consent that included the
// calendar permission.
const grantedScope = "Calendars.ReadWrite"

// newConnector returns a connector wired to the fake server with a
// working OAuth client, and a credential for it.
func newConnector(t *testing.T, s *fakeServer, opts ...microsoft.Option) (*microsoft.Connector, microsoft.Credential) {
	t.Helper()

	s.on(http.MethodPost, tokenEndpoint, tokenGrant(grantedScope, ""))

	all := append([]microsoft.Option{
		microsoft.WithClient(s),
		microsoft.WithOAuth(microsoft.OAuthConfig{ClientID: testClientID, ClientSecret: testClientSecret, RedirectURL: testRedirect}),
	}, opts...)

	cred, err := microsoft.NewCredential("conn-1", testRefresh)
	if err != nil {
		t.Fatalf("new credential: %v", err)
	}

	return microsoft.New(all...), cred
}

// clock is a settable time source.
type clock struct {
	mu  sync.Mutex
	now time.Time
}

func newClock() *clock {
	return &clock{now: time.Date(2026, time.November, 28, 9, 0, 0, 0, time.UTC)}
}

func (c *clock) Now() time.Time {
	c.mu.Lock()
	defer c.mu.Unlock()

	return c.now
}

func (c *clock) advance(d time.Duration) {
	c.mu.Lock()
	defer c.mu.Unlock()

	c.now = c.now.Add(d)
}
