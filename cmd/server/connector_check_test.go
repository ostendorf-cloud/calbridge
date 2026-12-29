// SPDX-License-Identifier: Elastic-2.0

package main

import (
	"bytes"
	"context"
	"go/ast"
	"go/parser"
	"go/token"
	"io"
	"net"
	"net/http"
	"net/url"
	"os"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/google/go-cmp/cmp"

	"github.com/ostendorf-cloud/calbridge/internal/connector"
)

func TestDocumentedConnectorFlags(t *testing.T) {
	t.Parallel()

	// The command builds a local FlagSet and discards its help output.
	file, err := parser.ParseFile(token.NewFileSet(), "connector_check.go", nil, parser.SkipObjectResolution)
	if err != nil {
		t.Fatal(err)
	}
	var want []string
	for node := range ast.Preorder(file) {
		call, ok := node.(*ast.CallExpr)
		if !ok || len(call.Args) < 3 {
			continue
		}
		method, ok := call.Fun.(*ast.SelectorExpr)
		if !ok {
			continue
		}
		receiver, ok := method.X.(*ast.Ident)
		if !ok || receiver.Name != "fs" {
			continue
		}
		// Methods such as IntVar take a destination before the name.
		index := 0
		if strings.HasSuffix(method.Sel.Name, "Var") {
			index = 1
		}
		name, ok := call.Args[index].(*ast.BasicLit)
		if !ok || name.Kind != token.STRING {
			t.Fatalf("expected a literal flag name for fs.%s", method.Sel.Name)
		}
		want = append(want, "--"+strings.Trim(name.Value, "\"`"))
	}
	if len(want) == 0 {
		t.Fatal("no connector flags found")
	}
	slices.Sort(want)
	docs, err := os.OpenRoot("../../docs")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = docs.Close() })
	for _, path := range []string{"04.reference/2.commands.md", "de/04.reference/2.commands.md"} {
		t.Run(path, func(t *testing.T) {
			page, err := docs.ReadFile(path)
			if err != nil {
				t.Fatal(err)
			}
			_, section, _ := strings.Cut(string(page), "\n## connector-check\n")
			section, _, _ = strings.Cut(section, "\n## ")
			var got []string
			for line := range strings.Lines(section) {
				if row, ok := strings.CutPrefix(line, "|"); ok {
					cell, _, _ := strings.Cut(row, "|")
					flag := strings.Trim(strings.TrimSpace(cell), "`")
					if flag != "Flag" && flag != "---" {
						got = append(got, flag)
					}
				}
			}
			slices.Sort(got)
			if diff := cmp.Diff(want, got); diff != "" {
				t.Errorf("connector flags (-source +docs):\n%s", diff)
			}
		})
	}
}

func TestUsageNamesConnectorCheck(t *testing.T) {
	var stdout, stderr bytes.Buffer
	if code := run([]string{"help"}, &stdout, &stderr); code != 0 || !strings.Contains(stdout.String(), "connector-check microsoft|google") {
		t.Errorf("code = %d, usage = %q", code, stdout.String())
	}
}

func TestConnectorCheckNeedsTheSettings(t *testing.T) {
	t.Setenv("CALBRIDGE_MICROSOFT_CLIENT_ID", "")
	t.Setenv("CALBRIDGE_MICROSOFT_CLIENT_SECRET", "")
	t.Setenv("CALBRIDGE_MICROSOFT_CLIENT_SECRET_FILE", "")
	t.Setenv("CALBRIDGE_GOOGLE_CALENDAR_CLIENT_ID", "")
	t.Setenv("CALBRIDGE_GOOGLE_CALENDAR_CLIENT_SECRET", "")
	t.Setenv("CALBRIDGE_GOOGLE_CALENDAR_CLIENT_SECRET_FILE", "")
	tests := []struct {
		name string
		args []string
		want string
	}{
		{"no settings", []string{"connector-check", "microsoft"}, "MICROSOFT_CLIENT_ID"},
		{"no provider", []string{"connector-check"}, "needs a provider"},
		{"google, no settings", []string{"connector-check", "google"}, "GOOGLE_CALENDAR_CLIENT_ID"},
		{"unknown provider", []string{"connector-check", "apple"}, "needs a provider: microsoft or google"},
		{"google, bad flag", []string{"connector-check", "google", "--nope"}, "connector-check google takes --port"},
		{"google, bad port", []string{"connector-check", "google", "--port", "70000"}, "--port"},
		{"bad flag", []string{"connector-check", "microsoft", "--nope"}, "takes --port"},
		{"bad port", []string{"connector-check", "microsoft", "--port", "0"}, "--port"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var stdout, stderr bytes.Buffer
			if code := run(tt.args, &stdout, &stderr); code != 2 {
				t.Fatalf("code = %d, want 2 (stderr: %s)", code, stderr.String())
			}
			if !strings.Contains(stderr.String(), tt.want) || !strings.Contains(stderr.String(), "usage: calbridge-server") {
				t.Errorf("stderr = %q", stderr.String())
			}
		})
	}
}

