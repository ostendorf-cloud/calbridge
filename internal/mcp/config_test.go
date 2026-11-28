// Copyright 2026 Simon Ostendorf
// SPDX-License-Identifier: Elastic-2.0

package mcp_test

import (
	"strings"
	"testing"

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
