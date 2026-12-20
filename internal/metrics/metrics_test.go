// SPDX-License-Identifier: Elastic-2.0

package metrics_test

import (
	"strings"
	"testing"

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
