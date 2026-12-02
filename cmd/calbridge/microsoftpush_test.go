// Copyright 2026 Simon Ostendorf
// SPDX-License-Identifier: Elastic-2.0

package main

import (
	"context"
	"errors"
	"log/slog"
	"testing"
	"time"

	"github.com/ostendorf-cloud/calbridge/internal/config"
	"github.com/ostendorf-cloud/calbridge/internal/httpapi"
	"github.com/ostendorf-cloud/calbridge/internal/mirror"
	"github.com/ostendorf-cloud/calbridge/internal/provider"
	"github.com/ostendorf-cloud/calbridge/internal/provider/google"
	"github.com/ostendorf-cloud/calbridge/internal/provider/microsoft"
)

func TestMicrosoftWebhookAddress_IsTheBaseURLPlusTheRoute(t *testing.T) {
	t.Parallel()

	got := microsoftWebhookAddress("https://calbridge.example.org")
	want := "https://calbridge.example.org" + httpapi.MicrosoftWebhookPath

	if got != want {
		t.Errorf("microsoftWebhookAddress() = %q, want %q", got, want)
	}
}

func TestWireMicrosoftPush(t *testing.T) {
	t.Parallel()

	withURL := config.Config{WebhookBaseURL: "https://calbridge.example.org"}

	t.Run("enabled hands one watcher to the route, the service and the renewal", func(t *testing.T) {
		t.Parallel()

		push, err := wireMicrosoftPush(withURL, microsoft.New(), func() {})
		if err != nil {
			t.Fatalf("wireMicrosoftPush() error = %v", err)
		}

		if push.Pusher == nil || push.Notifier == nil || push.Watcher == nil {
			t.Fatalf("wireMicrosoftPush() = %+v, want all three set", push)
		}

		if any(push.Pusher) != any(push.Watcher) || any(push.Notifier) != any(push.Watcher) {
			t.Error("Pusher, Notifier and Watcher are not the same instance")
		}
	})

	disabled := []struct {
		name      string
		cfg       config.Config
		connector *microsoft.Connector
	}{
		{"without a base URL", config.Config{}, microsoft.New()},
		{"without a connector", withURL, nil},
		{"without either", config.Config{}, nil},
	}

	for _, tc := range disabled {
		t.Run("disabled leaves every dependency nil "+tc.name, func(t *testing.T) {
			t.Parallel()

			push, err := wireMicrosoftPush(tc.cfg, tc.connector, func() {})
			if err != nil {
				t.Fatalf("wireMicrosoftPush() error = %v", err)
			}

			if push.Pusher != nil || push.Notifier != nil || push.Watcher != nil {
				t.Errorf("wireMicrosoftPush() = %+v, want none while push is off", push)
			}
		})
	}

	t.Run("refuses a plain HTTP base URL and returns no dependency", func(t *testing.T) {
		t.Parallel()

		push, err := wireMicrosoftPush(
			config.Config{WebhookBaseURL: "http://calbridge.example.org"}, microsoft.New(), func() {})
		if err == nil {
			t.Fatal("wireMicrosoftPush() error = nil, want an error for an insecure address")
		}

		if push.Pusher != nil || push.Notifier != nil || push.Watcher != nil {
			t.Errorf("wireMicrosoftPush() = %+v, want none on error", push)
		}
	})

	t.Run("refuses a missing trigger", func(t *testing.T) {
		t.Parallel()

		push, err := wireMicrosoftPush(withURL, microsoft.New(), nil)
		if err == nil || push.Watcher != nil {
			t.Errorf("wireMicrosoftPush() = (%+v, %v), want an error for a nil trigger", push, err)
		}
	})

	t.Run("a notification for an unknown subscription wakes nothing", func(t *testing.T) {
		t.Parallel()

		calls := 0

		push, err := wireMicrosoftPush(withURL, microsoft.New(), func() { calls++ })
		if err != nil {
			t.Fatalf("wireMicrosoftPush() error = %v", err)
		}

		// No subscription is held, so the watcher refuses the
		// notification and does not call the sink.
		if err := push.Notifier.Notify("unknown", "state"); !errors.Is(err, microsoft.ErrUnknownSubscription) {
			t.Fatalf("Notify() error = %v, want ErrUnknownSubscription", err)
		}

		if calls != 0 {
			t.Errorf("trigger ran %d times for a notification nobody asked for, want none", calls)
		}
	})
}

