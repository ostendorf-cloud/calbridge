// SPDX-License-Identifier: Elastic-2.0

package metrics

import "github.com/prometheus/client_golang/prometheus"

// The results of a notification.
const (
	PushAccepted    = "accepted"
	PushIgnored     = "ignored"
	PushDropped     = "dropped"
	PushRateLimited = "rate_limited"
)

// Push holds the metrics of the push notifications. The labels are the result of a notification,
// the operation on a channel (create, renew or stop) and its result, which is ok or a code. No label
// names a channel, a token, an organization or a calendar.
type Push struct {
	notifications *prometheus.CounterVec
	operations    *prometheus.CounterVec
}

// RegisterPush adds the metrics of the push notifications to the registry.
func RegisterPush(reg prometheus.Registerer) (*Push, error) {
	p := &Push{
		notifications: prometheus.NewCounterVec(prometheus.CounterOpts{
			Name: "calbridge_push_notifications_total",
			Help: "Push notifications by result: accepted, ignored, dropped or rate_limited.",
		}, []string{"result"}),
		operations: prometheus.NewCounterVec(prometheus.CounterOpts{
			Name: "calbridge_push_channel_operations_total",
			Help: "Calls that create, renew or stop a push channel by operation and result.",
		}, []string{"op", "result"}),
	}
	// Every result starts at zero, so a rate over it has a base.
	for _, r := range []string{PushAccepted, PushIgnored, PushDropped, PushRateLimited} {
		p.notifications.WithLabelValues(r)
	}
	if err := reg.Register(p.notifications); err != nil {
		return nil, err
	}
	if err := reg.Register(p.operations); err != nil {
		return nil, err
	}
	return p, nil
}

// ObserveNotification counts one notification. A nil Push does nothing.
func (p *Push) ObserveNotification(result string) {
	if p == nil {
		return
	}
	p.notifications.WithLabelValues(result).Inc()
}

// ObserveChannelOperation counts one call to create or stop a channel. A nil Push does nothing.
func (p *Push) ObserveChannelOperation(op, result string) {
	if p == nil {
		return
	}
	p.operations.WithLabelValues(op, result).Inc()
}
