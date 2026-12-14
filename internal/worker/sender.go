package worker

import (
	"context"
	"errors"
	"time"

	"github.com/jackc/pgx/v5/pgtype"

	"relay.local/relay/internal/store"
	"relay.local/relay/internal/webhook"
)

type snapshotReader interface {
	SigningSnapshot(context.Context, store.Claim, time.Duration) (store.SigningSnapshot, error)
}

type signedSender interface {
	Send(context.Context, string, string, []byte, []byte) (webhook.Response, error)
}

type signingVault interface {
	KeyID() string
	Open(tenant, endpoint pgtype.UUID, version int32, nonce, ciphertext []byte) ([]byte, error)
}

var errSigningKey = errors.New("signing key unavailable")

// NewSignedTransport loads all signing metadata in one snapshot immediately
// before sending. A rotation after this read can leave an attempt on the old key.
func NewSignedTransport(read snapshotReader, vault signingVault, sender signedSender, cfg Config) Transport {
	margin := cfg.SendTimeout + cfg.DBTimeout + leaseMargin
	return TransportFunc(func(ctx context.Context, claim store.Claim) (webhook.Response, error) {
		snapshot, err := read.SigningSnapshot(ctx, claim, margin)
		if err != nil {
			return webhook.Response{}, err
		}
		secret := snapshot.Secret
		if secret.MasterKeyID != vault.KeyID() {
			return webhook.Response{}, errSigningKey
		}
		plain, err := vault.Open(claim.TenantID, claim.EndpointID, secret.Version, secret.Nonce, secret.Ciphertext)
		if err != nil {
			return webhook.Response{}, errSigningKey
		}
		defer clear(plain)
		return sender.Send(ctx, snapshot.URL, claim.EventID.String(), claim.Body, plain)
	})
}
