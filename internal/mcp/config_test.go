// Copyright 2026 Simon Ostendorf
// SPDX-License-Identifier: Elastic-2.0

package mcp_test

import (
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/ostendorf-cloud/calbridge/internal/mcp"
)

func env(values map[string]string) func(string) string {
	return func(key string) string { return values[key] }
}

func TestLoadReadsADeploymentAndNamesEveryProblem(t *testing.T) {
	t.Parallel()

	valid := map[string]string{
		"DATABASE_URL":      "postgres://db:5432/calbridge",
		"DATABASE_USER":     "calbridge",
		"DATABASE_PASSWORD": "a-database-password",
		"ENCRYPTION_KEY":    strings.Repeat("ab", 32),
	}

	cfg, err := mcp.Load(env(valid))
	if err != nil {
		t.Fatalf("Load() error = %v", err)
	}

	if cfg.ListenAddr != ":8080" || cfg.AuthFailBurst != 10 || len(cfg.EncryptionKey) != 32 {
		t.Errorf("Load() = %+v, want the defaults and a 32 byte key", cfg)
	}

	_, err = mcp.Load(env(map[string]string{"ENCRYPTION_KEY": "not-hex-" + valid["ENCRYPTION_KEY"]}))
	if err == nil {
		t.Fatal("Load() error = nil, want every problem")
	}

	for _, name := range []string{"DATABASE_URL", "DATABASE_USER", "DATABASE_PASSWORD", "ENCRYPTION_KEY"} {
		if !strings.Contains(err.Error(), name) {
			t.Errorf("the error does not name %s: %v", name, err)
		}
	}

	if strings.Contains(err.Error(), "not-hex") {
		t.Error("the error repeats the key material")
	}
}

func validEnv(extra map[string]string) map[string]string {
	values := map[string]string{
		"DATABASE_URL":      "postgres://db:5432/calbridge",
		"DATABASE_USER":     "calbridge",
		"DATABASE_PASSWORD": "a-database-password",
		"ENCRYPTION_KEY":    strings.Repeat("ab", 32),
	}

	for key, value := range extra {
		values[key] = value
	}

	return values
}

func TestLoadGrantRateLimitAndOrigins(t *testing.T) {
	t.Parallel()

	t.Run("defaults match the web route", func(t *testing.T) {
		t.Parallel()

		cfg, err := mcp.Load(env(validEnv(nil)))
		if err != nil {
			t.Fatalf("Load() error = %v", err)
		}

		if cfg.GrantRateLimitBurst != 10 || cfg.GrantRateLimitPer != time.Minute || len(cfg.AllowedOrigins) != 0 {
			t.Errorf("Load() = %+v, want burst 10, per 1m and no origins", cfg)
		}
	})

	t.Run("set values", func(t *testing.T) {
		t.Parallel()

		cfg, err := mcp.Load(env(validEnv(map[string]string{
			"GRANT_RATE_LIMIT_BURST": "20",
			"GRANT_RATE_LIMIT_PER":   "2m",
			"ALLOWED_ORIGINS":        "https://claude.ai, HTTP://localhost:6274/",
		})))
		if err != nil {
			t.Fatalf("Load() error = %v", err)
		}

		if cfg.GrantRateLimitBurst != 20 || cfg.GrantRateLimitPer != 2*time.Minute {
			t.Errorf("limit = %d per %s, want 20 per 2m", cfg.GrantRateLimitBurst, cfg.GrantRateLimitPer)
		}

		want := []string{"https://claude.ai", "http://localhost:6274"}
		if !slices.Equal(cfg.AllowedOrigins, want) {
			t.Errorf("AllowedOrigins = %v, want %v", cfg.AllowedOrigins, want)
		}
	})

	for name, extra := range map[string]map[string]string{
		"a period below the minimum": {"GRANT_RATE_LIMIT_PER": "100ms"},
		"a burst below zero":         {"GRANT_RATE_LIMIT_BURST": "-1"},
		"an origin with a path":      {"ALLOWED_ORIGINS": "https://claude.ai/app"},
		"an origin with no scheme":   {"ALLOWED_ORIGINS": "claude.ai"},
		"a wildcard origin":          {"ALLOWED_ORIGINS": "*"},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			if _, err := mcp.Load(env(validEnv(extra))); err == nil {
				t.Error("Load() error = nil, want an error")
			}
		})
	}
}
