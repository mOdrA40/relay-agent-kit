//go:build integration

package main

import (
	"context"
	"io"
	"log/slog"
	"testing"
	"time"

	"relay.local/relay/internal/store"
	"relay.local/relay/internal/webhook"
	"relay.local/relay/internal/worker"
)

func TestWorkerDrainsCommittedAttempt(t *testing.T) {
	f := newEventFixture(t)
	f.endpoint(t, f.ka, "order.created")
	event := publishWorkerEvent(t, f, f.ka, "drain")
	ctx, cancel := context.WithCancel(f.ctx)
	defer cancel()
	sent := make(chan store.Claim, 1)
	release := make(chan struct{})
	fake := worker.TransportFunc(func(ctx context.Context, claim store.Claim) (webhook.Response, error) {
		sent <- claim
		select {
		case <-release:
			return webhook.Response{Status: 204}, nil
		case <-ctx.Done():
			return webhook.Response{}, ctx.Err()
		}
	})
	cfg := worker.DefaultConfig()
	cfg.Concurrency = 1
	process, err := worker.New(f.worker, fake, cfg, slog.New(slog.NewTextHandler(io.Discard, nil)))
	requireOK(t, err)
	done := make(chan error, 1)
	go func() { done <- process.Run(ctx) }()
	select {
	case claim := <-sent:
		if claim.EventID.String() != event {
			t.Fatal("transport got the wrong event")
		}
		assertReserved(t, f, claim)
	case <-time.After(8 * time.Second):
		t.Fatal("worker never reached fake transport")
	}
	cancel()
	close(release)
	select {
	case err := <-done:
		requireOK(t, err)
	case <-time.After(8 * time.Second):
		t.Fatal("worker did not drain")
	}
	assertDeliveryStatus(t, f, f.a, event, "succeeded", 1)
	var outcome string
	var status int
	requireOK(t, f.db.QueryRow(f.ctx, `SELECT a.outcome, a.http_status
		FROM delivery_attempts a JOIN deliveries d ON d.tenant_id=a.tenant_id AND d.id=a.delivery_id
		WHERE d.tenant_id=$1 AND d.event_id=$2`, f.a, event).Scan(&outcome, &status))
	if outcome != "success" || status != 204 {
		t.Fatal("drained attempt was not finalized")
	}
}
