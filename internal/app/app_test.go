// SPDX-License-Identifier: Elastic-2.0

package app_test

import (
	"bytes"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/ostendorf-cloud/calbridge/internal/app"
	"github.com/ostendorf-cloud/calbridge/internal/config"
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
			got, err := app.New(o)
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
	got, err := app.New(app.Options{Config: cfg, Pool: lazyPool(t)})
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
