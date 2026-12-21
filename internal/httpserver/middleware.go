// SPDX-License-Identifier: Elastic-2.0

package httpserver

import (
	"bufio"
	"context"
	"errors"
	"io"
	"log/slog"
	"net"
	"net/http"
	"runtime/debug"
	"slices"
	"strings"
	"time"

	"github.com/google/uuid"
)

const (
	// MaxBodyBytes is the largest request body the server reads.
	MaxBodyBytes = 1 << 20

	headerRequestID = "X-Request-ID"
)

// Middleware wraps a handler.
type Middleware func(http.Handler) http.Handler

// chain applies the middleware so that the first one is the outermost.
func chain(h http.Handler, mw ...Middleware) http.Handler {
	for _, m := range slices.Backward(mw) {
		h = m(h)
	}
	return h
}

type ctxKey int

const (
	keyRequestID ctxKey = iota
	keyLogger
	keyState
	keyLifecycle
)

// RequestID returns the ID of the request in ctx, or an empty string.
func RequestID(ctx context.Context) string {
	id, _ := ctx.Value(keyRequestID).(string)
	return id
}

func loggerFrom(ctx context.Context) *slog.Logger {
	if l, ok := ctx.Value(keyLogger).(*slog.Logger); ok {
		return l
	}
	return slog.Default()
}

// recorder remembers the status and the size of an answer.
type recorder struct {
	http.ResponseWriter
	status      int
	bytes       int
	wroteHeader bool
}

func (r *recorder) WriteHeader(status int) {
	if !r.wroteHeader {
		r.status = status
		r.wroteHeader = true
	}
	r.ResponseWriter.WriteHeader(status)
}

func (r *recorder) Write(b []byte) (int, error) {
	if !r.wroteHeader {
		r.WriteHeader(http.StatusOK)
	}
	n, err := r.ResponseWriter.Write(b)
	r.bytes += n
	return n, err
}

// Unwrap lets http.ResponseController reach the real writer.
func (r *recorder) Unwrap() http.ResponseWriter { return r.ResponseWriter }

// Flush supports streaming answers.
func (r *recorder) Flush() {
	if !r.wroteHeader {
		r.WriteHeader(http.StatusOK)
	}
	if f, ok := r.ResponseWriter.(http.Flusher); ok {
		f.Flush()
	}
}

// Hijack supports websocket upgrades.
func (r *recorder) Hijack() (net.Conn, *bufio.ReadWriter, error) {
	h, ok := r.ResponseWriter.(http.Hijacker)
	if !ok {
		return nil, nil, errors.New("the response writer cannot be hijacked")
	}
	r.wroteHeader = true
	r.status = http.StatusSwitchingProtocols
	return h.Hijack()
}

// requestIDMiddleware sets the request ID and a logger that carries it.
// It keeps a plausible ID of the caller and makes a new one otherwise.
func requestIDMiddleware(logger *slog.Logger, newID func() string) Middleware {
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			id := r.Header.Get(headerRequestID)
			if !validRequestID(id) {
				id = newID()
			}
			w.Header().Set(headerRequestID, id)
			ctx := context.WithValue(r.Context(), keyRequestID, id)
			ctx = context.WithValue(ctx, keyLogger, logger.With("request_id", id))
			next.ServeHTTP(w, r.WithContext(ctx))
		})
	}
}

func validRequestID(id string) bool {
	if id == "" || len(id) > 64 {
		return false
	}
	for _, c := range id {
		switch {
		case c >= 'a' && c <= 'z', c >= 'A' && c <= 'Z', c >= '0' && c <= '9', c == '-', c == '_', c == '.':
		default:
			return false
		}
	}
	return true
}

// NewRequestID makes a UUIDv7.
func NewRequestID() string {
	id, err := uuid.NewV7()
	if err != nil {
		return uuid.NewString()
	}
	return id.String()
}

// methodLabel bounds the method to a fixed set before it becomes a label.
func methodLabel(method string) string {
	switch method {
	case http.MethodGet, http.MethodHead, http.MethodPost, http.MethodPut,
		http.MethodPatch, http.MethodDelete, http.MethodOptions:
		return method
	default:
		return "other"
	}
}

// observeMiddleware logs one line per request and records the metrics.
// route gives the pattern of the router for the request. The line also
// carries the cause of an error answer, so an error is logged once.
func observeMiddleware(m *Metrics, route func(*http.Request) string) Middleware {
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			start := time.Now()
			rec := &recorder{ResponseWriter: w, status: http.StatusOK}
			st := &requestState{}
			r = r.WithContext(context.WithValue(r.Context(), keyState, st))

			// The deferred line also covers a handler that aborts the answer.
			defer logRequest(r, rec, st, start, m, route)
			next.ServeHTTP(rec, r)
		})
	}
}

