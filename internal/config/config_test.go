// SPDX-License-Identifier: Elastic-2.0

package config_test

import (
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/x509"
	"encoding/pem"
	"fmt"
	"io/fs"
	"log/slog"
	"maps"
	"os"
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

var defaultShare = config.ShareLimits{MaxOpenOffers: 10, MaxAccepted: 20, MaxOffersPerDay: 5, OfferTTL: 336 * time.Hour}

func TestLoadDefaults(t *testing.T) {
	t.Parallel()

	got, err := config.Load(lookup(validEnv()))
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	want := config.Config{
		ListenAddr:                   ":8080",
		MetricsAddr:                  ":9090",
		DatabaseURL:                  "postgres://db:5432/c",
		DatabaseWait:                 time.Minute,
		LogLevel:                     slog.LevelInfo,
		Share:                        defaultShare,
		AuthRateLimit:                20,
		ConnectionMaxPerOrganization: 20,
		SMTP:                         config.SMTP{Port: 587},
		Microsoft:                    config.Microsoft{Tenant: "common"},
		SyncInterval:                 5 * time.Minute,
		SyncRatePerGrant:             5, SyncBurstPerGrant: 10,
	}
	if diff := cmp.Diff(want, got, cmpopts.EquateEmpty(), cmp.Comparer(func(a, b config.SigningKey) bool { return a.Key() == b.Key() })); diff != "" {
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
		ListenAddr:                   "127.0.0.1:9000",
		MetricsAddr:                  "127.0.0.1:9001",
		DatabaseURL:                  "postgres://db:5432/c",
		DatabaseWait:                 time.Minute,
		AllowedOrigins:               []string{"https://app.example.com", "http://localhost:3000"},
		AllowedHosts:                 []string{"api.example.com", "localhost:8080"},
		LogLevel:                     slog.LevelDebug,
		AppURL:                       "https://app.example.com",
		APIURL:                       "https://api.example.com",
		ShutdownDrainDelay:           5 * time.Second,
		Share:                        defaultShare,
		AuthRateLimit:                20,
		ConnectionMaxPerOrganization: 20,
		SMTP:                         config.SMTP{Port: 587},
		Microsoft:                    config.Microsoft{Tenant: "common"},
		SyncInterval:                 5 * time.Minute,
		SyncRatePerGrant:             5, SyncBurstPerGrant: 10,
	}
	if diff := cmp.Diff(want, got, cmpopts.EquateEmpty(), cmp.Comparer(func(a, b config.SigningKey) bool { return a.Key() == b.Key() })); diff != "" {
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
		{"bad migration database", map[string]string{"CALBRIDGE_DATABASE_URL": "postgres://d/c", "CALBRIDGE_MIGRATION_DATABASE_URL": "://x"}, "CALBRIDGE_MIGRATION_DATABASE_URL: is not a valid PostgreSQL connection string"},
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

func TestValidateMigrate(t *testing.T) {
	t.Parallel()

	cfg, err := config.Load(lookup(validEnv()))
	if err != nil {
		t.Fatal(err)
	}
	err = cfg.ValidateMigrate()
	if err == nil || !strings.Contains(err.Error(), "CALBRIDGE_MIGRATION_DATABASE_URL: is required") {
		t.Errorf("ValidateMigrate = %v", err)
	}
	env := validEnv()
	env["CALBRIDGE_MIGRATION_DATABASE_URL"] = "postgres://owner:secret@db:5432/c"
	cfg, err = config.Load(lookup(env))
	if err != nil {
		t.Fatal(err)
	}
	if err := cfg.ValidateMigrate(); err != nil {
		t.Errorf("ValidateMigrate = %v", err)
	}
	if got := cfg.MigrationDatabaseURL.Reveal(); got != "postgres://owner:secret@db:5432/c" { //nolint:gosec // A test value, not a credential.
		t.Errorf("MigrationDatabaseURL = %q", got)
	}
}

func TestMigrationURLFromFile(t *testing.T) {
	t.Parallel()

	file := t.TempDir() + "/url"
	if err := writeFile(file, "postgres://owner@db/c\n"); err != nil {
		t.Fatal(err)
	}
	env := validEnv()
	env["CALBRIDGE_MIGRATION_DATABASE_URL_FILE"] = file
	got, err := config.Load(lookup(env))
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	if got.MigrationDatabaseURL.Reveal() != "postgres://owner@db/c" {
		t.Errorf("MigrationDatabaseURL = %q", got.MigrationDatabaseURL.Reveal())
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

func TestLoadShareLimits(t *testing.T) {
	t.Parallel()

	env := validEnv()
	env["CALBRIDGE_SHARE_MAX_OPEN_OFFERS"] = "3"
	env["CALBRIDGE_SHARE_MAX_ACCEPTED"] = "4"
	env["CALBRIDGE_SHARE_MAX_OFFERS_PER_DAY"] = "2"
	env["CALBRIDGE_SHARE_OFFER_TTL"] = "48h"
	got, err := config.Load(lookup(env))
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	want := config.ShareLimits{MaxOpenOffers: 3, MaxAccepted: 4, MaxOffersPerDay: 2, OfferTTL: 48 * time.Hour}
	if got.Share != want {
		t.Errorf("Share = %+v, want %+v", got.Share, want)
	}
}

func TestLoadConnectionLimit(t *testing.T) {
	t.Parallel()

	got, err := config.Load(lookup(validEnv()))
	if err != nil || got.ConnectionMaxPerOrganization != 20 {
		t.Errorf("default = %d, %v, want 20", got.ConnectionMaxPerOrganization, err)
	}
	env := validEnv()
	env["CALBRIDGE_CONNECTION_MAX_PER_ORGANIZATION"] = "7"
	if got, err := config.Load(lookup(env)); err != nil || got.ConnectionMaxPerOrganization != 7 {
		t.Errorf("set = %d, %v, want 7", got.ConnectionMaxPerOrganization, err)
	}
	env["CALBRIDGE_CONNECTION_MAX_PER_ORGANIZATION"] = "0"
	if _, err := config.Load(lookup(env)); err == nil || !strings.Contains(err.Error(), "CALBRIDGE_CONNECTION_MAX_PER_ORGANIZATION") {
		t.Errorf("zero: error = %v", err)
	}
}

func TestLoadAuthRateLimit(t *testing.T) {
	t.Parallel()

	got, err := config.Load(lookup(validEnv()))
	if err != nil || got.AuthRateLimit != 20 {
		t.Errorf("default = %d, %v, want 20", got.AuthRateLimit, err)
	}
	env := validEnv()
	env["CALBRIDGE_AUTH_RATE_LIMIT"] = "200"
	if got, err := config.Load(lookup(env)); err != nil || got.AuthRateLimit != 200 {
		t.Errorf("set = %d, %v, want 200", got.AuthRateLimit, err)
	}
	env["CALBRIDGE_AUTH_RATE_LIMIT"] = "0"
	if _, err := config.Load(lookup(env)); err == nil || !strings.Contains(err.Error(), "CALBRIDGE_AUTH_RATE_LIMIT") {
		t.Errorf("zero: error = %v", err)
	}
}

func TestLoadShareLimitErrors(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name, key, value string
	}{
		{"zero open offers", "SHARE_MAX_OPEN_OFFERS", "0"},
		{"negative accepted", "SHARE_MAX_ACCEPTED", "-1"},
		{"text per day", "SHARE_MAX_OFFERS_PER_DAY", "many"},
		{"too many", "SHARE_MAX_ACCEPTED", "100001"},
		{"ttl too short", "SHARE_OFFER_TTL", "59m"},
		{"ttl too long", "SHARE_OFFER_TTL", "2161h"},
		{"ttl not a duration", "SHARE_OFFER_TTL", "14 days"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			env := validEnv()
			env["CALBRIDGE_"+tt.key] = tt.value
			_, err := config.Load(lookup(env))
			if err == nil || !strings.Contains(err.Error(), "CALBRIDGE_"+tt.key) {
				t.Fatalf("Load error = %v, want it to name %s", err, tt.key)
			}
		})
	}

	env := validEnv()
	env["CALBRIDGE_SHARE_MAX_OPEN_OFFERS"] = "0"
	env["CALBRIDGE_SHARE_OFFER_TTL"] = "1m"
	_, err := config.Load(lookup(env))
	if err == nil || !strings.Contains(err.Error(), "MAX_OPEN_OFFERS") || !strings.Contains(err.Error(), "OFFER_TTL") {
		t.Errorf("both problems are not reported at once: %v", err)
	}
}

func TestLoadSMTP(t *testing.T) {
	t.Parallel()

	env := validEnv()
	env["CALBRIDGE_SMTP_HOST"] = "SMTP.Example.org"
	env["CALBRIDGE_SMTP_PORT"] = "465"
	env["CALBRIDGE_SMTP_USERNAME"] = "mailer"
	env["CALBRIDGE_SMTP_PASSWORD"] = "hunter2"
	env["CALBRIDGE_SMTP_FROM"] = "calbridge@example.org"
	got, err := config.Load(lookup(env))
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	want := config.SMTP{Host: "smtp.example.org", Port: 465, Username: "mailer", Password: "hunter2", From: "calbridge@example.org"}
	if got.SMTP != want {
		t.Errorf("SMTP = %+v, want %+v", got.SMTP, want)
	}
	if !got.SMTP.Enabled() || got.SMTP.Local() {
		t.Errorf("Enabled = %v, Local = %v", got.SMTP.Enabled(), got.SMTP.Local())
	}
	if strings.Contains(fmt.Sprintf("%+v %v", got.SMTP, got.SMTP), "hunter2") {
		t.Error("the password shows in the formatted settings")
	}
}

func TestLoadSMTPLocalHost(t *testing.T) {
	t.Parallel()

	for _, host := range []string{"localhost", "127.0.0.1"} {
		env := validEnv()
		env["CALBRIDGE_SMTP_HOST"] = host
		env["CALBRIDGE_SMTP_FROM"] = "a@example.org"
		got, err := config.Load(lookup(env))
		if err != nil {
			t.Fatalf("%s: Load: %v", host, err)
		}
		if !got.SMTP.Local() {
			t.Errorf("%s is not local", host)
		}
	}
}

func TestLoadSMTPSender(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name     string
		value    string
		from     string
		fromName string
	}{
		{"name", "Calbridge <no-reply@example.org>", "no-reply@example.org", "Calbridge"},
		{"quoted name with a comma", `"Calbridge, Team" <a@example.org>`, "a@example.org", "Calbridge, Team"},
		{"name outside ASCII", "Zoës Kalender <a@example.org>", "a@example.org", "Zoës Kalender"},
		{"brackets without a name", "<a@example.org>", "a@example.org", ""},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			env := validEnv()
			env["CALBRIDGE_SMTP_HOST"] = "smtp.example.org"
			env["CALBRIDGE_SMTP_FROM"] = tt.value
			got, err := config.Load(lookup(env))
			if err != nil {
				t.Fatalf("Load: %v", err)
			}
			if got.SMTP.From != tt.from || got.SMTP.FromName != tt.fromName {
				t.Errorf("From = %q, FromName = %q, want %q and %q", got.SMTP.From, got.SMTP.FromName, tt.from, tt.fromName)
			}
		})
	}
}