func TestMicrosoftPush_Renew(t *testing.T) {
	t.Parallel()

	logger := slog.New(slog.DiscardHandler)

	t.Run("returns at once while push is off", func(t *testing.T) {
		t.Parallel()

		done := make(chan struct{})

		go func() {
			defer close(done)

			microsoftPush{}.renew(context.Background(), logger)
		}()

		select {
		case <-done:
		case <-time.After(5 * time.Second):
			t.Fatal("renew() kept running with push off")
		}
	})

	t.Run("runs until the context ends while push is on", func(t *testing.T) {
		t.Parallel()

		push, err := wireMicrosoftPush(
			config.Config{WebhookBaseURL: "https://calbridge.example.org"}, microsoft.New(), func() {})
		if err != nil {
			t.Fatalf("wireMicrosoftPush() error = %v", err)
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

// recordingPusher notes the calls it receives.
type recordingPusher struct {
	watched   []string
	unwatched []string
	err       error
}

func (r *recordingPusher) Watch(_ context.Context, _ provider.Credential, calendarID string) error {
	r.watched = append(r.watched, calendarID)

	return r.err
}

func (r *recordingPusher) Unwatch(_ context.Context, _ provider.Credential, calendarID string) error {
	r.unwatched = append(r.unwatched, calendarID)

	return r.err
}

// providerCredential is a credential of a chosen provider.
type providerCredential struct{ id provider.ID }

func (c providerCredential) Provider() provider.ID { return c.id }

func (providerCredential) Connection() string { return "a-connection" }

func TestProviderPusher(t *testing.T) {
	t.Parallel()

	ctx := context.Background()

	t.Run("each provider's calls reach its own watcher", func(t *testing.T) {
		t.Parallel()

		g, m := &recordingPusher{}, &recordingPusher{}
		pusher := newPusher(map[provider.ID]mirror.Pusher{google.ID: g, microsoft.ID: m})

		if err := pusher.Watch(ctx, providerCredential{google.ID}, "g-cal"); err != nil {
			t.Fatalf("Watch() error = %v", err)
		}

		if err := pusher.Watch(ctx, providerCredential{microsoft.ID}, "m-cal"); err != nil {
			t.Fatalf("Watch() error = %v", err)
		}

		if err := pusher.Unwatch(ctx, providerCredential{microsoft.ID}, "m-cal"); err != nil {
			t.Fatalf("Unwatch() error = %v", err)
		}

		if len(g.watched) != 1 || g.watched[0] != "g-cal" || len(g.unwatched) != 0 {
			t.Errorf("google saw watch %v and unwatch %v, want one watch of its own calendar", g.watched, g.unwatched)
		}

		if len(m.watched) != 1 || m.watched[0] != "m-cal" || len(m.unwatched) != 1 || m.unwatched[0] != "m-cal" {
			t.Errorf("microsoft saw watch %v and unwatch %v, want one of each", m.watched, m.unwatched)
		}
	})

	t.Run("a failure is the watcher's own error", func(t *testing.T) {
		t.Parallel()

		boom := errors.New("watch failed")
		pusher := newPusher(map[provider.ID]mirror.Pusher{microsoft.ID: &recordingPusher{err: boom}})

		if err := pusher.Watch(ctx, providerCredential{microsoft.ID}, "m-cal"); !errors.Is(err, boom) {
			t.Errorf("Watch() error = %v, want the watcher's error", err)
		}
	})

	t.Run("a provider without push is a no-op", func(t *testing.T) {
		t.Parallel()

		m := &recordingPusher{}
		pusher := newPusher(map[provider.ID]mirror.Pusher{microsoft.ID: m, google.ID: nil})

		if err := pusher.Watch(ctx, providerCredential{google.ID}, "g-cal"); err != nil {
			t.Errorf("Watch() error = %v, want none for a provider without push", err)
		}

		if err := pusher.Unwatch(ctx, providerCredential{google.ID}, "g-cal"); err != nil {
			t.Errorf("Unwatch() error = %v, want none for a provider without push", err)
		}

		if len(m.watched) != 0 || len(m.unwatched) != 0 {
			t.Errorf("microsoft saw %v and %v for a Google credential", m.watched, m.unwatched)
		}
	})

	t.Run("no watcher at all leaves no pusher", func(t *testing.T) {
		t.Parallel()

		if got := newPusher(map[provider.ID]mirror.Pusher{google.ID: nil, microsoft.ID: nil}); got != nil {
			t.Errorf("newPusher() = %v, want nil so the service opens no channel", got)
		}
	})
}