// logRequest records the metrics and writes the one log line of a request.
func logRequest(r *http.Request, rec *recorder, st *requestState, start time.Time, m *Metrics, route func(*http.Request) string) {
	elapsed := time.Since(start)
	pattern := route(r)
	method := methodLabel(r.Method)
	m.observe(method, pattern, rec.status, elapsed)

	level := slog.LevelInfo
	switch {
	case rec.status == http.StatusServiceUnavailable:
		level = slog.LevelWarn
	case rec.status >= http.StatusInternalServerError && rec.status != http.StatusNotImplemented:
		level = slog.LevelError
	case isProbe(r.URL.Path):
		level = slog.LevelDebug
	}
	// The query is left out on purpose: it can carry codes and tokens.
	attrs := []slog.Attr{
		slog.String("method", method),
		slog.String("path", r.URL.Path),
		slog.String("route", pattern),
		slog.Int("status", rec.status),
		slog.Int("bytes", rec.bytes),
		slog.Float64("duration_ms", float64(elapsed.Microseconds())/1000),
	}
	if st.err != nil {
		attrs = append(attrs, slog.String("error", st.err.Error()))
	}
	loggerFrom(r.Context()).LogAttrs(r.Context(), level, "request", attrs...)
}

// recoverMiddleware turns a panic of a handler into a 500 answer. When the
// answer has begun already, it aborts the connection instead.
func recoverMiddleware() Middleware {
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			defer recoverPanic(w, r)
			next.ServeHTTP(w, r)
		})
	}
}

// recoverPanic must be deferred directly: recover only works there.
func recoverPanic(w http.ResponseWriter, r *http.Request) {
	v := recover()
	if v == nil {
		return
	}
	if v == http.ErrAbortHandler { //nolint:errorlint // recover returns the sentinel itself.
		panic(v)
	}
	loggerFrom(r.Context()).ErrorContext(r.Context(), "panic in handler",
		"panic", v, "stack", string(debug.Stack()))
	if rec, ok := w.(*recorder); ok && rec.wroteHeader {
		// A half written answer cannot be repaired: close the connection.
		panic(http.ErrAbortHandler)
	}
	WriteProblem(w, r, ErrInternal)
}

// isProbe reports whether the path is a health endpoint, which the
// infrastructure calls by address.
func isProbe(path string) bool { return path == "/healthz" || path == "/readyz" }

// hostMiddleware rejects a request whose Host is not allowed. An entry without
// a port matches every port. The probes are exempt.
func hostMiddleware(allowed []string) Middleware {
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if !isProbe(r.URL.Path) && !hostAllowed(allowed, r.Host) {
				WriteProblem(w, r, ErrHostNotAllowed)
				return
			}
			next.ServeHTTP(w, r)
		})
	}
}

func hostAllowed(allowed []string, host string) bool {
	if host == "" {
		return false
	}
	host = strings.ToLower(host)
	name := host
	if h, _, err := net.SplitHostPort(host); err == nil {
		name = h
		if strings.Contains(h, ":") {
			name = "[" + h + "]" // An IPv6 address keeps its brackets, like the entry.
		}
	}
	for _, a := range allowed {
		if a == host {
			return true
		}
		if _, _, err := net.SplitHostPort(a); err != nil && a == name {
			return true // The entry has no port, so every port matches.
		}
	}
	return false
}

// securityHeadersMiddleware sets the headers for browsers on every answer.
func securityHeadersMiddleware() Middleware {
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			h := w.Header()
			h.Set("Content-Security-Policy", "default-src 'none'; frame-ancestors 'none'")
			h.Set("Strict-Transport-Security", "max-age=63072000; includeSubDomains")
			h.Set("X-Content-Type-Options", "nosniff")
			h.Set("Referrer-Policy", "same-origin")
			next.ServeHTTP(w, r)
		})
	}
}

