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
	"github.com/ostendorf-cloud/calbridge/internal/mail"
	"github.com/ostendorf-cloud/calbridge/internal/metrics"
	"github.com/ostendorf-cloud/calbridge/internal/poller"
	"github.com/ostendorf-cloud/calbridge/internal/secretbox"
	"github.com/ostendorf-cloud/calbridge/internal/share"
	"github.com/ostendorf-cloud/calbridge/internal/signin"
	"github.com/ostendorf-cloud/calbridge/internal/signin/google"
	signinmicrosoft "github.com/ostendorf-cloud/calbridge/internal/signin/microsoft"
	"github.com/ostendorf-cloud/calbridge/internal/syncengine"
	"github.com/ostendorf-cloud/calbridge/internal/syncworker"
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
	// Worker runs the sync engine that writes copies. It is nil when no connector is configured
	// or there is no database. The caller runs it.
	Worker      *syncworker.Worker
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
	icloudProvider := icloud.New()
	pl, worker, store, err := newSync(o, icloudProvider, syncMetrics, copyMetrics)
	if err != nil {
		return nil, err
	}
	var database httpserver.Pinger
	var signIn *signin.Service
	var shares *share.Service
	var grants *httpserver.Grants
	if o.Pool != nil {
		database = o.Pool
		signIn = &signin.Service{Pool: o.Pool, Invitations: &invitation.Service{Pool: o.Pool}}
		shares = newShares(o)
		if store != nil && o.Config.ICloudEnabled() {
			grants = &httpserver.Grants{Store: store, ICloud: icloudProvider, Organizations: signIn}
		}
	}
	// A nil pointer in the interface would be a client that is not there, so set it only when on.
	var googleClient httpserver.GoogleClient
	if o.Config.Google.Enabled() {
		g := o.Config.Google
		googleClient = google.New(g, o.Config.APIURL+"/v1/auth/google/callback", google.Endpoints{
			Issuer: g.Issuer, AuthURL: g.AuthURL, TokenURL: g.TokenURL, JWKSURL: g.JWKSURL,
		}, nil)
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
		Shares:         shares,
		Google:         googleClient,
		Microsoft:      microsoftClient,
		AppURL:         o.Config.AppURL,
		Grants:         grants,
		AuthRateLimit:  o.Config.AuthRateLimit,
	})
	if err != nil {
		return nil, fmt.Errorf("build the handler: %w", err)
	}
	return &App{
		Handler: handler, Poller: pl, Worker: worker, Lifecycle: lifecycle, Metrics: m, CopyMetrics: copyMetrics,
	}, nil
}

// newShares builds the service of sharing. Without a mail server it sends no mail: the offer
// still exists, and the person who offered it can end it.
func newShares(o Options) *share.Service {
	s := &share.Service{Pool: o.Pool, Limits: o.Config.Share, AppURL: o.Config.AppURL, Logger: o.Logger}
	if o.Config.SMTP.Enabled() {
		s.Mail = mail.NewSMTP(o.Config.SMTP)
	}
	return s
}

// connectors are the provider connectors that are configured, by the name stored in a grant. Each
// one reads and writes, so the poller and the sync engine share them.
func connectors(cfg config.Config, icloudProvider *icloud.Provider) map[string]syncengine.Connector {
	out := map[string]syncengine.Connector{}
	if cfg.GoogleCalendar.Enabled() {
		out["google"] = calendargoogle.New(cfg.GoogleCalendar, cfg.APIURL+calendargoogle.CallbackPath)
	}
	if cfg.Microsoft.Enabled() {
		out["microsoft"] = microsoft.New(cfg.Microsoft, cfg.APIURL+microsoft.CallbackPath)
	}
	if cfg.ICloudEnabled() {
		out["icloud"] = icloudProvider
	}
	return out
}

// newSync builds the poller and the sync worker for the connectors that are configured, over one
// keyring and one calendar store. Both are nil when there is no connector, or no database.
func newSync(o Options, icloudProvider *icloud.Provider, syncMetrics *metrics.Sync, copyMetrics *metrics.Copies) (*poller.Poller, *syncworker.Worker, *calendar.Store, error) {
	cfg := o.Config
	conns := connectors(cfg, icloudProvider)
	if len(conns) == 0 || o.Pool == nil {
		return nil, nil, nil, nil
	}
	keys, err := secretbox.New(cfg.Encryption.KeyID, cfg.Encryption.Keys)
	if err != nil {
		return nil, nil, nil, fmt.Errorf("build the keyring: %w", err)
	}
	store := &calendar.Store{Pool: o.Pool, Keys: keys}
	providers := make(map[string]poller.Provider, len(conns))
	for name, c := range conns {
		providers[name] = c
	}
	pl := &poller.Poller{
		Store:     store,
		Providers: providers,
		Interval:  cfg.SyncInterval,
		Logger:    o.Logger,
		Metrics:   syncMetrics,
	}
	engine := &syncengine.Engine{
		Connections: &syncengine.PgConnections{Pool: o.Pool},
		Providers:   &syncengine.GrantProviders{Credentials: store, Connectors: conns},
		Store:       &syncengine.PgStore{Pool: o.Pool},
		Limits:      syncengine.Limits{PerSecond: cfg.SyncRatePerGrant, Burst: cfg.SyncBurstPerGrant},
		Logger:      o.Logger,
		Metrics:     copyMetrics,
	}
	worker := &syncworker.Worker{Pool: o.Pool, Engine: engine, Interval: cfg.SyncInterval, Logger: o.Logger}
	return pl, worker, store, nil
}
