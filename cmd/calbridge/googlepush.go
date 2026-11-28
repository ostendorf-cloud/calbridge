// Copyright 2026 Simon Ostendorf
// SPDX-License-Identifier: Elastic-2.0

package main

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"time"

	"github.com/ostendorf-cloud/calbridge/internal/config"
	"github.com/ostendorf-cloud/calbridge/internal/httpapi"
	"github.com/ostendorf-cloud/calbridge/internal/mirror"
	"github.com/ostendorf-cloud/calbridge/internal/provider/google"
)

const (
	// renewInterval is how often the Watcher looks for channels near their
	// end. A look that finds none costs no request.
	renewInterval = 15 * time.Minute
	// renewMargin is how long before its end a channel is replaced. It is
	// several renewInterval, so one failed look does not lose a channel.
	renewMargin = time.Hour
)

var (
	_ mirror.Pusher        = (*google.Watcher)(nil)
	_ httpapi.PushNotifier = (*google.Watcher)(nil)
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

// googlePush is the one Watcher seen from each of its three users. All
// three are the same instance, because a Watcher keeps its channels in
// itself: the route that verifies a notification and the service that
// opens the channel must share them. Every field is nil while push is off,
// and Pusher and Notifier are interfaces set only from an enabled Watcher,
// so a nil pointer is never stored in either.
type googlePush struct {
	// Pusher is mirror.Options.Pusher.
	Pusher mirror.Pusher
	// Notifier is httpapi.Deps.GooglePush.
	Notifier httpapi.PushNotifier
	// Watcher renews the channels.
	Watcher *google.Watcher
}

// wireGooglePush builds the Watcher once and hands it to everything that
// needs it. Push off gives the zero value, which leaves both Deps fields
// nil and so mounts no route and opens no channel.
func wireGooglePush(cfg config.Config, connector *google.Connector, trigger func()) (googlePush, error) {
	watcher, enabled, err := newGooglePush(cfg, connector, trigger)
	if err != nil {
		return googlePush{}, err
	}

	if !enabled {
		return googlePush{}, nil
	}

	return googlePush{Pusher: watcher, Notifier: watcher, Watcher: watcher}, nil
}

// renew keeps the channels alive until ctx ends. A Watcher only renews a
// channel it holds, and Watch does nothing for one it holds, so without
// this a channel would lapse and push would stop until the next restart.
// With push off it returns at once. A failure is logged without its
// error, which may carry provider text: the scheduled pass covers whatever
// a lapsed channel would have announced.
func (p googlePush) renew(ctx context.Context, logger *slog.Logger) {
	if p.Watcher == nil {
		return
	}

	p.Watcher.Run(ctx, renewInterval, renewMargin, func(error) {
		logger.Warn("renew the google push channels failed, the scheduled pass covers it")
	})
}
