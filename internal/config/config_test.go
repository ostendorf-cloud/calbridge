// Copyright 2026 Simon Ostendorf
// SPDX-License-Identifier: Elastic-2.0

package config

import (
	"encoding/hex"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/ostendorf-cloud/govue/oidc"

	"github.com/ostendorf-cloud/calbridge/internal/mcp"
)

// validEnv returns a getenv function satisfying every required field, so
// a test can start from a known-good baseline and change one thing. A
// key set to "" in overrides is removed from the environment instead of
// set to an empty string, so a test can exercise a missing required
// field.
func validEnv(overrides map[string]string) func(string) string {
	env := map[string]string{
		"DATABASE_URL":      "postgres://localhost:5432/calbridge?sslmode=disable",
		"DATABASE_USER":     "calbridge",
		"DATABASE_PASSWORD": "a-password",
		"ENCRYPTION_KEY":    hex.EncodeToString(make([]byte, 32)),
	}

	for k, v := range overrides {
		if v == "" {
			delete(env, k)
			continue
		}
		env[k] = v
	}

	return func(key string) string { return env[key] }
}

func TestLoad(t *testing.T) {
	t.Parallel()

	t.Run("happy path", func(t *testing.T) {
		t.Parallel()

		cfg, err := Load(validEnv(nil))
		if err != nil {
			t.Fatalf("Load() error = %v", err)
		}
		if cfg.ListenAddr != ":8080" {
			t.Errorf("ListenAddr = %q, want default :8080", cfg.ListenAddr)
		}
		if cfg.MetricsListenAddr != ":8081" {
			t.Errorf("MetricsListenAddr = %q, want default :8081", cfg.MetricsListenAddr)
		}
		if cfg.DrainDelay != 2*time.Second {
			t.Errorf("DrainDelay = %v, want default 2s", cfg.DrainDelay)
		}
		if cfg.LogLevel.String() != "INFO" {
			t.Errorf("LogLevel = %v, want default info", cfg.LogLevel)
		}
		if cfg.DatabaseUser != "calbridge" {
			t.Errorf("DatabaseUser = %q, want calbridge", cfg.DatabaseUser)
		}
		if len(cfg.EncryptionKey) != 32 {
			t.Errorf("EncryptionKey decodes to %d bytes, want 32", len(cfg.EncryptionKey))
		}
		if cfg.SessionAllowPlainHTTP {
			t.Error("SessionAllowPlainHTTP = true, want the secure default of false")
		}
		if cfg.RateLimitBurst != 10 {
			t.Errorf("RateLimitBurst = %d, want default 10", cfg.RateLimitBurst)
		}
		if cfg.RateLimitPer != time.Minute {
			t.Errorf("RateLimitPer = %v, want default 1m", cfg.RateLimitPer)
		}
		if cfg.GrantRateLimitBurst != 10 {
			t.Errorf("GrantRateLimitBurst = %d, want default 10, signup's own budget",
				cfg.GrantRateLimitBurst)
		}
		if cfg.GrantRateLimitPer != time.Minute {
			t.Errorf("GrantRateLimitPer = %v, want default 1m", cfg.GrantRateLimitPer)
		}
	})

	t.Run("listen addr override", func(t *testing.T) {
		t.Parallel()

		cfg, err := Load(validEnv(map[string]string{"LISTEN_ADDR": ":9090"}))
		if err != nil {
			t.Fatalf("Load() error = %v", err)
		}
		if cfg.ListenAddr != ":9090" {
			t.Errorf("ListenAddr = %q, want :9090", cfg.ListenAddr)
		}
	})

	t.Run("metrics listen addr override", func(t *testing.T) {
		t.Parallel()

		cfg, err := Load(validEnv(map[string]string{"METRICS_LISTEN_ADDR": ":9091"}))
		if err != nil {
			t.Fatalf("Load() error = %v", err)
		}
		if cfg.MetricsListenAddr != ":9091" {
			t.Errorf("MetricsListenAddr = %q, want :9091", cfg.MetricsListenAddr)
		}
	})

	t.Run("drain delay override", func(t *testing.T) {
		t.Parallel()

		cfg, err := Load(validEnv(map[string]string{"DRAIN_DELAY": "5s"}))
		if err != nil {
			t.Fatalf("Load() error = %v", err)
		}
		if cfg.DrainDelay != 5*time.Second {
			t.Errorf("DrainDelay = %v, want 5s", cfg.DrainDelay)
		}
	})

	t.Run("drain delay below the minimum is an error", func(t *testing.T) {
		t.Parallel()

		_, err := Load(validEnv(map[string]string{"DRAIN_DELAY": "100ms"}))
		if err == nil {
			t.Fatal("Load() error = nil, want an error for a DRAIN_DELAY below the minimum")
		}
	})

	t.Run("reconcile interval defaults to ten minutes", func(t *testing.T) {
		t.Parallel()

		cfg, err := Load(validEnv(nil))
		if err != nil {
			t.Fatalf("Load() error = %v", err)
		}
		if cfg.ReconcileInterval != 10*time.Minute {
			t.Errorf("ReconcileInterval = %v, want default 10m", cfg.ReconcileInterval)
		}
	})

	t.Run("reconcile interval override", func(t *testing.T) {
		t.Parallel()

		cfg, err := Load(validEnv(map[string]string{"RECONCILE_INTERVAL": "30m"}))
		if err != nil {
			t.Fatalf("Load() error = %v", err)
		}
		if cfg.ReconcileInterval != 30*time.Minute {
			t.Errorf("ReconcileInterval = %v, want 30m", cfg.ReconcileInterval)
		}
	})

	t.Run("reconcile interval outside its bounds is an error", func(t *testing.T) {
		t.Parallel()

		for _, value := range []string{"10s", "48h"} {
			if _, err := Load(validEnv(map[string]string{"RECONCILE_INTERVAL": value})); err == nil {
				t.Errorf("Load() error = nil, want an error for RECONCILE_INTERVAL=%s", value)
			}
		}
	})

	t.Run("log level override", func(t *testing.T) {
		t.Parallel()

		cfg, err := Load(validEnv(map[string]string{"LOG_LEVEL": "debug"}))
		if err != nil {
			t.Fatalf("Load() error = %v", err)
		}
		if cfg.LogLevel.String() != "DEBUG" {
			t.Errorf("LogLevel = %v, want debug", cfg.LogLevel)
		}
	})

	t.Run("invalid log level is an error", func(t *testing.T) {
		t.Parallel()

		_, err := Load(validEnv(map[string]string{"LOG_LEVEL": "not-a-level"}))
		if err == nil {
			t.Fatal("Load() error = nil, want an error for an invalid LOG_LEVEL")
		}
	})

	t.Run("missing database url is an error", func(t *testing.T) {
		t.Parallel()

		_, err := Load(validEnv(map[string]string{"DATABASE_URL": ""}))
		if err == nil {
			t.Fatal("Load() error = nil, want an error for a missing DATABASE_URL")
		}
	})

	t.Run("missing database user is an error", func(t *testing.T) {
		t.Parallel()

		_, err := Load(validEnv(map[string]string{"DATABASE_USER": ""}))
		if err == nil {
			t.Fatal("Load() error = nil, want an error for a missing DATABASE_USER")
		}
	})

	t.Run("missing database password is an error", func(t *testing.T) {
		t.Parallel()

		_, err := Load(validEnv(map[string]string{"DATABASE_PASSWORD": ""}))
		if err == nil {
			t.Fatal("Load() error = nil, want an error for a missing DATABASE_PASSWORD")
		}
	})

	t.Run("missing encryption key is an error", func(t *testing.T) {
		t.Parallel()

		_, err := Load(validEnv(map[string]string{"ENCRYPTION_KEY": ""}))
		if err == nil {
			t.Fatal("Load() error = nil, want an error for a missing ENCRYPTION_KEY")
		}
	})

	t.Run("encryption key too short", func(t *testing.T) {
		t.Parallel()

		_, err := Load(validEnv(map[string]string{"ENCRYPTION_KEY": hex.EncodeToString(make([]byte, 16))}))
		if err == nil {
			t.Fatal("Load() error = nil, want an error for an encryption key under 32 bytes")
		}
	})

	t.Run("encryption key too long", func(t *testing.T) {
		t.Parallel()

		_, err := Load(validEnv(map[string]string{"ENCRYPTION_KEY": hex.EncodeToString(make([]byte, 64))}))
		if err == nil {
			t.Fatal("Load() error = nil, want an error for an encryption key over 32 bytes")
		}
	})

	t.Run("encryption key not hex", func(t *testing.T) {
		t.Parallel()

		_, err := Load(validEnv(map[string]string{"ENCRYPTION_KEY": "not-hex!"}))
		if err == nil {
			t.Fatal("Load() error = nil, want an error for a non-hex ENCRYPTION_KEY")
		}
	})

	t.Run("session allow plain http override", func(t *testing.T) {
		t.Parallel()

		cfg, err := Load(validEnv(map[string]string{"SESSION_ALLOW_PLAIN_HTTP": "true"}))
		if err != nil {
			t.Fatalf("Load() error = %v", err)
		}
		if !cfg.SessionAllowPlainHTTP {
			t.Error("SessionAllowPlainHTTP = false, want true")
		}
	})

	t.Run("rate limit override", func(t *testing.T) {
		t.Parallel()

		cfg, err := Load(validEnv(map[string]string{"RATE_LIMIT_BURST": "5", "RATE_LIMIT_PER": "30s"}))
		if err != nil {
			t.Fatalf("Load() error = %v", err)
		}
		if cfg.RateLimitBurst != 5 {
			t.Errorf("RateLimitBurst = %d, want 5", cfg.RateLimitBurst)
		}
		if cfg.RateLimitPer != 30*time.Second {
			t.Errorf("RateLimitPer = %v, want 30s", cfg.RateLimitPer)
		}
	})

	t.Run("the grant rate limit is configured separately from the login one", func(t *testing.T) {
		t.Parallel()

		cfg, err := Load(validEnv(map[string]string{
			"RATE_LIMIT_BURST":       "5",
			"RATE_LIMIT_PER":         "30s",
			"GRANT_RATE_LIMIT_BURST": "20",
			"GRANT_RATE_LIMIT_PER":   "2m",
		}))
		if err != nil {
			t.Fatalf("Load() error = %v", err)
		}
		if cfg.GrantRateLimitBurst != 20 {
			t.Errorf("GrantRateLimitBurst = %d, want 20", cfg.GrantRateLimitBurst)
		}
		if cfg.GrantRateLimitPer != 2*time.Minute {
			t.Errorf("GrantRateLimitPer = %v, want 2m", cfg.GrantRateLimitPer)
		}
		if cfg.RateLimitBurst != 5 {
			t.Errorf("RateLimitBurst = %d, want 5; the grant settings must not reach the login "+
				"limiter", cfg.RateLimitBurst)
		}
		if cfg.RateLimitPer != 30*time.Second {
			t.Errorf("RateLimitPer = %v, want 30s", cfg.RateLimitPer)
		}
	})

	t.Run("grant rate limit per below the minimum is an error", func(t *testing.T) {
		t.Parallel()

		_, err := Load(validEnv(map[string]string{"GRANT_RATE_LIMIT_PER": "100ms"}))
		if err == nil {
			t.Fatal("Load() error = nil, want an error for a GRANT_RATE_LIMIT_PER below the minimum")
		}
	})

	t.Run("rate limit per below the minimum is an error", func(t *testing.T) {
		t.Parallel()

		_, err := Load(validEnv(map[string]string{"RATE_LIMIT_PER": "100ms"}))
		if err == nil {
			t.Fatal("Load() error = nil, want an error for a RATE_LIMIT_PER below the minimum")
		}
	})

	t.Run("the google webhook budgets have their own defaults", func(t *testing.T) {
		t.Parallel()

		cfg, err := Load(validEnv(nil))
		if err != nil {
			t.Fatalf("Load() error = %v", err)
		}
		if cfg.GoogleWebhookRateLimitBurst != 30 || cfg.GoogleWebhookRateLimitPer != time.Minute {
			t.Errorf("per channel budget = %d per %v, want 30 per 1m",
				cfg.GoogleWebhookRateLimitBurst, cfg.GoogleWebhookRateLimitPer)
		}
		if cfg.GoogleWebhookGlobalRateLimitBurst != 300 || cfg.GoogleWebhookGlobalRateLimitPer != time.Minute {
			t.Errorf("global budget = %d per %v, want 300 per 1m",
				cfg.GoogleWebhookGlobalRateLimitBurst, cfg.GoogleWebhookGlobalRateLimitPer)
		}
		if cfg.WebhookBaseURL != "" {
			t.Errorf("WebhookBaseURL = %q, want empty by default", cfg.WebhookBaseURL)
		}
	})

	t.Run("the google webhook budgets are configured separately", func(t *testing.T) {
		t.Parallel()

		cfg, err := Load(validEnv(map[string]string{
			"RATE_LIMIT_BURST":                       "5",
			"GOOGLE_WEBHOOK_RATE_LIMIT_BURST":        "7",
			"GOOGLE_WEBHOOK_RATE_LIMIT_PER":          "30s",
			"GOOGLE_WEBHOOK_GLOBAL_RATE_LIMIT_BURST": "70",
			"GOOGLE_WEBHOOK_GLOBAL_RATE_LIMIT_PER":   "2m",
		}))
		if err != nil {
			t.Fatalf("Load() error = %v", err)
		}
		if cfg.GoogleWebhookRateLimitBurst != 7 || cfg.GoogleWebhookRateLimitPer != 30*time.Second {
			t.Errorf("per channel budget = %d per %v, want 7 per 30s",
				cfg.GoogleWebhookRateLimitBurst, cfg.GoogleWebhookRateLimitPer)
		}
		if cfg.GoogleWebhookGlobalRateLimitBurst != 70 || cfg.GoogleWebhookGlobalRateLimitPer != 2*time.Minute {
			t.Errorf("global budget = %d per %v, want 70 per 2m",
				cfg.GoogleWebhookGlobalRateLimitBurst, cfg.GoogleWebhookGlobalRateLimitPer)
		}
		if cfg.RateLimitBurst != 5 {
			t.Errorf("RateLimitBurst = %d, want 5; the webhook settings must not reach the login limiter",
				cfg.RateLimitBurst)
		}
	})

	t.Run("a google webhook budget outside its bounds is an error", func(t *testing.T) {
		t.Parallel()

		for name, env := range map[string]map[string]string{
			"zero burst":        {"GOOGLE_WEBHOOK_RATE_LIMIT_BURST": "0"},
			"short period":      {"GOOGLE_WEBHOOK_RATE_LIMIT_PER": "100ms"},
			"zero global burst": {"GOOGLE_WEBHOOK_GLOBAL_RATE_LIMIT_BURST": "0"},
			"short global":      {"GOOGLE_WEBHOOK_GLOBAL_RATE_LIMIT_PER": "100ms"},
		} {
			if _, err := Load(validEnv(env)); err == nil {
				t.Errorf("%s: Load() error = nil, want an error", name)
			}
		}
	})

	t.Run("the microsoft webhook budgets have their own defaults", func(t *testing.T) {
		t.Parallel()

		cfg, err := Load(validEnv(nil))
		if err != nil {
			t.Fatalf("Load() error = %v", err)
		}
		if cfg.MicrosoftWebhookRateLimitBurst != 30 || cfg.MicrosoftWebhookRateLimitPer != time.Minute {
			t.Errorf("per subscription budget = %d per %v, want 30 per 1m",
				cfg.MicrosoftWebhookRateLimitBurst, cfg.MicrosoftWebhookRateLimitPer)
		}
		if cfg.MicrosoftWebhookGlobalRateLimitBurst != 300 || cfg.MicrosoftWebhookGlobalRateLimitPer != time.Minute {
			t.Errorf("global budget = %d per %v, want 300 per 1m",
				cfg.MicrosoftWebhookGlobalRateLimitBurst, cfg.MicrosoftWebhookGlobalRateLimitPer)
		}
	})

	t.Run("the microsoft webhook budgets are configured apart from google's", func(t *testing.T) {
		t.Parallel()

		cfg, err := Load(validEnv(map[string]string{
			"MICROSOFT_WEBHOOK_RATE_LIMIT_BURST":        "7",
			"MICROSOFT_WEBHOOK_RATE_LIMIT_PER":          "30s",
			"MICROSOFT_WEBHOOK_GLOBAL_RATE_LIMIT_BURST": "70",
			"MICROSOFT_WEBHOOK_GLOBAL_RATE_LIMIT_PER":   "2m",
		}))
		if err != nil {
			t.Fatalf("Load() error = %v", err)
		}
		if cfg.MicrosoftWebhookRateLimitBurst != 7 || cfg.MicrosoftWebhookRateLimitPer != 30*time.Second {
			t.Errorf("per subscription budget = %d per %v, want 7 per 30s",
				cfg.MicrosoftWebhookRateLimitBurst, cfg.MicrosoftWebhookRateLimitPer)
		}
		if cfg.MicrosoftWebhookGlobalRateLimitBurst != 70 || cfg.MicrosoftWebhookGlobalRateLimitPer != 2*time.Minute {
			t.Errorf("global budget = %d per %v, want 70 per 2m",
				cfg.MicrosoftWebhookGlobalRateLimitBurst, cfg.MicrosoftWebhookGlobalRateLimitPer)
		}
		if cfg.GoogleWebhookRateLimitBurst != 30 {
			t.Errorf("GoogleWebhookRateLimitBurst = %d, want the Google default left alone",
				cfg.GoogleWebhookRateLimitBurst)
		}
	})

	t.Run("a microsoft webhook budget outside its bounds is an error", func(t *testing.T) {
		t.Parallel()

		for name, env := range map[string]map[string]string{
			"zero burst":        {"MICROSOFT_WEBHOOK_RATE_LIMIT_BURST": "0"},
			"short period":      {"MICROSOFT_WEBHOOK_RATE_LIMIT_PER": "100ms"},
			"zero global burst": {"MICROSOFT_WEBHOOK_GLOBAL_RATE_LIMIT_BURST": "0"},
			"short global":      {"MICROSOFT_WEBHOOK_GLOBAL_RATE_LIMIT_PER": "100ms"},
		} {
			if _, err := Load(validEnv(env)); err == nil {
				t.Errorf("%s: Load() error = nil, want an error", name)
			}
		}
	})

	t.Run("the webhook base URL is https only", func(t *testing.T) {
		t.Parallel()

		cfg, err := Load(validEnv(map[string]string{"WEBHOOK_BASE_URL": "https://calbridge.example.com/"}))
		if err != nil {
			t.Fatalf("Load() error = %v", err)
		}
		if cfg.WebhookBaseURL != "https://calbridge.example.com" {
			t.Errorf("WebhookBaseURL = %q, want the trailing slash trimmed", cfg.WebhookBaseURL)
		}

		for _, value := range []string{
			"http://calbridge.example.com",
			"calbridge.example.com",
			"https://calbridge.example.com/api",
			"https://calbridge.example.com?x=1",
			"https://user:secret@calbridge.example.com",
			"user:secret@calbridge.example.com",
		} {
			_, err := Load(validEnv(map[string]string{"WEBHOOK_BASE_URL": value}))
			if err == nil {
				t.Errorf("WEBHOOK_BASE_URL %q: Load() error = nil, want an error", value)

				continue
			}
			if !strings.Contains(err.Error(), "WEBHOOK_BASE_URL") {
				t.Errorf("WEBHOOK_BASE_URL %q: error %q does not name the variable", value, err)
			}
			if strings.Contains(err.Error(), "secret") {
				t.Errorf("WEBHOOK_BASE_URL %q: error echoes the credentials: %q", value, err)
			}
		}
	})

	t.Run("no sign-in provider is configured by default", func(t *testing.T) {
		t.Parallel()

		cfg, err := Load(validEnv(nil))
		if err != nil {
			t.Fatalf("Load() error = %v", err)
		}
		if len(cfg.OIDCProviders) != 0 {
			t.Errorf("OIDCProviders = %v, want none by default", cfg.OIDCProviders)
		}
		if cfg.AppURL != "" {
			t.Errorf("AppURL = %q, want empty by default", cfg.AppURL)
		}
	})

	t.Run("providers load in the listed order with fixed scopes", func(t *testing.T) {
		t.Parallel()

		cfg, err := Load(validEnv(map[string]string{
			"OIDC_PROVIDERS":               "microsoft,apple,corp-idp",
			"OIDC_REDIRECT_BASE_URL":       "https://calbridge.example.com",
			"OIDC_MICROSOFT_ISSUER":        "https://login.microsoftonline.com/a-tenant/v2.0",
			"OIDC_MICROSOFT_CLIENT_ID":     "a-microsoft-client",
			"OIDC_MICROSOFT_CLIENT_SECRET": "a-microsoft-secret",
			"OIDC_APPLE_ISSUER":            "https://appleid.apple.com",
			"OIDC_APPLE_CLIENT_ID":         "an-apple-client",
			"OIDC_APPLE_CLIENT_SECRET":     "an-apple-secret",
			"OIDC_CORP_IDP_ISSUER":         "https://idp.example.com/realms/corp",
			"OIDC_CORP_IDP_CLIENT_ID":      "a-corp-client",
			"OIDC_CORP_IDP_CLIENT_SECRET":  "a-corp-secret",
			"OIDC_CORP_IDP_NAME":           "Corporate login",
			"OIDC_CORP_IDP_REDIRECT_URL":   "https://login.example.com/login/corp-idp/callback",
		}))
		if err != nil {
			t.Fatalf("Load() error = %v", err)
		}

		tests := []struct {
			name       string
			wantLabel  string
			wantRedir  string
			wantScopes []string
			wantIssuer string
			wantSecret string
			wantClient string
		}{
			{
				name:       "microsoft",
				wantRedir:  "https://calbridge.example.com/login/microsoft/callback",
				wantScopes: oidc.DefaultScopes,
				wantIssuer: "https://login.microsoftonline.com/a-tenant/v2.0",
				wantClient: "a-microsoft-client",
				wantSecret: "a-microsoft-secret",
			},
			{
				name:       "apple",
				wantRedir:  "https://calbridge.example.com/login/apple/callback",
				wantScopes: []string{"openid"},
				wantIssuer: "https://appleid.apple.com",
				wantClient: "an-apple-client",
				wantSecret: "an-apple-secret",
			},
			{
				name:       "corp-idp",
				wantLabel:  "Corporate login",
				wantRedir:  "https://login.example.com/login/corp-idp/callback",
				wantScopes: oidc.DefaultScopes,
				wantIssuer: "https://idp.example.com/realms/corp",
				wantClient: "a-corp-client",
				wantSecret: "a-corp-secret",
			},
		}

		if len(cfg.OIDCProviders) != len(tests) {
			t.Fatalf("OIDCProviders = %d entries, want %d", len(cfg.OIDCProviders), len(tests))
		}

		for i, tc := range tests {
			got := cfg.OIDCProviders[i]

			if got.Name != tc.name {
				t.Errorf("OIDCProviders[%d].Name = %q, want %q: the listed order is the button order", i, got.Name, tc.name)
			}
			if got.Label != tc.wantLabel {
				t.Errorf("%s Label = %q, want %q", tc.name, got.Label, tc.wantLabel)
			}
			if got.Config.RedirectURL != tc.wantRedir {
				t.Errorf("%s RedirectURL = %q, want %q", tc.name, got.Config.RedirectURL, tc.wantRedir)
			}
			if !slices.Equal(got.Config.Scopes, tc.wantScopes) {
				t.Errorf("%s Scopes = %v, want %v", tc.name, got.Config.Scopes, tc.wantScopes)
			}
			if got.Config.Issuer != tc.wantIssuer {
				t.Errorf("%s Issuer = %q, want %q", tc.name, got.Config.Issuer, tc.wantIssuer)
			}
			if got.Config.ClientID != tc.wantClient || got.Config.ClientSecret != tc.wantSecret {
				t.Errorf("%s client = %q, want %q with its secret", tc.name, got.Config.ClientID, tc.wantClient)
			}
		}
	})

	t.Run("a provider's scopes are its own copy", func(t *testing.T) {
		t.Parallel()

		cfg, err := Load(validEnv(map[string]string{
			"OIDC_PROVIDERS":            "google",
			"OIDC_REDIRECT_BASE_URL":    "https://calbridge.example.com",
			"OIDC_GOOGLE_ISSUER":        "https://accounts.google.com",
			"OIDC_GOOGLE_CLIENT_ID":     "a-google-client",
			"OIDC_GOOGLE_CLIENT_SECRET": "a-google-secret",
		}))
		if err != nil {
			t.Fatalf("Load() error = %v", err)
		}

		cfg.OIDCProviders[0].Config.Scopes[0] = "changed"

		if oidc.DefaultScopes[0] != "openid" {
			t.Fatal("changing a loaded provider's scopes changed oidc.DefaultScopes")
		}
	})

	t.Run("a client secret may come from a file", func(t *testing.T) {
		t.Parallel()

		secretFile := filepath.Join(t.TempDir(), "google-client-secret")
		if err := os.WriteFile(secretFile, []byte("a-google-secret\n"), 0o600); err != nil {
			t.Fatalf("write the secret file: %v", err)
		}

		cfg, err := Load(validEnv(map[string]string{
			"OIDC_PROVIDERS":                 "google",
			"OIDC_REDIRECT_BASE_URL":         "https://calbridge.example.com",
			"OIDC_GOOGLE_ISSUER":             "https://accounts.google.com",
			"OIDC_GOOGLE_CLIENT_ID":          "a-google-client",
			"OIDC_GOOGLE_CLIENT_SECRET_FILE": secretFile,
		}))
		if err != nil {
			t.Fatalf("Load() error = %v", err)
		}

		if len(cfg.OIDCProviders) != 1 || cfg.OIDCProviders[0].Config.ClientSecret != "a-google-secret" {
			t.Fatal("OIDCProviders: want one google provider whose secret came from the file")
		}
	})

	t.Run("the removed AUTH variables configure nothing", func(t *testing.T) {
		t.Parallel()

		cfg, err := Load(validEnv(map[string]string{
			"AUTH_BASE_URL":             "https://calbridge.example.com",
			"AUTH_GOOGLE_CLIENT_ID":     "a-google-client",
			"AUTH_GOOGLE_CLIENT_SECRET": "a-google-secret",
		}))
		if err != nil {
			t.Fatalf("Load() error = %v", err)
		}

		if len(cfg.OIDCProviders) != 0 || cfg.AppURL != "" {
			t.Fatalf("OIDCProviders = %d, AppURL = %q, want neither read from AUTH_*", len(cfg.OIDCProviders), cfg.AppURL)
		}
	})

	t.Run("no Google Calendar client is configured by default", func(t *testing.T) {
		t.Parallel()

		cfg, err := Load(validEnv(nil))
		if err != nil {
			t.Fatalf("Load() error = %v", err)
		}
		if cfg.GoogleCalendar.Configured() || cfg.GoogleCalendar != (GoogleCalendar{}) {
			t.Errorf("GoogleCalendar = %+v, want the zero value", cfg.GoogleCalendar)
		}
	})

	t.Run("a Google Calendar client takes its redirect URL from the base URL", func(t *testing.T) {
		t.Parallel()

		cfg, err := Load(validEnv(map[string]string{
			"APP_URL":                       "https://calbridge.example.com/",
			"GOOGLE_CALENDAR_CLIENT_ID":     "a-calendar-client",
			"GOOGLE_CALENDAR_CLIENT_SECRET": "a-calendar-secret",
		}))
		if err != nil {
			t.Fatalf("Load() error = %v", err)
		}

		want := GoogleCalendar{
			ClientID:     "a-calendar-client",
			ClientSecret: "a-calendar-secret",
			RedirectURL:  "https://calbridge.example.com/api/v1/connections/google/callback",
		}
		if cfg.GoogleCalendar != want {
			t.Errorf("GoogleCalendar = %+v, want %+v", cfg.GoogleCalendar, want)
		}
		if len(cfg.OIDCProviders) != 0 {
			t.Errorf("OIDCProviders = %d, want the calendar client kept apart from sign-in", len(cfg.OIDCProviders))
		}
	})

	t.Run("a Google Calendar client secret may come from a file", func(t *testing.T) {
		t.Parallel()

		secretFile := filepath.Join(t.TempDir(), "calendar-client-secret")
		if err := os.WriteFile(secretFile, []byte("a-calendar-secret\n"), 0o600); err != nil {
			t.Fatalf("write the secret file: %v", err)
		}

		cfg, err := Load(validEnv(map[string]string{
			"APP_URL":                            "https://calbridge.example.com",
			"GOOGLE_CALENDAR_CLIENT_ID":          "a-calendar-client",
			"GOOGLE_CALENDAR_CLIENT_SECRET_FILE": secretFile,
		}))
		if err != nil {
			t.Fatalf("Load() error = %v", err)
		}

		if cfg.GoogleCalendar.ClientSecret != "a-calendar-secret" {
			t.Fatalf("GoogleCalendar = %+v, want the secret read from the file", cfg.GoogleCalendar)
		}
	})

	t.Run("Google Calendar configuration refusals", func(t *testing.T) {
		t.Parallel()

		tests := map[string]map[string]string{
			"a client id with no secret": {
				"APP_URL":                   "https://calbridge.example.com",
				"GOOGLE_CALENDAR_CLIENT_ID": "a-calendar-client",
			},
			"a secret with no client id": {
				"APP_URL":                       "https://calbridge.example.com",
				"GOOGLE_CALENDAR_CLIENT_SECRET": "a-calendar-secret",
			},
			"a client with no base url": {
				"GOOGLE_CALENDAR_CLIENT_ID":     "a-calendar-client",
				"GOOGLE_CALENDAR_CLIENT_SECRET": "a-calendar-secret",
			},
			"a client with a base url carrying a path": {
				"APP_URL":                       "https://calbridge.example.com/app",
				"GOOGLE_CALENDAR_CLIENT_ID":     "a-calendar-client",
				"GOOGLE_CALENDAR_CLIENT_SECRET": "a-calendar-secret",
			},
		}

		for name, overrides := range tests {
			t.Run(name, func(t *testing.T) {
				t.Parallel()

				_, err := Load(validEnv(overrides))
				if err == nil {
					t.Fatal("Load() error = nil, want a refusal")
				}

				if strings.Contains(err.Error(), "a-calendar-secret") {
					t.Fatalf("Load() error = %v, want it never to carry a client secret's value", err)
				}
			})
		}
	})

	t.Run("no Microsoft calendar client is configured by default", func(t *testing.T) {
		t.Parallel()

		cfg, err := Load(validEnv(nil))
		if err != nil {
			t.Fatalf("Load() error = %v", err)
		}
		if cfg.MicrosoftCalendar.Configured() || cfg.MicrosoftCalendar != (MicrosoftCalendar{}) {
			t.Errorf("MicrosoftCalendar = %+v, want the zero value", cfg.MicrosoftCalendar)
		}
	})

	t.Run("a Microsoft calendar client takes its redirect URL from the base URL", func(t *testing.T) {
		t.Parallel()

		cfg, err := Load(validEnv(map[string]string{
			"APP_URL":                          "https://calbridge.example.com/",
			"MICROSOFT_CALENDAR_CLIENT_ID":     "a-graph-client",
			"MICROSOFT_CALENDAR_CLIENT_SECRET": "a-graph-secret",
			"MICROSOFT_CALENDAR_TENANT":        "contoso.example.com",
		}))
		if err != nil {
			t.Fatalf("Load() error = %v", err)
		}

		want := MicrosoftCalendar{
			ClientID:     "a-graph-client",
			ClientSecret: "a-graph-secret",
			Tenant:       "contoso.example.com",
			RedirectURL:  "https://calbridge.example.com/api/v1/connections/microsoft/callback",
		}
		if cfg.MicrosoftCalendar != want {
			t.Errorf("MicrosoftCalendar = %+v, want %+v", cfg.MicrosoftCalendar, want)
		}
		if len(cfg.OIDCProviders) != 0 {
			t.Errorf("OIDCProviders = %d, want the calendar client kept apart from sign-in", len(cfg.OIDCProviders))
		}
	})

	t.Run("a Microsoft calendar client secret may come from a file", func(t *testing.T) {
		t.Parallel()

		secretFile := filepath.Join(t.TempDir(), "graph-client-secret")
		if err := os.WriteFile(secretFile, []byte("a-graph-secret\n"), 0o600); err != nil {
			t.Fatalf("write the secret file: %v", err)
		}

		cfg, err := Load(validEnv(map[string]string{
			"APP_URL":                               "https://calbridge.example.com",
			"MICROSOFT_CALENDAR_CLIENT_ID":          "a-graph-client",
			"MICROSOFT_CALENDAR_CLIENT_SECRET_FILE": secretFile,
		}))
		if err != nil {
			t.Fatalf("Load() error = %v", err)
		}

		if cfg.MicrosoftCalendar.ClientSecret != "a-graph-secret" || cfg.MicrosoftCalendar.Tenant != "" {
			t.Fatalf("MicrosoftCalendar = %+v, want the secret from the file and no tenant", cfg.MicrosoftCalendar)
		}
	})

	t.Run("Microsoft calendar configuration refusals", func(t *testing.T) {
		t.Parallel()

		tests := map[string]map[string]string{
			"a client id with no secret": {
				"APP_URL":                      "https://calbridge.example.com",
				"MICROSOFT_CALENDAR_CLIENT_ID": "a-graph-client",
			},
			"a secret with no client id": {
				"APP_URL":                          "https://calbridge.example.com",
				"MICROSOFT_CALENDAR_CLIENT_SECRET": "a-graph-secret",
			},
			"a tenant with no client": {
				"APP_URL":                   "https://calbridge.example.com",
				"MICROSOFT_CALENDAR_TENANT": "common",
			},
			"a client with no base url": {
				"MICROSOFT_CALENDAR_CLIENT_ID":     "a-graph-client",
				"MICROSOFT_CALENDAR_CLIENT_SECRET": "a-graph-secret",
			},
			"a client with a base url carrying a path": {
				"APP_URL":                          "https://calbridge.example.com/app",
				"MICROSOFT_CALENDAR_CLIENT_ID":     "a-graph-client",
				"MICROSOFT_CALENDAR_CLIENT_SECRET": "a-graph-secret",
			},
			"a tenant that is not a path segment": {
				"APP_URL":                          "https://calbridge.example.com",
				"MICROSOFT_CALENDAR_CLIENT_ID":     "a-graph-client",
				"MICROSOFT_CALENDAR_CLIENT_SECRET": "a-graph-secret",
				"MICROSOFT_CALENDAR_TENANT":        "../common",
			},
		}

		for name, overrides := range tests {
			t.Run(name, func(t *testing.T) {
				t.Parallel()

				_, err := Load(validEnv(overrides))
				if err == nil {
					t.Fatal("Load() error = nil, want a refusal")
				}

				if strings.Contains(err.Error(), "a-graph-secret") {
					t.Fatalf("Load() error = %v, want it never to carry a client secret's value", err)
				}
			})
		}
	})

	t.Run("provider configuration refusals", func(t *testing.T) {
		t.Parallel()

		google := func(overrides map[string]string) map[string]string {
			env := map[string]string{
				"OIDC_PROVIDERS":            "google",
				"OIDC_REDIRECT_BASE_URL":    "https://calbridge.example.com",
				"OIDC_GOOGLE_ISSUER":        "https://accounts.google.com",
				"OIDC_GOOGLE_CLIENT_ID":     "a-google-client",
				"OIDC_GOOGLE_CLIENT_SECRET": "a-google-secret",
			}
			for key, value := range overrides {
				if value == "" {
					delete(env, key)

					continue
				}
				env[key] = value
			}

			return env
		}

		tests := []struct {
			name     string
			env      map[string]string
			wantCode oidc.SetCode
		}{
			{
				name:     "a provider with no secret",
				env:      google(map[string]string{"OIDC_GOOGLE_CLIENT_SECRET": ""}),
				wantCode: oidc.CodeMissing,
			},
			{
				name:     "a provider with no client id",
				env:      google(map[string]string{"OIDC_GOOGLE_CLIENT_ID": ""}),
				wantCode: oidc.CodeMissing,
			},
			{
				name:     "a provider with no issuer",
				env:      google(map[string]string{"OIDC_GOOGLE_ISSUER": ""}),
				wantCode: oidc.CodeMissing,
			},
			{
				name:     "a provider with no redirect",
				env:      google(map[string]string{"OIDC_REDIRECT_BASE_URL": ""}),
				wantCode: oidc.CodeMissing,
			},
			{
				name:     "a secret and its file",
				env:      google(map[string]string{"OIDC_GOOGLE_CLIENT_SECRET_FILE": "/run/secrets/google"}),
				wantCode: oidc.CodeConflict,
			},
			{
				name:     "a name that is not a valid provider name",
				env:      google(map[string]string{"OIDC_PROVIDERS": "Google"}),
				wantCode: oidc.CodeName,
			},
			{
				name:     "the reserved callback name",
				env:      google(map[string]string{"OIDC_PROVIDERS": "callback"}),
				wantCode: oidc.CodeName,
			},
			{
				name:     "a name listed twice",
				env:      google(map[string]string{"OIDC_PROVIDERS": "google,google"}),
				wantCode: oidc.CodeDuplicate,
			},
			{
				name: "a redirect base with no provider",
				env: map[string]string{
					"OIDC_REDIRECT_BASE_URL": "https://calbridge.example.com",
				},
				wantCode: oidc.CodeInvalid,
			},
			{
				name:     "a redirect base with a query",
				env:      google(map[string]string{"OIDC_REDIRECT_BASE_URL": "https://calbridge.example.com?x=1"}),
				wantCode: oidc.CodeInvalid,
			},
		}

		for _, tc := range tests {
			t.Run(tc.name, func(t *testing.T) {
				t.Parallel()

				_, err := Load(validEnv(tc.env))

				var setErr *oidc.SetError
				if !errors.As(err, &setErr) || setErr.Code != tc.wantCode {
					t.Fatalf("Load() error = %v, want an oidc.SetError with code %q", err, tc.wantCode)
				}

				if strings.Contains(err.Error(), "a-google-secret") {
					t.Fatalf("Load() error = %v, want it never to carry a client secret's value", err)
				}
			})
		}
	})

	t.Run("two providers with one issuer are refused", func(t *testing.T) {
		t.Parallel()

		tests := []struct {
			name         string
			secondIssuer string
		}{
			{name: "the same issuer", secondIssuer: "https://accounts.google.com"},
			{name: "the same issuer with a trailing slash", secondIssuer: "https://accounts.google.com/"},
		}

		for _, tc := range tests {
			t.Run(tc.name, func(t *testing.T) {
				t.Parallel()

				_, err := Load(validEnv(map[string]string{
					"OIDC_PROVIDERS":                "google,google-two",
					"OIDC_REDIRECT_BASE_URL":        "https://calbridge.example.com",
					"OIDC_GOOGLE_ISSUER":            "https://accounts.google.com",
					"OIDC_GOOGLE_CLIENT_ID":         "a-google-client",
					"OIDC_GOOGLE_CLIENT_SECRET":     "a-google-secret",
					"OIDC_GOOGLE_TWO_ISSUER":        tc.secondIssuer,
					"OIDC_GOOGLE_TWO_CLIENT_ID":     "another-google-client",
					"OIDC_GOOGLE_TWO_CLIENT_SECRET": "another-google-secret",
				}))
				if err == nil {
					t.Fatal("Load() error = nil, want two providers with one issuer refused")
				}

				if !strings.Contains(err.Error(), "OIDC_GOOGLE_TWO_ISSUER") {
					t.Errorf("Load() error = %v, want it to name the second provider's issuer variable", err)
				}

				if strings.Contains(err.Error(), "accounts.google.com") || strings.Contains(err.Error(), "secret") {
					t.Errorf("Load() error = %v, want it never to carry the issuer or a secret", err)
				}
			})
		}
	})

	t.Run("no public site url is configured by default", func(t *testing.T) {
		t.Parallel()

		cfg, err := Load(validEnv(nil))
		if err != nil {
			t.Fatalf("Load() error = %v", err)
		}
		if cfg.PublicSiteURL != "" {
			t.Errorf("PublicSiteURL = %q, want empty by default", cfg.PublicSiteURL)
		}
	})

	t.Run("public site url override drops a trailing slash", func(t *testing.T) {
		t.Parallel()

		cfg, err := Load(validEnv(map[string]string{"PUBLIC_SITE_URL": "https://calbridge.example.com/"}))
		if err != nil {
			t.Fatalf("Load() error = %v", err)
		}
		if cfg.PublicSiteURL != "https://calbridge.example.com" {
			t.Errorf("PublicSiteURL = %q, want the trailing slash dropped", cfg.PublicSiteURL)
		}
	})

	t.Run("public site url refusals", func(t *testing.T) {
		t.Parallel()

		// "carries credentials" is the case that keeps this check and the
		// landing server's own APP_URL check at one strictness: the
		// landing side reads its URL through envconf's Loader.URL, which
		// refuses user information, and a value accepted on one host and
		// refused on the other is a deployment that half starts.
		tests := map[string]string{
			"not absolute":                        "calbridge.example.com",
			"carries a path":                      "https://calbridge.example.com/imprint",
			"carries a query":                     "https://calbridge.example.com?ref=app",
			"carries a fragment":                  "https://calbridge.example.com#imprint",
			"carries credentials":                 "https://user:a-password@calbridge.example.com",
			"carries credentials with no scheme":  "user:a-password@calbridge.example.com",
			"carries a bare user with no scheme":  "user@calbridge.example.com",
			"carries credentials and a path only": "https://user:a-password@calbridge.example.com/imprint",
		}

		for name, value := range tests {
			t.Run(name, func(t *testing.T) {
				t.Parallel()

				_, err := Load(validEnv(map[string]string{"PUBLIC_SITE_URL": value}))
				if err == nil {
					t.Fatal("Load() error = nil, want a refusal")
				}
				if !strings.Contains(err.Error(), "PUBLIC_SITE_URL") {
					t.Errorf("error %q does not mention PUBLIC_SITE_URL", err)
				}
			})
		}
	})

	// A value that forgot its scheme is covered alongside the complete
	// one: url.Parse reads "user" as the scheme there and leaves User
	// nil, so the refusal has to come from a check of its own, and
	// without one the generic "not an absolute URL" message quotes the
	// password.
	t.Run("the credentials refusal names credentials and repeats none of them", func(t *testing.T) {
		t.Parallel()

		const password = "not-for-a-log-line"

		values := map[string]string{
			"with a scheme":    "https://user:" + password + "@calbridge.example.com",
			"with no scheme":   "user:" + password + "@calbridge.example.com",
			"with a path, too": "user:" + password + "@calbridge.example.com/imprint",
		}

		for name, value := range values {
			t.Run(name, func(t *testing.T) {
				t.Parallel()

				_, err := Load(validEnv(map[string]string{"PUBLIC_SITE_URL": value}))
				if err == nil {
					t.Fatal("Load() error = nil, want a refusal")
				}
				if !strings.Contains(err.Error(), "must not contain credentials") {
					t.Errorf("error %q does not name the credentials as the problem", err)
				}
				if strings.Contains(err.Error(), password) {
					t.Errorf("error %q repeats the password out of the URL", err)
				}
			})
		}
	})

	t.Run("no mcp public url is configured by default", func(t *testing.T) {
		t.Parallel()

		cfg, err := Load(validEnv(nil))
		if err != nil {
			t.Fatalf("Load() error = %v", err)
		}
		if cfg.MCPPublicURL != "" {
			t.Errorf("MCPPublicURL = %q, want empty by default", cfg.MCPPublicURL)
		}
	})

	t.Run("mcp public url is accepted with the endpoint path", func(t *testing.T) {
		t.Parallel()

		tests := map[string]string{
			"plain":               "https://mcp.calbridge.example.com/mcp",
			"trailing slash":      "https://mcp.calbridge.example.com/mcp/",
			"plain http and port": "http://localhost:8091/mcp",
		}

		for name, value := range tests {
			t.Run(name, func(t *testing.T) {
				t.Parallel()

				cfg, err := Load(validEnv(map[string]string{"MCP_PUBLIC_URL": value}))
				if err != nil {
					t.Fatalf("Load() error = %v", err)
				}
				if want := strings.TrimSuffix(value, "/"); cfg.MCPPublicURL != want {
					t.Errorf("MCPPublicURL = %q, want %q", cfg.MCPPublicURL, want)
				}
				if !strings.HasSuffix(cfg.MCPPublicURL, "/mcp") {
					t.Errorf("MCPPublicURL = %q, want it to end in /mcp", cfg.MCPPublicURL)
				}
			})
		}
	})

	t.Run("mcp public url refusals", func(t *testing.T) {
		t.Parallel()

		tests := map[string]string{
			"not absolute":                       "mcp.calbridge.example.com/mcp",
			"another scheme":                     "ftp://mcp.calbridge.example.com/mcp",
			"no path":                            "https://mcp.calbridge.example.com",
			"another path":                       "https://mcp.calbridge.example.com/api/mcp",
			"a path below the endpoint":          "https://mcp.calbridge.example.com/mcp/tools",
			"carries a query":                    "https://mcp.calbridge.example.com/mcp?token=x",
			"carries a fragment":                 "https://mcp.calbridge.example.com/mcp#tools",
			"carries credentials":                "https://user:a-password@mcp.calbridge.example.com/mcp",
			"carries credentials with no scheme": "user:a-password@mcp.calbridge.example.com/mcp",
			"a wildcard host":                    "https://*.calbridge.example.com/mcp",
		}

		for name, value := range tests {
			t.Run(name, func(t *testing.T) {
				t.Parallel()

				_, err := Load(validEnv(map[string]string{"MCP_PUBLIC_URL": value}))
				if err == nil {
					t.Fatal("Load() error = nil, want a refusal")
				}
				if !strings.Contains(err.Error(), "MCP_PUBLIC_URL") {
					t.Errorf("error %q does not mention MCP_PUBLIC_URL", err)
				}
				if strings.Contains(err.Error(), "a-password") {
					t.Errorf("error %q repeats the password out of the URL", err)
				}
			})
		}
	})

	t.Run("mcp public url wildcard refusal names no value", func(t *testing.T) {
		t.Parallel()

		_, err := Load(validEnv(map[string]string{"MCP_PUBLIC_URL": "https://*.calbridge.example.com/mcp"}))
		if err == nil {
			t.Fatal("Load() error = nil, want a refusal")
		}
		if !strings.Contains(err.Error(), "wildcard") {
			t.Errorf("error %q does not name the wildcard", err)
		}
		if strings.Contains(err.Error(), "calbridge.example.com") {
			t.Errorf("error %q repeats the value", err)
		}
	})
}

