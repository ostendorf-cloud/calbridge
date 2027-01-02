// SPDX-License-Identifier: Elastic-2.0

package app_test

import (
	"bytes"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/ostendorf-cloud/calbridge/internal/app"
	"github.com/ostendorf-cloud/calbridge/internal/config"
	"github.com/ostendorf-cloud/calbridge/internal/httpserver"
	"github.com/ostendorf-cloud/calbridge/internal/signin"
)

func lazyPool(t *testing.T) *pgxpool.Pool {
	t.Helper()
	// The pool connects on first use, and nothing here uses it.
	pool, err := pgxpool.New(t.Context(), "postgres://calbridge@127.0.0.1:1/calbridge?sslmode=disable")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(pool.Close)
	return pool
}

func keys() config.Encryption {
	return config.Encryption{KeyID: "a", Keys: config.Keys{"a": bytes.Repeat([]byte{1}, 32)}}
}

func TestPollerAndWorkerFollowTheConnectors(t *testing.T) {
	t.Parallel()

	google := config.GoogleCalendar{ClientID: "id", ClientSecret: "s"}
	microsoft := config.Microsoft{ClientID: "id", ClientSecret: "s", Tenant: "common"}
	tests := []struct {
		name    string
		cfg     config.Config
		pool    bool
		want    []string
		wantErr bool
	}{
		{"no connector and no key", config.Config{}, true, nil, false},
		{"keys only: iCloud needs no client", config.Config{Encryption: keys(), SyncInterval: time.Minute}, true, []string{"icloud"}, false},
		{"google", config.Config{GoogleCalendar: google, Encryption: keys(), SyncInterval: time.Minute}, true, []string{"google", "icloud"}, false},
		{"both", config.Config{GoogleCalendar: google, Microsoft: microsoft, Encryption: keys(), SyncInterval: time.Minute}, true, []string{"google", "icloud", "microsoft"}, false},
		{"no database", config.Config{GoogleCalendar: google, Encryption: keys()}, false, nil, false},
		{"current key missing", config.Config{GoogleCalendar: google, Encryption: config.Encryption{KeyID: "z", Keys: keys().Keys}}, true, nil, true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			o := app.Options{Config: tt.cfg}
			if tt.pool {
				o.Pool = lazyPool(t)
			}
			got, err := app.New(t.Context(), o)
			if tt.wantErr {
				if err == nil {
					t.Fatal("New succeeded")
				}
				return
			}
			if err != nil {
				t.Fatalf("New: %v", err)
			}
			if (got.Worker != nil) != (len(tt.want) > 0) {
				t.Fatalf("Worker = %v, want one for providers %v", got.Worker, tt.want)
			}
			if got.Worker != nil && (got.Worker.Interval != time.Minute || got.Worker.Engine == nil) {
				t.Errorf("Worker = %+v", got.Worker)
			}
			if (got.Poller != nil) != (len(tt.want) > 0) {
				t.Fatalf("Poller = %v, want providers %v", got.Poller, tt.want)
			}
			if got.Poller == nil {
				return
			}
			if len(got.Poller.Providers) != len(tt.want) || got.Poller.Interval != time.Minute {
				t.Errorf("providers = %d, interval = %v", len(got.Poller.Providers), got.Poller.Interval)
			}
			for _, name := range tt.want {
				if got.Poller.Providers[name] == nil {
					t.Errorf("no provider %q", name)
				}
			}
		})
	}
}

func TestAppHandsTheSyncLimitsOver(t *testing.T) {
	t.Parallel()

	google := config.GoogleCalendar{ClientID: "id", ClientSecret: "s"}
	cfg := config.Config{
		GoogleCalendar: google, Encryption: keys(), SyncInterval: time.Minute, SyncRatePerGrant: 2.5, SyncBurstPerGrant: 7,
	}
	got, err := app.New(t.Context(), app.Options{Config: cfg, Pool: lazyPool(t)})
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	if got.Worker == nil {
		t.Fatal("Worker is nil")
	}
	if l := got.Worker.Engine.Limits; l.PerSecond != 2.5 || l.Burst != 7 {
		t.Errorf("Limits = %+v", l)
	}
	if got.CopyMetrics == nil {
		t.Error("CopyMetrics is nil")
	}
}