func TestLoadSMTPErrors(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name string
		env  map[string]string
		want string
	}{
		{"host without from", map[string]string{"CALBRIDGE_SMTP_HOST": "smtp.example.org"}, "SMTP_FROM"},
		{"from without host", map[string]string{"CALBRIDGE_SMTP_FROM": "a@example.org"}, "SMTP_HOST"},
		{"bad from", map[string]string{"CALBRIDGE_SMTP_HOST": "smtp.example.org", "CALBRIDGE_SMTP_FROM": "Name"}, "SMTP_FROM"},
		{"two addresses", map[string]string{"CALBRIDGE_SMTP_HOST": "smtp.example.org", "CALBRIDGE_SMTP_FROM": "a@example.org, b@example.org"}, "SMTP_FROM"},
		{"two addresses, the first with a name", map[string]string{"CALBRIDGE_SMTP_HOST": "smtp.example.org", "CALBRIDGE_SMTP_FROM": "Name <a@example.org>, b@example.org"}, "SMTP_FROM"},
		{"line break in the name", map[string]string{"CALBRIDGE_SMTP_HOST": "smtp.example.org", "CALBRIDGE_SMTP_FROM": "Na\r\nme <a@example.org>"}, "SMTP_FROM"},
		{"header after the address", map[string]string{"CALBRIDGE_SMTP_HOST": "smtp.example.org", "CALBRIDGE_SMTP_FROM": "Name <a@example.org>\r\nBcc: x@example.org"}, "SMTP_FROM"},
		{"encoded line break in the name", map[string]string{"CALBRIDGE_SMTP_HOST": "smtp.example.org", "CALBRIDGE_SMTP_FROM": "=?utf-8?q?a=0D=0AB?= <a@example.org>"}, "SMTP_FROM"},
		{"local part that needs quotes", map[string]string{"CALBRIDGE_SMTP_HOST": "smtp.example.org", "CALBRIDGE_SMTP_FROM": `"a b"@example.org`}, "SMTP_FROM"},
		{"bad port", map[string]string{"CALBRIDGE_SMTP_HOST": "smtp.example.org", "CALBRIDGE_SMTP_FROM": "a@example.org", "CALBRIDGE_SMTP_PORT": "70000"}, "SMTP_PORT"},
		{"host with port", map[string]string{"CALBRIDGE_SMTP_HOST": "smtp.example.org:587", "CALBRIDGE_SMTP_FROM": "a@example.org"}, "SMTP_HOST"},
		{"user without password", map[string]string{"CALBRIDGE_SMTP_HOST": "smtp.example.org", "CALBRIDGE_SMTP_FROM": "a@example.org", "CALBRIDGE_SMTP_USERNAME": "u"}, "SMTP_USERNAME"},
		{"password without user", map[string]string{"CALBRIDGE_SMTP_HOST": "smtp.example.org", "CALBRIDGE_SMTP_FROM": "a@example.org", "CALBRIDGE_SMTP_PASSWORD": "p"}, "SMTP_USERNAME"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			env := validEnv()
			maps.Copy(env, tt.env)
			_, err := config.Load(lookup(env))
			if err == nil || !strings.Contains(err.Error(), tt.want) {
				t.Fatalf("Load error = %v, want it to contain %q", err, tt.want)
			}
			if strings.Contains(err.Error(), "\"p\"") {
				t.Errorf("the error shows the password: %v", err)
			}
		})
	}
}

func TestSMTPPasswordFromFile(t *testing.T) {
	t.Parallel()

	file := t.TempDir() + "/smtp"
	if err := writeFile(file, "s3cret\n"); err != nil {
		t.Fatal(err)
	}
	env := validEnv()
	env["CALBRIDGE_SMTP_HOST"] = "smtp.example.org"
	env["CALBRIDGE_SMTP_FROM"] = "a@example.org"
	env["CALBRIDGE_SMTP_USERNAME"] = "u"
	env["CALBRIDGE_SMTP_PASSWORD_FILE"] = file
	got, err := config.Load(lookup(env))
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	if got.SMTP.Password.Reveal() != "s3cret" {
		t.Errorf("password = %q", got.SMTP.Password.Reveal())
	}
	env["CALBRIDGE_SMTP_PASSWORD"] = "x"
	if _, err := config.Load(lookup(env)); err == nil || !strings.Contains(err.Error(), "not both") {
		t.Errorf("both set: error = %v", err)
	}
}

