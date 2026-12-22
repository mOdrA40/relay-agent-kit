//go:build integration && staging

package webhook_test

import (
	"bytes"
	"context"
	"crypto/sha256"
	"crypto/tls"
	"encoding/base64"
	"encoding/json"
	"io"
	"log/slog"
	"os"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgtype"
	"github.com/jackc/pgx/v5/pgxpool"

	"relay.local/relay/internal/auth"
	"relay.local/relay/internal/config"
	"relay.local/relay/internal/store"
	"relay.local/relay/internal/webhook"
	"relay.local/relay/internal/worker"
)

// This file stands in for the synthetic publisher and receiver's private
// state. Never include it in the database backup or a test artifact.
type recoveryState struct {
	Tenant                 pgtype.UUID
	Token, Secret, EventID string
	BodyHash               [32]byte
}

const recoveryFile = "/tmp/recovery.json"

func (r recoveryState) publish(t *testing.T, ingress *stageIngress) string {
	t.Helper()
	var receipt struct {
		ID    string `json:"event_id"`
		Count int    `json:"delivery_count"`
	}
	ingress.post(t, r.Token, "/v1/events", "recovery-seed",
		`{"type":"recovery.created","data":{"case":"restore"}}`, 202, &receipt)
	if receipt.ID == "" || receipt.Count != 1 {
		t.Fatal("unexpected recovery publish receipt")
	}
	return receipt.ID
}

func recoveryPool(t *testing.T) (*pgxpool.Pool, string) {
	t.Helper()
	t.Setenv("DATABASE_URL_FILE", "/tmp/relay_worker")
	dsn, key, err := config.Secrets(os.Getenv, "relay_worker", true)
	if err != nil {
		t.Fatal("missing worker credentials")
	}
	pool, err := store.OpenProduction(t.Context(), dsn, 5*time.Second, 4)
	if err != nil {
		t.Fatal("worker connection failed")
	}
	t.Cleanup(pool.Close)
	return pool, key
}

func (r recoveryState) pendingBody(t *testing.T, pool *pgxpool.Pool) []byte {
	t.Helper()
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	var body []byte
	err := pool.QueryRow(ctx, `SELECT e.body FROM events e JOIN deliveries d
		ON d.tenant_id=e.tenant_id AND d.event_id=e.id
		WHERE e.tenant_id=$1 AND e.id=$2 AND d.state='pending' AND d.attempt_count=0`,
		r.Tenant, r.EventID).Scan(&body)
	if err != nil || len(body) == 0 {
		t.Fatal("unattempted queued event missing")
	}
	return body
}

