// SPDX-License-Identifier: Elastic-2.0

package metrics_test

import (
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/prometheus/client_golang/prometheus"
	"github.com/prometheus/client_golang/prometheus/testutil"

	"github.com/ostendorf-cloud/calbridge/internal/httpserver"
	"github.com/ostendorf-cloud/calbridge/internal/metrics"
)

func TestRegisterBuildInfo(t *testing.T) {
	t.Parallel()

	reg := prometheus.NewRegistry()
	if err := metrics.Register(reg, "1.2.3", "abc", nil); err != nil {
		t.Fatalf("Register: %v", err)
	}
	want := `
# HELP calbridge_build_info The build of the server. The value is always 1.
# TYPE calbridge_build_info gauge
calbridge_build_info{revision="abc",version="1.2.3"} 1
`
	if err := testutil.GatherAndCompare(reg, strings.NewReader(want), "calbridge_build_info"); err != nil {
		t.Error(err)
	}
	if err := metrics.Register(reg, "1.2.3", "abc", nil); err == nil {
		t.Error("a second Register on the same registry succeeded")
	}
}

func TestSyncMetrics(t *testing.T) {
	t.Parallel()

	reg := prometheus.NewRegistry()
	sync, err := metrics.RegisterSync(reg)
	if err != nil {
		t.Fatalf("RegisterSync: %v", err)
	}
	sync.ObservePass("google", "ok", 1500*time.Millisecond)
	sync.ObservePass("google", "ok", time.Second)
	sync.ObservePass("google", "reauthorize", time.Second)
	want := `
# HELP calbridge_sync_passes_total Passes over one connected account by provider and result.
# TYPE calbridge_sync_passes_total counter
calbridge_sync_passes_total{provider="google",result="ok"} 2
calbridge_sync_passes_total{provider="google",result="reauthorize"} 1
`
	if err := testutil.GatherAndCompare(reg, strings.NewReader(want), "calbridge_sync_passes_total"); err != nil {
		t.Error(err)
	}
	if n, err := testutil.GatherAndCount(reg, "calbridge_sync_pass_duration_seconds"); err != nil || n != 1 {
		t.Errorf("duration series = %d, %v", n, err)
	}
	var none *metrics.Sync
	none.ObservePass("google", "ok", time.Second) // does not panic
	if _, err := metrics.RegisterSync(reg); err == nil {
		t.Error("a second RegisterSync on the same registry succeeded")
	}
}

func TestCopiesMetrics(t *testing.T) {
	t.Parallel()

	reg := prometheus.NewRegistry()
	copies, err := metrics.RegisterCopies(reg)
	if err != nil {
		t.Fatalf("RegisterCopies: %v", err)
	}
	copies.ObserveWrite("google", "create", "ok")
	copies.ObserveWrite("google", "create", "ok")
	copies.ObserveWrite("microsoft", "delete", "forbidden")
	copies.ObserveRateLimited("google")
	want := `
# HELP calbridge_copy_writes_total Writes of copies to a target calendar by provider, operation and result.
# TYPE calbridge_copy_writes_total counter
calbridge_copy_writes_total{op="create",provider="google",result="ok"} 2
calbridge_copy_writes_total{op="delete",provider="microsoft",result="forbidden"} 1
# HELP calbridge_provider_rate_limited_total Answers of a provider that told the engine to slow down, by provider.
# TYPE calbridge_provider_rate_limited_total counter
calbridge_provider_rate_limited_total{provider="google"} 1
`
	if err := testutil.GatherAndCompare(reg, strings.NewReader(want),
		"calbridge_copy_writes_total", "calbridge_provider_rate_limited_total"); err != nil {
		t.Error(err)
	}
	var none *metrics.Copies
	none.ObserveWrite("google", "create", "ok") // does not panic
	none.ObserveRateLimited("google")
	if _, err := metrics.RegisterCopies(reg); err == nil {
		t.Error("a second RegisterCopies on the same registry succeeded")
	}
}