func TestMicrosoft(t *testing.T) {
	t.Parallel()

	secretFile := t.TempDir() + "/secret"
	if err := writeFile(secretFile, "s3cret\n"); err != nil {
		t.Fatal(err)
	}
	tests := []struct {
		name    string
		env     map[string]string
		want    config.Microsoft
		wantErr string
	}{
		{"off", nil, config.Microsoft{Tenant: "common"}, ""},
		{
			"on",
			map[string]string{"CALBRIDGE_MICROSOFT_CLIENT_ID": "id", "CALBRIDGE_MICROSOFT_CLIENT_SECRET": "s"},
			config.Microsoft{ClientID: "id", ClientSecret: "s", Tenant: "common"},
			"",
		},
		{
			"tenant and secret file",
			map[string]string{
				"CALBRIDGE_MICROSOFT_CLIENT_ID": "id", "CALBRIDGE_MICROSOFT_CLIENT_SECRET_FILE": secretFile,
				"CALBRIDGE_MICROSOFT_TENANT": "contoso.onmicrosoft.com",
			},
			config.Microsoft{ClientID: "id", ClientSecret: "s3cret", Tenant: "contoso.onmicrosoft.com"},
			"",
		},
		{
			"stand-in addresses",
			map[string]string{
				"CALBRIDGE_MICROSOFT_CLIENT_ID": "id", "CALBRIDGE_MICROSOFT_CLIENT_SECRET": "s",
				"CALBRIDGE_MICROSOFT_AUTH_URL":  "http://localhost:8091/common/oauth2/v2.0/authorize",
				"CALBRIDGE_MICROSOFT_LOGIN_URL": "http://microsoft-stub:8091",
				"CALBRIDGE_MICROSOFT_GRAPH_URL": "http://microsoft-stub:8091/v1.0",
			},
			config.Microsoft{
				ClientID: "id", ClientSecret: "s", Tenant: "common",
				AuthURL:  "http://localhost:8091/common/oauth2/v2.0/authorize",
				LoginURL: "http://microsoft-stub:8091", GraphURL: "http://microsoft-stub:8091/v1.0",
			},
			"",
		},
		{"bad auth address", map[string]string{"CALBRIDGE_MICROSOFT_AUTH_URL": "localhost:8091/authorize"}, config.Microsoft{}, "CALBRIDGE_MICROSOFT_AUTH_URL"},
		{"bad login address", map[string]string{"CALBRIDGE_MICROSOFT_LOGIN_URL": "ftp://stub"}, config.Microsoft{}, "CALBRIDGE_MICROSOFT_LOGIN_URL"},
		{"bad graph address", map[string]string{"CALBRIDGE_MICROSOFT_GRAPH_URL": "stub/v1.0"}, config.Microsoft{}, "CALBRIDGE_MICROSOFT_GRAPH_URL"},
		{"only id", map[string]string{"CALBRIDGE_MICROSOFT_CLIENT_ID": "id"}, config.Microsoft{}, "must be set together"},
		{"only secret", map[string]string{"CALBRIDGE_MICROSOFT_CLIENT_SECRET": "s"}, config.Microsoft{}, "must be set together"},
		{
			"bad tenant",
			map[string]string{"CALBRIDGE_MICROSOFT_TENANT": "a/b"},
			config.Microsoft{},
			"CALBRIDGE_MICROSOFT_TENANT",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			env := validEnv()
			for k, v := range tt.env {
				env[k] = v
			}
			got, err := config.Load(lookup(env))
			if tt.wantErr != "" {
				if err == nil || !strings.Contains(err.Error(), tt.wantErr) {
					t.Fatalf("error = %v, want it to contain %q", err, tt.wantErr)
				}
				return
			}
			if err != nil {
				t.Fatalf("Load: %v", err)
			}
			if got.Microsoft != tt.want {
				t.Errorf("Microsoft = %+v, want %+v", got.Microsoft, tt.want)
			}
			if got.Microsoft.Enabled() != (tt.want.ClientID != "") {
				t.Errorf("Enabled = %v", got.Microsoft.Enabled())
			}
		})
	}
}

func TestLoadMicrosoftNeedsTheSettings(t *testing.T) {
	t.Parallel()

	_, err := config.LoadMicrosoft(lookup(nil))
	if err == nil || !strings.Contains(err.Error(), "MICROSOFT_CLIENT_ID") {
		t.Errorf("error = %v", err)
	}
	got, err := config.LoadMicrosoft(lookup(map[string]string{
		"CALBRIDGE_MICROSOFT_CLIENT_ID": "id", "CALBRIDGE_MICROSOFT_CLIENT_SECRET": "s",
	}))
	if err != nil || got.ClientID != "id" || got.Tenant != "common" {
		t.Errorf("LoadMicrosoft = %+v, %v", got, err)
	}
}

func TestGoogle(t *testing.T) {
	t.Parallel()

	secretFile := t.TempDir() + "/secret"
	if err := writeFile(secretFile, "s3cret\n"); err != nil {
		t.Fatal(err)
	}
	tests := []struct {
		name    string
		env     map[string]string
		want    config.Google
		wantErr string
	}{
		{"neither", nil, config.Google{}, ""},
		{
			"both",
			map[string]string{"CALBRIDGE_GOOGLE_CLIENT_ID": "id", "CALBRIDGE_GOOGLE_CLIENT_SECRET": "s"},
			config.Google{ClientID: "id", ClientSecret: "s"},
			"",
		},
		{
			"secret from a file",
			map[string]string{"CALBRIDGE_GOOGLE_CLIENT_ID": "id", "CALBRIDGE_GOOGLE_CLIENT_SECRET_FILE": secretFile},
			config.Google{ClientID: "id", ClientSecret: "s3cret"},
			"",
		},
		{"only id", map[string]string{"CALBRIDGE_GOOGLE_CLIENT_ID": "id"}, config.Google{}, "must be set together"},
		{"only secret", map[string]string{"CALBRIDGE_GOOGLE_CLIENT_SECRET": "s"}, config.Google{}, "must be set together"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			env := validEnv()
			for k, v := range tt.env {
				env[k] = v
			}
			got, err := config.Load(lookup(env))
			if tt.wantErr != "" {
				if err == nil || !strings.Contains(err.Error(), tt.wantErr) {
					t.Fatalf("error = %v, want it to contain %q", err, tt.wantErr)
				}
				return
			}
			if err != nil {
				t.Fatalf("Load: %v", err)
			}
			if got.Google != tt.want {
				t.Errorf("Google = %+v, want %+v", got.Google, tt.want)
			}
			if got.Google.Enabled() != (tt.want.ClientID != "") {
				t.Errorf("Enabled = %v", got.Google.Enabled())
			}
		})
	}
}

func TestGoogleStandInAddresses(t *testing.T) {
	t.Parallel()

	for name, bad := range map[string]string{ //nolint:gosec // G101: addresses of a test, not credentials.
		"CALBRIDGE_GOOGLE_AUTH_URL":  "localhost:8090/authorize",
		"CALBRIDGE_GOOGLE_TOKEN_URL": "ftp://stub/token",
		"CALBRIDGE_GOOGLE_JWKS_URL":  "http://stub/jwks#keys",
		"CALBRIDGE_GOOGLE_ISSUER":    "http://user:pass@stub",
	} {
		env := validEnv()
		env[name] = bad
		if _, err := config.Load(lookup(env)); err == nil || !strings.Contains(err.Error(), strings.TrimPrefix(name, "CALBRIDGE_")) {
			t.Errorf("%s = %q: error = %v", name, bad, err)
		}
	}
}

func TestGoogleSecretStaysHidden(t *testing.T) {
	t.Parallel()

	env := validEnv()
	env["CALBRIDGE_GOOGLE_CLIENT_ID"] = "id"
	env["CALBRIDGE_GOOGLE_CLIENT_SECRET"] = "hunter2-secret"
	cfg, err := config.Load(lookup(env))
	if err != nil {
		t.Fatal(err)
	}
	for _, text := range []string{fmt.Sprintf("%v", cfg.Google), fmt.Sprintf("%+v", cfg), fmt.Sprintf("%#v", cfg.Google)} {
		if strings.Contains(text, "hunter2-secret") {
			t.Errorf("the secret shows in %q", text)
		}
	}
}

func TestValidateServeNeedsURLsForGoogle(t *testing.T) {
	t.Parallel()

	env := validEnv()
	env["CALBRIDGE_ALLOWED_ORIGINS"] = "http://localhost:3000"
	env["CALBRIDGE_ALLOWED_HOSTS"] = "localhost"
	env["CALBRIDGE_GOOGLE_CLIENT_ID"] = "id"
	env["CALBRIDGE_GOOGLE_CLIENT_SECRET"] = "s"
	delete(env, "CALBRIDGE_APP_URL")
	delete(env, "CALBRIDGE_API_URL")
	cfg, err := config.Load(lookup(env))
	if err != nil {
		t.Fatal(err)
	}
	err = cfg.ValidateServe()
	if err == nil || !strings.Contains(err.Error(), "APP_URL") || !strings.Contains(err.Error(), "API_URL") {
		t.Fatalf("ValidateServe = %v, want both URLs named", err)
	}
	cfg.AppURL, cfg.APIURL = "http://localhost:3000", "http://localhost:8080"
	if err := cfg.ValidateServe(); err != nil {
		t.Errorf("ValidateServe = %v", err)
	}
}

