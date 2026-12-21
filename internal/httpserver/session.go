// SPDX-License-Identifier: Elastic-2.0

package httpserver

import (
	"context"
	"errors"
	"net"
	"net/http"
	"sync"
	"time"

	"github.com/getkin/kin-openapi/openapi3"

	"github.com/ostendorf-cloud/calbridge/internal/signin"
)

// Authenticator finds the account of a session token. signin.Service is one.
type Authenticator interface {
	Authenticate(ctx context.Context, token string) (signin.Account, error)
}

// credentials are the cookies of the sign-in that the middleware read from the request. The
// operations get them from the context, because a strict handler has no request.
type credentials struct {
	session string
	attempt string
	connect string
	passkey string
}

type (
	credentialsKey struct{}
	accountKey     struct{}
)

func credentialsFrom(ctx context.Context) credentials {
	c, _ := ctx.Value(credentialsKey{}).(credentials)
	return c
}

// AccountFrom returns the account of the session of the request. It is set for every operation
// that needs a session.
func AccountFrom(ctx context.Context) (signin.Account, bool) {
	a, ok := ctx.Value(accountKey{}).(signin.Account)
	return a, ok
}

// publicPatterns returns the routes the contract opens with `security: []`, as the patterns of
// the router. Every other route needs a session: the check fails closed, so a new operation is
// protected until the contract says otherwise.
func publicPatterns(spec *openapi3.T) map[string]bool {
	public := map[string]bool{}
	for path, item := range spec.Paths.Map() {
		for method, op := range item.Operations() {
			if isPublic(spec, op) {
				public[method+" "+path] = true
			}
		}
	}
	return public
}

// isPublic reports whether an operation has an empty list of security requirements. An
// operation without a list of its own takes the global one.
func isPublic(spec *openapi3.T, op *openapi3.Operation) bool {
	requirements := op.Security
	if requirements == nil {
		requirements = &spec.Security
	}
	return len(*requirements) == 0
}

// sessionMiddleware reads the cookies of the sign-in. For a route that needs a session it finds
// the account and answers 401 without one. pattern gives the route the router matched.
func sessionMiddleware(auth Authenticator, public map[string]bool, pattern func(*http.Request) string) Middleware {
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			var c credentials
			if cookie, err := r.Cookie(SessionCookie); err == nil {
				c.session = cookie.Value
			}
			if cookie, err := r.Cookie(AttemptCookie); err == nil {
				c.attempt = cookie.Value
			}
			if cookie, err := r.Cookie(ConnectCookie); err == nil {
				c.connect = cookie.Value
			}
			if cookie, err := r.Cookie(PasskeyCookie); err == nil {
				c.passkey = cookie.Value
			}
			ctx := context.WithValue(r.Context(), credentialsKey{}, c)

			// A request no route matches is answered by the router with 404 or 405.
			if p := pattern(r); p != "" && !public[p] {
				if auth == nil || c.session == "" {
					WriteProblem(w, r, ErrUnauthenticated)
					return
				}
				account, err := auth.Authenticate(ctx, c.session)
				switch {
				case errors.Is(err, signin.ErrUnauthenticated):
					WriteProblem(w, r, ErrUnauthenticated)
					return
				case err != nil:
					WriteProblem(w, r, ErrInternal.WithCause(err))
					return
				}
				ctx = context.WithValue(ctx, accountKey{}, account)
			}
			next.ServeHTTP(w, r.WithContext(ctx))
		})
	}
}

// DefaultAuthRateLimit is how many requests a client address may make to a route of the sign-in
// in one minute.
const DefaultAuthRateLimit = 20

// DefaultConnectRateLimit is how many credential checks at a provider one account may start in
// one minute.
const DefaultConnectRateLimit = 10

// limiter is a fixed window counter for each key: a client address or an account. It is in
// memory and for one process. A server behind a proxy sees the address of the proxy for every
// request, so all requests keyed by address share one counter there.
type limiter struct {
	limit  int
	window time.Duration
	now    func() time.Time

	mu      sync.Mutex
	clients map[string]*count
}

type count struct {
	start time.Time
	n     int
}

// maxClients bounds the table. When it is full, the windows that are over are dropped.
const maxClients = 10000

func newLimiter(limit int, window time.Duration, now func() time.Time) *limiter {
	return &limiter{limit: limit, window: window, now: now, clients: map[string]*count{}}
}

// allow counts a request of the client and reports whether it is within the limit.
func (l *limiter) allow(client string) bool {
	now := l.now()
	l.mu.Lock()
	defer l.mu.Unlock()
	c := l.clients[client]
	if c == nil || now.Sub(c.start) >= l.window {
		if c == nil && len(l.clients) >= maxClients {
			for k, v := range l.clients {
				if now.Sub(v.start) >= l.window {
					delete(l.clients, k)
				}
			}
		}
		c = &count{start: now}
		l.clients[client] = c
	}
	c.n++
	return c.n <= l.limit
}

// rateLimitMiddleware limits the requests to the given paths for each client address. The
// address is the one of the connection.
func rateLimitMiddleware(l *limiter, paths ...string) Middleware {
	return rateLimitMiddlewareFunc(l, nil, paths...)
}

// rateLimitMiddlewareFunc is rateLimitMiddleware that calls onLimited, when it is set, for every
// request it refuses.
func rateLimitMiddlewareFunc(l *limiter, onLimited func(), paths ...string) Middleware {
	limited := map[string]bool{}
	for _, p := range paths {
		limited[p] = true
	}
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if limited[r.URL.Path] {
				if !l.allow(clientAddress(r)) {
					if onLimited != nil {
						onLimited()
					}
					e := *ErrRateLimited
					e.Header = http.Header{"Retry-After": {"60"}}
					WriteProblem(w, r, &e)
					return
				}
			}
			next.ServeHTTP(w, r)
		})
	}
}

// clientAddress is the address of the connection of a request.
func clientAddress(r *http.Request) string {
	host, _, err := net.SplitHostPort(r.RemoteAddr)
	if err != nil {
		return r.RemoteAddr
	}
	return host
}

// accountRateLimitMiddleware limits the requests to the given route patterns for each account,
// all patterns sharing one counter. It matches the pattern of the router, not the path, so a
// route with a path parameter matches. It belongs after the session middleware; a request
// without an account is counted by its client address. Like every limiter here it is in memory
// and for one process: with several replicas the limit applies for each replica.
func accountRateLimitMiddleware(l *limiter, pattern func(*http.Request) string, patterns ...string) Middleware {
	limited := map[string]bool{}
	for _, p := range patterns {
		limited[p] = true
	}
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if limited[pattern(r)] {
				key := clientAddress(r)
				if account, ok := AccountFrom(r.Context()); ok {
					key = account.ID.String()
				}
				if !l.allow(key) {
					e := *ErrRateLimited
					e.Header = http.Header{"Retry-After": {"60"}}
					WriteProblem(w, r, &e)
					return
				}
			}
			next.ServeHTTP(w, r)
		})
	}
}
