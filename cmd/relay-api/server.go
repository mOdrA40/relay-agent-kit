package main

import (
	"context"
	"errors"
	"fmt"
	"io"
	"log"
	"net"
	"net/http"
	"net/netip"
	"os"
	"time"

	"relay.local/relay/internal/health"
	"relay.local/relay/internal/httpapi"
	"relay.local/relay/internal/store"
	"relay.local/relay/internal/webhook"
)

func settings(addr, rawTimeout string) (string, time.Duration, error) {
	if addr == "" {
		addr = "127.0.0.1:8080"
	}
	bind, err := netip.ParseAddrPort(addr)
	if err != nil || bind.Port() == 0 || bind.Addr().Zone() != "" {
		return "", 0, errors.New("invalid HTTP address")
	}
	if rawTimeout == "" {
		rawTimeout = "5s"
	}
	timeout, err := time.ParseDuration(rawTimeout)
	if err != nil || timeout < time.Millisecond || timeout > 10*time.Second {
		return "", 0, errors.New("invalid DB timeout")
	}
	return bind.String(), timeout, nil
}

func start(parent context.Context) error {
	addr, timeout, err := settings(os.Getenv("RELAY_HTTP_ADDR"), os.Getenv("RELAY_DB_TIMEOUT"))
	if err != nil {
		return err
	}
	vault, err := webhook.NewVault(os.Getenv("RELAY_MASTER_KEY_B64"), os.Getenv("RELAY_MASTER_KEY_ID"))
	if err != nil {
		return err
	}
	pool, err := store.Open(parent, os.Getenv("DATABASE_URL"), timeout, 20)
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
	srv := &http.Server{
		Handler:           httpapi.New(s, vault, timeout),
		ReadHeaderTimeout: 3 * time.Second, ReadTimeout: 10 * time.Second, WriteTimeout: 22 * time.Second, IdleTimeout: 30 * time.Second, MaxHeaderBytes: 16384,
		ErrorLog: log.New(io.Discard, "", 0),
	}
	ctx, cancel := context.WithCancel(parent)
	defer cancel()
	probes := make(chan error, 1)
	api := make(chan error, 1)
	go func() {
		probes <- health.RunWithReadiness(ctx, os.Getenv("RELAY_METRICS_ADDR"), nil, s.Ready)
		cancel()
	}()
	go func() { api <- srv.Serve(l); cancel() }()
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
	return errors.Join(err, <-probes)
}
