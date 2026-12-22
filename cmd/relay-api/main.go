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
	if handled, err := version.Print(os.Stdout, "relay-api", os.Args[1:]); handled {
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
	var err error
	if len(os.Args) > 1 {
		err = health.Run(ctx, os.Getenv("RELAY_METRICS_ADDR"), os.Args[1:])
	} else {
		err = start(ctx, logger)
	}
	stop()
	if err != nil {
		logger.Error("API startup or shutdown failed")
		os.Exit(1)
	}
}
