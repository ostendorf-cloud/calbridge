// SPDX-License-Identifier: Elastic-2.0

// Package metrics holds the metrics of the server that are not about HTTP:
// the build and the connection pool of the database. The sync metrics join
// them with the poller.
//
// No label carries an account, an organization or an address.
package metrics

import (
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/prometheus/client_golang/prometheus"
)

// Register adds the build information and, when pool is not nil, the
// statistics of the pool to the registry.
func Register(reg prometheus.Registerer, version, revision string, pool *pgxpool.Pool) error {
	info := prometheus.NewGauge(prometheus.GaugeOpts{
		Name:        "calbridge_build_info",
		Help:        "The build of the server. The value is always 1.",
		ConstLabels: prometheus.Labels{"version": version, "revision": revision},
	})
	info.Set(1)
	if err := reg.Register(info); err != nil {
		return err
	}
	if pool == nil {
		return nil
	}
	return reg.Register(&poolCollector{pool: pool})
}

type poolCollector struct {
	pool *pgxpool.Pool
}

var (
	connsDesc = prometheus.NewDesc("calbridge_db_connections",
		"Connections of the database pool by state.", []string{"state"}, nil)
	maxConnsDesc = prometheus.NewDesc("calbridge_db_connections_max",
		"The most connections the database pool opens.", nil, nil)
	acquiresDesc = prometheus.NewDesc("calbridge_db_acquires_total",
		"Connections taken from the database pool.", nil, nil)
)

// Describe implements prometheus.Collector.
func (*poolCollector) Describe(ch chan<- *prometheus.Desc) {
	ch <- connsDesc
	ch <- maxConnsDesc
	ch <- acquiresDesc
}

// Collect implements prometheus.Collector.
func (c *poolCollector) Collect(ch chan<- prometheus.Metric) {
	s := c.pool.Stat()
	ch <- prometheus.MustNewConstMetric(connsDesc, prometheus.GaugeValue, float64(s.AcquiredConns()), "acquired")
	ch <- prometheus.MustNewConstMetric(connsDesc, prometheus.GaugeValue, float64(s.IdleConns()), "idle")
	ch <- prometheus.MustNewConstMetric(maxConnsDesc, prometheus.GaugeValue, float64(s.MaxConns()))
	ch <- prometheus.MustNewConstMetric(acquiresDesc, prometheus.CounterValue, float64(s.AcquireCount()))
}
