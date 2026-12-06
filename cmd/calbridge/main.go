// Copyright 2026 Simon Ostendorf
// SPDX-License-Identifier: Elastic-2.0

// Command calbridge wires the service: configuration, structured
// logging, the database pool, the sign-in providers, the HTTP handler,
// and graceful shutdown. See internal/config, internal/storage/postgres,
// internal/auth and internal/httpapi for what each piece actually does;
// this file only assembles them in order.
package main

import (
	"context"
	"fmt"
	"io/fs"
	"log/slog"
	"os"
	"os/signal"
	"syscall"

	"github.com/ostendorf-cloud/govue/health"
	"github.com/ostendorf-cloud/govue/httpserver"
	"github.com/ostendorf-cloud/govue/logging"
	"github.com/ostendorf-cloud/govue/metrics"

	"github.com/ostendorf-cloud/calbridge/internal/auth"
	"github.com/ostendorf-cloud/calbridge/internal/config"
	"github.com/ostendorf-cloud/calbridge/internal/httpapi"
	"github.com/ostendorf-cloud/calbridge/internal/mirror"
	"github.com/ostendorf-cloud/calbridge/internal/provider"
	"github.com/ostendorf-cloud/calbridge/internal/provider/caldav"
	"github.com/ostendorf-cloud/calbridge/internal/provider/google"
	"github.com/ostendorf-cloud/calbridge/internal/provider/microsoft"
	"github.com/ostendorf-cloud/calbridge/internal/storage"
	"github.com/ostendorf-cloud/calbridge/internal/storage/postgres"
	"github.com/ostendorf-cloud/calbridge/internal/sync"
	"github.com/ostendorf-cloud/calbridge/internal/syncmetrics"
)

func main() {
	if err := run(); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}

