// Copyright 2026 Simon Ostendorf
// SPDX-License-Identifier: Elastic-2.0

package main

import (
	"encoding/hex"
	"errors"
	"net/url"
	"strings"
	"testing"

	"github.com/ostendorf-cloud/calbridge/internal/config"
	"github.com/ostendorf-cloud/calbridge/internal/httpapi"
	"github.com/ostendorf-cloud/calbridge/internal/provider"
	"github.com/ostendorf-cloud/calbridge/internal/provider/google"
)

func loadConfig(t *testing.T, extra map[string]string) config.Config {
	t.Helper()

	env := map[string]string{
		"DATABASE_URL":      "postgres://localhost:5432/calbridge?sslmode=disable",
		"DATABASE_USER":     "calbridge",
		"DATABASE_PASSWORD": "a-password",
		"ENCRYPTION_KEY":    hex.EncodeToString(make([]byte, 32)),
	}

	for k, v := range extra {
		env[k] = v
	}

	cfg, err := config.Load(func(key string) string { return env[key] })
	if err != nil {
		t.Fatalf("config.Load() error = %v", err)
	}

	return cfg
}

func TestNewGoogleConnector(t *testing.T) {
	t.Parallel()

	t.Run("without a client there is no connector", func(t *testing.T) {
		t.Parallel()

		if got := newGoogleConnector(loadConfig(t, nil)); got != nil {
			t.Errorf("newGoogleConnector() = %v, want nil", got)
		}
	})

	t.Run("a configured client builds one that asks for consent at the mounted route", func(t *testing.T) {
		t.Parallel()

		cfg := loadConfig(t, map[string]string{
			"APP_URL":                       "https://calbridge.example.com",
			"GOOGLE_CALENDAR_CLIENT_ID":     "a-calendar-client",
			"GOOGLE_CALENDAR_CLIENT_SECRET": "a-calendar-secret",
		})

		connector := newGoogleConnector(cfg)
		if connector == nil {
			t.Fatal("newGoogleConnector() = nil, want a connector")
		}

		got, err := googleOAuth{connector: connector}.AuthURL("a-state", "a-verifier")
		if err != nil {
			t.Fatalf("AuthURL() error = %v", err)
		}

		parsed, err := url.Parse(got)
		if err != nil {
			t.Fatalf("parse the consent address: %v", err)
		}

		redirect := parsed.Query().Get("redirect_uri")
		if !strings.HasSuffix(redirect, httpapi.GoogleConnectionCallbackPath) {
			t.Errorf("redirect_uri = %q, want it to end with the mounted route %q",
				redirect, httpapi.GoogleConnectionCallbackPath)
		}

		if parsed.Query().Get("state") != "a-state" {
			t.Errorf("state = %q, want the caller's", parsed.Query().Get("state"))
		}

		if parsed.Query().Get("code_challenge") == "" || parsed.Query().Get("code_challenge_method") != "S256" {
			t.Errorf("consent address %q carries no S256 code challenge", got)
		}
	})
}

func TestGoogleOAuth(t *testing.T) {
	t.Parallel()

	adapter := googleOAuth{connector: google.New()}

	t.Run("names its provider", func(t *testing.T) {
		t.Parallel()

		if adapter.Provider() != google.ID {
			t.Errorf("Provider() = %q, want %q", adapter.Provider(), google.ID)
		}
	})

	t.Run("a credential of another provider is refused", func(t *testing.T) {
		t.Parallel()

		_, err := adapter.Encode(foreignCredential{})
		if !errors.Is(err, provider.ErrCredentialMismatch) {
			t.Errorf("Encode() error = %v, want ErrCredentialMismatch", err)
		}
	})

	t.Run("an unconfigured connector builds no consent address", func(t *testing.T) {
		t.Parallel()

		if _, err := adapter.AuthURL("a-state", "a-verifier"); !errors.Is(err, google.ErrNotConfigured) {
			t.Errorf("AuthURL() error = %v, want ErrNotConfigured", err)
		}
	})
}

type foreignCredential struct{}

func (foreignCredential) Provider() provider.ID { return "other" }

func (foreignCredential) Connection() string { return "x" }
