//go:build integration

package main

import (
	"context"
	"sync/atomic"
	"testing"

	"relay.local/relay/internal/store"
	"relay.local/relay/internal/webhook"
)

func TestBenchSignedReceiver(t *testing.T) {
	var signed atomic.Int64
	var calls int
	var claim store.Claim
	claim.EventID.Valid = true
	claim.EventID.Bytes[0] = 1
	claim.Body = []byte("test body")
	receiver := benchReceiver{claim: claim, signed: &signed, receive: func(_ context.Context, got store.Claim) (webhook.Response, error) {
		calls++
		if got.EventID != claim.EventID || string(got.Body) != string(claim.Body) {
			t.Fatal("changed event at receiver")
		}
		return webhook.Response{Status: 204}, nil
	}}
	const endpoint = "https://hooks.relay-demo.com/inbound"
	key := make([]byte, 32)
	id := claim.EventID.String()
	for _, tc := range []struct {
		url, id string
		key     []byte
	}{
		{endpoint, id, key[:31]},
		{endpoint, "wrong", key},
		{"http://hooks.relay-demo.com", id, key},
	} {
		if _, err := receiver.Send(t.Context(), tc.url, tc.id, claim.Body, tc.key); err == nil {
			t.Fatal("invalid signing input reached receiver")
		}
	}
	resp, err := receiver.Send(t.Context(), endpoint, id, claim.Body, key)
	if err != nil || resp.Status != 204 || signed.Load() != 1 || calls != 1 {
		t.Fatalf("response=%v err=%v signed=%d calls=%d", resp, err, signed.Load(), calls)
	}
}
