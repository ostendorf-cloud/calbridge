// SPDX-License-Identifier: Elastic-2.0

// Package app builds the server: the metrics and the router, wired together. The
// server command and the tests build it the same way.
package app

import (
	"fmt"
	"log/slog"
	"net/http"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/ostendorf-cloud/calbridge/internal/calendar"
	"github.com/ostendorf-cloud/calbridge/internal/config"
	calendargoogle "github.com/ostendorf-cloud/calbridge/internal/connector/google"
	"github.com/ostendorf-cloud/calbridge/internal/connector/icloud"
	"github.com/ostendorf-cloud/calbridge/internal/connector/microsoft"
	"github.com/ostendorf-cloud/calbridge/internal/httpserver"
	"github.com/ostendorf-cloud/calbridge/internal/invitation"
	"github.com/ostendorf-cloud/calbridge/internal/metrics"
	"github.com/ostendorf-cloud/calbridge/internal/poller"
	"github.com/ostendorf-cloud/calbridge/internal/secretbox"
	"github.com/ostendorf-cloud/calbridge/internal/signin"
	"github.com/ostendorf-cloud/calbridge/internal/signin/google"
	signinmicrosoft "github.com/ostendorf-cloud/calbridge/internal/signin/microsoft"
	"github.com/ostendorf-cloud/calbridge/internal/syncengine"
)

// Options are the inputs of the server.
type Options struct {
	Config config.Config
	// Pool is the database. Readiness pings it.
	Pool    *pgxpool.Pool
	Logger  *slog.Logger
	Version string
	// Revision is the commit the binary was built from.
	Revision string
	// Lifecycle is shared with httpserver.Run. The default is a new one.
	Lifecycle *httpserver.Lifecycle
	// Metrics is the registry the server exposes. The default is a new one.
	Metrics *httpserver.Metrics
}

// App is the built server.
type App struct {
	Handler http.Handler
	// Poller reads the calendars of the connected accounts. It is nil when no connector is
	// configured. The caller runs it.
	Poller *poller.Poller
	// SyncLimits and CopyMetrics are the settings of the sync engine that writes copies. Nothing
	// runs the engine yet: the task that does takes both from here.
	SyncLimits  syncengine.Limits
	CopyMetrics *metrics.Copies
	Lifecycle   *httpserver.Lifecycle
	Metrics     *httpserver.Metrics
}

// New builds the server.
func New(o Options) (*App, error) {
	if o.Logger == nil {
		o.Logger = slog.Default()
	}
	lifecycle := o.Lifecycle
	if lifecycle == nil {
		lifecycle = httpserver.NewLifecycle()
	}
	m := o.Metrics
	if m == nil {
		m = httpserver.NewMetrics()
	}
	if err := metrics.Register(m.Registry(), o.Version, o.Revision, o.Pool); err != nil {
		return nil, fmt.Errorf("register the metrics: %w", err)
	}
	syncMetrics, err := metrics.RegisterSync(m.Registry())
	if err != nil {
		return nil, fmt.Errorf("register the sync metrics: %w", err)
	}
	copyMetrics, err := metrics.RegisterCopies(m.Registry())
	if err != nil {
		return nil, fmt.Errorf("register the copy metrics: %w", err)
	}
	store, err := newStore(o)
	if err != nil {
		return nil, err
	}
	icloudProvider := icloud.New()
	pl := newPoller(o, syncMetrics, store, icloudProvider)
	var database httpserver.Pinger
	var signIn *signin.Service
	var grants *httpserver.Grants
	if o.Pool != nil {
		database = o.Pool
		signIn = &signin.Service{Pool: o.Pool, Invitations: &invitation.Service{Pool: o.Pool}}
		if store != nil && o.Config.ICloudEnabled() {
			grants = &httpserver.Grants{Store: store, ICloud: icloudProvider, Organizations: signIn}
		}
	}
	// A nil pointer in the interface would be a client that is not there, so set it only when on.
	var googleClient httpserver.GoogleClient
	if o.Config.Google.Enabled() {
		googleClient = google.New(o.Config.Google, o.Config.APIURL+"/v1/auth/google/callback", google.Endpoints{}, nil)
	}
	var microsoftClient httpserver.MicrosoftClient
	if o.Config.SigninMicrosoft.Enabled() {
		microsoftClient = signinmicrosoft.New(o.Config.SigninMicrosoft, o.Config.APIURL+"/v1/auth/microsoft/callback", signinmicrosoft.Endpoints{}, nil)
	}
	handler, err := httpserver.New(httpserver.Options{
		Logger:         o.Logger,
		Metrics:        m,
		Database:       database,
		AllowedOrigins: o.Config.AllowedOrigins,
		AllowedHosts:   o.Config.AllowedHosts,
		Lifecycle:      lifecycle,
		SignIn:         signIn,
		Google:         googleClient,
		Microsoft:      microsoftClient,
		AppURL:         o.Config.AppURL,
		Grants:         grants,
	})
	if err != nil {
		return nil, fmt.Errorf("build the handler: %w", err)
	}
	return &App{
		Handler: handler, Poller: pl, Lifecycle: lifecycle, Metrics: m, CopyMetrics: copyMetrics,
		SyncLimits: syncengine.Limits{PerSecond: o.Config.SyncRatePerGrant, Burst: o.Config.SyncBurstPerGrant},
	}, nil
}

// newStore builds the store of the connected accounts. It returns nil when no connector is
// configured and no key is set, or when there is no database.
func newStore(o Options) (*calendar.Store, error) {
	cfg := o.Config
	if o.Pool == nil || (!cfg.GoogleCalendar.Enabled() && !cfg.Microsoft.Enabled() && !cfg.ICloudEnabled()) {
		return nil, nil //nolint:nilnil // No store is a valid answer.
	}
	keys, err := secretbox.New(cfg.Encryption.KeyID, cfg.Encryption.Keys)
	if err != nil {
		return nil, fmt.Errorf("build the keyring: %w", err)
	}
	return &calendar.Store{Pool: o.Pool, Keys: keys}, nil
}

// newPoller builds the poller for the connectors that are configured. It returns nil when there
// is none, or no store.
func newPoller(o Options, syncMetrics *metrics.Sync, store *calendar.Store, icloudProvider *icloud.Provider) *poller.Poller {
	cfg := o.Config
	providers := map[string]poller.Provider{}
	if cfg.GoogleCalendar.Enabled() {
		providers["google"] = calendargoogle.New(cfg.GoogleCalendar, cfg.APIURL+calendargoogle.CallbackPath)
	}
	if cfg.Microsoft.Enabled() {
		providers["microsoft"] = microsoft.New(cfg.Microsoft, cfg.APIURL+microsoft.CallbackPath)
	}
	if cfg.ICloudEnabled() {
		providers["icloud"] = icloudProvider
	}
	if len(providers) == 0 || store == nil {
		return nil
	}
	return &poller.Poller{
		Store:     store,
		Providers: providers,
		Interval:  cfg.SyncInterval,
		Logger:    o.Logger,
		Metrics:   syncMetrics,
	}
}