// corsMiddleware answers CORS requests with credentials for the allowed
// origins of the web app, and for no other origin.
func corsMiddleware(origins []string) Middleware {
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			origin := r.Header.Get("Origin")
			allowed := origin != "" && slices.Contains(origins, strings.ToLower(origin))
			// The answer depends on the Origin header, so a cache must know.
			w.Header().Add("Vary", "Origin")
			if allowed {
				h := w.Header()
				h.Set("Access-Control-Allow-Origin", origin)
				h.Set("Access-Control-Allow-Credentials", "true")
				h.Set("Access-Control-Expose-Headers", headerRequestID)
			}
			if r.Method == http.MethodOptions && r.Header.Get("Access-Control-Request-Method") != "" {
				if allowed {
					h := w.Header()
					h.Add("Vary", "Access-Control-Request-Method")
					h.Add("Vary", "Access-Control-Request-Headers")
					h.Set("Access-Control-Allow-Methods", "GET, POST, PUT, PATCH, DELETE")
					h.Set("Access-Control-Allow-Headers", "Content-Type")
					h.Set("Access-Control-Max-Age", "600")
				}
				w.WriteHeader(http.StatusNoContent)
				return
			}
			next.ServeHTTP(w, r)
		})
	}
}

// isWebsocketUpgrade reports whether the request asks to upgrade to a websocket.
func isWebsocketUpgrade(r *http.Request) bool {
	if !strings.EqualFold(strings.TrimSpace(r.Header.Get("Upgrade")), "websocket") {
		return false
	}
	for _, value := range r.Header.Values("Connection") {
		for token := range strings.SplitSeq(value, ",") {
			if strings.EqualFold(strings.TrimSpace(token), "upgrade") {
				return true
			}
		}
	}
	return false
}

// originMiddleware rejects a writing request and a websocket upgrade without
// an allowed Origin. A writing request with an Authorization header, which
// is how an API token comes, needs none. A request to one of the exempt paths
// needs none either: they are called by a server of another service, which
// sends no Origin, and authenticate the request by a secret of their own. The
// return of Apple is one more exception, see applePost.
func originMiddleware(origins []string, exempt ...string) Middleware {
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if needsOrigin(r) && !slices.Contains(exempt, r.URL.Path) && !slices.Contains(origins, strings.ToLower(r.Header.Get("Origin"))) {
				WriteProblem(w, r, ErrOriginNotAllowed)
				return
			}
			next.ServeHTTP(w, r)
		})
	}
}

// applePost is the POST of Apple at the end of a sign-in or a link (response_mode form_post).
// It comes from https://appleid.apple.com, which no configuration can list as an origin of the
// web app. The handler reads no cookie, sets none, writes nothing and only forwards the browser
// to a GET route of this server, so a forged POST can do nothing a forged GET to that route
// cannot. The pattern is exact: the method and the path, with no prefix and no other route.
const applePost = "POST /v1/auth/apple/callback"

func needsOrigin(r *http.Request) bool {
	if r.Method+" "+r.URL.Path == applePost && !isWebsocketUpgrade(r) {
		return false
	}
	switch r.Method {
	case http.MethodPost, http.MethodPut, http.MethodPatch, http.MethodDelete:
		// A request with an Authorization header is not one a browser sends by
		// itself: a page cannot attach the header to a form or a plain
		// request, and a script of another origin needs the preflight the CORS
		// rules answer for the allowed origins only.
		return r.Header.Get("Authorization") == ""
	}
	return isWebsocketUpgrade(r)
}

// bodyLimitMiddleware limits the request body to MaxBodyBytes and gives a
// non-streaming request with a body a deadline to send it. The deadline bounds
// the read of the body only: the end of the body clears it, so a handler may
// run as long as it needs afterwards.
func bodyLimitMiddleware(readTimeout time.Duration) Middleware {
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if r.ContentLength > MaxBodyBytes {
				WriteProblem(w, r, ErrPayloadTooLarge)
				return
			}
			r.Body = http.MaxBytesReader(w, r.Body, MaxBodyBytes)
			if readTimeout > 0 && r.ContentLength != 0 && !isWebsocketUpgrade(r) {
				rc := http.NewResponseController(w)
				// Not every writer supports a deadline, for example a test recorder.
				if err := rc.SetReadDeadline(time.Now().Add(readTimeout)); err == nil {
					r.Body = &deadlineBody{
						ReadCloser: r.Body,
						clear:      func() { _ = rc.SetReadDeadline(time.Time{}) },
					}
				}
			}
			next.ServeHTTP(w, r)
		})
	}
}

// deadlineBody clears the read deadline when the body ends or closes. After a
// failed read the deadline stays, so a slow sender cannot hold the server
// while it discards the rest of the body.
type deadlineBody struct {
	io.ReadCloser
	clear  func()
	failed bool
}

func (b *deadlineBody) Read(p []byte) (int, error) {
	n, err := b.ReadCloser.Read(p)
	switch {
	case errors.Is(err, io.EOF):
		b.clear()
	case err != nil:
		b.failed = true
	}
	return n, err
}

func (b *deadlineBody) Close() error {
	if !b.failed {
		b.clear()
	}
	return b.ReadCloser.Close()
}
