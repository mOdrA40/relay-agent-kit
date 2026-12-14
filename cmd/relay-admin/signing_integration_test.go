//go:build integration

package main

import (
	"bytes"
	"encoding/base64"
	"errors"
	"net/http"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgtype"

	"relay.local/relay/internal/store"
	"relay.local/relay/internal/webhook"
)

func TestSigningSnapshotUsesCurrentRotation(t *testing.T) {
	f := newEventFixture(t)
	id := f.endpoint(t, f.ka, "order.created")
	publishWorkerEvent(t, f, f.ka, "rotate-after-claim")
	c := claimOne(t, f)

	initial, err := f.worker.SigningSnapshot(f.ctx, c, time.Second)
	requireOK(t, err)
	if initial.URL != "https://hooks.relay-demo.com/inbound" ||
		initial.Secret.Version != 1 || initial.Secret.MasterKeyID != "test" {
		t.Fatal("unexpected initial signing snapshot")
	}

	rotatedVault, err := webhook.NewVault(base64.StdEncoding.EncodeToString(randomBytes()), "rotated")
	requireOK(t, err)
	var wire string
	requireOK(t, store.New(f.db).RotateSecret(f.ctx, c.TenantID, c.EndpointID, func(version int32) store.Secret {
		var nonce, ciphertext []byte
		wire, nonce, ciphertext = rotatedVault.Generate(c.TenantID, c.EndpointID, version)
		return store.Secret{
			MasterKeyID: rotatedVault.KeyID(), Version: version,
			Nonce: nonce, Ciphertext: ciphertext,
		}
	}))

	current, err := f.worker.SigningSnapshot(f.ctx, c, time.Second)
	requireOK(t, err)
	if current.URL != initial.URL || current.Secret.Version != 2 ||
		current.Secret.MasterKeyID != rotatedVault.KeyID() ||
		bytes.Equal(current.Secret.Ciphertext, initial.Secret.Ciphertext) {
		t.Fatal("dispatch did not see the new signing version")
	}
	secret, err := rotatedVault.Open(c.TenantID, c.EndpointID, current.Secret.Version,
		current.Secret.Nonce, current.Secret.Ciphertext)
	requireOK(t, err)
	if "whsec_"+base64.StdEncoding.EncodeToString(secret) != wire {
		t.Fatal("rotation metadata did not authenticate the current secret")
	}

	requireUnavailable := func(claim store.Claim, margin time.Duration) {
		t.Helper()
		_, err := f.worker.SigningSnapshot(f.ctx, claim, margin)
		if !errors.Is(err, store.ErrDispatchUnavailable) {
			t.Fatalf("expected unavailable signing snapshot, got error type %T", err)
		}
	}
	foreign := c
	requireOK(t, foreign.TenantID.Scan(f.b))
	requireUnavailable(foreign, time.Second)
	stale := c
	stale.Token = pgtype.UUID{Bytes: [16]byte{1}, Valid: true}
	requireUnavailable(stale, time.Second)
	wrongEndpoint := c
	wrongEndpoint.EndpointID = stale.Token
	requireUnavailable(wrongEndpoint, time.Second)
	requireUnavailable(c, workerTestLease)

	if got := f.request(f.ka, "DELETE", "/v1/endpoints/"+id, "", "").Code; got != http.StatusNoContent {
		t.Fatalf("disable endpoint returned %d", got)
	}
	requireUnavailable(c, time.Second)
}
