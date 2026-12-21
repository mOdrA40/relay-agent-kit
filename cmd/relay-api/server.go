package main

import (
	"context"
	"errors"
	"fmt"
	"io"
	"log"
	"log/slog"
	"net"
	"net/http"
	"net/netip"
	"os"
	"time"

	"relay.local/relay/internal/config"
	"relay.local/relay/internal/health"
	"relay.local/relay/internal/httpapi"
	"relay.local/relay/internal/store"
	"relay.local/relay/internal/telemetry"
	"relay.local/relay/internal/webhook"
)

func apiAddress(addr string) (string, error) {
	if addr == "" {
		addr = "127.0.0.1:8080"
	}
	bind, err := netip.ParseAddrPort(addr)
	if err != nil || bind.Port() == 0 || bind.Addr().Zone() != "" {
		return "", errors.New("invalid RELAY_HTTP_ADDR")
	}
	return bind.String(), nil
}

func start(parent context.Context, logger *slog.Logger) error {
	addr, err := apiAddress(os.Getenv("RELAY_HTTP_ADDR"))
	if err != nil {
		return err
	}
	dbConfig, err := config.DB(os.Getenv)
	if err != nil {
		return err
	}
	dsn, master, err := config.Secrets(os.Getenv, "relay_api", true)
	if err != nil {
		return err
	}
	vault, err := webhook.NewVault(master, os.Getenv("RELAY_MASTER_KEY_ID"))
	if err != nil {
		return err
	}
	probeListener, err := health.Listen(parent, os.Getenv("RELAY_METRICS_ADDR"))
	if err != nil {
		return err
	}
	defer func() { _ = probeListener.Close() }()
	open := store.Open
	if os.Getenv("RELAY_ENV") == "production" {
		open = store.OpenProduction
	}
	pool, err := open(parent, dsn, dbConfig.Timeout, dbConfig.MaxConns)
	if err != nil {
		return err
	}
	defer pool.Close()
	s := store.New(pool)
	if err := s.Ready(parent); err != nil {
		return fmt.Errorf("schema unavailable: %w", err)
	}
	var lc net.ListenConfig
	l, err := lc.Listen(parent, "tcp", addr)
	if err != nil {
		return fmt.Errorf("bind API: %w", err)
	}
	metrics := telemetry.New()
	srv := &http.Server{
		Handler:           httpapi.NewWithTelemetry(s, vault, dbConfig.Timeout, metrics, logger),
		ReadHeaderTimeout: 3 * time.Second, ReadTimeout: 10 * time.Second, WriteTimeout: 22 * time.Second, IdleTimeout: 30 * time.Second, MaxHeaderBytes: 16384,
		ErrorLog: log.New(io.Discard, "", 0),
	}
	ctx, cancel := context.WithCancel(parent)
	defer cancel()
	probes := make(chan error, 1)
	api := make(chan error, 1)
	go func() {
		probes <- health.Serve(ctx, probeListener, s.Ready, metrics.Handler())
		cancel()
	}()
	go func() { api <- srv.Serve(l); cancel() }()
	logger.Info("api started")
	<-ctx.Done()
	drain, stop := context.WithTimeout(context.Background(), 12*time.Second)
	defer stop()
	err = srv.Shutdown(drain)
	if err != nil {
		_ = srv.Close()
	}
	if serveErr := <-api; !errors.Is(serveErr, http.ErrServerClosed) {
		err = errors.Join(err, serveErr)
	}
	err = errors.Join(err, <-probes)
	if err == nil {
		logger.Info("api stopped")
	}
	return err
}