func TestGoogleCalendar(t *testing.T) {
	t.Parallel()

	secretFile := t.TempDir() + "/secret"
	if err := writeFile(secretFile, "s3cret\n"); err != nil {
		t.Fatal(err)
	}
	tests := []struct {
		name    string
		env     map[string]string
		want    config.GoogleCalendar
		wantErr string
	}{
		{"off", nil, config.GoogleCalendar{}, ""},
		{
			"on",
			map[string]string{"CALBRIDGE_GOOGLE_CALENDAR_CLIENT_ID": "id", "CALBRIDGE_GOOGLE_CALENDAR_CLIENT_SECRET": "s"},
			config.GoogleCalendar{ClientID: "id", ClientSecret: "s"},
			"",
		},
		{
			"secret file",
			map[string]string{"CALBRIDGE_GOOGLE_CALENDAR_CLIENT_ID": "id", "CALBRIDGE_GOOGLE_CALENDAR_CLIENT_SECRET_FILE": secretFile},
			config.GoogleCalendar{ClientID: "id", ClientSecret: "s3cret"},
			"",
		},
		{"only id", map[string]string{"CALBRIDGE_GOOGLE_CALENDAR_CLIENT_ID": "id"}, config.GoogleCalendar{}, "must be set together"},
		{"only secret", map[string]string{"CALBRIDGE_GOOGLE_CALENDAR_CLIENT_SECRET": "s"}, config.GoogleCalendar{}, "must be set together"},
		{
			"secret twice",
			map[string]string{
				"CALBRIDGE_GOOGLE_CALENDAR_CLIENT_ID": "id", "CALBRIDGE_GOOGLE_CALENDAR_CLIENT_SECRET": "s",
				"CALBRIDGE_GOOGLE_CALENDAR_CLIENT_SECRET_FILE": secretFile,
			},
			config.GoogleCalendar{},
			"not both",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			env := validEnv()
			for k, v := range tt.env {
				env[k] = v
			}
			got, err := config.Load(lookup(env))
			if tt.wantErr != "" {
				if err == nil || !strings.Contains(err.Error(), tt.wantErr) {
					t.Fatalf("error = %v, want it to contain %q", err, tt.wantErr)
				}
				return
			}
			if err != nil {
				t.Fatalf("Load: %v", err)
			}
			if got.GoogleCalendar != tt.want {
				t.Errorf("Google = %+v, want %+v", got.GoogleCalendar, tt.want)
			}
			if got.GoogleCalendar.Enabled() != (tt.want.ClientID != "") {
				t.Errorf("Enabled = %v", got.GoogleCalendar.Enabled())
			}
		})
	}
}

func TestLoadGoogleCalendarNeedsTheSettings(t *testing.T) {
	t.Parallel()

	_, err := config.LoadGoogleCalendar(lookup(nil))
	if err == nil || !strings.Contains(err.Error(), "GOOGLE_CALENDAR_CLIENT_ID") {
		t.Errorf("error = %v", err)
	}
	got, err := config.LoadGoogleCalendar(lookup(map[string]string{
		"CALBRIDGE_GOOGLE_CALENDAR_CLIENT_ID": "id", "CALBRIDGE_GOOGLE_CALENDAR_CLIENT_SECRET": "s",
	}))
	if err != nil || got.ClientID != "id" || got.ClientSecret.Reveal() != "s" {
		t.Errorf("LoadGoogle = %+v, %v", got, err)
	}
}

// keyText is a valid setting: two keys of 32 bytes.
const (
	keyA    = "AAECAwQFBgcICQoLDA0ODxAREhMUFRYXGBkaGxwdHh8="
	keyB    = "ICEiIyQlJicoKSorLC0uLzAxMjM0NTY3ODk6Ozw9Pj8="
	keyText = "a:" + keyA + ",b:" + keyB
)

func TestEncryption(t *testing.T) {
	t.Parallel()

	keyFile := t.TempDir() + "/keys"
	if err := writeFile(keyFile, keyText+"\n"); err != nil {
		t.Fatal(err)
	}
	tests := []struct {
		name    string
		env     map[string]string
		wantIDs []string
		wantID  string
		wantErr string
	}{
		{"none", nil, nil, "", ""},
		{"keys", map[string]string{"CALBRIDGE_ENCRYPTION_KEYS": keyText, "CALBRIDGE_ENCRYPTION_KEY_ID": "b"}, []string{"a", "b"}, "b", ""},
		{"file", map[string]string{"CALBRIDGE_ENCRYPTION_KEYS_FILE": keyFile, "CALBRIDGE_ENCRYPTION_KEY_ID": "a"}, []string{"a", "b"}, "a", ""},
		{"both", map[string]string{"CALBRIDGE_ENCRYPTION_KEYS": keyText, "CALBRIDGE_ENCRYPTION_KEYS_FILE": keyFile}, nil, "", "not both"},
		{"short key", map[string]string{"CALBRIDGE_ENCRYPTION_KEYS": "a:AAEC"}, nil, "", "ENCRYPTION_KEYS: entry 1: the key must be 32 bytes"},
		{"bad base64", map[string]string{"CALBRIDGE_ENCRYPTION_KEYS": "a:%%%"}, nil, "", "entry 1: the key is not standard base64"},
		{"duplicate", map[string]string{"CALBRIDGE_ENCRYPTION_KEYS": "a:" + keyA + ",a:" + keyB}, nil, "", `the ID "a" is used twice`},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			env := validEnv()
			for k, v := range tt.env {
				env[k] = v
			}
			got, err := config.Load(lookup(env))
			if tt.wantErr != "" {
				if err == nil || !strings.Contains(err.Error(), tt.wantErr) {
					t.Fatalf("error = %v, want it to contain %q", err, tt.wantErr)
				}
				return
			}
			if err != nil {
				t.Fatalf("Load: %v", err)
			}
			if got.Encryption.KeyID != tt.wantID || len(got.Encryption.Keys) != len(tt.wantIDs) {
				t.Errorf("Encryption = %v, want ID %q and keys %v", got.Encryption, tt.wantID, tt.wantIDs)
			}
			for _, id := range tt.wantIDs {
				if len(got.Encryption.Keys[id]) != 32 {
					t.Errorf("key %q has %d bytes", id, len(got.Encryption.Keys[id]))
				}
			}
		})
	}
}

func TestEncryptionNeverShowsAKey(t *testing.T) {
	t.Parallel()

	env := validEnv()
	env["CALBRIDGE_ENCRYPTION_KEYS"] = "a:" + keyA + ",b:" + keyB + ",c:" + keyA[:20]
	_, err := config.Load(lookup(env))
	if err == nil {
		t.Fatal("a short key was accepted")
	}
	if strings.Contains(err.Error(), keyA[:12]) || strings.Contains(err.Error(), keyB[:12]) {
		t.Errorf("the error shows a key: %v", err)
	}

	env["CALBRIDGE_ENCRYPTION_KEYS"] = keyText
	env["CALBRIDGE_ENCRYPTION_KEY_ID"] = "a"
	cfg, err := config.Load(lookup(env))
	if err != nil {
		t.Fatal(err)
	}
	for _, shown := range []string{
		fmt.Sprintf("%v", cfg.Encryption), fmt.Sprintf("%+v", cfg.Encryption), fmt.Sprintf("%#v", cfg.Encryption),
		fmt.Sprintf("%v", cfg), fmt.Sprint(slog.Any("keys", cfg.Encryption.Keys).Value.Resolve()),
	} {
		if strings.Contains(shown, keyA[:12]) || strings.Contains(shown, "[1 2 3") || strings.Contains(shown, "[0 1 2 3") {
			t.Errorf("a key is shown: %q", shown)
		}
	}
}

