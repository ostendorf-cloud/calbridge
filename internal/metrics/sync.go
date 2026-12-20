// SPDX-License-Identifier: Elastic-2.0

package metrics

import (
	"time"

	"github.com/prometheus/client_golang/prometheus"
)

// Sync holds the metrics of the poller. The labels are the provider and the result, which is
// ok, a code of the connector, credential_unreadable or error. No label names an organization,
// an account or a calendar.
type Sync struct {
	passes   *prometheus.CounterVec
	duration *prometheus.HistogramVec
}

// RegisterSync adds the metrics of the poller to the registry.
func RegisterSync(reg prometheus.Registerer) (*Sync, error) {
	s := &Sync{
		passes: prometheus.NewCounterVec(prometheus.CounterOpts{
			Name: "calbridge_sync_passes_total",
			Help: "Passes over one connected account by provider and result.",
		}, []string{"provider", "result"}),
		duration: prometheus.NewHistogramVec(prometheus.HistogramOpts{
			Name:    "calbridge_sync_pass_duration_seconds",
			Help:    "How long a pass over one connected account takes.",
			Buckets: []float64{0.1, 0.5, 1, 2, 5, 10, 30, 60, 120},
		}, []string{"provider"}),
	}
	if err := reg.Register(s.passes); err != nil {
		return nil, err
	}
	if err := reg.Register(s.duration); err != nil {
		return nil, err
	}
	return s, nil
}

// ObservePass counts one pass and records how long it took. A nil Sync does nothing.
func (s *Sync) ObservePass(provider, result string, d time.Duration) {
	if s == nil {
		return
	}
	s.passes.WithLabelValues(provider, result).Inc()
	s.duration.WithLabelValues(provider).Observe(d.Seconds())
}
