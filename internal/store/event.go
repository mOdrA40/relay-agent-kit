package store

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"

	"relay.local/relay/internal/store/db"
)

var ErrConflict = errors.New("different request for existing idempotency key")

type AcceptedEvent struct {
	EventID       pgtype.UUID `json:"event_id"`
	DeliveryCount int32       `json:"delivery_count"`
	Duplicate     bool        `json:"-"`
}

type Event struct {
	ID            pgtype.UUID `json:"id"`
	Type          string      `json:"type"`
	OccurredAt    time.Time   `json:"occurred_at"`
	CreatedAt     time.Time   `json:"created_at"`
	DeliveryCount int32       `json:"delivery_count"`
}

func envelope(typ string, accepted time.Time, data []byte) ([]byte, error) {
	// Keep arbitrary JSON numbers intact. Only the stored bytes are signed later.
	return json.Marshal(struct {
		Type      string          `json:"type"`
		Timestamp time.Time       `json:"timestamp"`
		Data      json.RawMessage `json:"data"`
	}{typ, accepted.UTC(), data})
}

// Publish takes the original request and its validated type and data object.
// The tenant lock serializes registration and disable with the recipient snapshot.
func (s *Store) Publish(ctx context.Context, tenant pgtype.UUID, key, typ string, raw, data []byte) (AcceptedEvent, error) {
	digest := sha256.Sum256(raw)
	var result AcceptedEvent
	err := s.withTenant(ctx, tenant, func(ctx context.Context, q *db.Queries) error {
		prepared, err := q.PreparePublish(ctx, db.PreparePublishParams{TenantID: tenant, IdempotencyKey: key, EventType: typ})
		if err != nil {
			return fmt.Errorf("prepare publish: %w", err)
		}
		if prepared.ID.Valid {
			if !bytes.Equal(prepared.RequestHash, digest[:]) {
				return ErrConflict
			}
			result = AcceptedEvent{EventID: prepared.ID, DeliveryCount: prepared.InitialDeliveryCount, Duplicate: true}
			return nil
		}
		count := int32(len(prepared.EndpointIds))
		if err := reserveAdmission(ctx, q, tenant, int64(count)); err != nil {
			return err
		}
		// PostgreSQL now() is fixed for this transaction, including all timestamp defaults.
		body, err := envelope(typ, prepared.AcceptedAt.Time, data)
		if err != nil {
			return fmt.Errorf("encode event: %w", err)
		}
		inserted, err := q.InsertEventAndDeliveries(ctx, db.InsertEventAndDeliveriesParams{
			TenantID: tenant, IdempotencyKey: key, RequestHash: digest[:], EventType: typ, Body: body, InitialDeliveryCount: count,
			EndpointIds: prepared.EndpointIds,
		})
		if err != nil {
			return fmt.Errorf("insert event and deliveries: %w", err)
		}
		if inserted.DeliveryCount != int64(count) {
			return errors.New("incomplete delivery fan-out")
		}
		result = AcceptedEvent{EventID: inserted.ID, DeliveryCount: count}
		return nil
	})
	// Even an ambiguous COMMIT must not return the tentative event ID as accepted.
	if err != nil {
		return AcceptedEvent{}, err
	}
	return result, nil
}

func (s *Store) GetEvent(ctx context.Context, tenant, id pgtype.UUID) (Event, error) {
	ctx, cancel := context.WithTimeout(ctx, s.timeout)
	defer cancel()
	row, err := s.queries.GetEvent(ctx, db.GetEventParams{TenantID: tenant, ID: id})
	if errors.Is(err, pgx.ErrNoRows) {
		return Event{}, ErrNotFound
	}
	if err != nil {
		return Event{}, fmt.Errorf("get event: %w", err)
	}
	return Event{ID: row.ID, Type: row.EventType, OccurredAt: row.OccurredAt.Time.UTC(), CreatedAt: row.CreatedAt.Time.UTC(), DeliveryCount: row.InitialDeliveryCount}, nil
}
