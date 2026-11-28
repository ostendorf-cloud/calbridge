// Copyright 2026 Simon Ostendorf
// SPDX-License-Identifier: Elastic-2.0

package main

import (
	"errors"
	"fmt"

	"github.com/ostendorf-cloud/calbridge/internal/config"
	"github.com/ostendorf-cloud/calbridge/internal/httpapi"
	"github.com/ostendorf-cloud/calbridge/internal/provider/google"
)

// webhookAddress is where Google delivers a channel's notifications: the
// public base URL plus the route httpapi mounts. config.Load has already
// checked the base URL is HTTPS and ends in no slash.
func webhookAddress(baseURL string) string {
	return baseURL + httpapi.GoogleWebhookPath
}

// pushSink is the Watcher's sink. A notification names a connection and a
// calendar, and this sink reads neither: it asks for one more full pass
// and the pass reads everything. trigger never blocks, which is what the
// Watcher requires of its sink.
func pushSink(trigger func()) google.Sink {
	return func(_, _ string) {
		trigger()
	}
}

// newGooglePush builds the push dependency httpapi mounts the webhook
// for. The bool says whether there is one: without a connector or a
// public base URL a deployment has no Google push, and the route stays
// unmounted. A separate flag, rather than a nil Watcher, keeps a nil
// pointer from being stored in the httpapi.PushNotifier interface, where
// it would compare unequal to nil and mount the route anyway.
func newGooglePush(cfg config.Config, connector *google.Connector, trigger func()) (*google.Watcher, bool, error) {
	if connector == nil || cfg.WebhookBaseURL == "" {
		return nil, false, nil
	}

	// pushSink wraps any trigger in a non nil sink, so NewWatcher cannot
	// see a missing one. Refuse it here, before a first notification
	// would call a nil function.
	if trigger == nil {
		return nil, false, errors.New("calbridge: build google push: a trigger is required")
	}

	watcher, err := google.NewWatcher(connector, webhookAddress(cfg.WebhookBaseURL), pushSink(trigger))
	if err != nil {
		return nil, false, fmt.Errorf("calbridge: build google push: %w", err)
	}

	return watcher, true, nil
}
