// SPDX-License-Identifier: Elastic-2.0

package main

import (
	"bytes"
	"cmp"
	"context"
	"encoding/json"
	"io"
	"io/fs"
	"net"
	"net/url"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/ostendorf-cloud/calbridge/internal/db"
	"github.com/ostendorf-cloud/calbridge/internal/db/dbtest"
	"github.com/ostendorf-cloud/calbridge/internal/db/dbtest/legacy"
)

const importIncomplete = "account import incomplete: stop writers and run migrate --import-accounts"

// logLine holds the fields of a log line that these tests read.
type logLine struct {
	Msg       string `json:"msg"`
	Level     string `json:"level"`
	Applied   *int   `json:"applied"`
	Error     string `json:"error"`
	AccountID string `json:"account_id"`
}

// logLines decodes a log and fails on a line that is not JSON.
func logLines(t *testing.T, log *bytes.Buffer) []logLine {
	t.Helper()
	var out []logLine
	for text := range strings.Lines(log.String()) {
		var line logLine
		if err := json.Unmarshal([]byte(text), &line); err != nil {
			t.Fatalf("the log line %q is not JSON: %v", text, err)
		}
		out = append(out, line)
	}
	return out
}

// setDatabase points the commands at a database through the environment.
func setDatabase(t *testing.T, owner, wait string) {
	t.Helper()
	for name, value := range map[string]string{
		"DATABASE_URL": dbtest.APIURL(owner), "DATABASE_URL_FILE": "",
		"MIGRATION_DATABASE_URL": owner, "MIGRATION_DATABASE_URL_FILE": "",
		"DATABASE_WAIT": wait, "LOG_LEVEL": "info",
	} {
		t.Setenv("CALBRIDGE_"+name, value)
	}
}

type step struct {
	msg     string
	applied int
}

// runMigrate runs the command and returns its log without the lines of single migrations.
func runMigrate(t *testing.T, args ...string) (int, []logLine) {
	t.Helper()
	var stdout, stderr bytes.Buffer
	code := run(append([]string{"migrate"}, args...), &stdout, &stderr)
	if stderr.Len() != 0 {
		t.Errorf("stderr = %q, want nothing", stderr.String())
	}
	lines := slices.DeleteFunc(logLines(t, &stdout), func(l logLine) bool { return l.Msg == "migration applied" })
	return code, lines
}

// checkSuccess fails unless the command ended well with exactly these summaries after its start line.
func checkSuccess(t *testing.T, code int, lines []logLine, want ...step) {
	t.Helper()
	got := make([]step, 0, len(lines))
	for _, l := range lines {
		s := step{msg: l.Msg, applied: -1}
		if l.Applied != nil {
			s.applied = *l.Applied
		}
		got = append(got, s)
	}
	want = append([]step{{"starting", -1}}, want...)
	if code != 0 || !slices.Equal(got, want) {
		t.Fatalf("code = %d, log = %+v, want 0 and %+v", code, lines, want)
	}
}

// checkFailure fails unless the command ended with exit code 1 and logged nothing but its
// start and the failure. It returns the logged error.
func checkFailure(t *testing.T, code int, lines []logLine) string {
	t.Helper()
	if code != 1 || len(lines) != 2 || lines[0].Msg != "starting" || lines[1].Msg != "command failed" || lines[1].Level != "ERROR" {
		t.Fatalf("code = %d, log = %+v, want 1 and only the failure after the start", code, lines)
	}
	return lines[1].Error
}

func TestMigrateReportsEveryStep(t *testing.T) {
	files, err := db.Migrations()
	if err != nil {
		t.Fatal(err)
	}
	names, err := fs.Glob(files, "*.sql")
	if err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		name     string
		database func(*testing.T) string
		public   int
	}{
		{"empty database", dbtest.New, len(names)},
		{"interrupted before the import", dbtest.NewMigrated, 0},
	} {
		t.Run(tc.name, func(t *testing.T) {
			setDatabase(t, tc.database(t), "0s")
			code, lines := runMigrate(t)
			checkSuccess(t, code, lines, step{"account import done", 1}, step{"migrations done", tc.public})
			code, lines = runMigrate(t)
			checkSuccess(t, code, lines, step{"migrations done", 0})
		})
	}
}

