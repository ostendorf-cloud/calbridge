// Copyright 2026 Simon Ostendorf
// SPDX-License-Identifier: Elastic-2.0

package main

import (
	"testing"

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
