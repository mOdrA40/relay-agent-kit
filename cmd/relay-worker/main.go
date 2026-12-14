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
	err := health.Run(ctx, os.Getenv("RELAY_METRICS_ADDR"), os.Args[1:])
	stop()
	if err != nil {
		slog.Error("worker health command failed")
		os.Exit(1)
	}
}
