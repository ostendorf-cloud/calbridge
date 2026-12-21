// SPDX-License-Identifier: Elastic-2.0

package push

import (
	"context"
	"log/slog"

	"github.com/ostendorf-cloud/calbridge/internal/metrics"
)

// Receiver handles a notification of the webhook: it verifies it and, when it is ours, asks the
// trigger for a pass. It never reports back why a notification was refused.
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
