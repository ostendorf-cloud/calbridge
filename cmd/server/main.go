// SPDX-License-Identifier: Elastic-2.0

// Command calbridge-server is the calbridge server: `serve` (the default), `migrate`,
// `invite`, `account`, `connector-check`, `healthcheck` and `version`.
package main

import (
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"os"
	"os/signal"
	"syscall"
	"time"

	"github.com/ostendorf-cloud/calbridge/internal/account"
	"github.com/ostendorf-cloud/calbridge/internal/app"
	"github.com/ostendorf-cloud/calbridge/internal/config"
	"github.com/ostendorf-cloud/calbridge/internal/db"
	"github.com/ostendorf-cloud/calbridge/internal/dbwait"
	"github.com/ostendorf-cloud/calbridge/internal/httpserver"
	"github.com/ostendorf-cloud/calbridge/internal/share"
	"github.com/ostendorf-cloud/calbridge/internal/signin"
)

// Set by the linker: -X main.version=... -X main.revision=...
var (
	version  = "dev"
	revision = "unknown"
)

const usage = `usage: calbridge-server [command]

commands:
  serve                                   run the API (the default)
  migrate                                 apply the database migrations
  migrate --import-accounts               import accounts once with all writers stopped
  invite create --email ADDRESS [--note TEXT] [--ttl DURATION]
  invite list
  invite revoke ID
  account export ID                       write everything stored about an account as JSON
  account delete ID --yes                 delete an account and its data
  connector-check microsoft|google [--port N] [--calendar ID]
                                          sign in once and read a calendar, for the check against a real account
  healthcheck                             call /healthz of the running server
  version`

// versionLine is what `version` and `--version` print.
func versionLine() string { return fmt.Sprintf("calbridge %s (%s)", version, revision) }

func main() {
	os.Exit(run(os.Args[1:], os.Stdout, os.Stderr))
}

func run(args []string, stdout, stderr io.Writer) int {
	command := "serve"
	if len(args) > 0 {
		command, args = args[0], args[1:]
	}
	switch command {
	case "--version":
		command = "version"
	case "-h", "--help", "help":
		_, _ = fmt.Fprintln(stdout, usage)
		return 0
	}

	switch command {
	case "version":
		_, _ = fmt.Fprintln(stdout, versionLine())
		return 0
	case "serve", "migrate", "healthcheck", "invite", "account", "connector-check":
	default:
		_, _ = fmt.Fprintln(stderr, usage)
		return 2
	}
	importing := command == "migrate" && len(args) == 1 && args[0] == "--import-accounts"
	if !importing && command != "invite" && command != "account" && command != "connector-check" && len(args) > 0 {
		_, _ = fmt.Fprintln(stderr, usage)
		return 2
	}

	// The first signal starts a clean shutdown. After it the default action is
	// back, so a second signal ends the process at once.
	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGTERM, syscall.SIGINT)
	defer stop()
	go func() {
		<-ctx.Done()
		stop()
	}()

	logger := slog.New(slog.NewJSONHandler(stdout, nil))
	if command == "invite" || command == "account" || command == "connector-check" {
		// The output of this command is for a person, so the log goes to stderr.
		logger = slog.New(slog.NewJSONHandler(stderr, nil))
	}
	err := execute(ctx, command, args, logger, stdout)
	var usageErr usageError
	switch {
	case errors.As(err, &usageErr):
		_, _ = fmt.Fprintf(stderr, "calbridge-server: %v\n\n%s\n", err, usage)
		return 2
	case err != nil:
		logger.ErrorContext(ctx, "command failed", "command", command, "error", err)
		return 1
	}
	return 0
}

func execute(ctx context.Context, command string, args []string, logger *slog.Logger, stdout io.Writer) error {
	if command == "connector-check" {
		return runConnectorCheck(ctx, stdout, args)
	}
	if command == "healthcheck" {
		addr, err := config.LoadListenAddr(os.LookupEnv)
		if err != nil {
			return err
		}
		return httpserver.Healthcheck(ctx, addr)
	}

	cfg, err := config.Load(os.LookupEnv)
	if err != nil {
		return err
	}
	if command != "invite" && command != "account" {
		logger = slog.New(slog.NewJSONHandler(stdout, &slog.HandlerOptions{Level: cfg.LogLevel}))
		logger.InfoContext(ctx, "starting", "command", command, "version", version, "revision", revision)
		warnDeprecated(ctx, logger, cfg.DeprecatedOIDC)
	}
	wait := db.WithWait(dbwait.Default(cfg.DatabaseWait, logger))

	switch command {
	case "migrate":
		if err := cfg.ValidateMigrate(); err != nil {
			return err
		}
		if len(args) == 1 && args[0] == "--import-accounts" {
			return db.ImportAccounts(ctx, cfg.MigrationDatabaseURL.Reveal(), cfg.ImportMicrosoftClientID, logger, wait)
		}
		return db.Install(ctx, cfg.MigrationDatabaseURL.Reveal(), logger, wait)
	case "invite", "account":
		pool, err := db.Connect(ctx, cfg.DatabaseURL.Reveal(), wait)
		if err != nil {
			return fmt.Errorf("connect to database: %w", err)
		}
		defer pool.Close()
		if err := checkImport(ctx, pool); err != nil {
			return err
		}
		if command == "invite" && cfg.AppURL == "" && len(args) > 0 && args[0] == "revoke" {
			return errors.New("CALBRIDGE_APP_URL is required for the invitation service")
		}
		svc, err := signin.New(ctx, pool, pool, cfg, httpserver.AccountLimits(cfg.AuthRateLimit), logger)
		if err != nil {
			return err
		}
		if command == "invite" {
			return runInvite(ctx, operatorInvitations{pool, svc.Shared}, cfg.AppURL, args, stdout)
		}
		return runAccount(ctx, operatorAccounts{&account.Service{Pool: pool, Logger: logger}, svc.Shared}, args, stdout)
	default:
		return serve(ctx, logger, cfg, wait)
	}
}

