// SPDX-License-Identifier: Elastic-2.0

package httpserver

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net"
	"net/http"
	"sync"
	"time"
)

// ShutdownTimeout is how long running requests get to finish after the
// server was told to stop.
const ShutdownTimeout = 25 * time.Second

// Lifecycle tells the handlers that the server is shutting down.
type Lifecycle struct {
	once sync.Once
	done chan struct{}
}

// NewLifecycle returns a lifecycle that has not begun to shut down.
func NewLifecycle() *Lifecycle { return &Lifecycle{done: make(chan struct{})} }

// Begin marks the start of the shutdown. Calling it again does nothing.
func (l *Lifecycle) Begin() { l.once.Do(func() { close(l.done) }) }

// Done is closed when the shutdown has begun.
func (l *Lifecycle) Done() <-chan struct{} { return l.done }

// ShuttingDown returns a channel that is closed when the shutdown of the
// server begins. A stream or websocket handler selects on it and ends. The
// context of a request is not canceled at that point: a normal request gets
// the deadline of the shutdown to finish.
func ShuttingDown(ctx context.Context) <-chan struct{} {
	if l, ok := ctx.Value(keyLifecycle).(*Lifecycle); ok {
		return l.Done()
	}
	return nil // A nil channel never fires.
}

// Service is a server with the listener it serves on.
type Service struct {
	Server   *http.Server
	Listener net.Listener
}

// Listen opens the listener of a server on its address.
func Listen(ctx context.Context, s *http.Server) (Service, error) {
	var lc net.ListenConfig
	ln, err := lc.Listen(ctx, "tcp", s.Addr)
	if err != nil {
		return Service{}, fmt.Errorf("listen on %s: %w", s.Addr, err)
	}
	return Service{Server: s, Listener: ln}, nil
}

// Run serves every service until ctx ends or one of them fails. Then it marks
// the shutdown in lc, so readiness fails and streams end, waits for the drain
// delay so a load balancer notices, stops accepting, waits for running requests up to the
// deadline and returns. The base context of the requests ends after the
// deadline. A clean stop returns nil.
func Run(ctx context.Context, logger *slog.Logger, deadline, drain time.Duration, lc *Lifecycle, services ...Service) error {
	baseCtx, cancelBase := context.WithCancel(context.WithValue(context.WithoutCancel(ctx), keyLifecycle, lc))
	defer cancelBase()

	failed := make(chan error, len(services))
	var wg sync.WaitGroup
	for _, svc := range services {
		svc.Server.BaseContext = func(net.Listener) context.Context { return baseCtx }
		logger.InfoContext(ctx, "listening", "addr", svc.Listener.Addr().String())
		wg.Add(1)
		go func() {
			defer wg.Done()
			if err := svc.Server.Serve(svc.Listener); err != nil && !errors.Is(err, http.ErrServerClosed) {
				failed <- fmt.Errorf("serve %s: %w", svc.Server.Addr, err)
			}
		}()
	}

	var runErr error
	signaled := false
	select {
	case <-ctx.Done():
		signaled = true
		logger.InfoContext(ctx, "shutting down")
	case runErr = <-failed:
	}
	lc.Begin()
	// A server that failed has nothing left to drain.
	if drain > 0 && signaled {
		logger.InfoContext(ctx, "draining", "delay", drain.String())
		select {
		case <-time.After(drain):
		case err := <-failed:
			runErr = errors.Join(runErr, err)
		}
	}

	shutdownCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), deadline)
	defer cancel()
	for _, svc := range services {
		if err := svc.Server.Shutdown(shutdownCtx); err != nil {
			runErr = errors.Join(runErr, fmt.Errorf("shut down %s: %w", svc.Server.Addr, err))
			cancelBase()
			_ = svc.Server.Close()
		}
	}
	wg.Wait()
	return runErr
}