func TestSyncInterval(t *testing.T) {
	t.Parallel()

	tests := []struct {
		value string
		want  time.Duration
		bad   bool
	}{
		{"", 5 * time.Minute, false},
		{"1m", time.Minute, false},
		{"90s", 90 * time.Second, false},
		{"24h", 24 * time.Hour, false},
		{"59s", 0, true},
		{"25h", 0, true},
		{"0s", 0, true},
		{"-5m", 0, true},
		{"often", 0, true},
		{"5", 0, true},
	}
	for _, tt := range tests {
		t.Run(tt.value, func(t *testing.T) {
			t.Parallel()
			env := validEnv()
			if tt.value != "" {
				env["CALBRIDGE_SYNC_INTERVAL"] = tt.value
			}
			got, err := config.Load(lookup(env))
			if tt.bad {
				if err == nil || !strings.Contains(err.Error(), "CALBRIDGE_SYNC_INTERVAL") {
					t.Fatalf("error = %v", err)
				}
				return
			}
			if err != nil || got.SyncInterval != tt.want {
				t.Errorf("SyncInterval = %v, %v, want %v", got.SyncInterval, err, tt.want)
			}
		})
	}
}

func TestSyncRateAndBurstPerGrant(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name    string
		key     string
		value   string
		rate    float64
		burst   int
		wantBad bool
	}{
		{"defaults", "", "", 5, 10, false},
		{"rate", "CALBRIDGE_SYNC_RATE_PER_GRANT", "2.5", 2.5, 10, false},
		{"lowest rate", "CALBRIDGE_SYNC_RATE_PER_GRANT", "0.1", 0.1, 10, false},
		{"highest rate", "CALBRIDGE_SYNC_RATE_PER_GRANT", "50", 50, 10, false},
		{"rate too low", "CALBRIDGE_SYNC_RATE_PER_GRANT", "0.09", 0, 0, true},
		{"rate too high", "CALBRIDGE_SYNC_RATE_PER_GRANT", "50.1", 0, 0, true},
		{"rate zero", "CALBRIDGE_SYNC_RATE_PER_GRANT", "0", 0, 0, true},
		{"rate not a number", "CALBRIDGE_SYNC_RATE_PER_GRANT", "fast", 0, 0, true},
		{"rate NaN", "CALBRIDGE_SYNC_RATE_PER_GRANT", "NaN", 0, 0, true},
		{"burst", "CALBRIDGE_SYNC_BURST_PER_GRANT", "25", 5, 25, false},
		{"lowest burst", "CALBRIDGE_SYNC_BURST_PER_GRANT", "1", 5, 1, false},
		{"highest burst", "CALBRIDGE_SYNC_BURST_PER_GRANT", "100", 5, 100, false},
		{"burst zero", "CALBRIDGE_SYNC_BURST_PER_GRANT", "0", 0, 0, true},
		{"burst too high", "CALBRIDGE_SYNC_BURST_PER_GRANT", "101", 0, 0, true},
		{"burst not whole", "CALBRIDGE_SYNC_BURST_PER_GRANT", "2.5", 0, 0, true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			env := validEnv()
			if tt.key != "" {
				env[tt.key] = tt.value
			}
			got, err := config.Load(lookup(env))
			if tt.wantBad {
				if err == nil || !strings.Contains(err.Error(), tt.key) {
					t.Fatalf("error = %v, want one that names %s", err, tt.key)
				}
				return
			}
			if err != nil || got.SyncRatePerGrant != tt.rate || got.SyncBurstPerGrant != tt.burst {
				t.Errorf("rate = %v, burst = %v, %v, want %v and %v", got.SyncRatePerGrant, got.SyncBurstPerGrant, err, tt.rate, tt.burst)
			}
		})
	}
}

func TestValidateServeKeys(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name    string
		env     map[string]string
		wantErr string
	}{
		{"no connector, no keys", nil, ""},
		{"google calendar without keys", map[string]string{"CALBRIDGE_GOOGLE_CALENDAR_CLIENT_ID": "i", "CALBRIDGE_GOOGLE_CALENDAR_CLIENT_SECRET": "s"}, "ENCRYPTION_KEYS: is required"},
		{"microsoft without keys", map[string]string{"CALBRIDGE_MICROSOFT_CLIENT_ID": "i", "CALBRIDGE_MICROSOFT_CLIENT_SECRET": "s"}, "ENCRYPTION_KEYS: is required"},
		{
			"keys without an ID",
			map[string]string{"CALBRIDGE_GOOGLE_CALENDAR_CLIENT_ID": "i", "CALBRIDGE_GOOGLE_CALENDAR_CLIENT_SECRET": "s", "CALBRIDGE_ENCRYPTION_KEYS": keyText},
			"ENCRYPTION_KEY_ID: is required",
		},
		{
			"an ID that is not a key",
			map[string]string{
				"CALBRIDGE_GOOGLE_CALENDAR_CLIENT_ID": "i", "CALBRIDGE_GOOGLE_CALENDAR_CLIENT_SECRET": "s",
				"CALBRIDGE_ENCRYPTION_KEYS": keyText, "CALBRIDGE_ENCRYPTION_KEY_ID": "c",
			},
			"ENCRYPTION_KEY_ID: is not an ID in CALBRIDGE_ENCRYPTION_KEYS",
		},
		{
			"google calendar with keys",
			map[string]string{
				"CALBRIDGE_GOOGLE_CALENDAR_CLIENT_ID": "i", "CALBRIDGE_GOOGLE_CALENDAR_CLIENT_SECRET": "s",
				"CALBRIDGE_ENCRYPTION_KEYS": keyText, "CALBRIDGE_ENCRYPTION_KEY_ID": "a",
			},
			"",
		},
		{"an ID without keys, no connector", map[string]string{"CALBRIDGE_ENCRYPTION_KEY_ID": "a"}, "ENCRYPTION_KEYS: is required"},
		{"keys with a wrong ID, no connector", map[string]string{"CALBRIDGE_ENCRYPTION_KEYS": keyText, "CALBRIDGE_ENCRYPTION_KEY_ID": "z"}, "is not an ID"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			env := validEnv()
			env["CALBRIDGE_ALLOWED_ORIGINS"] = "https://app.example.com"
			env["CALBRIDGE_ALLOWED_HOSTS"] = "api.example.com"
			for k, v := range tt.env {
				env[k] = v
			}
			cfg, err := config.Load(lookup(env))
			if err != nil {
				t.Fatalf("Load: %v", err)
			}
			err = cfg.ValidateServe()
			if tt.wantErr == "" {
				if err != nil {
					t.Errorf("ValidateServe = %v", err)
				}
				return
			}
			if err == nil || !strings.Contains(err.Error(), tt.wantErr) {
				t.Errorf("ValidateServe = %v, want it to contain %q", err, tt.wantErr)
			}
			if err != nil && (strings.Contains(err.Error(), keyA[:12]) || strings.Contains(err.Error(), keyB[:12])) {
				t.Errorf("the error shows a key: %v", err)
			}
		})
	}
}

func TestSigninMicrosoft(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name    string
		env     map[string]string
		want    config.SigninMicrosoft
		wantErr string
	}{
		{"neither", nil, config.SigninMicrosoft{}, ""},
		{
			"both",
			map[string]string{"CALBRIDGE_SIGNIN_MICROSOFT_CLIENT_ID": "id", "CALBRIDGE_SIGNIN_MICROSOFT_CLIENT_SECRET": "s"},
			config.SigninMicrosoft{ClientID: "id", ClientSecret: "s"},
			"",
		},
		{"only id", map[string]string{"CALBRIDGE_SIGNIN_MICROSOFT_CLIENT_ID": "id"}, config.SigninMicrosoft{}, "must be set together"},
		{"only secret", map[string]string{"CALBRIDGE_SIGNIN_MICROSOFT_CLIENT_SECRET": "s"}, config.SigninMicrosoft{}, "must be set together"},
		{
			"the id of the connector",
			map[string]string{
				"CALBRIDGE_SIGNIN_MICROSOFT_CLIENT_ID": "same", "CALBRIDGE_SIGNIN_MICROSOFT_CLIENT_SECRET": "s",
				"CALBRIDGE_MICROSOFT_CLIENT_ID": "same", "CALBRIDGE_MICROSOFT_CLIENT_SECRET": "t",
			},
			config.SigninMicrosoft{},
			"must differ from MICROSOFT_CLIENT_ID",
		},
		{
			"another id than the connector",
			map[string]string{
				"CALBRIDGE_SIGNIN_MICROSOFT_CLIENT_ID": "one", "CALBRIDGE_SIGNIN_MICROSOFT_CLIENT_SECRET": "s",
				"CALBRIDGE_MICROSOFT_CLIENT_ID": "two", "CALBRIDGE_MICROSOFT_CLIENT_SECRET": "t",
			},
			config.SigninMicrosoft{ClientID: "one", ClientSecret: "s"},
			"",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			env := validEnv()
			for k, v := range tt.env {
				env[k] = v
			}
			got, err := config.Load(lookup(env))
			if tt.wantErr != "" {
				if err == nil || !strings.Contains(err.Error(), tt.wantErr) {
					t.Fatalf("error = %v, want it to contain %q", err, tt.wantErr)
				}
				return
			}
			if err != nil {
				t.Fatalf("Load: %v", err)
			}
			if got.SigninMicrosoft != tt.want || got.SigninMicrosoft.Enabled() != (tt.want.ClientID != "") {
				t.Errorf("SigninMicrosoft = %+v, want %+v", got.SigninMicrosoft, tt.want)
			}
		})
	}
}

