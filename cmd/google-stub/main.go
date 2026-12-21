// SPDX-License-Identifier: Elastic-2.0

// Command google-stub is a fake Google sign-in for local runs and tests. It signs in anyone who
// types an e-mail address, so it never runs in production. Settings come from the environment:
// STUB_LISTEN_ADDR, STUB_ISSUER, STUB_CLIENT_ID, STUB_CLIENT_SECRET and STUB_REDIRECT_URIS.
// The subcommand healthcheck calls /healthz, for the image without a shell.
package main

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net"
	"net/http"
	"os"
	"os/signal"
	"strings"
	"syscall"
	"time"
)

func main() {
	if len(os.Args) > 1 && os.Args[1] == "healthcheck" {
		if err := healthcheck(env("STUB_LISTEN_ADDR", ":8090")); err != nil {
			fmt.Fprintln(os.Stderr, "google-stub:", err)
			os.Exit(1)
		}
		return
	}
	if err := run(); err != nil {
		slog.Error("google-stub failed", "error", err)
		os.Exit(1)
	}
}

func env(name, fallback string) string {
	if v := strings.TrimSpace(os.Getenv(name)); v != "" {
		return v
	}
	return fallback
}

func run() error {
	issuer := env("STUB_ISSUER", "")
	id, secret := env("STUB_CLIENT_ID", ""), env("STUB_CLIENT_SECRET", "")
	var redirects []string
	for r := range strings.SplitSeq(env("STUB_REDIRECT_URIS", ""), ",") {
		if r = strings.TrimSpace(r); r != "" {
			redirects = append(redirects, r)
		}
	}
	if issuer == "" || id == "" || secret == "" || len(redirects) == 0 {
		return errors.New("STUB_ISSUER, STUB_CLIENT_ID, STUB_CLIENT_SECRET and STUB_REDIRECT_URIS are required")
	}
	addr := env("STUB_LISTEN_ADDR", ":8090")
	srv := &http.Server{
		Addr: addr, Handler: newStub(strings.TrimRight(issuer, "/"), id, secret, redirects).handler(),
		ReadHeaderTimeout: 10 * time.Second,
	}
	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGTERM, syscall.SIGINT)
	defer stop()
	go func() {
		<-ctx.Done()
		shutdown, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		_ = srv.Shutdown(shutdown) //nolint:contextcheck // The context of the signal is done here, so the shutdown needs its own.
	}()
	slog.Info("google-stub listening", "addr", addr)
	if err := srv.ListenAndServe(); err != nil && !errors.Is(err, http.ErrServerClosed) {
		return err
	}
	return nil
}

func healthcheck(addr string) error {
	host, port, err := net.SplitHostPort(addr)
	if err != nil {
		return err
	}
	if host == "" || host == "0.0.0.0" || host == "::" {
		host = "127.0.0.1"
	}
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, "http://"+net.JoinHostPort(host, port)+"/healthz", nil)
	if err != nil {
		return err
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		return err
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("healthz answered %d", resp.StatusCode)
	}
	return nil
}
