// SPDX-License-Identifier: Elastic-2.0

package config_test

import (
	"fmt"
	"log/slog"
	"strings"
	"testing"
	"time"

	"github.com/google/go-cmp/cmp"
	"github.com/google/go-cmp/cmp/cmpopts"

	"github.com/ostendorf-cloud/calbridge/internal/config"
)

func lookup(env map[string]string) config.Lookup {
	return func(name string) (string, bool) {
		v, ok := env[name]
		return v, ok
	}
}

func validEnv() map[string]string {
	return map[string]string{"CALBRIDGE_DATABASE_URL": "postgres://db:5432/c"}
}

func TestLoadDefaults(t *testing.T) {
	t.Parallel()

	got, err := config.Load(lookup(validEnv()))
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	want := config.Config{
		ListenAddr:   ":8080",
		MetricsAddr:  ":9090",
		DatabaseURL:  "postgres://db:5432/c",
		DatabaseWait: time.Minute,
		LogLevel:     slog.LevelInfo,
	}
	if diff := cmp.Diff(want, got, cmpopts.EquateEmpty()); diff != "" {
		t.Errorf("config mismatch (-want +got):\n%s", diff)
	}
}

func TestLoadValues(t *testing.T) {
	t.Parallel()

	env := validEnv()
	env["CALBRIDGE_LISTEN_ADDR"] = "127.0.0.1:9000"
	env["CALBRIDGE_METRICS_ADDR"] = "127.0.0.1:9001"
	env["CALBRIDGE_ALLOWED_ORIGINS"] = "https://App.Example.com, http://localhost:3000/"
	env["CALBRIDGE_ALLOWED_HOSTS"] = "API.example.com,localhost:8080"
	env["CALBRIDGE_LOG_LEVEL"] = "debug"
	env["CALBRIDGE_APP_URL"] = "https://app.example.com/"
	env["CALBRIDGE_API_URL"] = "https://api.example.com"
	env["CALBRIDGE_SHUTDOWN_DRAIN_DELAY"] = "5s"

	got, err := config.Load(lookup(env))
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	want := config.Config{
		ListenAddr:         "127.0.0.1:9000",
		MetricsAddr:        "127.0.0.1:9001",
		DatabaseURL:        "postgres://db:5432/c",
		DatabaseWait:       time.Minute,
		AllowedOrigins:     []string{"https://app.example.com", "http://localhost:3000"},
		AllowedHosts:       []string{"api.example.com", "localhost:8080"},
		LogLevel:           slog.LevelDebug,
		AppURL:             "https://app.example.com",
		APIURL:             "https://api.example.com",
		ShutdownDrainDelay: 5 * time.Second,
	}
	if diff := cmp.Diff(want, got, cmpopts.EquateEmpty()); diff != "" {
		t.Errorf("config mismatch (-want +got):\n%s", diff)
	}
}

func TestLoadErrors(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name string
		env  map[string]string
		want string
	}{
		{"no database", map[string]string{}, "CALBRIDGE_DATABASE_URL: is required"},
		{"bad database", map[string]string{"CALBRIDGE_DATABASE_URL": "://x"}, "not a valid PostgreSQL connection string"},
		{"same address", map[string]string{"CALBRIDGE_DATABASE_URL": "postgres://d/c", "CALBRIDGE_LISTEN_ADDR": ":1", "CALBRIDGE_METRICS_ADDR": ":1"}, "must differ"},
		{"bad origin", map[string]string{"CALBRIDGE_DATABASE_URL": "postgres://d/c", "CALBRIDGE_ALLOWED_ORIGINS": "app.example.com"}, "is not an origin"},
		{"bad host", map[string]string{"CALBRIDGE_DATABASE_URL": "postgres://d/c", "CALBRIDGE_ALLOWED_HOSTS": "a b"}, "is not a host name"},
		{"bad app url", map[string]string{"CALBRIDGE_DATABASE_URL": "postgres://d/c", "CALBRIDGE_APP_URL": "https://app.example.com/x"}, "CALBRIDGE_APP_URL"},
		{"bad level", map[string]string{"CALBRIDGE_DATABASE_URL": "postgres://d/c", "CALBRIDGE_LOG_LEVEL": "loud"}, "must be debug, info, warn or error"},
		{"bad drain", map[string]string{"CALBRIDGE_DATABASE_URL": "postgres://d/c", "CALBRIDGE_SHUTDOWN_DRAIN_DELAY": "2m"}, "SHUTDOWN_DRAIN_DELAY"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			_, err := config.Load(lookup(tt.env))
			if err == nil || !strings.Contains(err.Error(), tt.want) {
				t.Fatalf("Load error = %v, want it to contain %q", err, tt.want)
			}
		})
	}
}

