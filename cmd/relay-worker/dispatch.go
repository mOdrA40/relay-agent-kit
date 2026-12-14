package main

import (
	"context"
	"errors"
	"log/slog"
	"net/netip"
	"os"
	"strings"

	"relay.local/relay/internal/health"
	"relay.local/relay/internal/store"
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

func dispatch(parent context.Context) error {
	denied, err := deniedPrefixes(os.Getenv("RELAY_EGRESS_DENY_CIDRS"))
	if err != nil {
		return err
	}
	sender, err := webhook.NewSender(denied)
	if err != nil {
		return err
	}
	vault, err := webhook.NewVault(os.Getenv("RELAY_MASTER_KEY_B64"), os.Getenv("RELAY_MASTER_KEY_ID"))
	if err != nil {
		return err
	}
	cfg := worker.DefaultConfig()
	pool, err := store.Open(parent, os.Getenv("DATABASE_URL"), cfg.DBTimeout, 20)
	if err != nil {
		return err
	}
	defer pool.Close()
	queue := store.New(pool)
	if err := queue.Ready(parent); err != nil {
		return err
	}
	process, err := worker.New(queue, worker.NewSignedTransport(queue, vault, sender, cfg), cfg, slog.Default())
	if err != nil {
		return err
	}
	ctx, cancel := context.WithCancel(parent)
	defer cancel()
	probes := make(chan error, 1)
	go func() {
		err := health.RunWithReadiness(ctx, os.Getenv("RELAY_METRICS_ADDR"), nil, queue.Ready)
		cancel()
		probes <- err
	}()
	err = process.Run(ctx)
	cancel()
	return errors.Join(err, <-probes)
}