func TestPushMetrics(t *testing.T) {
	t.Parallel()

	reg := prometheus.NewRegistry()
	push, err := metrics.RegisterPush(reg)
	if err != nil {
		t.Fatalf("RegisterPush: %v", err)
	}
	push.ObserveNotification(metrics.PushIgnored)
	push.ObserveNotification(metrics.PushIgnored)
	push.ObserveNotification(metrics.PushAccepted)
	push.ObserveChannelOperation("create", "ok")
	push.ObserveChannelOperation("stop", "reauthorize")
	want := `
# HELP calbridge_push_notifications_total Push notifications by result: accepted, ignored, dropped or rate_limited.
# TYPE calbridge_push_notifications_total counter
calbridge_push_notifications_total{result="accepted"} 1
calbridge_push_notifications_total{result="dropped"} 0
calbridge_push_notifications_total{result="ignored"} 2
calbridge_push_notifications_total{result="rate_limited"} 0
`
	if err := testutil.GatherAndCompare(reg, strings.NewReader(want), "calbridge_push_notifications_total"); err != nil {
		t.Error(err)
	}
	if n, err := testutil.GatherAndCount(reg, "calbridge_push_channel_operations_total"); err != nil || n != 2 {
		t.Errorf("operation series = %d, %v", n, err)
	}
	var none *metrics.Push
	none.ObserveNotification(metrics.PushDropped) // does not panic
	none.ObserveChannelOperation("create", "ok")  // does not panic
}

func TestDocumentedMetrics(t *testing.T) {
	t.Parallel()

	m := httpserver.NewMetrics()
	reg := m.Registry()
	h, err := httpserver.New(httpserver.Options{
		Logger: slog.New(slog.DiscardHandler), Metrics: m, AllowedHosts: []string{"api.example.com"},
	})
	if err != nil {
		t.Fatal(err)
	}
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequestWithContext(t.Context(), http.MethodGet, "/healthz", nil))
	if rec.Code != http.StatusOK {
		t.Fatalf("GET /healthz returned %d, want 200", rec.Code)
	}

	// Collect pool statistics without opening a database connection.
	pool, err := pgxpool.New(t.Context(), "postgres://localhost/calbridge?pool_min_conns=0")
	if err != nil {
		t.Fatal(err)
	}
	defer pool.Close()
	if err := metrics.Register(reg, "dev", "unknown", pool); err != nil {
		t.Fatal(err)
	}
	sync, err := metrics.RegisterSync(reg)
	if err != nil {
		t.Fatal(err)
	}
	sync.ObservePass("google", "ok", time.Second)
	copies, err := metrics.RegisterCopies(reg)
	if err != nil {
		t.Fatal(err)
	}
	copies.ObserveWrite("google", "create", "ok")
	copies.ObserveRateLimited("google")
	push, err := metrics.RegisterPush(reg)
	if err != nil {
		t.Fatal(err)
	}
	push.ObserveNotification(metrics.PushAccepted)
	push.ObserveChannelOperation("create", "ok")

	families, err := reg.Gather()
	if err != nil {
		t.Fatal(err)
	}
	var want []string
	for _, family := range families {
		if strings.HasPrefix(family.GetName(), "calbridge_") {
			want = append(want, family.GetName())
		}
	}
	slices.Sort(want)
	docs, err := os.OpenRoot("../../docs")
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = docs.Close() }()
	for _, locale := range []string{"", "de"} {
		path := filepath.Join(locale, "05.operations", "2.ports-and-endpoints.md")
		page, err := docs.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		var got []string
		for line := range strings.Lines(string(page)) {
			if row, ok := strings.CutPrefix(line, "| `calbridge_"); ok {
				name, _, _ := strings.Cut(row, "`")
				got = append(got, "calbridge_"+name)
			}
		}
		slices.Sort(got)
		if !slices.Equal(got, want) {
			t.Errorf("%s documents %v, registered %v", path, got, want)
		}
	}
}
