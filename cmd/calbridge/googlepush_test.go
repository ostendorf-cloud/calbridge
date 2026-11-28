// Copyright 2026 Simon Ostendorf
// SPDX-License-Identifier: Elastic-2.0

package main

import (
	"context"
	"log/slog"
	"testing"
	"time"

	"github.com/ostendorf-cloud/calbridge/internal/config"
	"github.com/ostendorf-cloud/calbridge/internal/httpapi"
	"github.com/ostendorf-cloud/calbridge/internal/provider/google"
)

func TestWebhookAddress_IsTheBaseURLPlusTheRoute(t *testing.T) {
	t.Parallel()

	got := webhookAddress("https://calbridge.example.org")
	want := "https://calbridge.example.org" + httpapi.GoogleWebhookPath

	if got != want {
		t.Errorf("webhookAddress() = %q, want %q", got, want)
	}
}

func TestPushSink_TriggersOnceWhateverTheNotificationNames(t *testing.T) {
	t.Parallel()

	calls := 0
	sink := pushSink(func() { calls++ })

	sink("connection-1", "calendar-1")
	sink("", "")

	if calls != 2 {
		t.Errorf("trigger calls = %d, want 1 per notification", calls)
	}
}

func TestNewGooglePush(t *testing.T) {
	t.Parallel()

	withURL := config.Config{WebhookBaseURL: "https://calbridge.example.org"}

	t.Run("builds a watcher when the connector and the base URL exist", func(t *testing.T) {
		t.Parallel()

		watcher, enabled, err := newGooglePush(withURL, google.New(), func() {})
		if err != nil {
			t.Fatalf("newGooglePush() error = %v", err)
		}
		if !enabled || watcher == nil {
			t.Fatalf("newGooglePush() = (%v, %v), want a watcher", watcher, enabled)
		}
	})

	t.Run("is off without a base URL", func(t *testing.T) {
		t.Parallel()

		watcher, enabled, err := newGooglePush(config.Config{}, google.New(), func() {})
		if err != nil {
			t.Fatalf("newGooglePush() error = %v", err)
		}
		if enabled || watcher != nil {
			t.Errorf("newGooglePush() = (%v, %v), want none without WEBHOOK_BASE_URL", watcher, enabled)
		}
	})

	t.Run("is off without a connector", func(t *testing.T) {
		t.Parallel()

		watcher, enabled, err := newGooglePush(withURL, nil, func() {})
		if err != nil {
			t.Fatalf("newGooglePush() error = %v", err)
		}
		if enabled || watcher != nil {
			t.Errorf("newGooglePush() = (%v, %v), want none without a connector", watcher, enabled)
		}
	})

	t.Run("refuses a plain HTTP base URL even if config let it through", func(t *testing.T) {
		t.Parallel()

		_, enabled, err := newGooglePush(config.Config{WebhookBaseURL: "http://calbridge.example.org"}, google.New(), func() {})
		if err == nil || enabled {
			t.Errorf("newGooglePush() = (_, %v, %v), want an error for an insecure address", enabled, err)
		}
	})

	t.Run("refuses a missing trigger", func(t *testing.T) {
		t.Parallel()

		// pushSink wraps a nil trigger in a non nil sink, so NewWatcher
		// accepts it and the first notification would panic.
		_, enabled, err := newGooglePush(withURL, google.New(), nil)
		if err == nil || enabled {
			t.Errorf("newGooglePush() = (_, %v, %v), want an error for a nil trigger", enabled, err)
		}
	})
}

func TestWireGooglePush(t *testing.T) {
	t.Parallel()

	withURL := config.Config{WebhookBaseURL: "https://calbridge.example.org"}

	t.Run("enabled hands one watcher to the route, the service and the renewal", func(t *testing.T) {
		t.Parallel()

		push, err := wireGooglePush(withURL, google.New(), func() {})
		if err != nil {
			t.Fatalf("wireGooglePush() error = %v", err)
		}

		if push.Pusher == nil || push.Notifier == nil || push.Watcher == nil {
			t.Fatalf("wireGooglePush() = %+v, want all three set", push)
		}

		// One instance, because a Watcher keeps its channels in itself.
		if any(push.Pusher) != any(push.Watcher) || any(push.Notifier) != any(push.Watcher) {
			t.Error("Pusher, Notifier and Watcher are not the same instance")
		}
	})

	disabled := []struct {
		name      string
		cfg       config.Config
		connector *google.Connector
	}{
		{"without a base URL", config.Config{}, google.New()},
		{"without a connector", withURL, nil},
		{"without either", config.Config{}, nil},
	}

	for _, tc := range disabled {
		t.Run("disabled leaves every dependency nil "+tc.name, func(t *testing.T) {
			t.Parallel()

			push, err := wireGooglePush(tc.cfg, tc.connector, func() {})
			if err != nil {
				t.Fatalf("wireGooglePush() error = %v", err)
			}

			// Compared as interfaces, which is what the route and the
			// service see: a typed nil pointer inside one would not be nil.
			if push.Pusher != nil || push.Notifier != nil || push.Watcher != nil {
				t.Errorf("wireGooglePush() = %+v, want none while push is off", push)
			}
		})
	}

	t.Run("returns the build error and no dependency", func(t *testing.T) {
		t.Parallel()

		push, err := wireGooglePush(config.Config{WebhookBaseURL: "http://calbridge.example.org"}, google.New(), func() {})
		if err == nil {
			t.Fatal("wireGooglePush() error = nil, want an error for an insecure address")
		}

		if push.Pusher != nil || push.Notifier != nil || push.Watcher != nil {
			t.Errorf("wireGooglePush() = %+v, want none on error", push)
		}
	})
}

func TestGooglePush_Renew(t *testing.T) {
	t.Parallel()

	logger := slog.New(slog.DiscardHandler)

	t.Run("returns at once while push is off", func(t *testing.T) {
		t.Parallel()

		done := make(chan struct{})

		go func() {
			defer close(done)

			googlePush{}.renew(context.Background(), logger)
		}()

		select {
		case <-done:
		case <-time.After(5 * time.Second):
			t.Fatal("renew() kept running with push off")
		}
	})

	t.Run("runs until the context ends while push is on", func(t *testing.T) {
		t.Parallel()

		push, err := wireGooglePush(
			config.Config{WebhookBaseURL: "https://calbridge.example.org"}, google.New(), func() {},
		)
		if err != nil {
			t.Fatalf("wireGooglePush() error = %v", err)
		}

		ctx, cancel := context.WithCancel(context.Background())
		done := make(chan struct{})

		go func() {
			defer close(done)

			push.renew(ctx, logger)
		}()

		select {
		case <-done:
			cancel()
			t.Fatal("renew() returned before its context ended")
		case <-time.After(100 * time.Millisecond):
		}

		cancel()

		select {
		case <-done:
		case <-time.After(5 * time.Second):
			t.Fatal("renew() did not stop with its context")
		}
	})
}