func run() error {
	cfg, err := config.Load(os.Getenv)
	if err != nil {
		return err
	}

	logger := logging.New(os.Stdout, cfg.LogLevel)

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	healthRegistry := health.New()
	metricsRegistry := metrics.NewRegistry()

	// distFS is cmd/calbridge/embed.go's embedded dist/, written by
	// "task web:build"; fs.Sub strips the leading "dist" element so
	// internal/httpapi serves paths exactly as the built index.html
	// references them.
	distFS, err := fs.Sub(distFS, "dist")
	if err != nil {
		return fmt.Errorf("calbridge: %w", err)
	}

	// The pool is opened before anything listens, so a database that
	// cannot be reached at all is a startup failure rather than a stream
	// of failed logins. ctx bounds this attempt only; the pool outlives
	// it.
	pool, err := postgres.NewPoolWithCredentials(ctx, cfg.DatabaseURL, cfg.DatabaseUser, cfg.DatabasePassword)
	if err != nil {
		// Not wrapped with the connection's own details: an error from
		// here must never carry the password that was tried.
		return fmt.Errorf("calbridge: open the database: %w", err)
	}
	defer pool.Close()

	store, err := postgres.NewStore(pool, cfg.EncryptionKey)
	if err != nil {
		return fmt.Errorf("calbridge: build the store: %w", err)
	}

	providers, err := signInProviders(cfg)
	if err != nil {
		return err
	}

	// The Watcher needs the service's Trigger as its sink, and the service
	// needs the Watcher as its Pusher. The sink reads mirrorService only
	// when a notification arrives, which can happen only once the handler
	// is serving, long after the assignment below.
	var mirrorService *mirror.Service

	trigger := func() { mirrorService.Trigger() }

	// The Microsoft connector hands every rotated refresh token to the
	// rotator, which writes it back through the binder newMirror builds.
	rotator := &credentialRotator{store: store}

	conns := connectors{
		google:    newGoogleConnector(cfg),
		microsoft: newMicrosoftConnector(cfg, rotator.rotate),
	}

	push, err := wireGooglePush(cfg, conns.google, trigger)
	if err != nil {
		return err
	}

	graphPush, err := wireMicrosoftPush(cfg, conns.microsoft, trigger)
	if err != nil {
		return err
	}

	pusher := newPusher(map[provider.ID]mirror.Pusher{
		google.ID:    push.Pusher,
		microsoft.ID: graphPush.Pusher,
	})

	mirrorService, err = newMirror(store, cfg, logger, conns, pusher, rotator, syncmetrics.New(metricsRegistry))
	if err != nil {
		return err
	}

	webhookLimits := httpapi.WebhookLimits{
		ChannelBurst: cfg.GoogleWebhookRateLimitBurst,
		ChannelPer:   cfg.GoogleWebhookRateLimitPer,
		GlobalBurst:  cfg.GoogleWebhookGlobalRateLimitBurst,
		GlobalPer:    cfg.GoogleWebhookGlobalRateLimitPer,
	}

	microsoftWebhookLimits := httpapi.WebhookLimits{
		ChannelBurst: cfg.MicrosoftWebhookRateLimitBurst,
		ChannelPer:   cfg.MicrosoftWebhookRateLimitPer,
		GlobalBurst:  cfg.MicrosoftWebhookGlobalRateLimitBurst,
		GlobalPer:    cfg.MicrosoftWebhookGlobalRateLimitPer,
	}

	handlers, err := httpapi.NewHandler(httpapi.Deps{
		Logger:                 logger,
		HealthRegistry:         healthRegistry,
		MetricsRegistry:        metricsRegistry,
		DistFS:                 distFS,
		PublicSiteURL:          cfg.PublicSiteURL,
		MCPPublicURL:           cfg.MCPPublicURL,
		AllowPlainHTTP:         cfg.SessionAllowPlainHTTP,
		RegistrationClosed:     cfg.RegistrationClosed,
		RateLimitBurst:         cfg.RateLimitBurst,
		RateLimitPer:           cfg.RateLimitPer,
		GrantRateLimitBurst:    cfg.GrantRateLimitBurst,
		GrantRateLimitPer:      cfg.GrantRateLimitPer,
		GooglePush:             push.Notifier,
		GoogleWebhookLimits:    webhookLimits,
		MicrosoftPush:          graphPush.Notifier,
		MicrosoftWebhookLimits: microsoftWebhookLimits,
		TrustedProxyCIDRs:      cfg.TrustedProxyCIDRs,
		Store:                  store,
		Mirror:                 mirrorService,
		Connections:            mirrorService,
		AuthProviders:          providers,
	})
	if err != nil {
		return fmt.Errorf("calbridge: build http handler: %w", err)
	}

	// The mirror runs beside the server and stops with it. The server
	// returns when ctx ends, and the mirror is waited for so no pass is
	// cut off in the middle of a provider call by the process exiting.
	mirrorCtx, stopMirror := context.WithCancel(ctx)
	mirrorDone := make(chan struct{})

	go func() {
		defer close(mirrorDone)

		if err := mirrorService.Run(mirrorCtx); err != nil {
			logger.Error("the mirror service stopped", "error", err)
		}
	}()

	// The channels are renewed beside the mirror and stop with it. With
	// push off, renew returns at once.
	renewDone := make(chan struct{})

	go func() {
		defer close(renewDone)

		push.renew(mirrorCtx, logger)
	}()

	renewMicrosoftDone := make(chan struct{})

	go func() {
		defer close(renewMicrosoftDone)

		graphPush.renew(mirrorCtx, logger)
	}()

	defer func() {
		stopMirror()
		<-mirrorDone
		<-renewDone
		<-renewMicrosoftDone
	}()

	return httpserver.RunMetrics(ctx, httpserver.Config{
		Addr:    cfg.ListenAddr,
		Handler: handlers.Public,
		Logger:  logger,
		// DrainDelay must stay above charts/calbridge's own readiness
		// probe periodSeconds times failureThreshold; see
		// config.Config.DrainDelay's own doc comment.
		DrainDelay: cfg.DrainDelay,
		// Failing the readiness probe before the drain delay starts is
		// what lets a load balancer stop sending new requests before
		// either listener stops accepting connections at all. This runs
		// once, for both listeners together; see httpserver.ServeMetrics's
		// own doc comment.
		BeforeShutdown: healthRegistry.Drain,
	}, httpserver.MetricsConfig{
		Addr:    cfg.AdminListenAddr,
		Handler: handlers.Admin,
	})
}

