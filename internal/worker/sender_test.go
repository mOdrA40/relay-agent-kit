package worker

import (
	"bytes"
	"context"
	"encoding/base64"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgtype"

	"relay.local/relay/internal/store"
	"relay.local/relay/internal/webhook"
)

type signingReadFunc func(context.Context, store.Claim, time.Duration) (store.SigningSnapshot, error)

func (f signingReadFunc) SigningSnapshot(ctx context.Context, claim store.Claim, remaining time.Duration) (store.SigningSnapshot, error) {
	return f(ctx, claim, remaining)
}

type signedSendFunc func(context.Context, string, string, []byte, []byte) (webhook.Response, error)

func (f signedSendFunc) Send(ctx context.Context, url, id string, raw, secret []byte) (webhook.Response, error) {
	return f(ctx, url, id, raw, secret)
}

func TestSignedTransport(t *testing.T) {
	vault, err := webhook.NewVault(base64.StdEncoding.EncodeToString(make([]byte, 32)), "test-key")
	if err != nil {
		t.Fatal(err)
	}
	c := store.Claim{
		TenantID: pgtype.UUID{Bytes: [16]byte{1}, Valid: true}, EndpointID: pgtype.UUID{Bytes: [16]byte{2}, Valid: true},
		EventID: pgtype.UUID{Bytes: [16]byte{3}, Valid: true}, Body: []byte("{ \"a\": 1 }"),
	}
	_, nonce, sealed := vault.Generate(c.TenantID, c.EndpointID, 2)
	want, err := vault.Open(c.TenantID, c.EndpointID, 2, nonce, sealed)
	if err != nil {
		t.Fatal(err)
	}
	const target = "https://hooks.relay-demo.com/path?private=marker"
	snapshot := store.SigningSnapshot{
		URL: target, Secret: store.Secret{MasterKeyID: vault.KeyID(), Version: 2, Nonce: nonce, Ciphertext: sealed},
	}
	for _, tc := range []struct {
		name             string
		edit             func(*store.SigningSnapshot)
		readErr, wantErr error
	}{
		{name: "current"},
		{name: "expired or disabled", readErr: store.ErrDispatchUnavailable, wantErr: store.ErrDispatchUnavailable},
		{name: "master key mismatch", edit: func(s *store.SigningSnapshot) { s.Secret.MasterKeyID = "old" }, wantErr: errSigningKey},
		{name: "bad ciphertext", edit: func(s *store.SigningSnapshot) { s.Secret.Ciphertext = make([]byte, 48) }, wantErr: errSigningKey},
	} {
		t.Run(tc.name, func(t *testing.T) {
			current := snapshot
			if tc.edit != nil {
				tc.edit(&current)
			}
			cfg := DefaultConfig()
			read := signingReadFunc(func(_ context.Context, claim store.Claim, margin time.Duration) (store.SigningSnapshot, error) {
				if claim.TenantID != c.TenantID || claim.EndpointID != c.EndpointID || margin <= cfg.SendTimeout {
					t.Fatal("invalid dispatch boundary")
				}
				return current, tc.readErr
			})
			calls := 0
			sender := signedSendFunc(func(_ context.Context, url, id string, raw, secret []byte) (webhook.Response, error) {
				calls++
				if url != target || id != c.EventID.String() || !bytes.Equal(raw, c.Body) || !bytes.Equal(secret, want) {
					t.Fatal("incorrect signed transport input")
				}
				return webhook.Response{Status: 204}, nil
			})
			status, err := NewSignedTransport(read, vault, sender, cfg).Send(t.Context(), c)
			if !errors.Is(err, tc.wantErr) {
				t.Fatal("unexpected result")
			}
			if tc.wantErr != nil && (calls != 0 || status != (webhook.Response{})) {
				t.Fatal("unsafe claim reached sender")
			}
			if tc.wantErr == nil && (calls != 1 || status.Status != 204) {
				t.Fatal("valid claim was not sent once")
			}
		})
	}
}

func TestSecureErrorCodes(t *testing.T) {
	if r := classify(0, webhook.ErrDestination); r.Outcome != "permanent" || r.Code != "destination_policy" {
		t.Fatal("security-policy violations must be permanent")
	}
	if r := classify(0, errSigningKey); r.Outcome != "retryable" || r.Code != "signing_key_unavailable" {
		t.Fatal("missing or unusable signing key must fail closed with a safe code")
	}
}

func TestDispatchRedactsErrorsAndLeavesUnavailableClaims(t *testing.T) {
	for _, lookupLost := range []bool{false, true} {
		const private = "fixture-token-and-url-query"
		var logs bytes.Buffer
		var saved *store.Result
		q := testQueue{
			dispatchable: func(context.Context, store.Claim, time.Duration) (bool, bool, error) {
				return true, true, nil
			},
			finalize: func(_ context.Context, _ store.Claim, result store.Result) (bool, error) {
				saved = &result
				return false, errors.New(private)
			},
		}
		w := testWorker(t, DefaultConfig(), q, func(context.Context, store.Claim) (webhook.Response, error) {
			if lookupLost {
				return webhook.Response{}, store.ErrDispatchUnavailable
			}
			return webhook.Response{}, errors.New(private)
		}, &logs)
		w.process(t.Context(), store.Claim{Body: []byte(private)})
		if strings.Contains(logs.String(), private) {
			t.Fatal("dispatch exposed private data")
		}
		if lookupLost {
			if saved != nil {
				t.Fatal("unavailable snapshot should leave the lease for recovery")
			}
		} else if saved == nil || saved.Code != "transport_error" || saved.Outcome != "retryable" {
			t.Fatal("transport errors must be stored with a fixed code")
		}
	}
}
