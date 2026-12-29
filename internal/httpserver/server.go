// SPDX-License-Identifier: Elastic-2.0

// Package httpserver builds the HTTP side of the server: the router, the
// middleware, the probes and the metrics.
package httpserver

import (
	"context"
	"fmt"
	"log/slog"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/ostendorf-cloud/calbridge/internal/api/gen"
	"github.com/ostendorf-cloud/calbridge/internal/metrics"
	"github.com/ostendorf-cloud/calbridge/internal/share"
	"github.com/ostendorf-cloud/calbridge/internal/signin"
)

const (
	readHeaderTimeout  = 10 * time.Second
	idleTimeout        = 2 * time.Minute
	readyTimeout       = 2 * time.Second
	defaultBodyTimeout = 30 * time.Second
)

// Pinger checks that a backing service answers.
type Pinger interface {
	Ping(ctx context.Context) error
}

// Options are the inputs of the router.
type Options struct {
	Logger         *slog.Logger
	Metrics        *Metrics
	Database       Pinger
	AllowedOrigins []string
	AllowedHosts   []string
	// API answers the operations of the contract. The default answers the
	// probes and the sign-in.
	API gen.StrictServerInterface
	// Shares offers, accepts, changes and ends shares. Without it the operations of sharing
	// answer 500.
	Shares *share.Service
	// SignIn keeps sign-ins and sessions. Without it no route has a session, so every
	// route that needs one answers 401.
	SignIn *signin.Service
	// AppURL is the address of the web app, where every sign-in ends.
	AppURL string
	APIURL string
	// Grants answers the routes of the connected calendar accounts. Without it they answer 404.
	Grants *Grants
	// Connect answers the routes that connect a calendar account at a provider. Without it they
	// answer 404.
	Connect *Connect
	// Connections serves the routes of the connections. Nil leaves them answering 404.
	Connections *Connections
	// AuthRateLimit is how many requests a client address may make to a route of the
	// sign-in in one minute. The default is DefaultAuthRateLimit.
	AuthRateLimit int
	// ConnectRateLimit is how many requests one account may make in one minute to a route that
	// checks a credential at a provider. The default is DefaultConnectRateLimit.
	ConnectRateLimit int
	// Push handles the notifications of the webhook /v1/push/google. Nil means push notifications
	// are off: the route answers 404, and it needs no Origin only when it is on.
	Push PushReceiver
	// MicrosoftPush handles the notifications of the webhook /v1/push/microsoft, as Push does for
	// Google.
	MicrosoftPush MicrosoftPushReceiver
	// PushRateLimit is how many requests a client address may make to a webhook in one minute.
	// The default is DefaultPushRateLimit.
	PushRateLimit int
	// PushMetrics counts the requests the rate limit refuses. It is optional.
	PushMetrics *metrics.Push
	// Now is the clock of the rate limit. The default is the wall clock.
	Now func() time.Time
	// NewID makes a request ID. The default is a UUIDv7.
	NewID func() string
	// Lifecycle tells the handlers about the shutdown. The default never ends.
	Lifecycle *Lifecycle
	// BodyReadTimeout is how long a request has to send its body. The default
	// is 30 seconds.
	BodyReadTimeout time.Duration
}

