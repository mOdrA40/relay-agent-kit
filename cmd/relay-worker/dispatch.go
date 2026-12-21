package main

import (
	"context"
	"errors"
	"log/slog"
	"net/netip"
	"os"
	"strings"
	"time"

	"relay.local/relay/internal/config"
	"relay.local/relay/internal/health"
	"relay.local/relay/internal/store"
	"relay.local/relay/internal/telemetry"
	"relay.local/relay/internal/webhook"
	"relay.local/relay/internal/worker"
)

func deniedPrefixes(raw string) ([]netip.Prefix, error) {
	if raw == "" {
		return nil, nil
	}
	parts := strings.Split(raw, ",")
	prefixes := make([]netip.Prefix, 0, len(parts))
	for _, part := range parts {
		prefix, err := netip.ParsePrefix(strings.TrimSpace(part))
		if err != nil || prefix.Addr().Is4In6() || prefix != prefix.Masked() {
			return nil, errors.New("invalid RELAY_EGRESS_DENY_CIDRS")
		}
		prefixes = append(prefixes, prefix)
	}
	return prefixes, nil
}

func workerSettings(get func(string) string) (worker.Config, config.Database, error) {
	cfg := worker.DefaultConfig()
	if get("RELAY_ENV") == "production" && get("RELAY_EGRESS_DENY_CIDRS") == "" {
		return cfg, config.Database{}, errors.New("production dispatch requires organization deny prefixes")
	}
	dbConfig, err := config.DB(get)
	if err != nil {
		return cfg, dbConfig, err
	}
	cfg.DBTimeout = dbConfig.Timeout
	cfg.Concurrency, err = config.PositiveInt(get("RELAY_WORKER_CONCURRENCY"), "RELAY_WORKER_CONCURRENCY", cfg.Concurrency, 128)
	if err != nil {
		return cfg, dbConfig, err
	}
	for _, option := range []struct {
		name        string
		destination *time.Duration
	}{
		{"RELAY_LEASE_TTL", &cfg.Lease},
		{"RELAY_HTTP_TIMEOUT", &cfg.SendTimeout},
		{"RELAY_POLL_INTERVAL", &cfg.PollInterval},
	} {
		*option.destination, err = config.Duration(get(option.name), option.name, *option.destination)
		if err != nil {
			return cfg, dbConfig, err
		}
	}
	// The HTTPS transport enforces a matching absolute ceiling.
	if cfg.SendTimeout > 10*time.Second {
		return cfg, dbConfig, errors.New("invalid RELAY_HTTP_TIMEOUT")
	}
	return cfg, dbConfig, worker.ValidateConfig(cfg)
}

func dispatch(parent context.Context, logger *slog.Logger) error {
	cfg, dbConfig, err := workerSettings(os.Getenv)
	if err != nil {
		return err
	}
	denied, err := deniedPrefixes(os.Getenv("RELAY_EGRESS_DENY_CIDRS"))
	if err != nil {
		return err
	}
	sender, err := webhook.NewSender(denied)
	if err != nil {
		return err
	}
	dsn, master, err := config.Secrets(os.Getenv, "relay_worker", true)
	if err != nil {
		return err
	}
	vault, err := webhook.NewVault(master, os.Getenv("RELAY_MASTER_KEY_ID"))
	if err != nil {
		return err
	}
	listener, err := health.Listen(parent, os.Getenv("RELAY_METRICS_ADDR"))
	if err != nil {
		return err
	}
	defer func() { _ = listener.Close() }()
	open := store.Open
	if os.Getenv("RELAY_ENV") == "production" {
		open = store.OpenProduction
	}
	pool, err := open(parent, dsn, cfg.DBTimeout, dbConfig.MaxConns)
	if err != nil {
		return err
	}
	defer pool.Close()
	queue := store.New(pool)
	if err := queue.Ready(parent); err != nil {
		return err
	}
	metrics := telemetry.NewWithQueue(queue.QueueStats)
	process, err := worker.NewWithMetrics(queue, worker.NewSignedTransport(queue, vault, sender, cfg), cfg, logger, metrics)
	if err != nil {
		return err
	}
	ctx, cancel := context.WithCancel(parent)
	defer cancel()
	probes := make(chan error, 1)
	go func() {
		err := health.Serve(ctx, listener, queue.Ready, metrics.Handler())
		cancel()
		probes <- err
	}()
	logger.Info("worker dispatch started")
	err = process.Run(ctx)
	cancel()
	err = errors.Join(err, <-probes)
	if err == nil {
		logger.Info("worker dispatch stopped")
	}
	return err
}
