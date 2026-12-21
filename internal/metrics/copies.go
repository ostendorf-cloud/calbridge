// SPDX-License-Identifier: Elastic-2.0

package metrics

import "github.com/prometheus/client_golang/prometheus"

// Copies holds the metrics of the sync engine that writes copies. The labels are the provider,
// the operation (create, update or delete) and the result, which is ok or a code. No label
// names an organization, an account, a calendar or an event.
type Copies struct {
	writes      *prometheus.CounterVec
	rateLimited *prometheus.CounterVec
}

// RegisterCopies adds the metrics of the copies to the registry.
func RegisterCopies(reg prometheus.Registerer) (*Copies, error) {
	c := &Copies{
		writes: prometheus.NewCounterVec(prometheus.CounterOpts{
			Name: "calbridge_copy_writes_total",
			Help: "Writes of copies to a target calendar by provider, operation and result.",
		}, []string{"provider", "op", "result"}),
		rateLimited: prometheus.NewCounterVec(prometheus.CounterOpts{
			Name: "calbridge_provider_rate_limited_total",
			Help: "Answers of a provider that told the engine to slow down, by provider.",
		}, []string{"provider"}),
	}
	if err := reg.Register(c.writes); err != nil {
		return nil, err
	}
	if err := reg.Register(c.rateLimited); err != nil {
		return nil, err
	}
	return c, nil
}

// ObserveWrite counts one write. A nil Copies does nothing.
func (c *Copies) ObserveWrite(provider, op, result string) {
	if c == nil {
		return
	}
	c.writes.WithLabelValues(provider, op, result).Inc()
}

// ObserveRateLimited counts one rate limit answer. A nil Copies does nothing.
func (c *Copies) ObserveRateLimited(provider string) {
	if c == nil {
		return
	}
	c.rateLimited.WithLabelValues(provider).Inc()
}
