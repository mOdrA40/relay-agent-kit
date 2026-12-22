package main

import (
	"context"
	_ "embed"
	"log/slog"
	"net/url"
	"os"
	"os/signal"
	"syscall"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/stdlib"
	"github.com/pressly/goose/v3"
	"golang.org/x/term"

	"relay.local/relay/db/migrations"
	"relay.local/relay/internal/config"
	"relay.local/relay/internal/version"
)

func main() {
	if handled, err := version.Print(os.Stdout, "relay-admin", os.Args[1:]); handled {
		if err != nil {
			os.Exit(1)
		}
		return
	}
	logger, logErr := config.Logger(os.Stderr, os.Getenv("RELAY_LOG_LEVEL"))
	if logErr != nil {
		logger.Error("invalid RELAY_LOG_LEVEL")
		os.Exit(2)
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	code := execute(ctx, os.Args[1:], os.Getenv, logger)
	stop()
	os.Exit(code)
}

func execute(ctx context.Context, args []string, get func(string) string, logger *slog.Logger) int {
	role := "relay_admin"
	if len(args) > 0 && args[0] == "migrate" {
		role = "relay_migrate"
		if get("RELAY_ENV") == "production" && len(args) != 1 {
			logger.Error("production migrations do not accept local options")
			return 2
		}
	}
	rotate := len(args) >= 2 && args[0] == "endpoint" && args[1] == "rotate-secret"
	dsn, master, err := config.Secrets(get, role, rotate)
	if err != nil {
		logger.Error("invalid admin secret configuration")
		return 2
	}
	return run(ctx, args, dsn, master, logger)
}

//go:embed grants.sql
var grants string

func run(parent context.Context, args []string, dsn, master string, log *slog.Logger) int {
	local := len(args) == 2 && args[0] == "migrate" && args[1] == "--local-grants"
	ctx, cancel := context.WithTimeout(parent, 30*time.Second)
	defer cancel()
	if len(args) > 0 && args[0] == "cleanup" {
		return runCleanup(ctx, args[1:], dsn, os.Stdout, log)
	}
	if !local && (len(args) != 1 || args[0] != "migrate") {
		c, ok := parse(args, term.IsTerminal(int(os.Stdout.Fd())))
		if !ok {
			log.Error("invalid admin command or missing terminal for secret output")
			return 2
		}
		if err := manage(ctx, c, dsn, master, os.Stdout); err != nil {
			log.Error("admin operation failed")
			return 1
		}
		return 0
	}
	u, err := url.Parse(dsn)
	if err != nil || (u.Scheme != "postgres" && u.Scheme != "postgresql") ||
		u.Hostname() == "" || len(u.Path) < 2 || u.Fragment != "" {
		log.Error("DATABASE_URL must be a PostgreSQL URL with a host and database name")
		return 2
	}
	cfg, err := pgx.ParseConfig(dsn)
	if err != nil || cfg.Database == "" {
		log.Error("invalid DATABASE_URL or missing database name")
		return 2
	}
	db := stdlib.OpenDB(*cfg)
	defer func() {
		if err := db.Close(); err != nil {
			log.Error("database close failed")
		}
	}()
	// Neither driver errors nor raw migration SQL belong in operational logs.
	provider, err := goose.NewProvider(goose.DialectPostgres, db, migrations.Files(),
		goose.WithDisableGlobalRegistry(true), goose.WithLogger(goose.NopLogger()))
	if err != nil {
		log.Error("could not load embedded migrations")
		return 1
	}
	results, err := provider.Up(ctx)
	if err != nil {
		log.Error("database migration failed")
		return 1
	}
	if local {
		if _, err := db.ExecContext(ctx, grants); err != nil {
			log.Error("local role grants failed")
			return 1
		}
	}
	log.Info("database migration complete", "applied", len(results))
	return 0
}
