// Copyright 2026 Simon Ostendorf
// SPDX-License-Identifier: Elastic-2.0

package sync_test

import (
	"context"
	"slices"
	"sync"
	"testing"
	"time"

	"github.com/ostendorf-cloud/calbridge/internal/provider"
)

// fakeRecorder writes down what the engine reports.
type fakeRecorder struct {
	mu      sync.Mutex
	passes  []bool
	changes []string
	classes []string
}

func (r *fakeRecorder) Pass(ok bool, _ time.Duration) {
	r.mu.Lock()
	defer r.mu.Unlock()

	r.passes = append(r.passes, ok)
}

func (r *fakeRecorder) Change(action string) {
	r.mu.Lock()
	defer r.mu.Unlock()

	r.changes = append(r.changes, action)
}

func (r *fakeRecorder) ProviderError(class string) {
	r.mu.Lock()
	defer r.mu.Unlock()

	r.classes = append(r.classes, class)
}

func TestEngine_Run_recordsChangesAndPasses(t *testing.T) {
	t.Parallel()

	rec := &fakeRecorder{}
	h := newHarness(t, setup{recorder: rec})
	ctx := context.Background()

	stored := h.put(meeting("Jour fixe", 4, 9))

	if _, err := h.engine.Run(ctx, h.user); err != nil {
		t.Fatalf("first Run() error = %v", err)
	}
	if want := []string{"create"}; !slices.Equal(rec.changes, want) {
		t.Fatalf("changes after the first pass: got %v, want %v", rec.changes, want)
	}

	// Nothing changed, so the pass writes nothing and counts no change.
	if _, err := h.engine.Run(ctx, h.user); err != nil {
		t.Fatalf("second Run() error = %v", err)
	}
	if want := []string{"create"}; !slices.Equal(rec.changes, want) {
		t.Fatalf("changes after an unchanged pass: got %v, want %v", rec.changes, want)
	}

	edited := stored
	edited.Summary = "Jour fixe, moved"
	h.replace(edited)

	if _, err := h.engine.Run(ctx, h.user); err != nil {
		t.Fatalf("third Run() error = %v", err)
	}

	if err := h.source.DeleteEvent(ctx, testCredential(), h.sourceCal, stored.ID); err != nil {
		t.Fatalf("delete the source event: %v", err)
	}
	if _, err := h.engine.Run(ctx, h.user); err != nil {
		t.Fatalf("fourth Run() error = %v", err)
	}

	if want := []string{"create", "update", "delete"}; !slices.Equal(rec.changes, want) {
		t.Errorf("changes: got %v, want %v", rec.changes, want)
	}
	if want := []bool{true, true, true, true}; !slices.Equal(rec.passes, want) {
		t.Errorf("passes: got %v, want %v", rec.passes, want)
	}
	if len(rec.classes) != 0 {
		t.Errorf("provider errors on clean passes: got %v, want none", rec.classes)
	}
}

func TestEngine_Run_recordsAFailedPassByClass(t *testing.T) {
	t.Parallel()

	rec := &fakeRecorder{}
	h := newHarness(t, setup{recorder: rec})
	h.put(meeting("Jour fixe", 4, 9))
	h.target.RejectWritesAfter(0)

	if _, err := h.engine.Run(context.Background(), h.user); err == nil {
		t.Fatal("Run() error = nil, want a refused credential")
	}

	if want := []bool{false}; !slices.Equal(rec.passes, want) {
		t.Errorf("passes: got %v, want %v", rec.passes, want)
	}
	if want := []string{provider.ClassCredential}; !slices.Equal(rec.classes, want) {
		t.Errorf("provider error classes: got %v, want %v", rec.classes, want)
	}
}

func TestEngine_Apply_recordsTheChangeItWrites(t *testing.T) {
	t.Parallel()

	rec := &fakeRecorder{}
	h := newHarness(t, setup{recorder: rec})

	h.apply(h.put(meeting("Jour fixe", 4, 9)))

	if want := []string{"create"}; !slices.Equal(rec.changes, want) {
		t.Errorf("changes: got %v, want %v", rec.changes, want)
	}
}
