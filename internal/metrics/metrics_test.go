// SPDX-License-Identifier: Elastic-2.0

package metrics_test

import (
	"strings"
	"testing"
	"time"

	"github.com/prometheus/client_golang/prometheus"
	"github.com/prometheus/client_golang/prometheus/testutil"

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
