// Copyright 2026 Simon Ostendorf
// SPDX-License-Identifier: Elastic-2.0

package syncmetrics_test

import (
	"testing"
	"time"

	"github.com/prometheus/client_golang/prometheus"

	"github.com/ostendorf-cloud/calbridge/internal/provider"
	"github.com/ostendorf-cloud/calbridge/internal/syncmetrics"
)

// series gathers the registry into name -> label name -> label value ->
// sample count (a counter's value, a histogram's observations).
func series(t *testing.T, registry *prometheus.Registry) map[string]map[string]map[string]float64 {
	t.Helper()

	families, err := registry.Gather()
	if err != nil {
		t.Fatalf("gather: %v", err)
	}

	out := map[string]map[string]map[string]float64{}
	for _, family := range families {
		byLabel := map[string]map[string]float64{}
		for _, metric := range family.GetMetric() {
			value := metric.GetCounter().GetValue()
			if histogram := metric.GetHistogram(); histogram != nil {
				value = float64(histogram.GetSampleCount())
			}

			if len(metric.GetLabel()) == 0 {
				byLabel[""] = map[string]float64{"": value}
			}
			for _, label := range metric.GetLabel() {
				if byLabel[label.GetName()] == nil {
					byLabel[label.GetName()] = map[string]float64{}
				}
				byLabel[label.GetName()][label.GetValue()] += value
			}
		}
		out[family.GetName()] = byLabel
	}

	return out
}

// exercise records every label value the metrics declare, plus values that
// must not become a series of their own.
func exercise(m *syncmetrics.Metrics) {
	m.Pass(true, time.Second)
	m.Pass(false, 2*time.Second)

	for _, action := range []string{
		syncmetrics.ActionCreate, syncmetrics.ActionUpdate, syncmetrics.ActionDelete, "none",
	} {
		m.Change(action)
	}

	for _, class := range []string{
		provider.ClassCredential, provider.ClassNetwork, provider.ClassData,
		provider.ClassConfig, provider.ClassOther, "a user@example.com address",
	} {
		m.ProviderError(class)
	}
}

func TestMetrics_exportsEveryDeclaredValue(t *testing.T) {
	t.Parallel()

	registry := prometheus.NewRegistry()
	exercise(syncmetrics.New(registry))
	got := series(t, registry)

	tests := []struct {
		name   string
		metric string
		label  string
		want   map[string]float64
	}{
		{
			name:   "pass results",
			metric: syncmetrics.PassesName,
			label:  syncmetrics.LabelResult,
			want:   map[string]float64{syncmetrics.ResultOK: 1, syncmetrics.ResultError: 1},
		},
		{
			name:   "change actions without none",
			metric: syncmetrics.ChangesName,
			label:  syncmetrics.LabelAction,
			want: map[string]float64{
				syncmetrics.ActionCreate: 1, syncmetrics.ActionUpdate: 1, syncmetrics.ActionDelete: 1,
			},
		},
		{
			name:   "provider error classes, free text folded into other",
			metric: syncmetrics.ProviderErrName,
			label:  syncmetrics.LabelClass,
			want: map[string]float64{
				provider.ClassCredential: 1, provider.ClassNetwork: 1, provider.ClassData: 1,
				provider.ClassConfig: 1, provider.ClassOther: 2,
			},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			values := got[tt.metric][tt.label]
			if len(values) != len(tt.want) {
				t.Errorf("%s values: got %v, want %v", tt.label, values, tt.want)
			}
			for value, want := range tt.want {
				if values[value] != want {
					t.Errorf("%s{%s=%q} = %v, want %v", tt.metric, tt.label, value, values[value], want)
				}
			}
		})
	}

	t.Run("pass duration without a label", func(t *testing.T) {
		t.Parallel()

		byLabel, ok := got[syncmetrics.PassDurationName]
		if !ok {
			t.Fatalf("%s is not exported", syncmetrics.PassDurationName)
		}
		if len(byLabel) != 1 || byLabel[""][""] != 2 {
			t.Errorf("%s: got %v, want two observations and no label", syncmetrics.PassDurationName, byLabel)
		}
	})
}

func TestMetrics_labelNamesStayWithinTheEnum(t *testing.T) {
	t.Parallel()

	allowed := map[string]bool{
		syncmetrics.LabelResult: true,
		syncmetrics.LabelAction: true,
		syncmetrics.LabelClass:  true,
	}

	registry := prometheus.NewRegistry()
	exercise(syncmetrics.New(registry))

	families, err := registry.Gather()
	if err != nil {
		t.Fatalf("gather: %v", err)
	}
	if len(families) != 4 {
		t.Errorf("metric families: got %d, want 4", len(families))
	}

	for _, family := range families {
		for _, metric := range family.GetMetric() {
			for _, label := range metric.GetLabel() {
				if !allowed[label.GetName()] {
					t.Errorf("%s exports label %q, outside the enum names", family.GetName(), label.GetName())
				}
			}
		}
	}
}

func TestNew_registersOncePerRegistry(t *testing.T) {
	t.Parallel()

	registry := prometheus.NewRegistry()
	syncmetrics.New(registry)

	defer func() {
		if recover() == nil {
			t.Error("a second New on one registry did not panic")
		}
	}()

	syncmetrics.New(registry)
}
