//go:build integration

package main

import (
	"context"
	"log/slog"
	"os"
	"time"

	"relay.local/relay/internal/store"
	"relay.local/relay/internal/webhook"
	"relay.local/relay/internal/worker"
)

func simulate(ctx context.Context, logger *slog.Logger) error {
	pool, err := store.Open(ctx, os.Getenv("DATABASE_URL"), 5*time.Second, 20)
	if err != nil {
		return err
	}
	defer pool.Close()
	queue := store.New(pool)
	if err := queue.Ready(ctx); err != nil {
		return err
	}
	fake := worker.TransportFunc(func(context.Context, store.Claim) (webhook.Response, error) {
		return webhook.Response{Status: 204}, nil
	})
	process, err := worker.New(queue, fake, worker.DefaultConfig(), logger)
	if err != nil {
		return err
	}
	return process.Run(ctx)
}
