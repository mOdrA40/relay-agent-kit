//go:build !integration

package main

import (
	"context"
	"errors"
	"log/slog"
)

func simulate(context.Context, *slog.Logger) error {
	return errors.New("queue simulation is available only in integration builds")
}
