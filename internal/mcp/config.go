// Copyright 2026 Simon Ostendorf
// SPDX-License-Identifier: Elastic-2.0

// Package mcp is the MCP server's own code: its configuration, the
// streamable HTTP endpoint, the bearer token check and the nine tools.
// The rules a tool applies are not here. They live in internal/httpapi's
// Graph, the same bodies the web handlers run. See docs/calbridge-mcp.md.
package mcp

import (
	"encoding/hex"
	"errors"
	"fmt"
	"log/slog"
	"net/netip"
	"os"
	"time"

	"github.com/ostendorf-cloud/govue/clientip"
	"github.com/ostendorf-cloud/govue/envconf"
	"github.com/ostendorf-cloud/govue/httpserver"
	"github.com/ostendorf-cloud/govue/logging"
)

// encryptionKeyBytes is the AES-256 key length internal/storage/postgres
// needs. The MCP process holds the key because the store decrypts
// credentials at its boundary, even though no tool reads one.
const encryptionKeyBytes = 32

const (
	defaultAuthFailBurst = 10
	defaultAuthFailPer   = time.Minute

	// The grant budget is the web route's own default, which is signup's.
	defaultGrantRateLimitBurst = 10
	defaultGrantRateLimitPer   = time.Minute
)

// Config is every setting cmd/calbridge-mcp reads from the environment.
// The names match internal/config's so one Secret and one ConfigMap feed
// both processes.
type Config struct {
	// ListenAddr is where the MCP endpoint listens.
	ListenAddr string
	// MetricsListenAddr serves liveness, readiness and metrics.
	MetricsListenAddr string
	// DrainDelay is the wait between readiness failing and the listeners
	// closing. See internal/config.Config.DrainDelay.
	DrainDelay time.Duration
	// LogLevel is the logger's minimum level.
	LogLevel slog.Level

	// DatabaseURL, DatabaseUser and DatabasePassword name the same
	// application role the main service uses, which is NOBYPASSRLS.
	DatabaseURL      string
	DatabaseUser     string
	DatabasePassword string

	// EncryptionKey is the raw AES-256 key of the store.
	EncryptionKey []byte

	// TrustedProxyCIDRs lists the proxies whose forwarded address is
	// believed. The failed attempt limit keys on the resolved address.
	TrustedProxyCIDRs []netip.Prefix

	// AuthFailBurst and AuthFailPer bound the failed bearer attempts one
	// client address may make.
	AuthFailBurst int
	AuthFailPer   time.Duration

	// GrantRateLimitBurst and GrantRateLimitPer bound the grant changes one
	// user may make through the tools. The
	// names and defaults match internal/config's, which bound the web route
	// for the same change.
	GrantRateLimitBurst int
	GrantRateLimitPer   time.Duration

	// AllowedOrigins lists the browser origins that may call the endpoint.
	// A request with no Origin header is always allowed. A request with one
	// is refused unless it is listed. The default is an empty list.
	AllowedOrigins []string
}

// Load reads the configuration through getenv and reports every problem at
// once. A nil getenv reads the process environment.
func Load(getenv func(string) string) (Config, error) {
	if getenv == nil {
		getenv = os.Getenv
	}

	l := envconf.New(getenv)

	var problems []error

	cfg := Config{
		ListenAddr:        l.String("LISTEN_ADDR", ":8080"),
		MetricsListenAddr: l.String("METRICS_LISTEN_ADDR", ":8081"),
	}

	cfg.DrainDelay = l.Duration("DRAIN_DELAY", httpserver.DefaultDrainDelay, time.Second, 5*time.Minute)

	level, err := logging.Level(l.String("LOG_LEVEL", "info"))
	if err != nil {
		problems = append(problems, err)
	}

	cfg.LogLevel = level

	cfg.DatabaseURL = l.Required("DATABASE_URL")
	cfg.DatabaseUser = l.Required("DATABASE_USER")
	cfg.DatabasePassword = l.RequiredSecretOrFile("DATABASE_PASSWORD")

	key, err := decodeHexKey("ENCRYPTION_KEY", l.SecretOrFile("ENCRYPTION_KEY"))
	if err != nil {
		problems = append(problems, err)
	}

	cfg.EncryptionKey = key

	cidrs, err := clientip.ParseCIDRs(l.String("TRUSTED_PROXY_CIDRS", ""))
	if err != nil {
		problems = append(problems, err)
	}

	cfg.TrustedProxyCIDRs = cidrs

	cfg.AuthFailBurst = l.Int("AUTH_FAIL_RATE_LIMIT_BURST", defaultAuthFailBurst, 1, 10_000)
	cfg.AuthFailPer = l.Duration("AUTH_FAIL_RATE_LIMIT_PER", defaultAuthFailPer, time.Second, time.Hour)

	cfg.GrantRateLimitBurst = l.Int("GRANT_RATE_LIMIT_BURST", defaultGrantRateLimitBurst, 0, 100_000)
	cfg.GrantRateLimitPer = l.Duration("GRANT_RATE_LIMIT_PER", defaultGrantRateLimitPer, time.Second, time.Hour)

	origins, err := ParseOrigins(l.String("ALLOWED_ORIGINS", ""))
	if err != nil {
		problems = append(problems, fmt.Errorf("ALLOWED_ORIGINS: %w", err))
	}

	cfg.AllowedOrigins = origins

	if err := errors.Join(append(problems, l.Err())...); err != nil {
		return Config{}, fmt.Errorf("mcp: load config: %w", err)
	}

	return cfg, nil
}

// decodeHexKey mirrors internal/config's own: the message never repeats
// the key material.
func decodeHexKey(name, raw string) ([]byte, error) {
	key, err := hex.DecodeString(raw)
	if err != nil {
		return nil, fmt.Errorf("%s: must be hex encoded", name)
	}

	if len(key) != encryptionKeyBytes {
		return nil, fmt.Errorf("%s: decodes to %d bytes, exactly %d are required", name, len(key), encryptionKeyBytes)
	}

	return key, nil
}