func TestValidateServeNeedsURLsForSigninMicrosoft(t *testing.T) {
	t.Parallel()

	env := validEnv()
	env["CALBRIDGE_ALLOWED_ORIGINS"] = "http://localhost:3000"
	env["CALBRIDGE_ALLOWED_HOSTS"] = "localhost"
	env["CALBRIDGE_SIGNIN_MICROSOFT_CLIENT_ID"] = "id"
	env["CALBRIDGE_SIGNIN_MICROSOFT_CLIENT_SECRET"] = "s"
	delete(env, "CALBRIDGE_APP_URL")
	delete(env, "CALBRIDGE_API_URL")
	cfg, err := config.Load(lookup(env))
	if err != nil {
		t.Fatal(err)
	}
	err = cfg.ValidateServe()
	if err == nil || !strings.Contains(err.Error(), "APP_URL") || !strings.Contains(err.Error(), "API_URL") {
		t.Fatalf("ValidateServe = %v, want both URLs named", err)
	}
	cfg.AppURL, cfg.APIURL = "http://localhost:3000", "http://localhost:8080"
	if err := cfg.ValidateServe(); err != nil {
		t.Errorf("ValidateServe = %v", err)
	}
}

func TestGooglePush(t *testing.T) {
	t.Parallel()

	connector := map[string]string{"CALBRIDGE_GOOGLE_CALENDAR_CLIENT_ID": "id", "CALBRIDGE_GOOGLE_CALENDAR_CLIENT_SECRET": "s"}
	keys := map[string]string{
		"CALBRIDGE_ENCRYPTION_KEYS":   "k:" + "YWJjZGVmZ2hpamtsbW5vcHFyc3R1dnd4eXowMTIzNDU=",
		"CALBRIDGE_ENCRYPTION_KEY_ID": "k",
	}
	merge := func(ms ...map[string]string) map[string]string {
		out := map[string]string{}
		for _, m := range ms {
			maps.Copy(out, m)
		}
		return out
	}
	tests := []struct {
		name     string
		env      map[string]string
		want     bool
		loadErr  string
		serveErr string
	}{
		{name: "default is off", env: nil, want: false},
		{name: "false", env: map[string]string{"CALBRIDGE_GOOGLE_PUSH": "false"}, want: false},
		{name: "invalid value", env: map[string]string{"CALBRIDGE_GOOGLE_PUSH": "yes"}, loadErr: "GOOGLE_PUSH"},
		{
			name: "true without the connector",
			env:  merge(keys, map[string]string{"CALBRIDGE_GOOGLE_PUSH": "true", "CALBRIDGE_API_URL": "https://api.example.com"}),
			want: true, serveErr: "GOOGLE_CALENDAR_CLIENT_ID",
		},
		{
			name: "true with an http API URL",
			env:  merge(connector, keys, map[string]string{"CALBRIDGE_GOOGLE_PUSH": "true", "CALBRIDGE_API_URL": "http://api.example.com"}),
			want: true, serveErr: "API_URL",
		},
		{
			name: "true valid",
			env:  merge(connector, keys, map[string]string{"CALBRIDGE_GOOGLE_PUSH": "true", "CALBRIDGE_API_URL": "https://api.example.com"}),
			want: true,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			env := validEnv()
			env["CALBRIDGE_ALLOWED_ORIGINS"] = "http://localhost:3000"
			env["CALBRIDGE_ALLOWED_HOSTS"] = "localhost"
			maps.Copy(env, tt.env)
			cfg, err := config.Load(lookup(env))
			if tt.loadErr != "" {
				if err == nil || !strings.Contains(err.Error(), tt.loadErr) {
					t.Fatalf("Load = %v, want %q", err, tt.loadErr)
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			if cfg.GooglePush != tt.want {
				t.Errorf("GooglePush = %v, want %v", cfg.GooglePush, tt.want)
			}
			err = cfg.ValidateServe()
			switch {
			case tt.serveErr == "" && err != nil:
				t.Errorf("ValidateServe = %v", err)
			case tt.serveErr != "" && (err == nil || !strings.Contains(err.Error(), tt.serveErr)):
				t.Errorf("ValidateServe = %v, want %q", err, tt.serveErr)
			}
		})
	}
}

func TestMicrosoftPush(t *testing.T) {
	t.Parallel()

	keys := map[string]string{
		"CALBRIDGE_ENCRYPTION_KEYS":   "k:" + "YWJjZGVmZ2hpamtsbW5vcHFyc3R1dnd4eXowMTIzNDU=",
		"CALBRIDGE_ENCRYPTION_KEY_ID": "k",
	}
	connector := map[string]string{"CALBRIDGE_MICROSOFT_CLIENT_ID": "id", "CALBRIDGE_MICROSOFT_CLIENT_SECRET": "s"}
	on := map[string]string{"CALBRIDGE_MICROSOFT_PUSH": "true", "CALBRIDGE_API_URL": "https://api.example.com"}
	merge := func(ms ...map[string]string) map[string]string {
		out := map[string]string{}
		for _, m := range ms {
			maps.Copy(out, m)
		}
		return out
	}
	for _, tt := range []struct {
		name     string
		env      map[string]string
		want     bool
		serveErr string
	}{
		{name: "off by default", env: map[string]string{}},
		{name: "on", env: merge(connector, keys, on), want: true},
		{name: "without the connector", env: merge(keys, on), want: true, serveErr: "MICROSOFT_PUSH"},
		{name: "with http", env: merge(connector, keys, on, map[string]string{"CALBRIDGE_API_URL": "http://api.example.com"}), want: true, serveErr: "API_URL"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			env := merge(validEnv(), map[string]string{"CALBRIDGE_ALLOWED_ORIGINS": "https://app.example.com", "CALBRIDGE_ALLOWED_HOSTS": "api.example.com"}, tt.env)
			cfg, err := config.Load(lookup(env))
			if err != nil {
				t.Fatalf("Load: %v", err)
			}
			if cfg.MicrosoftPush != tt.want {
				t.Errorf("MicrosoftPush = %v, want %v", cfg.MicrosoftPush, tt.want)
			}
			err = cfg.ValidateServe()
			if (tt.serveErr == "") != (err == nil) || err != nil && !strings.Contains(err.Error(), tt.serveErr) {
				t.Errorf("ValidateServe = %v, want %q", err, tt.serveErr)
			}
		})
	}
}

func pkcs8PEM(t *testing.T, curve elliptic.Curve) string {
	t.Helper()
	key, err := ecdsa.GenerateKey(curve, rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	der, err := x509.MarshalPKCS8PrivateKey(key)
	if err != nil {
		t.Fatal(err)
	}
	return string(pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: der}))
}

