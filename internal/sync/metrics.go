// Copyright 2026 Simon Ostendorf
// SPDX-License-Identifier: Elastic-2.0

package sync

import (
	"time"

	"github.com/ostendorf-cloud/calbridge/internal/provider"
)

// Recorder receives what the engine did, for a metrics backend. The engine
// names no backend. Every argument is a fixed word or a number, never an
// identifier or the text of an error, so a Recorder can use it as a label.
type Recorder interface {
	// Pass records one pass over a user's edges: whether it returned no
	// error, and how long it took.
	Pass(ok bool, elapsed time.Duration)
	// Change records one applied change. action is "create", "update" or
	// "delete". An operation that wrote nothing is never recorded.
	Change(action string)
	// ProviderError records one failed pass over an edge, by the class
	// provider.Class names.
	ProviderError(class string)
}

// discardRecorder is the Recorder where Options names none.
type discardRecorder struct{}

// Pass discards the pass.
func (discardRecorder) Pass(bool, time.Duration) {}

// Change discards the change.
func (discardRecorder) Change(string) {}

// ProviderError discards the error.
func (discardRecorder) ProviderError(string) {}

// countChanges records every operation of the report that wrote something.
func (e *Engine) countChanges(report Report) {
	for _, op := range report.Operations {
		if op.Action == ActionNone {
			continue
		}

		e.rec.Change(op.Action.String())
	}
}

// countFailure records the failure of one edge's pass by class.
func (e *Engine) countFailure(err error) {
	if err != nil {
		e.rec.ProviderError(provider.Class(err))
	}
}