func serve(ctx context.Context, logger *slog.Logger, cfg config.Config, wait db.Option) error {
	if err := cfg.ValidateServe(); err != nil {
		return err
	}
	pool, err := db.Connect(ctx, cfg.DatabaseURL.Reveal(), wait)
	if err != nil {
		return fmt.Errorf("connect to database: %w", err)
	}
	defer pool.Close()

	if err := checkImport(ctx, pool); err != nil {
		return err
	}
	policy, err := db.Connect(ctx, cfg.DatabaseURL.Reveal(), wait)
	if err != nil {
		return fmt.Errorf("open account policy pool: %w", err)
	}
	defer policy.Close()
	server, err := app.New(ctx, app.Options{
		Policy: policy,
		Config: cfg, Pool: pool, Logger: logger, Version: version, Revision: revision,
	})
	if err != nil {
		return err
	}

	// The poller, the sync worker and the push parts stop with the server, and the pool closes only
	// after all of them have returned.
	if server.Accounts != nil {
		stopAccounts, waitAccounts := background(ctx, "account cleanup", logger, func(ctx context.Context) error {
			ticker := time.NewTicker(time.Minute)
			defer ticker.Stop()
			for {
				if err := server.Accounts.Shared.RunPendingDeletions(ctx); err != nil && ctx.Err() == nil {
					logger.ErrorContext(ctx, "account cleanup failed")
				}
				select {
				case <-ctx.Done():
					return nil
				case <-ticker.C:
				}
			}
		})
		defer func() { stopAccounts(); waitAccounts() }()
	}
	stopPoller, waitPoller := background(ctx, "poller", logger, func(ctx context.Context) error {
		if server.Poller == nil {
			return nil
		}
		return server.Poller.Run(ctx)
	})
	defer func() { stopPoller(); waitPoller() }()
	stopWorker, waitWorker := background(ctx, "sync worker", logger, func(ctx context.Context) error {
		if server.Worker == nil {
			return nil
		}
		return server.Worker.Run(ctx)
	})
	defer func() { stopWorker(); waitWorker() }()
	for _, keeper := range server.Keepers {
		stopKeeper, waitKeeper := background(ctx, "push keeper "+keeper.Name, logger, keeper.Run)
		defer func() { stopKeeper(); waitKeeper() }()
	}
	stopTrigger, waitTrigger := background(ctx, "push trigger", logger, func(ctx context.Context) error {
		if server.Trigger == nil {
			return nil
		}
		return server.Trigger.Run(ctx)
	})
	defer func() { stopTrigger(); waitTrigger() }()
	stopPurge, waitPurge := background(ctx, "purge", logger, func(ctx context.Context) error {
		purgeLoop(ctx, logger, []purgeJob{
			{"deleted organizations", (&account.Service{Pool: pool, Logger: logger}).PurgeDeleted},
			{"closed shares", (&share.Service{Pool: pool}).Purge},
		}, purgeInterval)
		return nil
	})
	defer func() { stopPurge(); waitPurge() }()

	api, err := httpserver.Listen(ctx, httpserver.NewServer(cfg.ListenAddr, server.Handler))
	if err != nil {
		return err
	}
	metricsServer, err := httpserver.Listen(ctx, httpserver.NewMetricsServer(cfg.MetricsAddr, server.Metrics))
	if err != nil {
		_ = api.Listener.Close()
		return err
	}

	err = httpserver.Run(ctx, logger, httpserver.ShutdownTimeout, cfg.ShutdownDrainDelay, server.Lifecycle, api, metricsServer)
	if err != nil && !errors.Is(err, context.Canceled) {
		return fmt.Errorf("run servers: %w", err)
	}
	return nil
}

// background runs fn in a goroutine with its own cancel. The first function stops it and the
// second waits until it returned.
func background(ctx context.Context, name string, logger *slog.Logger, fn func(context.Context) error) (stop context.CancelFunc, wait func()) {
	bctx, stop := context.WithCancel(ctx)
	done := make(chan struct{})
	go func() {
		defer close(done)
		if err := fn(bctx); err != nil {
			logger.ErrorContext(bctx, name+" stopped", "error", err)
		}
	}()
	return stop, func() { <-done }
}

// purgeInterval is how often serve purges the audit rows of deleted organizations.
const purgeInterval = time.Hour

type purgeJob struct {
	name string
	run  func(context.Context) (int, error)
}

// purgeLoop purges once at once and then every interval, until the context ends. A failure is
// logged and the loop goes on. Several servers can run it: a second purge finds nothing to do.
func purgeLoop(ctx context.Context, logger *slog.Logger, jobs []purgeJob, interval time.Duration) {
	ticker := time.NewTicker(interval)
	defer ticker.Stop()
	for {
		for _, job := range jobs {
			removed, err := job.run(ctx)
			switch {
			case ctx.Err() != nil:
				return
			case err != nil:
				logger.ErrorContext(ctx, "purge failed", "job", job.name, "error", err)
			default:
				logger.InfoContext(ctx, "purge finished", "job", job.name, "removed", removed)
			}
		}
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
		}
	}
}

func warnDeprecated(ctx context.Context, logger *slog.Logger, names []config.Replacement) {
	for _, name := range names {
		logger.WarnContext(ctx, "deprecated setting", "old", name.Old, "replacement", name.New, "removal", "1.0.0")
	}
}