// New builds the handler of the API with its middleware.
func New(opts Options) (http.Handler, error) {
	if opts.Logger == nil {
		opts.Logger = slog.Default()
	}
	if opts.NewID == nil {
		opts.NewID = NewRequestID
	}
	if opts.Metrics == nil {
		opts.Metrics = NewMetrics()
	}
	if opts.Lifecycle == nil {
		opts.Lifecycle = NewLifecycle()
	}
	if opts.BodyReadTimeout == 0 {
		opts.BodyReadTimeout = defaultBodyTimeout
	}
	if opts.AuthRateLimit == 0 {
		opts.AuthRateLimit = DefaultAuthRateLimit
	}
	if opts.ConnectRateLimit == 0 {
		opts.ConnectRateLimit = DefaultConnectRateLimit
	}
	if opts.PushRateLimit == 0 {
		opts.PushRateLimit = DefaultPushRateLimit
	}
	if opts.Now == nil {
		opts.Now = time.Now
	}

	spec, err := gen.GetSpec()
	if err != nil {
		return nil, fmt.Errorf("load the embedded contract: %w", err)
	}
	validate, err := validationMiddleware(spec)
	if err != nil {
		return nil, fmt.Errorf("build the request validation: %w", err)
	}

	if opts.API == nil {
		opts.API = &API{
			Server:  &Server{Database: opts.Database, Lifecycle: opts.Lifecycle},
			Auth:    &Auth{SignIn: opts.SignIn},
			Grants:  opts.Grants,
			Connect: opts.Connect,
			Shares:  &Shares{Service: opts.Shares, SignIn: opts.SignIn},
			Push:    &Push{Receiver: opts.Push, Microsoft: opts.MicrosoftPush},

			Connections: opts.Connections,
		}
	}
	var sessions Authenticator
	if opts.SignIn != nil {
		sessions = opts.SignIn
	}

	mux := http.NewServeMux()

	// The strict handler maps every error of an operation to a Problem.
	si := gen.NewStrictHandlerWithOptions(opts.API, nil, gen.StrictHTTPServerOptions{
		RequestErrorHandlerFunc:  requestError,
		ResponseErrorHandlerFunc: WriteProblem,
	})
	gen.HandlerWithOptions(si, gen.StdHTTPServerOptions{
		BaseRouter:       mux,
		ErrorHandlerFunc: requestError,
		// Attached to every operation: it runs for exactly the requests this router serves.
		Middlewares: []gen.MiddlewareFunc{gen.MiddlewareFunc(validate)},
	})
	router := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		// Existing connector registrations still return to the API origin.
		// Only the app origin receives the browser's host-only cookies.
		if opts.APIURL != "" && opts.AppURL != "" && opts.APIURL != opts.AppURL && r.Method == http.MethodGet &&
			(r.URL.Path == "/v1/connect/google/callback" || r.URL.Path == "/v1/connect/microsoft/callback") {
			api, _ := url.Parse(opts.APIURL)
			if api != nil && strings.EqualFold(r.Host, api.Host) {
				w.Header().Set("Referrer-Policy", "no-referrer")
				w.Header().Set("Cache-Control", "no-store")
				w.Header().Set("Location", opts.AppURL+r.URL.Path+"?"+r.URL.Query().Encode())
				w.WriteHeader(http.StatusSeeOther)
				return
			}
		}

		_, pattern := mux.Handler(r)
		if pattern != "" {
			mux.ServeHTTP(w, r)
			return
		}
		notMatched(mux, w, r)
	})

	route := func(r *http.Request) string {
		if _, pattern := mux.Handler(r); pattern != "" {
			return pattern
		}
		return "unmatched"
	}

	pattern := func(r *http.Request) string {
		_, p := mux.Handler(r)
		return p
	}
	authLimit := newLimiter(opts.AuthRateLimit, opts.Now)
	connectLimit := newLimiter(opts.ConnectRateLimit, opts.Now)
	pushLimit := newLimiter(opts.PushRateLimit, opts.Now)
	// A provider sends no Origin, so its webhook is exempt from the check, and only while it is on:
	// with push off the path is as unknown as any other.
	// The same goes for the rate limit: with push off a request is as unknown as on any other path.
	// Only Google sends no body, so only its webhook has the small body limit.
	var originExempt, limitedPaths, bodylessPaths []string
	if opts.Push != nil {
		originExempt = append(originExempt, pushPath)
		limitedPaths = append(limitedPaths, pushPath)
		bodylessPaths = append(bodylessPaths, pushPath)
	}
	if opts.MicrosoftPush != nil {
		originExempt = append(originExempt, microsoftPushPath)
		limitedPaths = append(limitedPaths, microsoftPushPath)
	}

	core := http.Handler(router)
	if opts.SignIn != nil && opts.SignIn.Shared != nil {
		session, csrf := cookieNames(opts.AppURL)
		shared, err := opts.SignIn.Shared.Handler(opts.AppURL, session, csrf)
		if err != nil {
			return nil, fmt.Errorf("mount accounts: %w", err)
		}
		mounted := http.StripPrefix("/auth", shared)
		core = http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if strings.HasPrefix(r.URL.Path, "/auth/") {
				if r.Method != "GET" && !authLimit.allow(clientAddress(r)) {
					WriteProblem(w, r, ErrRateLimited)
					return
				}
				ctx := context.WithValue(r.Context(), clientKey{}, clientAddress(r))
				mounted.ServeHTTP(w, r.WithContext(ctx))
				return
			}
			router.ServeHTTP(w, r)
		})
		originExempt = append(originExempt, "/auth/v1/oidc/apple/callback")
	}
	return chain(core,
		requestIDMiddleware(opts.Logger, opts.NewID),
		observeMiddleware(opts.Metrics, route),
		recoverMiddleware(),
		securityHeadersMiddleware(),
		hostMiddleware(opts.AllowedHosts),
		corsMiddleware(opts.AllowedOrigins),
		originMiddleware(opts.AllowedOrigins, originExempt...),
		sessionMiddleware(sessions, publicPatterns(spec), pattern, opts.AppURL),
		// Every route that checks a credential at a provider belongs in this list. They share one
		// counter for each account.
		accountRateLimitMiddleware(connectLimit, pattern,
			"POST /v1/grants/icloud", "PUT /v1/grants/icloud/{grant_id}/credential"),
		rateLimitMiddleware(authLimit, "/v1/shares/accept", "/v1/connect/google/start", "/v1/connect/google/callback",
			"/v1/connect/microsoft/start", "/v1/connect/microsoft/callback",
		),
		rateLimitMiddlewareFunc(pushLimit, func() { opts.PushMetrics.ObserveNotification(metrics.PushRateLimited) }, limitedPaths...),
		bodyLimitMiddleware(opts.BodyReadTimeout),
		pushBodyMiddleware(bodylessPaths...),
	), nil
}