func TestPushPartsFollowTheSetting(t *testing.T) {
	t.Parallel()

	base := config.Config{
		GoogleCalendar: config.GoogleCalendar{ClientID: "id", ClientSecret: "s"}, Encryption: keys(), SyncInterval: time.Minute,
		APIURL: "https://api.example.com", AllowedHosts: []string{"api.example.com"}, AllowedOrigins: []string{"https://app.example.com"},
	}
	for _, on := range []bool{false, true} {
		t.Run(fmt.Sprintf("push %v", on), func(t *testing.T) {
			t.Parallel()

			cfg := base
			cfg.GooglePush = on
			got, err := app.New(t.Context(), app.Options{Config: cfg, Pool: lazyPool(t)})
			if err != nil {
				t.Fatalf("New: %v", err)
			}
			if (len(got.Keepers) == 1) != on || (got.Trigger != nil) != on {
				t.Fatalf("Keepers = %v, Trigger = %v, want them set: %v", got.Keepers, got.Trigger, on)
			}
			if on && (got.Keepers[0].Address != "https://api.example.com/v1/push/google" || got.Keepers[0].Interval != time.Minute) {
				t.Errorf("Keeper = %+v", got.Keepers[0])
			}
			// The route is there for a sync message only when push is on.
			req := httptest.NewRequestWithContext(t.Context(), http.MethodPost, "/v1/push/google", nil)
			req.Host = "api.example.com"
			req.Header.Set("Origin", "https://app.example.com")
			req.Header.Set("X-Goog-Resource-State", "sync")
			rec := httptest.NewRecorder()
			got.Handler.ServeHTTP(rec, req)
			want := http.StatusNotFound
			if on {
				want = http.StatusNoContent
			}
			if rec.Code != want {
				t.Errorf("status = %d, want %d", rec.Code, want)
			}
		})
	}
}

func TestMicrosoftPushPartsFollowTheSetting(t *testing.T) {
	t.Parallel()

	for _, google := range []bool{false, true} {
		t.Run(fmt.Sprintf("with google %v", google), func(t *testing.T) {
			t.Parallel()

			cfg := config.Config{
				Microsoft: config.Microsoft{ClientID: "id", ClientSecret: "s", Tenant: "common"}, MicrosoftPush: true,
				Encryption: keys(), SyncInterval: time.Minute, APIURL: "https://api.example.com",
				AllowedHosts: []string{"api.example.com"}, AllowedOrigins: []string{"https://app.example.com"},
			}
			want := []string{"https://api.example.com/v1/push/microsoft"}
			if google {
				cfg.GoogleCalendar = config.GoogleCalendar{ClientID: "id", ClientSecret: "s"}
				cfg.GooglePush = true
				want = append([]string{"https://api.example.com/v1/push/google"}, want...)
			}
			got, err := app.New(t.Context(), app.Options{Config: cfg, Pool: lazyPool(t)})
			if err != nil {
				t.Fatalf("New: %v", err)
			}
			var addresses []string
			for _, k := range got.Keepers {
				addresses = append(addresses, k.Address)
			}
			if fmt.Sprint(addresses) != fmt.Sprint(want) || got.Trigger == nil {
				t.Fatalf("addresses = %v, want %v", addresses, want)
			}
			req := httptest.NewRequestWithContext(t.Context(), http.MethodPost, "/v1/push/microsoft?validationToken=abc", nil)
			req.Host = "api.example.com"
			rec := httptest.NewRecorder()
			got.Handler.ServeHTTP(rec, req)
			if rec.Code != http.StatusOK || rec.Body.String() != "abc" {
				t.Errorf("validation = %d %q", rec.Code, rec.Body.String())
			}
		})
	}
}

func TestPasskeysNeedAValidRelyingParty(t *testing.T) {
	t.Parallel()

	base := config.Config{AppURL: "https://app.example.com:8443", AllowedOrigins: []string{"https://app.example.com:8443"}, AllowedHosts: []string{"api.example.com"}}
	if _, err := app.New(t.Context(), app.Options{Config: base, Pool: lazyPool(t)}); err != nil {
		t.Fatalf("New: %v", err)
	}
	bad := base
	bad.AllowedOrigins = []string{"app.example.com"}
	_, err := app.New(t.Context(), app.Options{Config: bad, Pool: lazyPool(t)})
	if err == nil || !strings.Contains(err.Error(), "CALBRIDGE_ALLOWED_ORIGINS") {
		t.Errorf("New = %v, want an error that names the setting", err)
	}
}

func TestAccountCommandsDoNotNeedBrowserSettings(t *testing.T) {
	pool := lazyPool(t)
	for _, origin := range []string{"", "https://app.example.org", "http://localhost:3000"} {
		if _, err := signin.New(t.Context(), pool, pool, config.Config{AppURL: origin}, httpserver.AccountLimits(20), nil); err != nil {
			t.Errorf("%q: %v", origin, err)
		}
	}
}
