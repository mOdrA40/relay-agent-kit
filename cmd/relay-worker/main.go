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
	args := os.Args[1:]
	var err error
	if len(args) == 1 && args[0] == "simulate" {
		err = simulate(ctx)
	} else {
		err = health.Run(ctx, os.Getenv("RELAY_METRICS_ADDR"), args)
	}
	stop()
	if err != nil {
		slog.Error("worker command failed")
		os.Exit(1)
	}
}
