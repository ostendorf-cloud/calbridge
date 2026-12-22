// SPDX-License-Identifier: Elastic-2.0

package push

import (
	"context"
	"log/slog"

	"github.com/ostendorf-cloud/calbridge/internal/metrics"
)

// maxNotifications is how many notifications of one body of Microsoft are looked at.
const maxNotifications = 1000

// Receiver handles the notifications of the webhooks: it verifies each one and, when it is ours,
// asks the trigger for a pass. It never reports back why a notification was refused.
type Receiver struct {
	Channels *Channels
	Trigger  *Trigger
	Metrics  *metrics.Push
	Logger   *slog.Logger
}

func (r *Receiver) logger() *slog.Logger {
	if r.Logger != nil {
		return r.Logger
	}
	return slog.Default()
}

// Receive handles one notification of the state exists or not_exists. The log has the channel ID
// and the calendar, never the token.
func (r *Receiver) Receive(ctx context.Context, n Notification) {
	calendarID, _, ok, err := r.Channels.Verify(ctx, n)
	if err != nil {
		// Google would retry, and polling is the floor.
		r.logger().ErrorContext(ctx, "push notification could not be verified", "channel", n.ChannelID, "error", err)
		r.Metrics.ObserveNotification(metrics.PushIgnored)
		return
	}
	if !ok {
		r.logger().DebugContext(ctx, "push notification ignored", "channel", n.ChannelID)
		r.Metrics.ObserveNotification(metrics.PushIgnored)
		return
	}
	if !r.Trigger.Enqueue(calendarID) {
		r.logger().WarnContext(ctx, "push notification dropped, the queue is full", "channel", n.ChannelID, "calendar", calendarID)
		r.Metrics.ObserveNotification(metrics.PushDropped)
		return
	}
	r.Metrics.ObserveNotification(metrics.PushAccepted)
}

// ReceiveMicrosoft handles the notifications of one call of Microsoft. A verified one asks the
// trigger for a pass. reauthorizationRequired also makes the subscription due for renewal, and
// subscriptionRemoved deletes it, so the keeper makes a new one. Nothing a sender chose is logged.
func (r *Receiver) ReceiveMicrosoft(ctx context.Context, ns []Notification) {
	if len(ns) > maxNotifications {
		ns = ns[:maxNotifications]
	}
	seen := map[Notification]bool{}
	unique := make([]Notification, 0, len(ns))
	for _, n := range ns {
		if !seen[n] {
			seen[n] = true
			unique = append(unique, n)
		}
	}
	matches, err := r.Channels.VerifySubscriptions(ctx, unique)
	if err != nil {
		// Polling is the floor.
		r.logger().ErrorContext(ctx, "push notifications could not be verified", "error", err)
		matches = make([]Match, len(unique))
	}
	ignored := 0
	for i, m := range matches {
		if !m.OK {
			ignored++
			r.Metrics.ObserveNotification(metrics.PushIgnored)
			continue
		}
		var err error
		switch unique[i].State {
		case EventReauthorizationRequired:
			err = r.Channels.MarkDue(ctx, m)
		case EventSubscriptionRemoved:
			err = r.Channels.Remove(ctx, m)
		}
		if err != nil {
			r.logger().ErrorContext(ctx, "push lifecycle notification not applied", "channel", m.ChannelID, "error", err)
		}
		if !r.Trigger.Enqueue(m.CalendarID) {
			r.logger().WarnContext(ctx, "push notification dropped, the queue is full", "channel", m.ChannelID, "calendar", m.CalendarID)
			r.Metrics.ObserveNotification(metrics.PushDropped)
			continue
		}
		r.Metrics.ObserveNotification(metrics.PushAccepted)
	}
	if ignored > 0 {
		r.logger().DebugContext(ctx, "push notifications ignored", "count", ignored)
	}
}
