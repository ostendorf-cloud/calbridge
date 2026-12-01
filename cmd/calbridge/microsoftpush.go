// Copyright 2026 Simon Ostendorf
// SPDX-License-Identifier: Elastic-2.0

package main

import (
	"context"
	"errors"
	"fmt"
	"log/slog"

	"github.com/ostendorf-cloud/calbridge/internal/config"
	"github.com/ostendorf-cloud/calbridge/internal/httpapi"
	"github.com/ostendorf-cloud/calbridge/internal/mirror"
	"github.com/ostendorf-cloud/calbridge/internal/provider"
	"github.com/ostendorf-cloud/calbridge/internal/provider/microsoft"
)

var (
	_ mirror.Pusher             = (*microsoft.Watcher)(nil)
	_ httpapi.MicrosoftNotifier = (*microsoft.Watcher)(nil)
)

// microsoftWebhookAddress is where Graph delivers a subscription's
// notifications: the public base URL plus the route httpapi mounts.
// config.Load has already checked the base URL is HTTPS and ends in no
// slash.
func microsoftWebhookAddress(baseURL string) string {
	return baseURL + httpapi.MicrosoftWebhookPath
}

// microsoftPush is the one Watcher seen from each of its three users, the
// way googlePush is. Every field is nil while push is off, and Pusher and
// Notifier are interfaces set only from an enabled Watcher, so a nil
// pointer is never stored in either.
type microsoftPush struct {
	// Pusher is one entry of the service's pusher.
	Pusher mirror.Pusher
	// Notifier is httpapi.Deps.MicrosoftPush.
	Notifier httpapi.MicrosoftNotifier
	// Watcher renews the subscriptions.
	Watcher *microsoft.Watcher
}

// wireMicrosoftPush builds the Watcher once and hands it to everything
// that needs it. Without a connector or a public base URL there is no
// push, and the route stays unmounted. The sink wakes the reconcile loop
// and reads nothing from the notification, like Google's.
func wireMicrosoftPush(cfg config.Config, connector *microsoft.Connector, trigger func()) (microsoftPush, error) {
	if connector == nil || cfg.WebhookBaseURL == "" {
		return microsoftPush{}, nil
	}

	// The sink below wraps any trigger in a non nil function, so
	// NewWatcher cannot see a missing one. Refuse it here, before a first
	// notification would call a nil function.
	if trigger == nil {
		return microsoftPush{}, errors.New("calbridge: build microsoft push: a trigger is required")
	}

	watcher, err := microsoft.NewWatcher(connector, microsoftWebhookAddress(cfg.WebhookBaseURL),
		func(_, _ string) { trigger() })
	if err != nil {
		return microsoftPush{}, fmt.Errorf("calbridge: build microsoft push: %w", err)
	}

	return microsoftPush{Pusher: watcher, Notifier: watcher, Watcher: watcher}, nil
}

// renew keeps the subscriptions alive until ctx ends. A Watcher only
// renews a subscription it holds, so without this one would lapse after
// its lifetime and push would stop until the next restart. With push off
// it returns at once. A failure is logged without its error, which may
// carry provider text: the scheduled pass covers whatever a lapsed
// subscription would have announced.
func (p microsoftPush) renew(ctx context.Context, logger *slog.Logger) {
	if p.Watcher == nil {
		return
	}

	p.Watcher.Run(ctx, renewInterval, renewMargin, func(error) {
		logger.Warn("renew the microsoft push subscriptions failed, the scheduled pass covers it")
	})
}

// providerPusher picks the watcher by the provider of the credential, so
// one mirror.Pusher serves every provider with push and a subscription is
// opened and torn down by the watcher that holds it. A provider without
// an entry has no push in this deployment: the call does nothing, and the
// scheduled pass covers the calendar.
type providerPusher map[provider.ID]mirror.Pusher

var _ mirror.Pusher = providerPusher(nil)

// newPusher returns the pusher for the given entries. An entry with a nil
// pusher is left out, and without any entry the result is nil, so the
// service opens no channel at all.
func newPusher(entries map[provider.ID]mirror.Pusher) mirror.Pusher {
	pushers := providerPusher{}

	for id, pusher := range entries {
		if pusher != nil {
			pushers[id] = pusher
		}
	}

	if len(pushers) == 0 {
		return nil
	}

	return pushers
}

func (p providerPusher) Watch(ctx context.Context, cred provider.Credential, calendarID string) error {
	pusher, ok := p[cred.Provider()]
	if !ok {
		return nil
	}

	return pusher.Watch(ctx, cred, calendarID)
}

func (p providerPusher) Unwatch(ctx context.Context, cred provider.Credential, calendarID string) error {
	pusher, ok := p[cred.Provider()]
	if !ok {
		return nil
	}

	return pusher.Unwatch(ctx, cred, calendarID)
}