// fakeProvider is a provider that returns fixed values and records the code it got.
type fakeProvider struct {
	redirect string
	gotCode  string
	scopes   []string
	passes   []*connector.Cursor
}

func (f *fakeProvider) AuthCodeURL(state, _ string) string {
	return f.redirect + "?state=" + url.QueryEscape(state)
}

func (f *fakeProvider) Exchange(_ context.Context, code, _ string) (connector.Credential, connector.Account, error) {
	f.gotCode = code
	return connector.Credential{AccessToken: "secret-access", RefreshToken: "secret-refresh", Scopes: f.scopes},
		connector.Account{ID: "acct", Email: "a@example.org"}, nil
}

func (f *fakeProvider) CanWrite(scopes []string) bool { return slices.Contains(scopes, "write") }

func (f *fakeProvider) Refresh(context.Context, connector.Credential) (connector.Credential, error) {
	return connector.Credential{}, nil
}

func (f *fakeProvider) Calendars(context.Context, connector.Credential) ([]connector.Calendar, error) {
	return []connector.Calendar{{ID: "cal-1", Name: "Calendar", Role: connector.RoleOwner}}, nil
}

func (f *fakeProvider) Changes(_ context.Context, _ connector.Credential, _ string, c *connector.Cursor, _ time.Time) (connector.Changes, error) {
	f.passes = append(f.passes, c)
	if c == nil {
		return connector.Changes{
			Full:   true,
			Events: []connector.Event{{ID: "e1", Title: "Private title", Marker: "m"}, {ID: "e2", Title: "Other"}},
			Next:   connector.Cursor{Token: "t1"},
		}, nil
	}
	return connector.Changes{Removed: []string{"e1"}, Next: connector.Cursor{Token: "t2"}}, nil
}

func TestCheckConnector(t *testing.T) {
	for _, tt := range []struct {
		name   string
		scopes []string
		want   string
	}{
		{"can write", []string{"read", "write"}, "write: granted"},
		{"read only", []string{"read"}, "write: not granted, connect again and allow writing"},
	} {
		t.Run(tt.name, func(t *testing.T) { checkConnectorOnce(t, tt.scopes, tt.want) })
	}
}

