//go:build !internaldelivery

package main

import (
	"os"

	"relay.local/relay/internal/store"
	"relay.local/relay/internal/webhook"
	"relay.local/relay/internal/worker"
)

func dispatchQueue(q *store.Store, _ worker.Config) *store.Store { return q }

func deliveryFactory() (func(*store.Store, *webhook.Vault, worker.Config) worker.Transport, error) {
	denied, err := deniedPrefixes(os.Getenv("RELAY_EGRESS_DENY_CIDRS"))
	if err != nil {
		return nil, err
	}
	sender, err := webhook.NewSender(denied)
	if err != nil {
		return nil, err
	}
	return func(queue *store.Store, vault *webhook.Vault, cfg worker.Config) worker.Transport {
		return worker.NewSignedTransport(queue, vault, sender, cfg)
	}, nil
}