func TestLoadReportsEveryProblem(t *testing.T) {
	t.Parallel()

	_, err := config.Load(lookup(map[string]string{"CALBRIDGE_LOG_LEVEL": "loud"}))
	if err == nil {
		t.Fatal("Load succeeded")
	}
	for _, want := range []string{"DATABASE_URL", "LOG_LEVEL"} {
		if !strings.Contains(err.Error(), want) {
			t.Errorf("error %q does not name %s", err, want)
		}
	}
}

func TestSecretIsRedacted(t *testing.T) {
	t.Parallel()

	s := config.Secret("postgres://user:hunter2@db/c")
	for _, got := range []string{
		s.String(),
		fmt.Sprintf("%v", s),
		fmt.Sprintf("%+v", s),
		fmt.Sprintf("%#v", s),
		fmt.Sprint(slog.Any("db", s).Value.Resolve()),
	} {
		if strings.Contains(got, "hunter2") {
			t.Errorf("secret leaked: %q", got)
		}
	}
	text, err := s.MarshalText()
	if err != nil || strings.Contains(string(text), "hunter2") {
		t.Errorf("MarshalText = %q, %v", text, err)
	}
	if s.Reveal() != "postgres://user:hunter2@db/c" { //nolint:gosec // A test value, not a credential.
		t.Error("Reveal does not return the value")
	}
}

func TestSecretFromFile(t *testing.T) {
	t.Parallel()

	file := t.TempDir() + "/url"
	if err := writeFile(file, "postgres://db/c\n"); err != nil {
		t.Fatal(err)
	}
	got, err := config.Load(lookup(map[string]string{"CALBRIDGE_DATABASE_URL_FILE": file}))
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	if got.DatabaseURL.Reveal() != "postgres://db/c" {
		t.Errorf("DatabaseURL = %q", got.DatabaseURL.Reveal())
	}
	_, err = config.Load(lookup(map[string]string{"CALBRIDGE_DATABASE_URL_FILE": file, "CALBRIDGE_DATABASE_URL": "postgres://db/c"}))
	if err == nil || !strings.Contains(err.Error(), "not both") {
		t.Errorf("both set: error = %v", err)
	}
}

func TestValidateServe(t *testing.T) {
	t.Parallel()

	cfg, err := config.Load(lookup(validEnv()))
	if err != nil {
		t.Fatal(err)
	}
	err = cfg.ValidateServe()
	if err == nil || !strings.Contains(err.Error(), "ALLOWED_ORIGINS") || !strings.Contains(err.Error(), "ALLOWED_HOSTS") {
		t.Errorf("ValidateServe = %v", err)
	}
	cfg.AllowedOrigins = []string{"https://app.example.com"}
	cfg.AllowedHosts = []string{"api.example.com"}
	if err := cfg.ValidateServe(); err != nil {
		t.Errorf("ValidateServe = %v", err)
	}
}

func TestLoadListenAddr(t *testing.T) {
	t.Parallel()

	got, err := config.LoadListenAddr(lookup(map[string]string{"CALBRIDGE_LISTEN_ADDR": ":9"}))
	if err != nil || got != ":9" {
		t.Errorf("LoadListenAddr = %q, %v", got, err)
	}
	if _, err := config.LoadListenAddr(lookup(map[string]string{"CALBRIDGE_LISTEN_ADDR": "nope"})); err == nil {
		t.Error("a bad address was accepted")
	}
}
