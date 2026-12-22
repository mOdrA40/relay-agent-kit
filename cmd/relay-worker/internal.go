//go:build internaldelivery

package main

import (
	"context"

	"github.com/jackc/pgx/v5/pgtype"

	"relay.local/relay/internal/registry"
	"relay.local/relay/internal/store"
	"relay.local/relay/internal/webhook"
	"relay.local/relay/internal/worker"
)

type tenantSender struct {
	registry *registry.Registry
	tenant   pgtype.UUID
}

func (s tenantSender) Send(ctx context.Context, rawURL, eventID string, body, secret []byte) (webhook.Response, error) {
	sender := s.registry.Sender(s.tenant, rawURL)
	if sender == nil {
		return webhook.Response{}, webhook.ErrDestination
	}
	return sender.Send(ctx, rawURL, eventID, body, secret)
}

func deliveryFactory() (func(*store.Store, *webhook.Vault, worker.Config) worker.Transport, error) {
	reg, err := registry.Load()
	if err != nil {
		return nil, err
	}
	return func(queue *store.Store, vault *webhook.Vault, cfg worker.Config) worker.Transport {
		return worker.TransportFunc(func(ctx context.Context, c store.Claim) (webhook.Response, error) {
			return worker.NewSignedTransport(queue, vault, tenantSender{reg, c.TenantID}, cfg).Send(ctx, c)
		})
	}, nil
}
