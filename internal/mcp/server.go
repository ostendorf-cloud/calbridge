// Copyright 2026 Simon Ostendorf
// SPDX-License-Identifier: Elastic-2.0

package mcp

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/ostendorf-cloud/govue/clientip"
	"github.com/ostendorf-cloud/govue/ratelimit"

	"github.com/ostendorf-cloud/calbridge/internal/apitoken"
	"github.com/ostendorf-cloud/calbridge/internal/httpapi"
	"github.com/ostendorf-cloud/calbridge/internal/storage"
)

// Path is where the endpoint is mounted.
const Path = "/mcp"

// maxBody bounds one JSON-RPC message. The largest tool call is an edge or
// a grant, a few hundred bytes.
const maxBody = 64 << 10

// supportedVersions are the protocol revisions with a streamable HTTP
// transport, newest first. An initialize naming another gets the newest.
var supportedVersions = []string{"2025-06-18", "2025-03-26"}

// serverVersion is reported in initialize. It names the tool surface, not a
// release: the binary's own version is not wired into this package.
const serverVersion = "1"

// JSON-RPC 2.0 error codes.
const (
	codeParse          = -32700
	codeInvalidRequest = -32600
	codeMethodNotFound = -32601
	codeInvalidParams  = -32602
)

// Store is what the server needs: the graph's store, which carries the
// token lookup, and the audit log.
type Store interface {
	httpapi.Store

	MCPAudit() storage.MCPAuditRepository
}

// Options configures NewServer.
type Options struct {
	Store  Store
	Logger *slog.Logger
	// Now is the clock tokens are checked against. Nil is time.Now.
	Now func() time.Time
	// FailedAttempts limits bearer failures per client address. Required:
	// a server with no limit on guesses is not offered.
	FailedAttempts *ratelimit.Limiter
	// ClientIP resolves the address the limit keys on. Nil trusts no proxy.
	ClientIP *clientip.Resolver
	// GrantChanges limits the grant tools like the web route for a grant is
	// limited, per user. Required, and sized from GRANT_RATE_LIMIT_*.
	GrantChanges *ratelimit.Limiter
	// AllowedOrigins lists the browser origins that may call the endpoint.
	// A request with no Origin header is allowed. A request with one is
	// refused unless it is listed. Each entry is scheme://host[:port].
	AllowedOrigins []string
}

// Server is the MCP endpoint. It is safe for concurrent use.
type Server struct {
	store    Store
	graph    *httpapi.Graph
	logger   *slog.Logger
	now      func() time.Time
	failures *ratelimit.Limiter
	// grants is the per user budget of the grant tools.
	grants   *ratelimit.Limiter
	clientIP *clientip.Resolver
	origins  map[string]struct{}
	tools    []tool
}

// NewServer builds the endpoint.
func NewServer(opts Options) (*Server, error) {
	switch {
	case opts.Store == nil:
		return nil, errors.New("mcp: a server needs a store")
	case opts.Logger == nil:
		return nil, errors.New("mcp: a server needs a logger")
	case opts.FailedAttempts == nil:
		return nil, errors.New("mcp: a server needs a failed attempt limit")
	case opts.GrantChanges == nil:
		return nil, errors.New("mcp: a server needs a grant change limit")
	}

	origins := make(map[string]struct{}, len(opts.AllowedOrigins))

	for _, raw := range opts.AllowedOrigins {
		origin, err := normalizeOrigin(raw)
		if err != nil {
			return nil, fmt.Errorf("mcp: allowed origin %q: %w", raw, err)
		}

		origins[origin] = struct{}{}
	}

	graph, err := httpapi.NewGraph(opts.Store, mirror{}, opts.Logger)
	if err != nil {
		return nil, fmt.Errorf("mcp: build the graph: %w", err)
	}

	s := &Server{
		store:    opts.Store,
		graph:    graph,
		logger:   opts.Logger,
		now:      opts.Now,
		failures: opts.FailedAttempts,
		grants:   opts.GrantChanges,
		clientIP: opts.ClientIP,
		origins:  origins,
	}

	if s.now == nil {
		s.now = time.Now
	}

	if s.clientIP == nil {
		s.clientIP = clientip.NewResolver(nil)
	}

	s.tools = s.buildTools()

	return s, nil
}

// Handler serves POST /mcp. Any other method on the path is a 405 from the
// mux, which carries Allow.
func (s *Server) Handler() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("POST "+Path, s.handle)

	return mux
}

type rpcRequest struct {
	JSONRPC string          `json:"jsonrpc"`
	ID      json.RawMessage `json:"id"`
	Method  string          `json:"method"`
	Params  json.RawMessage `json:"params"`
}

type rpcError struct {
	Code    int    `json:"code"`
	Message string `json:"message"`
}

type rpcResponse struct {
	JSONRPC string          `json:"jsonrpc"`
	ID      json.RawMessage `json:"id"`
	Result  any             `json:"result,omitempty"`
	Error   *rpcError       `json:"error,omitempty"`
}

