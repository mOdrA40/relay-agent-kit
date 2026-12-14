package main

import (
	"context"
	"log/slog"
	"os"
	"os/signal"
	"syscall"

	"relay.local/relay/internal/health"
)

func main() {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	var err error
	if len(os.Args) > 1 {
		err = health.Run(ctx, os.Getenv("RELAY_METRICS_ADDR"), os.Args[1:])
	} else {
		err = start(ctx)
	}
	stop()
	if err != nil {
		slog.Error("API startup or shutdown failed")
		os.Exit(1)
	}
}
