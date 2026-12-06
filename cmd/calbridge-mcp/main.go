// Copyright 2026 Simon Ostendorf
// SPDX-License-Identifier: Elastic-2.0

// Command calbridge-mcp wires the MCP server: configuration, logging, the
// database pool, the endpoint and graceful shutdown. It shares the graph
// rules with the main service through internal/httpapi and holds no
// provider connector. See internal/mcp and docs/calbridge-mcp.md.
package main

import (
	"context"
	"fmt"
	"net/http"
	"os"
	"os/signal"
	"syscall"

	"github.com/ostendorf-cloud/govue/clientip"
	"github.com/ostendorf-cloud/govue/health"
	"github.com/ostendorf-cloud/govue/httpserver"
	"github.com/ostendorf-cloud/govue/logging"
	"github.com/ostendorf-cloud/govue/metrics"
	"github.com/ostendorf-cloud/govue/ratelimit"

	"github.com/ostendorf-cloud/calbridge/internal/mcp"
	"github.com/ostendorf-cloud/calbridge/internal/storage/postgres"
)

// maxFailureKeys bounds the addresses the failed attempt limiter tracks.
const maxFailureKeys = 100_000

func main() {
	if err := run(); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}

func run() error {
	cfg, err := mcp.Load(os.Getenv)
	if err != nil {
		return err
	}

	logger := logging.New(os.Stdout, cfg.LogLevel)

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	pool, err := postgres.NewPoolWithCredentials(ctx, cfg.DatabaseURL, cfg.DatabaseUser, cfg.DatabasePassword)
	if err != nil {
		// Not wrapped with the connection's details: the error must never
		// carry the password that was tried.
		return fmt.Errorf("calbridge-mcp: open the database: %w", err)
	}
	defer pool.Close()

	store, err := postgres.NewStore(pool, cfg.EncryptionKey)
	if err != nil {
		return fmt.Errorf("calbridge-mcp: build the store: %w", err)
	}

	server, err := mcp.NewServer(mcp.Options{
		Store:          store,
		Logger:         logger,
		FailedAttempts: ratelimit.New(cfg.AuthFailBurst, cfg.AuthFailPer, maxFailureKeys),
		GrantChanges:   ratelimit.New(cfg.GrantRateLimitBurst, cfg.GrantRateLimitPer, maxFailureKeys),
		ClientIP:       clientip.NewResolver(cfg.TrustedProxyCIDRs),
		AllowedOrigins: cfg.AllowedOrigins,
	})
	if err != nil {
		return fmt.Errorf("calbridge-mcp: build the server: %w", err)
	}

	healthRegistry := health.New()
	metricsRegistry := metrics.NewRegistry()

	metricsMux := http.NewServeMux()
	healthRegistry.Handle(metricsMux)
	metricsMux.Handle("GET /metrics", metrics.Handler(metricsRegistry))

	// The HTTP metrics wrap the mux itself, so they read the route pattern
	// the mux matched, never the raw path.
	handler := metrics.NewHTTP(metricsRegistry).Middleware(server.Handler())

	return httpserver.RunMetrics(ctx, httpserver.Config{
		Addr:           cfg.ListenAddr,
		Handler:        handler,
		Logger:         logger,
		DrainDelay:     cfg.DrainDelay,
		BeforeShutdown: healthRegistry.Drain,
	}, httpserver.MetricsConfig{
		Addr:    cfg.MetricsListenAddr,
		Handler: metricsMux,
	})
}
