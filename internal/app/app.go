// SPDX-License-Identifier: Elastic-2.0

// Package app builds the server: the metrics and the router, wired together. The
// server command and the tests build it the same way.
package app

import (
	"fmt"
	"log/slog"
	"net/http"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/ostendorf-cloud/calbridge/internal/account"
	"github.com/ostendorf-cloud/calbridge/internal/calendar"
	"github.com/ostendorf-cloud/calbridge/internal/config"
	"github.com/ostendorf-cloud/calbridge/internal/connection"
	calendargoogle "github.com/ostendorf-cloud/calbridge/internal/connector/google"
	"github.com/ostendorf-cloud/calbridge/internal/connector/icloud"
	"github.com/ostendorf-cloud/calbridge/internal/connector/microsoft"
	"github.com/ostendorf-cloud/calbridge/internal/httpserver"
	"github.com/ostendorf-cloud/calbridge/internal/invitation"
	"github.com/ostendorf-cloud/calbridge/internal/mail"
	"github.com/ostendorf-cloud/calbridge/internal/metrics"
	"github.com/ostendorf-cloud/calbridge/internal/poller"
	"github.com/ostendorf-cloud/calbridge/internal/push"
	"github.com/ostendorf-cloud/calbridge/internal/secretbox"
	"github.com/ostendorf-cloud/calbridge/internal/share"
	"github.com/ostendorf-cloud/calbridge/internal/signin"
	"github.com/ostendorf-cloud/calbridge/internal/signin/apple"
	"github.com/ostendorf-cloud/calbridge/internal/signin/google"
	signinmicrosoft "github.com/ostendorf-cloud/calbridge/internal/signin/microsoft"
	"github.com/ostendorf-cloud/calbridge/internal/signin/oidc"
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
	Worker *syncworker.Worker
	// Keepers open and renew the push channels, one for each provider with push on, and Trigger
	// passes the connections of a calendar that a notification names. Keepers is empty and Trigger
	// is nil unless CALBRIDGE_GOOGLE_PUSH or CALBRIDGE_MICROSOFT_PUSH is on. The caller runs them.
	Keepers     []*push.Keeper
	Trigger     *push.Trigger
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
	var pushMetrics *metrics.Push
	if o.Config.GooglePush || o.Config.MicrosoftPush {
		if pushMetrics, err = metrics.RegisterPush(m.Registry()); err != nil {
			return nil, fmt.Errorf("register the push metrics: %w", err)
		}
	}
	parts, err := newSync(o, icloudProvider, syncMetrics, copyMetrics, pushMetrics)
	if err != nil {
		return nil, err
	}
	var database httpserver.Pinger
	var signIn *signin.Service
	var shares *share.Service
	var grants *httpserver.Grants
	var connect *httpserver.Connect
	var connections *httpserver.Connections
	if o.Pool != nil {
		database = o.Pool
		signIn = &signin.Service{Pool: o.Pool, Invitations: &invitation.Service{Pool: o.Pool}}
		// Passkeys need the address of the web app: its host name is the relying party ID.
		if o.Config.AppURL != "" {
			if signIn.WebAuthn, err = signin.NewWebAuthn(o.Config.AppURL, o.Config.AllowedOrigins); err != nil {
				return nil, fmt.Errorf("%sAPP_URL or %sALLOWED_ORIGINS: passkeys: %w", config.Prefix, config.Prefix, err)
			}
		}
		shares = newShares(o)
		writers := connection.Connectors{}
		for name, c := range connectors(o.Config, icloudProvider) {
			writers[name] = c
		}
		connections = &httpserver.Connections{
			Organizations: signIn,
			Service: &connection.Service{
				Pool: o.Pool, MaxPerOrganization: o.Config.ConnectionMaxPerOrganization,
				Connectors: writers, Interval: o.Config.SyncInterval,
			},
		}
		if parts.store != nil {
			grants = &httpserver.Grants{Store: parts.store, Organizations: signIn, Writable: writers.Writable}
			// A nil pointer in the interface would be a connector that is not there.
			if o.Config.ICloudEnabled() {
				grants.ICloud = icloudProvider
			}
			connect = &httpserver.Connect{
				Store: parts.store, Organizations: signIn, Sessions: signIn, Providers: connectProviders(o.Config), AppURL: o.Config.AppURL,
			}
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
	var oidcClient httpserver.OIDCClient
	if cfg := o.Config.SigninOIDC; cfg.Enabled() {
		client, err := oidc.New(cfg, o.Config.APIURL+"/v1/auth/oidc/callback", nil)
		if err != nil {
			return nil, err
		}
		oidcClient = client
	}
	var microsoftClient httpserver.MicrosoftClient
	if o.Config.SigninMicrosoft.Enabled() {
		microsoftClient = signinmicrosoft.New(o.Config.SigninMicrosoft, o.Config.APIURL+"/v1/auth/microsoft/callback", signinmicrosoft.Endpoints{}, nil)
	}
	// A nil pointer in the interface would be a receiver that is not there, so set it only when on.
	var pushReceiver httpserver.PushReceiver
	var microsoftReceiver httpserver.MicrosoftPushReceiver
	if parts.receiver != nil {
		if o.Config.GooglePush {
			pushReceiver = parts.receiver
		}
		if o.Config.MicrosoftPush {
			microsoftReceiver = parts.receiver
		}
	}
	var appleClient httpserver.AppleClient
	if o.Config.Apple.Enabled() {
		appleClient = apple.New(o.Config.Apple, o.Config.APIURL+apple.CallbackPath, apple.Endpoints{}, nil)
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
		OIDC:           oidcClient,
		OIDCButtonName: o.Config.SigninOIDC.ButtonName,
		Microsoft:      microsoftClient,
		Apple:          appleClient,
		AppURL:         o.Config.AppURL,
		Grants:         grants,
		Connect:        connect,
		Connections:    connections,
		AuthRateLimit:  o.Config.AuthRateLimit,
		Push:           pushReceiver,
		MicrosoftPush:  microsoftReceiver,
		PushMetrics:    pushMetrics,
	})
	if err != nil {
		return nil, fmt.Errorf("build the handler: %w", err)
	}
	return &App{
		Handler: handler, Poller: parts.poller, Worker: parts.worker, Keepers: parts.keepers, Trigger: parts.trigger,
		Lifecycle: lifecycle, Metrics: m, CopyMetrics: copyMetrics,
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

// connectProviders are the connectors of the providers a person connects in the browser.
func connectProviders(cfg config.Config) map[string]httpserver.ConnectProvider {
	out := map[string]httpserver.ConnectProvider{}
	for name, c := range connectors(cfg, nil) {
		if name != "icloud" {
			out[name] = c
		}
	}
	return out
}

// syncParts are the background parts of the server. Each is nil when it is off.
type syncParts struct {
	poller   *poller.Poller
	worker   *syncworker.Worker
	keepers  []*push.Keeper
	trigger  *push.Trigger
	receiver *push.Receiver
	store    *calendar.Store
}

// newSync builds the poller and the sync worker for the connectors that are configured, over one
// keyring and one calendar store, and the parts of the push notifications when they are on.
// Everything is nil when there is no connector, or no database.
func newSync(o Options, icloudProvider *icloud.Provider, syncMetrics *metrics.Sync, copyMetrics *metrics.Copies, pushMetrics *metrics.Push) (syncParts, error) {
	cfg := o.Config
	conns := connectors(cfg, icloudProvider)
	if len(conns) == 0 || o.Pool == nil {
		return syncParts{}, nil
	}
	keys, err := secretbox.New(cfg.Encryption.KeyID, cfg.Encryption.Keys)
	if err != nil {
		return syncParts{}, fmt.Errorf("build the keyring: %w", err)
	}
	store := &calendar.Store{Pool: o.Pool, Keys: keys}
	providers := make(map[string]poller.Provider, len(conns))
	for name, c := range conns {
		providers[name] = c
	}
	engine := &syncengine.Engine{
		Connections: &syncengine.PgConnections{Pool: o.Pool},
		Providers:   &syncengine.GrantProviders{Credentials: store, Connectors: conns},
		Store:       &syncengine.PgStore{Pool: o.Pool},
		Limits:      syncengine.Limits{PerSecond: cfg.SyncRatePerGrant, Burst: cfg.SyncBurstPerGrant},
		Logger:      o.Logger,
		Metrics:     copyMetrics,
	}
	anyConns := make(map[string]any, len(conns))
	for name, c := range conns {
		anyConns[name] = c
	}
	parts := syncParts{
		store: store,
		poller: &poller.Poller{
			Store:     store,
			Providers: providers,
			Interval:  cfg.SyncInterval,
			Logger:    o.Logger,
			Metrics:   syncMetrics,
		},
		worker: &syncworker.Worker{
			Pool: o.Pool, Engine: engine, Interval: cfg.SyncInterval, Logger: o.Logger,
			// The second phase of the deletion of an account, after the worker removed its copies.
			Deletions: &account.Service{Pool: o.Pool, Logger: o.Logger, Credentials: store, Connectors: anyConns},
		},
	}
	// The address of a webhook by provider, for those with push on.
	addresses := map[string]string{}
	if cfg.GooglePush {
		addresses[push.Google] = cfg.APIURL + push.Path
	}
	if cfg.MicrosoftPush {
		addresses[push.Microsoft] = cfg.APIURL + push.MicrosoftPath
	}
	if len(addresses) == 0 {
		return parts, nil
	}
	passer := &syncworker.Passer{Pool: o.Pool, Engine: engine, Logger: o.Logger}
	parts.trigger = push.NewTrigger(passer, push.QueueSize, pushMetrics, o.Logger)
	for _, name := range []string{push.Google, push.Microsoft} {
		address, on := addresses[name]
		if !on {
			continue
		}
		provider, ok := conns[name].(push.Provider)
		if !ok {
			return syncParts{}, fmt.Errorf("push notifications need the %s calendar connector", name)
		}
		parts.keepers = append(parts.keepers, &push.Keeper{
			Store: store, Name: name, Provider: provider, Address: address, Interval: cfg.SyncInterval,
			Logger: o.Logger, Metrics: pushMetrics,
		})
	}
	parts.receiver = &push.Receiver{
		Channels: &push.Channels{Pool: o.Pool}, Trigger: parts.trigger, Metrics: pushMetrics, Logger: o.Logger,
	}
	return parts, nil
}
