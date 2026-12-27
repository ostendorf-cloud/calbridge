// SPDX-License-Identifier: Elastic-2.0

// Package dbtest gives tests a real PostgreSQL.
//
// The PostgreSQL comes from one of two places. When CALBRIDGE_TEST_DATABASE_URL
// is set, the tests use that server and create their databases on it. Otherwise
// dbtest starts one through Compose. Without a container engine the database
// tests are skipped on a developer machine, with a message. When the variable CI
// is set, a missing engine fails the run instead, so CI never skips them.
//
// A package with many database tests calls Run from TestMain: it starts one
// PostgreSQL for the whole test binary, migrates a template database once and
// hands every test its own copy of it through NewMigrated. A test that needs
// an empty database, or a package without TestMain, uses New.
//
// A run that only fuzzes (-fuzz together with -run '^$') selects no unit test,
// so Run starts no PostgreSQL for it, neither in the coordinator nor in the
// fuzz workers. New and NewMigrated skip in such a run, so a fuzz target cannot
// use a database there.
package dbtest

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"flag"
	"fmt"
	"log/slog"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/ostendorf-cloud/calbridge/internal/db"
)

const (
	startTimeout = 90 * time.Second
	stopTimeout  = 60 * time.Second

	projectPrefix = "calbridge-test-"

	// URLVariable names the PostgreSQL the tests use instead of Compose.
	URLVariable = "CALBRIDGE_TEST_DATABASE_URL"

	// APIRole is the role the API connects as. Its password is its name, for tests only.
	APIRole = "calbridge_api"

	skipMessage = "PostgreSQL needs Docker or Podman; CI runs this test"
)

// template is the name of the migrated database of this run. Every run has
// its own, so two test binaries on one server do not meet.
var template = "calbridge_template"

// instance is a running PostgreSQL started through Compose.
type instance struct {
	compose []string
	root    string
	project string
	// port is the host port Compose chose for PostgreSQL.
	port int
	// external is the PostgreSQL of URLVariable. Compose is not used then.
	external *url.URL
}

// shared is the PostgreSQL of Run. It is set before the tests start and read
// by them, never changed while they run.
var shared *instance

// unavailable is set by Run when there is no PostgreSQL and the tests may skip.
var unavailable bool

// engineAvailable reports whether the Compose command can run at all.
func engineAvailable() bool {
	compose := composeCommand()
	_, err := exec.LookPath(compose[0])
	return err == nil
}

func composeCommand() []string {
	compose := strings.Fields(os.Getenv("COMPOSE"))
	if len(compose) == 0 {
		compose = []string{"podman", "compose"}
	}
	return compose
}

// mustRun reports whether a missing PostgreSQL fails the run.
func mustRun() bool { return os.Getenv("CI") != "" }

// Run starts one PostgreSQL for the tests of a package, migrates the template
// database and runs the tests. Use it as `os.Exit(dbtest.Run(m))` in TestMain.
func Run(m *testing.M) int {
	// The testing flags are not parsed yet in TestMain.
	if !flag.Parsed() {
		flag.Parse()
	}
	if onlyFuzzing(flagValue("test.fuzz"), flagValue("test.run")) {
		unavailable = true
		return m.Run()
	}
	if os.Getenv(URLVariable) == "" && !engineAvailable() && !mustRun() {
		fmt.Fprintln(os.Stderr, "dbtest: no container engine found, the database tests are skipped")
		unavailable = true
		return m.Run()
	}
	ctx, cancel := context.WithTimeout(context.Background(), startTimeout)
	defer cancel()
	inst, err := start(ctx)
	if err != nil {
		fmt.Fprintln(os.Stderr, "dbtest: start postgres:", err)
		return 1
	}
	defer inst.stop(ctx)

	if err := inst.createTemplate(ctx); err != nil {
		fmt.Fprintln(os.Stderr, "dbtest: prepare the template database:", err)
		return 1
	}
	shared = inst
	return m.Run()
}

// onlyFuzzing reports whether the values of -test.fuzz and -test.run select a
// fuzz target and no unit test. A plain -fuzz runs the unit tests too.
func onlyFuzzing(fuzz, run string) bool { return fuzz != "" && run == "^$" }