func checkConnectorOnce(t *testing.T, scopes []string, wantWrite string) {
	t.Helper()
	ln, err := listenLoopback(t)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = ln.Close() })
	p := &fakeProvider{redirect: "http://" + ln.Addr().String() + "/callback", scopes: scopes}

	out := &syncBuffer{}
	done := make(chan error, 1)
	go func() { done <- checkConnector(context.Background(), out, p, ln, "", time.Now) }()

	// Wait for the printed address, then play the browser.
	var authURL string
	deadline := time.Now().Add(5 * time.Second)
	for authURL == "" && time.Now().Before(deadline) {
		for line := range strings.SplitSeq(out.String(), "\n") {
			if strings.HasPrefix(line, "http://") {
				authURL = line
			}
		}
		time.Sleep(10 * time.Millisecond)
	}
	if authURL == "" {
		t.Fatal("no authorization address printed")
	}
	state := strings.SplitN(authURL, "state=", 2)[1]
	get := func(query string) int {
		resp, err := http.Get(p.redirect + query) //nolint:noctx,gosec // A loopback test request.
		if err != nil {
			t.Fatal(err)
		}
		defer func() { _ = resp.Body.Close() }()
		_, _ = io.Copy(io.Discard, resp.Body)
		return resp.StatusCode
	}
	if got := get("?state=wrong&code=x"); got != http.StatusBadRequest {
		t.Errorf("wrong state: status %d", got)
	}
	if got := get("?state=" + state + "&code=the-code"); got != http.StatusOK {
		t.Errorf("callback: status %d", got)
	}
	if err := <-done; err != nil {
		t.Fatalf("checkConnector: %v", err)
	}
	if p.gotCode != "the-code" {
		t.Errorf("code = %q", p.gotCode)
	}
	if len(p.passes) != 2 || p.passes[0] != nil || p.passes[1] == nil || p.passes[1].Token != "t1" {
		t.Errorf("passes = %+v", p.passes)
	}
	text := out.String()
	for _, want := range []string{
		"account: id=acct address=a@example.org",
		wantWrite,
		`calendar: id=cal-1 name="Calendar" role=owner`,
		"pass 1: full=true events=2 removed=0 marked=1",
		"pass 2: full=false events=0 removed=1 marked=0",
	} {
		if !strings.Contains(text, want) {
			t.Errorf("output lacks %q:\n%s", want, text)
		}
	}
	for _, secret := range []string{"secret-access", "secret-refresh", "Private title"} {
		if strings.Contains(text, secret) {
			t.Errorf("output holds %q", secret)
		}
	}
}

func TestCheckConnectorSignInError(t *testing.T) {
	ln, err := listenLoopback(t)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = ln.Close() })
	p := &fakeProvider{redirect: "http://" + ln.Addr().String() + "/callback"}
	out := &syncBuffer{}
	done := make(chan error, 1)
	go func() { done <- checkConnector(context.Background(), out, p, ln, "", time.Now) }()
	var state string
	for state == "" {
		if _, rest, ok := strings.Cut(out.String(), "state="); ok {
			state = strings.TrimSpace(rest)
		}
		time.Sleep(10 * time.Millisecond)
	}
	resp, err := http.Get(p.redirect + "?error=access_denied&state=" + state) //nolint:noctx,gosec // A loopback test request.
	if err != nil {
		t.Fatal(err)
	}
	_ = resp.Body.Close()
	if err := <-done; err == nil || !strings.Contains(err.Error(), "access_denied") {
		t.Errorf("error = %v", err)
	}
}

// syncBuffer is a buffer that a test reads while the command writes.
type syncBuffer struct {
	mu sync.Mutex
	b  bytes.Buffer
}

func (s *syncBuffer) Write(p []byte) (int, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.b.Write(p)
}

func (s *syncBuffer) String() string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.b.String()
}

func listenLoopback(t *testing.T) (net.Listener, error) {
	t.Helper()
	var lc net.ListenConfig
	return lc.Listen(context.Background(), "tcp", "127.0.0.1:0")
}

func TestNewCheckProviderUsesTheSettingsOfItsProvider(t *testing.T) {
	t.Setenv("CALBRIDGE_GOOGLE_CALENDAR_CLIENT_ID", "gid")
	t.Setenv("CALBRIDGE_GOOGLE_CALENDAR_CLIENT_SECRET", "gsecret")
	t.Setenv("CALBRIDGE_MICROSOFT_CLIENT_ID", "mid")
	t.Setenv("CALBRIDGE_MICROSOFT_CLIENT_SECRET", "msecret")

	g, err := newCheckProvider("google", "http://localhost:8765/callback")
	if err != nil {
		t.Fatalf("google: %v", err)
	}
	if u := g.AuthCodeURL("s", "v"); !strings.Contains(u, "accounts.google.com") || !strings.Contains(u, "client_id=gid") ||
		!strings.Contains(u, "calendar.readonly") || !strings.Contains(u, "calendar.events.owned") || strings.Contains(u, "gsecret") {
		t.Errorf("google URL = %q", u)
	}
	m, err := newCheckProvider("microsoft", "http://localhost:8765/callback")
	if err != nil {
		t.Fatalf("microsoft: %v", err)
	}
	if u := m.AuthCodeURL("s", "v"); !strings.Contains(u, "login.microsoftonline.com") || !strings.Contains(u, "client_id=mid") ||
		!strings.Contains(u, "Calendars.ReadWrite") {
		t.Errorf("microsoft URL = %q", u)
	}
}
