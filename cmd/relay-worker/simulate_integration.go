//go:build integration

package main

import (
	"context"
	"encoding/json"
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
	mode := os.Getenv("RELAY_TEST_RELEASE_FIXTURE")
	fake := worker.TransportFunc(func(sendCtx context.Context, claim store.Claim) (webhook.Response, error) {
		if mode == "lifecycle" {
			var body struct{ Type string }
			if err := json.Unmarshal(claim.Body, &body); err != nil {
				return webhook.Response{}, err
			}
			switch body.Type {
			case "fixture.reject":
				return webhook.Response{Status: 400}, nil
			case "fixture.retry":
				if claim.Attempt == 1 {
					return webhook.Response{Status: 503, RetryAfter: time.Second}, nil
				}
			case "fixture.crash":
				logger.Info("fixture claim waiting")
				<-sendCtx.Done()
				return webhook.Response{}, sendCtx.Err()
			}
		}
		return webhook.Response{Status: 204}, nil
	})
	process, err := worker.New(queue, fake, worker.DefaultConfig(), logger)
	if err != nil {
		return err
	}
	return process.Run(ctx)
}
