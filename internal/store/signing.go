package store

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/jackc/pgx/v5"

	"relay.local/relay/internal/store/db"
)

// ErrDispatchUnavailable means the claim is no longer eligible for dispatch.
var ErrDispatchUnavailable = errors.New("dispatch unavailable")

type SigningSnapshot struct {
	URL    string
	Secret Secret
}

// SigningSnapshot reads the current endpoint and encrypted secret in a single
// statement. A rotation or disable committed after the read can race with send.
func (s *Store) SigningSnapshot(ctx context.Context, c Claim, minRemaining time.Duration) (SigningSnapshot, error) {
	if minRemaining < 0 || minRemaining > 24*time.Hour {
		return SigningSnapshot{}, errors.New("invalid dispatch margin")
	}
	ctx, cancel := context.WithTimeout(ctx, s.timeout)
	defer cancel()
	row, err := s.queries.LoadSigningSnapshot(ctx, db.LoadSigningSnapshotParams{
		TenantID: c.TenantID, ID: c.ID, EventID: c.EventID, EndpointID: c.EndpointID,
		Token: c.Token, MinimumMs: (minRemaining + time.Millisecond - 1).Milliseconds(),
	})
	if errors.Is(err, pgx.ErrNoRows) {
		return SigningSnapshot{}, ErrDispatchUnavailable
	}
	if err != nil {
		return SigningSnapshot{}, fmt.Errorf("read signing snapshot: %w", err)
	}
	return SigningSnapshot{
		URL: row.Url,
		Secret: Secret{
			MasterKeyID: row.MasterKeyID, Version: row.SigningKeyVersion,
			Nonce: row.Nonce, Ciphertext: row.EncryptedSecret,
		},
	}, nil
}