// TestMCPEndpointPathMatchesTheServer is the drift check between the URL
// the token page hands a client and the path cmd/calbridge-mcp serves.
// checkMCPPublicURL accepts mcpEndpointPath alone, so the two must agree.
func TestMCPEndpointPathMatchesTheServer(t *testing.T) {
	t.Parallel()

	if mcpEndpointPath != mcp.Path {
		t.Errorf("mcpEndpointPath = %q, internal/mcp serves %q", mcpEndpointPath, mcp.Path)
	}
}

// TestCheckPublicSiteURLAcceptsATrailingSlash pins the direction the two
// validators agree on, and does it against checkPublicSiteURL itself
// rather than through Load: Load trims a trailing slash before calling
// this function, so a Load test alone would keep passing while the check
// drifted away from envconf's Loader.URL, which the landing server's
// APP_URL goes through and which accepts the same value. The landing
// side's TestLoadDropsATrailingSlashFromAppURL is this test's other
// half.
func TestCheckPublicSiteURLAcceptsATrailingSlash(t *testing.T) {
	t.Parallel()

	if err := checkPublicSiteURL("https://calbridge.example.com/"); err != nil {
		t.Errorf("checkPublicSiteURL() error = %v, want a trailing slash accepted", err)
	}
}

// TestLoadReadsTheRegistrationSwitch: registration stays open for a
// deployment that sets nothing, and a value that is not a boolean is a
// startup error rather than a quietly open instance.
func TestLoadReadsTheRegistrationSwitch(t *testing.T) {
	t.Parallel()

	tests := map[string]struct {
		value      string
		want       bool
		wantFailed bool
	}{
		"not set":     {value: "", want: false},
		"true":        {value: "true", want: true},
		"false":       {value: "false", want: false},
		"not boolean": {value: "closed", wantFailed: true},
	}

	for name, test := range tests {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			cfg, err := Load(validEnv(map[string]string{"REGISTRATION_CLOSED": test.value}))
			if test.wantFailed {
				if err == nil {
					t.Fatal("Load() error = nil, want an error for a REGISTRATION_CLOSED that is not a boolean")
				}

				return
			}

			if err != nil {
				t.Fatalf("Load() error = %v", err)
			}

			if cfg.RegistrationClosed != test.want {
				t.Fatalf("RegistrationClosed = %v, want %v", cfg.RegistrationClosed, test.want)
			}
		})
	}
}