func TestApple(t *testing.T) {
	t.Parallel()

	good := pkcs8PEM(t, elliptic.P256())
	keyFile := t.TempDir() + "/key.p8"
	if err := writeFile(keyFile, good); err != nil {
		t.Fatal(err)
	}
	ids := map[string]string{
		"CALBRIDGE_APPLE_SERVICE_ID": "de.calbridge.signin",
		"CALBRIDGE_APPLE_TEAM_ID":    "TEAM123456",
		"CALBRIDGE_APPLE_KEY_ID":     "KEY1234567",
	}
	with := func(extra map[string]string) map[string]string {
		env := map[string]string{}
		maps.Copy(env, ids)
		maps.Copy(env, extra)
		return env
	}
	tests := []struct {
		name    string
		env     map[string]string
		on      bool
		wantErr string
	}{
		{"none", nil, false, ""},
		{"all set", with(map[string]string{"CALBRIDGE_APPLE_PRIVATE_KEY": good}), true, ""},
		{"key from a file", with(map[string]string{"CALBRIDGE_APPLE_PRIVATE_KEY_FILE": keyFile}), true, ""},
		{"no key", with(nil), false, "must be set together"},
		{"only the key", map[string]string{"CALBRIDGE_APPLE_PRIVATE_KEY": good}, false, "must be set together"},
		{
			"no team",
			map[string]string{"CALBRIDGE_APPLE_SERVICE_ID": "s", "CALBRIDGE_APPLE_KEY_ID": "k", "CALBRIDGE_APPLE_PRIVATE_KEY": good},
			false, "must be set together",
		},
		{"not a PEM", with(map[string]string{"CALBRIDGE_APPLE_PRIVATE_KEY": "hunter2-not-a-key"}), false, "PKCS#8"},
		{"not P-256", with(map[string]string{"CALBRIDGE_APPLE_PRIVATE_KEY": pkcs8PEM(t, elliptic.P384())}), false, "P-256"},
		{"key and file", with(map[string]string{"CALBRIDGE_APPLE_PRIVATE_KEY": good, "CALBRIDGE_APPLE_PRIVATE_KEY_FILE": keyFile}), false, "not both"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			env := validEnv()
			maps.Copy(env, tt.env)
			got, err := config.Load(lookup(env))
			if tt.wantErr != "" {
				if err == nil || !strings.Contains(err.Error(), tt.wantErr) {
					t.Fatalf("error = %v, want it to contain %q", err, tt.wantErr)
				}
				if strings.Contains(err.Error(), "hunter2") || strings.Contains(err.Error(), "PRIVATE KEY-----") {
					t.Errorf("the error quotes the key: %v", err)
				}
				return
			}
			if err != nil {
				t.Fatalf("Load: %v", err)
			}
			if got.Apple.Enabled() != tt.on {
				t.Fatalf("Enabled = %v, want %v", got.Apple.Enabled(), tt.on)
			}
			if tt.on && (got.Apple.PrivateKey.Key() == nil || got.Apple.TeamID != "TEAM123456" || got.Apple.KeyID != "KEY1234567") {
				t.Errorf("Apple = %+v", got.Apple)
			}
		})
	}
}

func TestAppleKeyStaysHidden(t *testing.T) {
	t.Parallel()

	env := validEnv()
	env["CALBRIDGE_APPLE_SERVICE_ID"] = "s"
	env["CALBRIDGE_APPLE_TEAM_ID"] = "t"
	env["CALBRIDGE_APPLE_KEY_ID"] = "k"
	env["CALBRIDGE_APPLE_PRIVATE_KEY"] = pkcs8PEM(t, elliptic.P256())
	cfg, err := config.Load(lookup(env))
	if err != nil {
		t.Fatal(err)
	}
	key := cfg.Apple.PrivateKey.Key()
	if key == nil {
		t.Fatal("no key")
	}
	d, err := key.Bytes()
	if err != nil {
		t.Fatal(err)
	}
	secretBytes := fmt.Sprintf("%x", d)
	for _, text := range []string{
		fmt.Sprintf("%v", cfg.Apple), fmt.Sprintf("%+v", cfg), fmt.Sprintf("%#v", cfg.Apple), fmt.Sprint(cfg.Apple.PrivateKey),
	} {
		if strings.Contains(text, secretBytes) || strings.Contains(text, "PRIVATE KEY") {
			t.Errorf("the key shows in %q", text)
		}
	}
	if !strings.Contains(fmt.Sprint(cfg.Apple.PrivateKey), "[redacted]") {
		t.Error("the key does not print [redacted]")
	}
}

func TestValidateServeNeedsURLsForApple(t *testing.T) {
	t.Parallel()

	env := validEnv()
	env["CALBRIDGE_ALLOWED_ORIGINS"] = "http://localhost:3000"
	env["CALBRIDGE_ALLOWED_HOSTS"] = "localhost"
	env["CALBRIDGE_APPLE_SERVICE_ID"] = "s"
	env["CALBRIDGE_APPLE_TEAM_ID"] = "t"
	env["CALBRIDGE_APPLE_KEY_ID"] = "k"
	env["CALBRIDGE_APPLE_PRIVATE_KEY"] = pkcs8PEM(t, elliptic.P256())
	cfg, err := config.Load(lookup(env))
	if err != nil {
		t.Fatal(err)
	}
	err = cfg.ValidateServe()
	if err == nil || !strings.Contains(err.Error(), "APP_URL") || !strings.Contains(err.Error(), "API_URL") {
		t.Fatalf("ValidateServe = %v, want both URLs named", err)
	}
	cfg.AppURL, cfg.APIURL = "http://localhost:3000", "http://localhost:8080"
	if err := cfg.ValidateServe(); err != nil {
		t.Errorf("ValidateServe = %v", err)
	}
}