func TestMigrateFailsUntilTheOperatorImports(t *testing.T) {
	owner := dbtest.NewMigrated(t)
	pool, err := pgxpool.New(t.Context(), dbtest.APIURL(owner))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(pool.Close)
	if _, err := legacy.Owner(t.Context(), pool, time.Now().UTC(), "anna@example.org", "Anna", ""); err != nil {
		t.Fatal(err)
	}
	setDatabase(t, owner, "0s")

	code, lines := runMigrate(t)
	if got := checkFailure(t, code, lines); got != importIncomplete {
		t.Errorf("error = %q, want %q", got, importIncomplete)
	}
	for _, applied := range []int{1, 0} {
		code, lines = runMigrate(t, "--import-accounts")
		checkSuccess(t, code, lines, step{"account import done", applied})
	}
	code, lines = runMigrate(t)
	checkSuccess(t, code, lines, step{"migrations done", 0})
}

// flakyProxy forwards TCP connections to PostgreSQL, but closes the first one.
type flakyProxy struct {
	target   string
	accepted atomic.Int32
}

// startFlakyProxy returns the proxy and the URL of the same database through it.
func startFlakyProxy(t *testing.T, rawURL string) (*flakyProxy, string) {
	t.Helper()
	u, err := url.Parse(rawURL)
	if err != nil {
		t.Fatal(err)
	}
	p := &flakyProxy{target: net.JoinHostPort(u.Hostname(), cmp.Or(u.Port(), "5432"))}
	listener, err := new(net.ListenConfig).Listen(t.Context(), "tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(t.Context())
	var wg sync.WaitGroup
	wg.Go(func() {
		for {
			client, err := listener.Accept()
			if err != nil {
				return
			}
			if p.accepted.Add(1) == 1 {
				_ = client.Close()
				continue
			}
			wg.Go(func() { p.forward(ctx, client) })
		}
	})
	t.Cleanup(func() {
		cancel()
		_ = listener.Close()
		wg.Wait()
	})
	u.Host = listener.Addr().String()
	// With another mode a dropped connection makes pgx try again on its own.
	query := u.Query()
	query.Set("sslmode", "disable")
	u.RawQuery = query.Encode()
	return p, u.String()
}

func (p *flakyProxy) forward(ctx context.Context, client net.Conn) {
	server, err := new(net.Dialer).DialContext(ctx, "tcp", p.target)
	if err != nil {
		_ = client.Close()
		return
	}
	closeBoth := func() { _ = client.Close(); _ = server.Close() }
	stop := context.AfterFunc(ctx, closeBoth)
	defer stop()
	var wg sync.WaitGroup
	wg.Go(func() { _, _ = io.Copy(server, client); closeBoth() })
	_, _ = io.Copy(client, server)
	closeBoth()
	wg.Wait()
}

func TestExplicitImportWaitsForTheDatabase(t *testing.T) {
	imported := func(t *testing.T, owner string) bool {
		t.Helper()
		conn, err := pgx.Connect(t.Context(), owner)
		if err != nil {
			t.Fatal(err)
		}
		defer func() { _ = conn.Close(t.Context()) }()
		var done bool
		if err := conn.QueryRow(t.Context(), "SELECT to_regclass('public.account_import_complete') IS NOT NULL").Scan(&done); err != nil {
			t.Fatal(err)
		}
		return done
	}

	t.Run("retries within the budget", func(t *testing.T) {
		owner := dbtest.NewMigrated(t)
		proxy, through := startFlakyProxy(t, owner)
		setDatabase(t, through, "30s")
		code, lines := runMigrate(t, "--import-accounts")
		checkSuccess(t, code, lines, step{"account import done", 1})
		if n := proxy.accepted.Load(); n < 2 {
			t.Errorf("connections = %d, want a second one after the dropped one", n)
		}
		if !imported(t, owner) {
			t.Error("the import is missing")
		}
	})
	t.Run("tries once without a budget", func(t *testing.T) {
		owner := dbtest.NewMigrated(t)
		proxy, through := startFlakyProxy(t, owner)
		setDatabase(t, through, "0s")
		code, lines := runMigrate(t, "--import-accounts")
		if got := checkFailure(t, code, lines); !strings.HasPrefix(got, "ping database: ") {
			t.Errorf("error = %q, want the failed ping", got)
		}
		if n := proxy.accepted.Load(); n != 1 {
			t.Errorf("connections = %d, want 1", n)
		}
		if imported(t, owner) {
			t.Error("the import ran")
		}
	})
}