// API implements every operation of the contract: the probes, the sign-in, the account, the
// grants, sharing, the webhooks of the push notifications and the connections.
type API struct {
	*Server
	*Auth
	*Grants
	*Connect
	*Shares
	*Push
	*Connections
}

var _ gen.StrictServerInterface = (*API)(nil)

// statusProbe records what a handler would answer, without answering.
type statusProbe struct {
	header http.Header
	status int
}

func (p *statusProbe) Header() http.Header         { return p.header }
func (p *statusProbe) Write(b []byte) (int, error) { return len(b), nil }
func (p *statusProbe) WriteHeader(status int)      { p.status = status }

// notMatched answers a request no route matches: 405 with Allow when the path
// exists for other methods, 404 otherwise.
func notMatched(mux *http.ServeMux, w http.ResponseWriter, r *http.Request) {
	h, _ := mux.Handler(r)
	probe := &statusProbe{header: http.Header{}}
	h.ServeHTTP(probe, r)
	if probe.status == http.StatusMethodNotAllowed {
		e := *ErrMethodNotAllowed
		e.Header = http.Header{"Allow": probe.header.Values("Allow")}
		WriteProblem(w, r, &e)
		return
	}
	WriteProblem(w, r, ErrNotFound)
}

// NewServer wraps a handler in an http.Server with the timeouts every
// server of the process uses. There is no read or write timeout on the
// server, because the websocket and the event stream live longer than any
// fixed value. A request body gets its own deadline in the middleware.
func NewServer(addr string, h http.Handler) *http.Server {
	return &http.Server{
		Addr:              addr,
		Handler:           h,
		ReadHeaderTimeout: readHeaderTimeout,
		IdleTimeout:       idleTimeout,
	}
}