func TestSigninOIDC(t *testing.T) {
	t.Parallel()
	env := validEnv()
	env["CALBRIDGE_SIGNIN_OIDC_BUTTON_NAME"] = "Example"
	cfg, err := config.Load(lookup(env))
	if err != nil || cfg.SigninOIDC.Enabled() {
		t.Fatal("label enabled sign-in")
	}
	file := t.TempDir() + "/client"
	if err := os.WriteFile(file, []byte("example-value\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	env["CALBRIDGE_SIGNIN_OIDC_CLIENT_SECRET_FILE"] = file
	env["CALBRIDGE_SIGNIN_OIDC_CLIENT_ID"] = "client"
	const issuer = "https://login.example.org/realms/example/"
	for _, raw := range []string{"", "http://example.org", "https:///path", "https://user@example.org", issuer + "?", issuer + "#"} {
		env["CALBRIDGE_SIGNIN_OIDC_ISSUER"] = raw
		if _, err := config.Load(lookup(env)); err == nil || strings.Contains(err.Error(), "example-value") {
			t.Errorf("issuer %q", raw)
		}
	}
	env["CALBRIDGE_SIGNIN_OIDC_ISSUER"] = issuer
	cfg, err = config.Load(lookup(env))
	if err != nil || len(cfg.DeprecatedOIDC) != 4 || cfg.SigninOIDC.Name != "Example" || cfg.SigninOIDC.Issuer != issuer || cfg.SigninOIDC.ClientSecret.Reveal() != "example-value" {
		t.Fatalf("file configuration: %v", err)
	}
	if err := cfg.ValidateServe(); err == nil || !strings.Contains(err.Error(), "APP_URL") {
		t.Error("missing app URL")
	}
	for _, key := range []string{"CLIENT_ID", "CLIENT_SECRET_FILE"} {
		partial := maps.Clone(env)
		delete(partial, "CALBRIDGE_SIGNIN_OIDC_"+key)
		if _, err := config.Load(lookup(partial)); err == nil {
			t.Error(key)
		}
	}
}

func TestMicrosoftImportUsesOriginalClient(t *testing.T) {
	env := validEnv()
	env["CALBRIDGE_SIGNIN_MICROSOFT_CLIENT_ID"] = "original"
	env["CALBRIDGE_SIGNIN_MICROSOFT_CLIENT_SECRET"] = "test"
	cfg, err := config.Load(lookup(env))
	if err != nil || cfg.ImportMicrosoftClientID != "original" {
		t.Fatalf("import client: %v", err)
	}
	env["CALBRIDGE_IMPORT_MICROSOFT_CLIENT_ID"] = "different"
	if _, err := config.Load(lookup(env)); err == nil {
		t.Fatal("conflicting clients")
	}
	delete(env, "CALBRIDGE_SIGNIN_MICROSOFT_CLIENT_ID")
	delete(env, "CALBRIDGE_SIGNIN_MICROSOFT_CLIENT_SECRET")
	if _, err := config.Load(lookup(env)); err != nil {
		t.Fatal(err)
	}
}

func TestDocumentedSettings(t *testing.T) {
	t.Parallel()

	// Record names only, including the file variants the loader checks.
	want := map[string]bool{}
	get := lookup(validEnv())
	_, err := config.Load(func(name string) (string, bool) {
		want[name] = true
		return get(name)
	})
	if err != nil {
		t.Fatal(err)
	}

	// The loader looks up these removed settings only to reject them.
	for _, name := range []string{
		"CALBRIDGE_GOOGLE_AUTH_URL",
		"CALBRIDGE_GOOGLE_TOKEN_URL",
		"CALBRIDGE_GOOGLE_JWKS_URL",
		"CALBRIDGE_GOOGLE_ISSUER",
	} {
		t.Run(name, func(t *testing.T) {
			env := validEnv()
			env[name] = "https://example.org"
			if _, err := config.Load(lookup(env)); err == nil || !strings.Contains(err.Error(), name+": removed") {
				t.Errorf("expected removal error for %s, got %v", name, err)
			}
		})
		delete(want, name)
	}

	const importID = "CALBRIDGE_IMPORT_MICROSOFT_CLIENT_ID"
	if !want[importID] {
		t.Fatalf("loader no longer reads %s", importID)
	}
	delete(want, importID)

	docs := os.DirFS("../../docs")
	for _, doc := range []struct{ path, secret, accounts string }{
		{"04.reference/1.settings.md", "secret", "Shared account settings"},
		{"de/04.reference/1.settings.md", "Geheimnis", "Kontoeinstellungen"},
	} {
		path := doc.path
		page, err := fs.ReadFile(docs, path)
		if err != nil {
			t.Fatal(err)
		}
		// The import ID appears in the account settings paragraph outside the tables.
		_, section, _ := strings.Cut(string(page), "## "+doc.accounts+"\n\n")
		paragraph, _, _ := strings.Cut(section, "\n\n")
		if !strings.Contains(paragraph, "`"+importID+"`") {
			t.Errorf("%s: missing %s in account settings paragraph", path, importID)
		}

		got := map[string]bool{}
		for line := range strings.Lines(string(page)) {
			if !strings.HasPrefix(line, "| `"+config.Prefix) {
				continue
			}
			columns := strings.SplitN(line, "|", 4)
			if len(columns) < 4 {
				t.Fatalf("%s: incomplete settings row", path)
			}
			name := strings.Trim(columns[1], " `")
			got[name] = true
			if strings.Contains(columns[2], doc.secret) {
				got[name+"_FILE"] = true
			}
		}
		if diff := cmp.Diff(want, got); diff != "" {
			t.Errorf("%s settings (-loaded +documented):\n%s", path, diff)
		}
	}
}

func TestOIDCSettings(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name, icon             string
		old, override, invalid bool
	}{
		{"new", "keycloak", false, false, false}, {"legacy", "", true, false, false}, {"mixed", "", true, true, false}, {"invalid", "other", false, false, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			env := validEnv()
			env["CALBRIDGE_OIDC_ICON"] = tc.icon
			if tc.invalid {
				if _, err := config.Load(lookup(env)); err == nil || !strings.Contains(err.Error(), "OIDC_ICON") {
					t.Fatal("expected icon error")
				}
				return
			}
			prefix := "CALBRIDGE_OIDC_"
			if tc.old {
				prefix = "CALBRIDGE_SIGNIN_OIDC_"
			}
			env[prefix+"ISSUER"] = "https://example.org:8443/path"
			env[prefix+"CLIENT_ID"] = "client"
			env[prefix+"CLIENT_SECRET"] = "fixture"
			if tc.override {
				env[prefix+"CLIENT_SECRET_FILE"] = "/missing"
				env["CALBRIDGE_OIDC_CLIENT_SECRET"] = "replacement"
				env["CALBRIDGE_OIDC_CLIENT_ID"] = "new"
			}
			cfg, err := config.Load(lookup(env))
			if err != nil {
				t.Fatal(err)
			}
			o := cfg.SigninOIDC
			if o.Name != "example.org" || o.Icon != tc.icon || tc.old != (len(cfg.DeprecatedOIDC) > 0) {
				t.Error("wrong provider metadata")
			}
			if tc.override && (o.ClientID != "new" || o.ClientSecret.Reveal() != "replacement" || len(cfg.DeprecatedOIDC) != 4) {
				t.Error("wrong precedence")
			}
			env["CALBRIDGE_OIDC_CLIENT_SECRET"] = "fixture"
			env["CALBRIDGE_OIDC_CLIENT_SECRET_FILE"] = "/missing"
			if _, err := config.Load(lookup(env)); err == nil || !strings.Contains(err.Error(), "not both") {
				t.Error("expected conflicting forms")
			}
		})
	}
}

func TestOIDCFileAndDeprecation(t *testing.T) {
	t.Parallel()
	env := validEnv()
	env["CALBRIDGE_OIDC_ISSUER"] = "https://example.org"
	env["CALBRIDGE_OIDC_CLIENT_ID"] = "client"
	env["CALBRIDGE_SIGNIN_OIDC_CLIENT_SECRET_FILE"] = t.TempDir() + "/missing"
	if _, err := config.Load(lookup(env)); err == nil || !strings.Contains(err.Error(), "CALBRIDGE_OIDC_CLIENT_SECRET_FILE") {
		t.Fatal("expected current setting name")
	}
	path := t.TempDir() + "/client"
	if err := os.WriteFile(path, []byte("example-value"), 0o600); err != nil {
		t.Fatal(err)
	}
	env["CALBRIDGE_OIDC_CLIENT_SECRET_FILE"] = path
	env["CALBRIDGE_OIDC_NAME"] = "Office"
	env["CALBRIDGE_SIGNIN_OIDC_BUTTON_NAME"] = "Old"
	cfg, err := config.Load(lookup(env))
	if err != nil || cfg.SigninOIDC.Name != "Office" || cfg.SigninOIDC.ClientSecret.Reveal() != "example-value" || len(cfg.DeprecatedOIDC) != 2 {
		t.Fatalf("file configuration: %v", err)
	}
}

func TestOfferFooter(t *testing.T) {
	t.Parallel()
	env := validEnv()
	env["CALBRIDGE_OPERATOR_NAME"] = "  Example  "
	env["CALBRIDGE_IMPRINT_URL"] = "https://example.com/legal/imprint"
	for _, privacy := range []string{
		"", "http://Example.com:8080/privacy?lang=en",
		"https://192.0.2.1/privacy", "https://[2001:db8::1]:8443/legal/privacy",
	} {
		env["CALBRIDGE_PRIVACY_URL"] = privacy
		cfg, err := config.Load(lookup(env))
		if err != nil || cfg.OfferFooter != (config.OfferFooter{OperatorName: "Example", ImprintURL: env["CALBRIDGE_IMPRINT_URL"], PrivacyURL: privacy}) {
			t.Fatalf("footer = %+v, %v", cfg.OfferFooter, err)
		}
	}
}

func TestInvalidOfferFooter(t *testing.T) {
	t.Parallel()
	for key, values := range map[string][]string{
		"CALBRIDGE_OPERATOR_NAME": {"Example\n", "A\x00B"},
		"CALBRIDGE_IMPRINT_URL":   {"https://example..com/imprint", "https://-bad.example.com", "javascript:alert(1)", "/legal", "https://:80", "https://user@example.com", "https://example.com:65536"},
		"CALBRIDGE_PRIVACY_URL":   {"https://example..com/privacy", "https://[example.com]/privacy", "https://example.com/\n", "https://example.com/a b", "https://example.com/%0d", "https://example.com/?q=%09", "https://example.com/?q=%xx"},
	} {
		for _, value := range values {
			t.Run(key, func(t *testing.T) {
				env := validEnv()
				env[key] = value
				if _, err := config.Load(lookup(env)); err == nil || !strings.Contains(err.Error(), key) {
					t.Errorf("unexpected validation result for %q: %v", value, err)
				}
			})
		}
	}
}