func flagValue(name string) string { return flag.Lookup(name).Value.String() }

// New returns the URL of an empty database. It uses the PostgreSQL of Run when
// there is one, and starts its own for this test otherwise.
func New(t *testing.T) string {
	t.Helper()
	if unavailable {
		t.Skip(skipMessage)
	}
	if shared != nil {
		return shared.newDatabase(t, "")
	}
	if os.Getenv(URLVariable) == "" && !engineAvailable() && !mustRun() {
		t.Skip(skipMessage)
	}
	ctx, cancel := context.WithTimeout(context.Background(), startTimeout)
	defer cancel()
	inst, err := start(ctx)
	if err != nil {
		t.Fatalf("start postgres: %v", err)
	}
	t.Cleanup(func() { inst.stop(t.Context()) })
	return inst.url("")
}

// APIURL returns the URL of the same database for the role of the API: no owner, no BYPASSRLS.
// New and NewMigrated return the URL of the owner.
func APIURL(rawURL string) string {
	u, err := url.Parse(rawURL)
	if err != nil {
		panic("dbtest: bad URL: " + err.Error())
	}
	u.User = url.UserPassword(APIRole, APIRole)
	return u.String()
}

// NewMigrated returns the URL of a database with every migration applied. It
// needs Run in TestMain.
func NewMigrated(t *testing.T) string {
	t.Helper()
	if unavailable {
		t.Skip(skipMessage)
	}
	if shared == nil {
		t.Fatal("NewMigrated needs TestMain to call dbtest.Run")
	}
	return shared.newDatabase(t, template)
}

func start(ctx context.Context) (*instance, error) {
	if raw := os.Getenv(URLVariable); raw != "" {
		return startExternal(ctx, raw)
	}
	compose := composeCommand()
	root, err := repoRoot()
	if err != nil {
		return nil, err
	}
	suffix := make([]byte, 4)
	if _, err := rand.Read(suffix); err != nil {
		return nil, fmt.Errorf("make project name: %w", err)
	}
	inst := &instance{compose: compose, root: root, project: projectPrefix + hex.EncodeToString(suffix)}
	removeStale(ctx, inst)

	if out, err := inst.run(ctx, "up", "--detach", "postgres"); err != nil {
		inst.stop(ctx)
		return nil, fmt.Errorf("start postgres with %q: %w\n%s", strings.Join(compose, " "), err, out)
	}
	// Compose picks a free port, so two test binaries cannot race for one.
	out, err := inst.run(ctx, "port", "postgres", "5432")
	if err != nil {
		inst.stop(ctx)
		return nil, fmt.Errorf("read the port of postgres: %w\n%s", err, out)
	}
	if inst.port, err = parsePort(string(out)); err != nil {
		inst.stop(ctx)
		return nil, err
	}
	if err := waitReady(ctx, inst.url("")); err != nil {
		inst.stop(ctx)
		return nil, err
	}
	if err := inst.createAPIRole(ctx); err != nil {
		inst.stop(ctx)
		return nil, err
	}
	return inst, nil
}

// startExternal uses the PostgreSQL of URLVariable. The tests create their
// databases on it, so the role needs the right to create databases.
func startExternal(ctx context.Context, raw string) (*instance, error) {
	u, err := url.Parse(raw)
	if err != nil || u.Host == "" {
		return nil, fmt.Errorf("%s is not a PostgreSQL URL", URLVariable)
	}
	suffix := make([]byte, 4)
	if _, err := rand.Read(suffix); err != nil {
		return nil, fmt.Errorf("make template name: %w", err)
	}
	template = "calbridge_template_" + hex.EncodeToString(suffix)
	inst := &instance{external: u}
	if err := waitReady(ctx, inst.url("")); err != nil {
		return nil, err
	}
	if err := inst.createAPIRole(ctx); err != nil {
		return nil, err
	}
	return inst, nil
}