// connectors are the OAuth connectors of one deployment. A field is nil
// when its client is not configured.
type connectors struct {
	google    *google.Connector
	microsoft *microsoft.Connector
}

// newMirror builds the provider registry, the sync engine and the service
// that runs it. A connector is one Register call, so a later provider is a
// line here and a package, not an edit to the engine.
//
// conns holds the OAuth connectors, each nil without a client. pusher
// picks the watcher by provider, nil while no provider has push. main
// builds both first because a route and the service must share one
// Watcher. rotator learns the owners from the binder built here.
func newMirror(
	store *postgres.Store,
	cfg config.Config,
	logger *slog.Logger,
	conns connectors,
	pusher mirror.Pusher,
	rotator *credentialRotator,
	recorder sync.Recorder,
) (*mirror.Service, error) {
	registry := provider.NewRegistry()

	if err := registry.Register(caldav.New()); err != nil {
		return nil, fmt.Errorf("calbridge: register the caldav connector: %w", err)
	}

	var oauth []mirror.OAuth

	if conns.google != nil {
		if err := registry.Register(conns.google); err != nil {
			return nil, fmt.Errorf("calbridge: register the google connector: %w", err)
		}

		oauth = append(oauth, googleOAuth{connector: conns.google})
	}

	if conns.microsoft != nil {
		if err := registry.Register(conns.microsoft); err != nil {
			return nil, fmt.Errorf("calbridge: register the microsoft connector: %w", err)
		}

		oauth = append(oauth, microsoftOAuth{connector: conns.microsoft})
	}

	binder, err := mirror.NewBinder(store, registry)
	if err != nil {
		return nil, fmt.Errorf("calbridge: build the binder: %w", err)
	}

	if rotator != nil {
		rotator.bind(binder)
	}

	engine, err := sync.New(sync.Options{
		Scope:     store,
		Edges:     store.Edges(),
		Calendars: store.Calendars(),
		Grants:    store.CalendarGrants(),
		Mappings:  store.EventMappings(),
		Binder:    binder,
		Logger:    logger,
		Recorder:  recorder,
	})
	if err != nil {
		return nil, fmt.Errorf("calbridge: build the sync engine: %w", err)
	}

	service, err := mirror.New(mirror.Options{
		Store:    store,
		Engine:   engine,
		Binder:   binder,
		Interval: cfg.ReconcileInterval,
		Pusher:   pusher,
		OAuth:    oauth,
		Logger:   logger,
	})
	if err != nil {
		return nil, fmt.Errorf("calbridge: build the mirror service: %w", err)
	}

	return service, nil
}

// signInProviders builds one auth.Provider per configured sign-in
// provider. Each redirect URL is assembled here, from the public base
// URL and the route internal/httpapi actually mounts the callback at, so
// the URL registered at the provider and the route that answers it
// cannot drift apart; see httpapi.ProviderCallbackPath.
//
// A deployment that configured none gets none, which is the ordinary
// shape of a deployment offering local accounts only.
func signInProviders(cfg config.Config) ([]*auth.Provider, error) {
	providers := make([]*auth.Provider, 0, len(cfg.AuthProviders))

	for _, configured := range cfg.AuthProviders {
		built, err := auth.NewProvider(storage.IdentityProvider(configured.ID), auth.ProviderConfig{
			Issuer:       configured.Issuer,
			ClientID:     configured.ClientID,
			ClientSecret: configured.ClientSecret,
			RedirectURL:  cfg.AuthBaseURL + httpapi.ProviderCallbackPath(configured.ID),
		})
		if err != nil {
			return nil, fmt.Errorf("calbridge: %w", err)
		}

		providers = append(providers, built)
	}

	return providers, nil
}
