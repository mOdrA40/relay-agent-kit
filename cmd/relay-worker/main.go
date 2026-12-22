package main

import (
	"context"
	"os"
	"os/signal"
	"syscall"

	"relay.local/relay/internal/config"
	"relay.local/relay/internal/health"
	"relay.local/relay/internal/version"
)

func main() {
	if handled, err := version.Print(os.Stdout, "relay-worker", os.Args[1:]); handled {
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
	args := os.Args[1:]
	var err error
	switch {
	case len(args) == 1 && args[0] == "dispatch":
		err = dispatch(ctx, logger)
	case len(args) == 1 && args[0] == "simulate":
		err = simulate(ctx, logger)
	default:
		err = health.Run(ctx, os.Getenv("RELAY_METRICS_ADDR"), args)
	}
	stop()
	if err != nil {
		logger.Error("worker command failed")
		os.Exit(1)
	}
}
