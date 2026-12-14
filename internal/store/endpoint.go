package store

import (
	"context"
	"errors"
	"fmt"
	"math"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"

	"relay.local/relay/internal/store/db"
)

type Endpoint struct {
	ID         pgtype.UUID
	URL        string
	EventTypes []string
	Enabled    bool
	CreatedAt  time.Time
}

type Secret struct {
	MasterKeyID       string
	Version           int32
	Nonce, Ciphertext []byte
}

type Cursor struct {
	CreatedAt time.Time
	ID        pgtype.UUID
}

func (s *Store) CreateEndpoint(ctx context.Context, tenant pgtype.UUID, ep Endpoint, secret Secret) (Endpoint, error) {
	if len(ep.EventTypes) < 1 || len(ep.EventTypes) > 50 || secret.Version != 1 {
		return Endpoint{}, errors.New("invalid subscriptions or initial key version")
	}
	err := s.withTenant(ctx, tenant, func(ctx context.Context, q *db.Queries) error {
		n, err := q.CountEnabledEndpoints(ctx, tenant)
		if err != nil {
			return fmt.Errorf("count enabled endpoints: %w", err)
		}
		if n >= 100 {
			return ErrLimit
		}
		created, err := q.CreateEndpoint(ctx, db.CreateEndpointParams{
			TenantID: tenant, ID: ep.ID, Url: ep.URL, SigningKeyVersion: secret.Version,
			MasterKeyID: secret.MasterKeyID, EncryptedSecret: secret.Ciphertext, Nonce: secret.Nonce,
		})
		if err != nil {
			return fmt.Errorf("insert endpoint: %w", err)
		}
		err = q.Subscribe(ctx, db.SubscribeParams{TenantID: tenant, EndpointID: ep.ID, EventTypes: ep.EventTypes})
		if err != nil {
			return fmt.Errorf("subscribe endpoint: %w", err)
		}
		ep.CreatedAt = created.Time.UTC()
		ep.Enabled = true
		return nil
	})
	if err != nil {
		return Endpoint{}, err
	}
	return ep, nil
}

func (s *Store) GetEndpoint(ctx context.Context, tenant, id pgtype.UUID) (Endpoint, error) {
	ctx, cancel := context.WithTimeout(ctx, s.timeout)
	defer cancel()
	row, err := s.queries.GetEndpoint(ctx, db.GetEndpointParams{TenantID: tenant, ID: id})
	if errors.Is(err, pgx.ErrNoRows) {
		return Endpoint{}, ErrNotFound
	}
	if err != nil {
		return Endpoint{}, fmt.Errorf("get endpoint: %w", err)
	}
	return endpoint(row), nil
}

func endpoint(row db.GetEndpointRow) Endpoint {
	return Endpoint{ID: row.ID, URL: row.Url, Enabled: row.Enabled, CreatedAt: row.CreatedAt.Time.UTC(), EventTypes: row.EventTypes}
}

func (s *Store) ListEndpoints(ctx context.Context, tenant pgtype.UUID, before *Cursor, limit int32) ([]Endpoint, error) {
	if limit < 1 || limit > 101 {
		return nil, errors.New("invalid page size")
	}
	params := db.ListEndpointsParams{TenantID: tenant, PageSize: limit}
	if before != nil {
		params.BeforeTime = pgtype.Timestamptz{Time: before.CreatedAt, Valid: true}
		params.BeforeID = before.ID
	}
	ctx, cancel := context.WithTimeout(ctx, s.timeout)
	defer cancel()
	rows, err := s.queries.ListEndpoints(ctx, params)
	if err != nil {
		return nil, fmt.Errorf("list endpoints: %w", err)
	}
	items := make([]Endpoint, len(rows))
	for i, row := range rows {
		items[i] = endpoint(db.GetEndpointRow(row))
	}
	return items, nil
}

func (s *Store) DisableEndpoint(ctx context.Context, tenant, id pgtype.UUID) error {
	return s.withTenant(ctx, tenant, func(ctx context.Context, q *db.Queries) error {
		n, err := q.DisableEndpoint(ctx, db.DisableEndpointParams{TenantID: tenant, ID: id})
		if err != nil {
			return fmt.Errorf("disable endpoint: %w", err)
		}
		if n == 0 {
			return ErrNotFound
		}
		return nil
	})
}

// makeSecret performs local encryption only. Never expose its plaintext until commit.
func (s *Store) RotateSecret(ctx context.Context, tenant, id pgtype.UUID, makeSecret func(version int32) Secret) error {
	return s.withTenant(ctx, tenant, func(ctx context.Context, q *db.Queries) error {
		version, err := q.LockSigningVersion(ctx, db.LockSigningVersionParams{TenantID: tenant, ID: id})
		if err != nil {
			return fmt.Errorf("lock signing version: %w", err)
		}
		if version == math.MaxInt32 {
			return errors.New("signing version exhausted")
		}
		secret := makeSecret(version + 1)
		if secret.Version != version+1 {
			return errors.New("invalid rotated signing version")
		}
		err = q.RotateSecret(ctx, db.RotateSecretParams{
			TenantID: tenant, ID: id, SigningKeyVersion: secret.Version,
			MasterKeyID: secret.MasterKeyID, EncryptedSecret: secret.Ciphertext, Nonce: secret.Nonce,
		})
		if err != nil {
			return fmt.Errorf("rotate signing secret: %w", err)
		}
		return nil
	})
}
