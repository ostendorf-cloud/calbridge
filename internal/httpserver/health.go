// SPDX-License-Identifier: Elastic-2.0

package httpserver

import (
	"context"
	"fmt"
	"net"
	"net/http"
	"time"

	"github.com/ostendorf-cloud/calbridge/internal/api/gen"
)

// Server implements the operations of the contract: the probes.
type Server struct {
	// Database is checked by readiness. Nil means there is nothing to check.
	Database Pinger
	// Lifecycle makes readiness fail when the shutdown begins. Nil never fails.
	Lifecycle *Lifecycle
}

var _ gen.StrictServerInterface = (*Server)(nil)

// GetLiveness says the process lives. It checks nothing else.
func (*Server) GetLiveness(context.Context, gen.GetLivenessRequestObject) (gen.GetLivenessResponseObject, error) {
	return gen.GetLiveness200JSONResponse{Status: gen.Ok}, nil
}

// GetReadiness says the process can serve: the database answers and the
// server is not shutting down.
func (s *Server) GetReadiness(ctx context.Context, _ gen.GetReadinessRequestObject) (gen.GetReadinessResponseObject, error) {
	if s.Lifecycle != nil {
		select {
		case <-s.Lifecycle.Done():
			return nil, ErrServiceNotReady
		default:
		}
	}
	if s.Database != nil {
		ctx, cancel := context.WithTimeout(ctx, readyTimeout)
		defer cancel()
		if err := s.Database.Ping(ctx); err != nil {
			return nil, ErrServiceNotReady.WithCause(err)
		}
	}
	return gen.GetReadiness200JSONResponse{Status: gen.Ready}, nil
}

// Healthcheck calls /healthz of the server that listens on listenAddr. It is
// the container health check: the image has no shell and no curl.
func Healthcheck(ctx context.Context, listenAddr string) error {
	host, port, err := net.SplitHostPort(listenAddr)
	if err != nil {
		return fmt.Errorf("parse listen address: %w", err)
	}
	if ip := net.ParseIP(host); host == "" || (ip != nil && ip.IsUnspecified()) {
		host = "127.0.0.1"
	}

	ctx, cancel := context.WithTimeout(ctx, 3*time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, "http://"+net.JoinHostPort(host, port)+"/healthz", nil)
	if err != nil {
		return fmt.Errorf("build request: %w", err)
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		return fmt.Errorf("call healthz: %w", err)
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("healthz answered %d", resp.StatusCode)
	}
	return nil
}