// createAPIRole creates the role of the API if it is missing. Roles belong to the cluster, so
// the migrations do not create it. The Compose instance has it from its init script already.
// On an external server the role of the URL needs CREATEROLE.
func (i *instance) createAPIRole(ctx context.Context) error {
	conn, err := pgx.Connect(ctx, i.url(""))
	if err != nil {
		return fmt.Errorf("connect: %w", err)
	}
	defer func() { _ = conn.Close(ctx) }()
	const stmt = `DO $$
BEGIN
    -- Test binaries of several packages can start at once on one server.
    PERFORM pg_advisory_xact_lock(hashtext('` + APIRole + `'));
    IF NOT EXISTS (SELECT 1 FROM pg_roles WHERE rolname = '` + APIRole + `') THEN
        CREATE ROLE ` + APIRole + ` LOGIN PASSWORD '` + APIRole + `';
    END IF;
END
$$`
	if _, err := conn.Exec(ctx, stmt); err != nil {
		return fmt.Errorf("create the role %s (an external server needs CREATEROLE for the role of %s): %w", APIRole, URLVariable, err)
	}
	return nil
}

func (i *instance) run(ctx context.Context, args ...string) ([]byte, error) {
	full := append([]string{}, i.compose[1:]...)
	full = append(full, "--project-name", i.project, "--file", filepath.Join(i.root, "compose.yaml"))
	full = append(full, args...)
	cmd := exec.CommandContext(ctx, i.compose[0], full...) //nolint:gosec // The command is the developer's own COMPOSE setting.
	cmd.Dir = i.root
	// An empty POSTGRES_PORT publishes the port on a free host port.
	cmd.Env = append(os.Environ(), "POSTGRES_PORT=")
	return cmd.CombinedOutput()
}

func (i *instance) stop(ctx context.Context) {
	if i.external != nil {
		dropDatabase(ctx, i, template)
		return
	}
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), stopTimeout)
	defer cancel()
	if out, err := i.run(ctx, "down", "--volumes"); err != nil {
		fmt.Fprintf(os.Stderr, "dbtest: stop postgres: %v\n%s", err, out)
	}
}

// dropDatabase removes a database of an external server, best effort.
func dropDatabase(ctx context.Context, i *instance, name string) {
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), stopTimeout)
	defer cancel()
	conn, err := pgx.Connect(ctx, i.url(""))
	if err != nil {
		return
	}
	defer func() { _ = conn.Close(ctx) }()
	_, _ = conn.Exec(ctx, "DROP DATABASE IF EXISTS "+name+" WITH (FORCE)")
}

// url returns the URL of a database. An empty name is the database to connect
// to for administration.
func (i *instance) url(database string) string {
	if i.external != nil {
		u := *i.external
		if database != "" {
			u.Path = "/" + database
		}
		return u.String()
	}
	if database == "" {
		database = "calbridge"
	}
	return "postgres://calbridge:calbridge@127.0.0.1:" + strconv.Itoa(i.port) + "/" + database + "?sslmode=disable"
}

// createTemplate migrates a database that later tests copy.
func (i *instance) createTemplate(ctx context.Context) error {
	admin, err := pgx.Connect(ctx, i.url(""))
	if err != nil {
		return fmt.Errorf("connect: %w", err)
	}
	defer func() { _ = admin.Close(ctx) }()
	if _, err := admin.Exec(ctx, "CREATE DATABASE "+template); err != nil {
		return fmt.Errorf("create template database: %w", err)
	}
	logger := slog.New(slog.DiscardHandler)
	if err := db.Migrate(ctx, i.url(template), logger); err != nil {
		return fmt.Errorf("migrate template database: %w", err)
	}
	return nil
}

