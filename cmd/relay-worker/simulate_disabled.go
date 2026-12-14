//go:build !integration

package main

import (
	"context"
	"errors"
)

func simulate(context.Context) error {
	return errors.New("queue simulation is available only in integration builds")
}