// caller is who a request acts as: the token's owner, and the token for the
// audit log.
type caller struct {
	token storage.APIToken
}

func (s *Server) handle(w http.ResponseWriter, r *http.Request) {
	// The Origin check comes first and spends nothing: a page in a browser
	// is refused before it can try a token. A request with no Origin is not
	// from a browser page and goes on to the token check.
	if !s.originAllowed(r.Header) {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusForbidden)
		_, _ = io.WriteString(w, `{"error":"forbidden origin"}`)

		return
	}

	who, ok := s.authenticate(w, r)
	if !ok {
		return
	}

	body, err := io.ReadAll(http.MaxBytesReader(w, r.Body, maxBody))
	if err != nil {
		writeRPC(w, nil, nil, &rpcError{Code: codeParse, Message: "the message is unreadable or too large"})

		return
	}

	if bytes.HasPrefix(bytes.TrimSpace(body), []byte("[")) {
		writeRPC(w, nil, nil, &rpcError{Code: codeInvalidRequest, Message: "batches are not supported"})

		return
	}

	var req rpcRequest
	if err := json.Unmarshal(body, &req); err != nil {
		writeRPC(w, nil, nil, &rpcError{Code: codeParse, Message: "the message is not JSON"})

		return
	}

	if req.JSONRPC != "2.0" || req.Method == "" {
		writeRPC(w, req.ID, nil, &rpcError{Code: codeInvalidRequest, Message: "not a JSON-RPC 2.0 request"})

		return
	}

	// A message with no id is a notification, and a notification gets no
	// answer. There is no session, so none changes any state.
	if len(req.ID) == 0 {
		w.WriteHeader(http.StatusAccepted)

		return
	}

	result, rpcErr := s.dispatch(r.Context(), who, req)
	writeRPC(w, req.ID, result, rpcErr)
}

// authenticate checks the bearer token. Every failure is one answer: a
// missing header, a malformed secret, an unknown token, a revoked one and
// an expired one cannot be told apart by the caller. A failure also spends
// from the address's budget, so a guess costs the guesser.
func (s *Server) authenticate(w http.ResponseWriter, r *http.Request) (caller, bool) {
	if token, ok := s.lookup(r); ok {
		return caller{token: token}, true
	}

	if allowed, retry := s.failures.Take(clientip.Key(s.clientIP.Resolve(r))); !allowed {
		w.Header().Set("Retry-After", strconv.Itoa(int(retry.Seconds())+1))
		http.Error(w, `{"error":"too many attempts"}`, http.StatusTooManyRequests)

		return caller{}, false
	}

	w.Header().Set("WWW-Authenticate", "Bearer")
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(http.StatusUnauthorized)
	_, _ = io.WriteString(w, `{"error":"unauthorized"}`)

	return caller{}, false
}

func (s *Server) lookup(r *http.Request) (storage.APIToken, bool) {
	const scheme = "Bearer "

	header := r.Header.Get("Authorization")
	if len(header) <= len(scheme) || !strings.EqualFold(header[:len(scheme)], scheme) {
		return storage.APIToken{}, false
	}

	hash, ok := apitoken.Parse(header[len(scheme):])
	if !ok {
		return storage.APIToken{}, false
	}

	token, err := s.store.APITokens().FindByHash(r.Context(), hash)
	if err != nil {
		if !errors.Is(err, storage.ErrNotFound) {
			s.logger.ErrorContext(r.Context(), "look up an api token", "error", err)
		}

		return storage.APIToken{}, false
	}

	return token, token.Usable(s.now())
}

func (s *Server) dispatch(ctx context.Context, who caller, req rpcRequest) (any, *rpcError) {
	switch req.Method {
	case "initialize":
		return initializeResult(req.Params), nil
	case "ping":
		return map[string]any{}, nil
	case "tools/list":
		return s.listTools(who), nil
	case "tools/call":
		return s.callTool(ctx, who, req.Params)
	default:
		return nil, &rpcError{Code: codeMethodNotFound, Message: "unknown method"}
	}
}

func initializeResult(params json.RawMessage) map[string]any {
	var asked struct {
		ProtocolVersion string `json:"protocolVersion"`
	}

	_ = json.Unmarshal(params, &asked) // a bad body gets the newest version

	version := supportedVersions[0]

	for _, supported := range supportedVersions {
		if asked.ProtocolVersion == supported {
			version = supported
		}
	}

	return map[string]any{
		"protocolVersion": version,
		"capabilities":    map[string]any{"tools": map[string]any{"listChanged": false}},
		"serverInfo":      map[string]any{"name": "calbridge-mcp", "version": serverVersion},
	}
}

func writeRPC(w http.ResponseWriter, id json.RawMessage, result any, rpcErr *rpcError) {
	if len(id) == 0 {
		id = json.RawMessage("null")
	}

	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-store")

	// A failed write means the client went away. There is no one to tell.
	_ = json.NewEncoder(w).Encode(rpcResponse{JSONRPC: "2.0", ID: id, Result: result, Error: rpcErr})
}
