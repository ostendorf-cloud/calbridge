// Copyright 2026 Simon Ostendorf
// SPDX-License-Identifier: Elastic-2.0

// Package syncmetrics exports the sync engine's counts and timings as
// Prometheus metrics. It implements sync.Recorder, so internal/sync never
// imports Prometheus.
//
// Every label is a fixed enum. A label is never a user, a calendar, an
// event, an account, an address, a path or the text of an error.
package syncmetrics

import (
	"time"

	"github.com/prometheus/client_golang/prometheus"

	"github.com/ostendorf-cloud/govue/metrics"

	"github.com/ostendorf-cloud/calbridge/internal/provider"
)

// Metric names.
const (
	PassesName       = "calbridge_sync_passes_total"
	PassDurationName = "calbridge_sync_pass_duration_seconds"
	ChangesName      = "calbridge_sync_changes_total"
	ProviderErrName  = "calbridge_provider_errors_total"
)

// Label names. A test asserts the exported labels stay within this set.
const (
	LabelResult = "result"
	LabelAction = "action"
	LabelClass  = "class"
)

// Values of the result label.
const (
	ResultOK    = "ok"
	ResultError = "error"
)

// Values of the action label. The action none is never counted.
const (
	ActionCreate = "create"
	ActionUpdate = "update"
	ActionDelete = "delete"
)

// passBuckets suit a pass that reads two calendars per edge and runs up to
// the edge timeout.
var passBuckets = []float64{0.1, 0.5, 1, 2.5, 5, 10, 30, 60, 120, 300}

// Metrics is the set of sync metrics of one registry.
type Metrics struct {
	passes   *metrics.CounterVec
	duration prometheus.Histogram
	changes  *metrics.CounterVec
	errors   *metrics.CounterVec
}

// New registers the sync metrics into registry. A name already registered
// panics, like govue's own constructors do.
//
// The value other is not declared on a label: govue's vectors count any
// value outside the declared set as other, which is also how the class
// other is exported.
func New(registry prometheus.Registerer) *Metrics {
	m := &Metrics{
		passes: metrics.NewCounterVec(registry, PassesName,
			"Passes over the edges of one user, by result.",
			metrics.Label{Name: LabelResult, Values: []string{ResultOK, ResultError}}),
		duration: prometheus.NewHistogram(prometheus.HistogramOpts{
			Name:    PassDurationName,
			Help:    "Time one pass over the edges of one user took.",
			Buckets: passBuckets,
		}),
		changes: metrics.NewCounterVec(registry, ChangesName,
			"Changes applied to a target calendar, by action.",
			metrics.Label{Name: LabelAction, Values: []string{ActionCreate, ActionUpdate, ActionDelete}}),
		errors: metrics.NewCounterVec(registry, ProviderErrName,
			"Failed passes over an edge, by class of the error.",
			metrics.Label{Name: LabelClass, Values: []string{
				provider.ClassCredential, provider.ClassNetwork, provider.ClassData, provider.ClassConfig,
			}}),
	}
	registry.MustRegister(m.duration)

	return m
}

// Pass records one pass over a user's edges.
func (m *Metrics) Pass(ok bool, elapsed time.Duration) {
	result := ResultOK
	if !ok {
		result = ResultError
	}

	m.passes.Inc(result)
	m.duration.Observe(elapsed.Seconds())
}

// Change records one applied change.
func (m *Metrics) Change(action string) {
	switch action {
	case ActionCreate, ActionUpdate, ActionDelete:
		m.changes.Inc(action)
	}
	// Any other word, none included, is not a change and is not counted.
}

// ProviderError records one failed pass over an edge.
func (m *Metrics) ProviderError(class string) {
	m.errors.Inc(class)
}
