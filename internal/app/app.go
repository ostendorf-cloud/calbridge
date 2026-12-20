// SPDX-License-Identifier: Elastic-2.0

// Package app builds the server: the metrics and the router, wired together. The
// server command and the tests build it the same way.
package app

import (
	"fmt"
	"log/slog"
	"net/http"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/ostendorf-cloud/calbridge/internal/config"
	"github.com/ostendorf-cloud/calbridge/internal/httpserver"
	"github.com/ostendorf-cloud/calbridge/internal/invitation"
	"github.com/ostendorf-cloud/calbridge/internal/metrics"
	"github.com/ostendorf-cloud/calbridge/internal/signin"
	"github.com/ostendorf-cloud/calbridge/internal/signin/google"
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
	Handler   http.Handler
	Lifecycle *httpserver.Lifecycle
	Metrics   *httpserver.Metrics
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
	var database httpserver.Pinger
	var signIn *signin.Service
	if o.Pool != nil {
		database = o.Pool
		signIn = &signin.Service{Pool: o.Pool, Invitations: &invitation.Service{Pool: o.Pool}}
	}
	// A nil pointer in the interface would be a client that is not there, so set it only when on.
	var googleClient httpserver.GoogleClient
	if o.Config.Google.Enabled() {
		googleClient = google.New(o.Config.Google, o.Config.APIURL+"/v1/auth/google/callback", google.Endpoints{}, nil)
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
		AppURL:         o.Config.AppURL,
	})
	if err != nil {
		return nil, fmt.Errorf("build the handler: %w", err)
	}
	return &App{Handler: handler, Lifecycle: lifecycle, Metrics: m}, nil
}