// newDatabase creates a database for one test, optionally as a copy of the
// template, and drops it when the test ends.
func (i *instance) newDatabase(t *testing.T, from string) string {
	t.Helper()
	ctx := t.Context()
	suffix := make([]byte, 6)
	if _, err := rand.Read(suffix); err != nil {
		t.Fatalf("make database name: %v", err)
	}
	name := "t_" + hex.EncodeToString(suffix)

	admin, err := pgx.Connect(ctx, i.url(""))
	if err != nil {
		t.Fatalf("connect to postgres: %v", err)
	}
	defer func() { _ = admin.Close(ctx) }()
	stmt := "CREATE DATABASE " + name
	if from != "" {
		stmt += " TEMPLATE " + from
	}
	if _, err := admin.Exec(ctx, stmt); err != nil {
		t.Fatalf("create database: %v", err)
	}
	t.Cleanup(func() {
		cleanCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), stopTimeout)
		defer cancel()
		conn, err := pgx.Connect(cleanCtx, i.url(""))
		if err != nil {
			t.Logf("connect to drop %s: %v", name, err)
			return
		}
		defer func() { _ = conn.Close(cleanCtx) }()
		if _, err := conn.Exec(cleanCtx, "DROP DATABASE IF EXISTS "+name+" WITH (FORCE)"); err != nil {
			t.Logf("drop %s: %v", name, err)
		}
	})
	return i.url(name)
}

func waitReady(ctx context.Context, url string) error {
	var last error
	for ctx.Err() == nil {
		conn, err := pgx.Connect(ctx, url)
		if err == nil {
			err = conn.Ping(ctx)
			_ = conn.Close(ctx)
			if err == nil {
				return nil
			}
		}
		last = err
		select {
		case <-ctx.Done():
		case <-time.After(500 * time.Millisecond):
		}
	}
	return fmt.Errorf("postgres did not become ready: %w", errors.Join(ctx.Err(), last))
}

// parsePort reads the host port from the answer of `compose port`, which is
// "127.0.0.1:49153" for one engine and "49153" for another.
func parsePort(out string) (int, error) {
	text := strings.TrimSpace(out)
	if i := strings.LastIndex(text, ":"); i >= 0 {
		text = text[i+1:]
	}
	port, err := strconv.Atoi(strings.TrimSpace(text))
	if err != nil || port < 1 || port > 65535 {
		return 0, fmt.Errorf("cannot read a port from %q", strings.TrimSpace(out))
	}
	return port, nil
}

// staleAfter is how old a left-over test project must be before it is removed:
// younger ones may belong to a test binary that runs right now.
const staleAfter = 30 * time.Minute

var projectOfContainer = regexp.MustCompile(`^(` + projectPrefix + `[0-9a-f]{8})[_-]`)

// removeStale stops the test projects an interrupted run left behind. It is
// best effort: a failure is not a failure of the test.
func removeStale(ctx context.Context, self *instance) {
	engine := self.compose[0]
	out, err := exec.CommandContext(ctx, engine, "ps", "-a", "--filter", "name="+projectPrefix, "--format", "{{.Names}}").Output() //nolint:gosec // The engine is the developer's own COMPOSE setting.
	if err != nil {
		return
	}
	done := map[string]bool{}
	for name := range strings.SplitSeq(string(out), "\n") {
		m := projectOfContainer.FindStringSubmatch(strings.TrimSpace(name))
		if m == nil || done[m[1]] || m[1] == self.project {
			continue
		}
		created, err := exec.CommandContext(ctx, engine, "inspect", "--format", "{{.Created}}", strings.TrimSpace(name)).Output() //nolint:gosec // See above.
		if err != nil {
			continue
		}
		if at, ok := parseTime(strings.TrimSpace(string(created))); ok && time.Since(at) > staleAfter {
			done[m[1]] = true
			old := *self
			old.project = m[1]
			old.stop(ctx)
		}
	}
}

func parseTime(s string) (time.Time, bool) {
	for _, layout := range []string{time.RFC3339Nano, "2006-01-02 15:04:05.999999999 -0700 MST"} {
		if t, err := time.Parse(layout, s); err == nil {
			return t, true
		}
	}
	// "... -0700 MST m=+0.1" keeps a monotonic suffix in some engines.
	if i := strings.Index(s, " m="); i > 0 {
		return parseTime(s[:i])
	}
	return time.Time{}, false
}

func repoRoot() (string, error) {
	dir, err := os.Getwd()
	if err != nil {
		return "", fmt.Errorf("get working directory: %w", err)
	}
	for {
		if _, err := os.Stat(filepath.Join(dir, "go.mod")); err == nil {
			return dir, nil
		}
		parent := filepath.Dir(dir)
		if parent == dir {
			return "", errors.New("go.mod not found above the test directory")
		}
		dir = parent
	}
}