// TestNamesCredentialsBeforeHost covers the shapes the credentials check
// has to tell apart, the scheme-less one above all.
func TestNamesCredentialsBeforeHost(t *testing.T) {
	t.Parallel()

	cases := map[string]bool{
		"https://calbridge.example.com":         false,
		"https://calbridge.example.com/imprint": false,
		"calbridge.example.com":                 false,
		"":                                      false,
		"https://calbridge.example.com/mail@example.com":     false,
		"https://calbridge.example.com?reply-to=a@example.c": false,
		"https://user:secret@calbridge.example.com":          true,
		"user:secret@calbridge.example.com":                  true,
		"user@calbridge.example.com":                         true,
		"  user:secret@calbridge.example.com  ":              true,
		"http://user:secret@calbridge.example.com/imprint":   true,
	}

	for value, want := range cases {
		t.Run(value, func(t *testing.T) {
			t.Parallel()

			if got := namesCredentialsBeforeHost(value); got != want {
				t.Errorf("namesCredentialsBeforeHost(%q) = %v, want %v", value, got, want)
			}
		})
	}
}

// TestLoadWithNilGetenvReadsTheRealProcessEnvironment is its own top
// level test, not a TestLoad subtest: t.Setenv forbids a parallel
// ancestor, and TestLoad's own subtests above all call t.Parallel(). It
// sets every required variable itself, through t.Setenv, rather than
// relying on validEnv's map, since Load(nil) reads the real process
// environment, not a map.
func TestLoadWithNilGetenvReadsTheRealProcessEnvironment(t *testing.T) {
	t.Setenv("LISTEN_ADDR", "")
	t.Setenv("LOG_LEVEL", "")
	t.Setenv("DATABASE_URL", "postgres://localhost:5432/calbridge?sslmode=disable")
	t.Setenv("DATABASE_USER", "calbridge")
	t.Setenv("DATABASE_PASSWORD", "a-password")
	t.Setenv("ENCRYPTION_KEY", hex.EncodeToString(make([]byte, 32)))

	cfg, err := Load(nil)
	if err != nil {
		t.Fatalf("Load() error = %v", err)
	}
	if cfg.ListenAddr != ":8080" {
		t.Errorf("ListenAddr = %q, want default :8080", cfg.ListenAddr)
	}
}
