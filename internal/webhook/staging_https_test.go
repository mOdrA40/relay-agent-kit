//go:build integration && staging

package webhook_test

import (
	"bytes"
	"context"
	"crypto/tls"
	"fmt"
	"io"
	"log/slog"
	"os"
	"testing"
	"time"

	"relay.local/relay/internal/auth"
	"relay.local/relay/internal/config"
	"relay.local/relay/internal/store"
	"relay.local/relay/internal/webhook"
	"relay.local/relay/internal/worker"
)

func TestStageHTTPS(t *testing.T) {
	if os.Getenv("RELAY_ENV") != "production" {
		t.Fatal("requires isolated staging harness")
	}
	ctx, cancel := context.WithTimeout(t.Context(), 35*time.Second)
	defer cancel()
	t.Setenv("DATABASE_URL_FILE", "/tmp/relay_admin")
	adminDSN, _, err := config.Secrets(os.Getenv, "relay_admin", false)
	if err != nil {
		t.Fatal(err)
	}
	adminPool, err := store.Open(ctx, adminDSN, 5*time.Second, 2)
	if err != nil {
		t.Fatal("admin connection failed")
	}
	defer adminPool.Close()
	admin := store.New(adminPool)
	tenant, err := admin.CreateTenant(ctx, "staging")
	if err != nil {
		t.Fatal("tenant creation failed")
	}
	token, digest := auth.NewKey()
	if _, err := admin.CreateKey(ctx, tenant, digest); err != nil {
		t.Fatal("key creation failed")
	}
	t.Setenv("DATABASE_URL_FILE", "/tmp/relay_worker")
	dsn, key, err := config.Secrets(os.Getenv, "relay_worker", true)
	if err != nil {
		t.Fatal(err)
	}
	pool, err := store.OpenProduction(ctx, dsn, 5*time.Second, 8)
	if err != nil {
		t.Fatal("worker connection failed")
	}
	defer pool.Close()
	vault, err := webhook.NewVault(key, os.Getenv("RELAY_MASTER_KEY_ID"))
	if err != nil {
		t.Fatal(err)
	}
	cert, err := tls.LoadX509KeyPair("receiver.crt", "receiver.key")
	if err != nil {
		t.Fatal("missing fixture TLS credentials")
	}
	receiver := newStageReceiver(t, cert)
	ingress := newStageIngress(t)
	sender, dials := webhook.NewStageSender(t, receiver.address(), cert.Certificate[0])
	cfg := worker.DefaultConfig()
	cfg.Concurrency = 4
	queue := store.New(pool)
	process, err := worker.New(queue, worker.NewSignedTransport(queue, vault, sender, cfg), cfg, slog.New(slog.NewTextHandler(io.Discard, nil)))
	if err != nil {
		t.Fatal(err)
	}
	work, stop := context.WithCancel(ctx)
	done := make(chan error, 1)
	go func() { done <- process.Run(work) }()
	defer func() {
		stop()
		if err := <-done; err != nil {
			t.Error("worker failed to drain")
		}
	}()

	for _, r := range []struct{ host, path string }{
		{"hooks", "/success"}, {"hooks", "/retry"}, {"hooks", "/redirect"},
		{"wrong", "/wrong"}, {"mixed", "/mixed"}, {"denied", "/denied"},
	} {
		var endpoint struct {
			Secret string `json:"signing_secret"`
		}
		payload := fmt.Sprintf(`{"url":"https://%s.relay-demo.com%s","event_types":["stage.created"]}`, r.host, r.path)
		ingress.post(t, token, "/v1/endpoints", "", payload, 201, &endpoint)
		receiver.register(r.path, endpoint.Secret)
	}
	type receipt struct {
		ID    string `json:"event_id"`
		Count int    `json:"delivery_count"`
	}
	const event = `{"type":"stage.created","data":{"order":7,"note":"exact bytes"}}`
	var a, b receipt
	ingress.post(t, token, "/v1/events", "staging", event, 202, &a)
	ingress.post(t, token, "/v1/events", "staging", event, 202, &b)
	if a.ID == "" || a.Count != 6 || a != b {
		t.Fatal("idempotent fan-out mismatch")
	}
	ingress.post(t, token, "/v1/events", "staging", event+" ", 409, nil)
	var body []byte
	if err := pool.QueryRow(ctx, "SELECT body FROM events WHERE tenant_id=$1 AND id=$2", tenant, a.ID).Scan(&body); err != nil {
		t.Fatal("missing committed body")
	}
	tick := time.NewTicker(50 * time.Millisecond)
	defer tick.Stop()
	for {
		var complete int
		err := pool.QueryRow(ctx, `SELECT count(*) FROM deliveries WHERE tenant_id=$1 AND event_id=$2 AND state IN ('succeeded','dead')`, tenant, a.ID).Scan(&complete)
		if err != nil {
			t.Fatal("delivery reconciliation failed")
		}
		if complete == 6 {
			break
		}
		select {
		case <-ctx.Done():
			t.Fatal("delivery deadline exceeded")
		case <-tick.C:
		}
	}
	for path, statuses := range map[string][]int{"/success": {204}, "/retry": {503, 204}, "/redirect": {302}} {
		got := receiver.receipts(path)
		if len(got) != len(statuses) {
			t.Fatalf("unexpected receipt count for %s: %d", path, len(got))
		}
		for i, r := range got {
			if r.status != statuses[i] || r.id != a.ID || !bytes.Equal(r.body, body) || i > 0 && r.timestamp <= got[i-1].timestamp {
				t.Fatalf("receipt mismatch for %s", path)
			}
		}
	}
	if dials.Load() != 5 {
		t.Fatalf("expected four HTTPS requests and one rejected handshake, got %d dials", dials.Load())
	}
	t.Log("verified ingress, idempotency, four signed requests, 503 recovery and blocked destinations")
}