func TestRecoverySeed(t *testing.T) {
	if os.Getenv("RELAY_ENV") != "production" {
		t.Fatal("requires isolated staging harness")
	}
	t.Setenv("DATABASE_URL_FILE", "/tmp/relay_admin")
	dsn, _, err := config.Secrets(os.Getenv, "relay_admin", false)
	if err != nil {
		t.Fatal("missing admin credentials")
	}
	pool, err := store.Open(t.Context(), dsn, 5*time.Second, 2)
	if err != nil {
		t.Fatal("admin connection failed")
	}
	defer pool.Close()
	admin := store.New(pool)
	tenant, err := admin.CreateTenant(t.Context(), "recovery")
	if err != nil {
		t.Fatal("tenant setup failed")
	}
	token, digest := auth.NewKey()
	if _, err := admin.CreateKey(t.Context(), tenant, digest); err != nil {
		t.Fatal("key setup failed")
	}
	ingress := newStageIngress(t)
	var endpoint struct {
		Secret string `json:"signing_secret"`
	}
	ingress.post(t, token, "/v1/endpoints", "", `{"url":"https://hooks.relay-demo.com/success","event_types":["recovery.created"]}`, 201, &endpoint)
	r := recoveryState{Tenant: tenant, Token: token, Secret: endpoint.Secret}
	r.EventID = r.publish(t, ingress)
	reader, _ := recoveryPool(t)
	r.BodyHash = sha256.Sum256(r.pendingBody(t, reader))
	file, err := os.OpenFile(recoveryFile, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
	if err != nil {
		t.Fatal("cannot create recovery fixture state")
	}
	err = json.NewEncoder(file).Encode(r)
	if closeErr := file.Close(); err != nil || closeErr != nil {
		t.Fatal("cannot persist recovery fixture state")
	}
}

func TestRecoveryVerify(t *testing.T) {
	if os.Getenv("RELAY_ENV") != "production" {
		t.Fatal("requires isolated staging harness")
	}
	var r recoveryState
	data, err := os.ReadFile(recoveryFile)
	if err != nil || json.Unmarshal(data, &r) != nil {
		t.Fatal("missing recovery fixture state")
	}
	pool, key := recoveryPool(t)
	body := r.pendingBody(t, pool)
	if sha256.Sum256(body) != r.BodyHash || r.publish(t, newStageIngress(t)) != r.EventID {
		t.Fatal("restored event bytes or idempotency mismatch")
	}

	ctx, cancel := context.WithTimeout(t.Context(), 20*time.Second)
	defer cancel()
	var id pgtype.UUID
	var secret store.Secret
	err = pool.QueryRow(ctx, `SELECT p.id,p.master_key_id,p.signing_key_version,p.nonce,p.encrypted_secret
		FROM endpoints p JOIN deliveries d ON d.tenant_id=p.tenant_id AND d.endpoint_id=p.id
		WHERE d.tenant_id=$1 AND d.event_id=$2`, r.Tenant, r.EventID).Scan(&id, &secret.MasterKeyID, &secret.Version, &secret.Nonce, &secret.Ciphertext)
	if err != nil || secret.MasterKeyID != os.Getenv("RELAY_MASTER_KEY_ID") {
		t.Fatal("restored key metadata mismatch")
	}
	wrongKey := sha256.Sum256([]byte("wrong recovery key"))
	wrong, err := webhook.NewVault(base64.StdEncoding.EncodeToString(wrongKey[:]), secret.MasterKeyID)
	if err != nil {
		t.Fatal("invalid negative fixture")
	}
	if _, err := wrong.Open(r.Tenant, id, secret.Version, secret.Nonce, secret.Ciphertext); err == nil {
		t.Fatal("wrong master key accepted")
	}
	vault, err := webhook.NewVault(key, secret.MasterKeyID)
	if err != nil {
		t.Fatal("invalid restored master key")
	}
	cert, err := tls.LoadX509KeyPair("receiver.crt", "receiver.key")
	if err != nil {
		t.Fatal("missing receiver certificate")
	}
	receiver := newStageReceiver(t, cert)
	receiver.register("/success", r.Secret)
	sender, dials := webhook.NewStageSender(t, receiver.address(), cert.Certificate[0])
	queue := store.New(pool)
	cfg := worker.DefaultConfig()
	cfg.Concurrency = 1
	process, err := worker.New(queue, worker.NewSignedTransport(queue, vault, sender, cfg), cfg, slog.New(slog.NewTextHandler(io.Discard, nil)))
	if err != nil {
		t.Fatal("cannot start recovery worker")
	}
	work, stop := context.WithCancel(ctx)
	done := make(chan error, 1)
	go func() { done <- process.Run(work) }()
	defer func() {
		stop()
		if err := <-done; err != nil {
			t.Error("worker drain failed")
		}
	}()
	tick := time.NewTicker(50 * time.Millisecond)
	defer tick.Stop()
	for {
		var success bool
		err = pool.QueryRow(ctx, `SELECT state='succeeded' AND attempt_count=1 FROM deliveries WHERE tenant_id=$1 AND event_id=$2`, r.Tenant, r.EventID).Scan(&success)
		if err != nil {
			t.Fatal("restored delivery missing")
		}
		if success {
			break
		}
		select {
		case <-ctx.Done():
			t.Fatal("recovery deadline exceeded")
		case <-tick.C:
		}
	}
	got := receiver.receipts("/success")
	if dials.Load() != 1 || len(got) != 1 || got[0].status != 204 || got[0].id != r.EventID || !bytes.Equal(got[0].body, body) {
		t.Fatal("unexpected recovery delivery")
	}
	t.Log("restored pending bytes, idempotency, wrong-key rejection and signed HTTPS delivery verified")
}
