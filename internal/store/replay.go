package store

import (
	"context"
	"errors"
	"fmt"
	"math"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"

	"relay.local/relay/internal/store/db"
)

var ErrReplayConflict = errors.New("delivery cannot be replayed")

type ReplayAccepted struct {
	DeliveryID pgtype.UUID `json:"delivery_id"`
	EventID    pgtype.UUID `json:"event_id"`
	Generation int32       `json:"generation"`
}

func (s *Store) Replay(ctx context.Context, tenant, source pgtype.UUID, key string) (ReplayAccepted, error) {
	var result ReplayAccepted
	err := s.withTenant(ctx, tenant, func(ctx context.Context, q *db.Queries) error {
		// A committed receipt outlives the eligibility of the source and
		// never consumes a second admission, even after the new job finishes.
		prior, err := q.LookupReplay(ctx, db.LookupReplayParams{
			TenantID: tenant, SourceDeliveryID: source, IdempotencyKey: key,
		})
		if err == nil {
			result = ReplayAccepted{DeliveryID: prior.ID, EventID: prior.EventID, Generation: prior.Generation}
			return nil
		}
		if !errors.Is(err, pgx.ErrNoRows) {
			return fmt.Errorf("lookup replay: %w", err)
		}

		row, err := q.LockReplaySource(ctx, db.LockReplaySourceParams{TenantID: tenant, ID: source})
		if err != nil {
			return fmt.Errorf("lock replay source: %w", err)
		}
		if row.State != "dead" || !row.Latest || !row.Enabled || row.Generation == math.MaxInt32 {
			return ErrReplayConflict
		}
		if err := reserveAdmission(ctx, q, tenant, 1); err != nil {
			return err
		}

		generation := row.Generation + 1
		id, err := q.InsertReplayDelivery(ctx, db.InsertReplayDeliveryParams{
			TenantID: tenant, EventID: row.EventID, EndpointID: row.EndpointID, Generation: generation,
		})
		if err != nil {
			return fmt.Errorf("insert replay delivery: %w", err)
		}
		if err := q.RecordReplay(ctx, db.RecordReplayParams{
			TenantID: tenant, SourceDeliveryID: source, IdempotencyKey: key, NewDeliveryID: id,
		}); err != nil {
			return fmt.Errorf("record replay receipt: %w", err)
		}
		result = ReplayAccepted{DeliveryID: id, EventID: row.EventID, Generation: generation}
		return nil
	})
	if err != nil {
		return ReplayAccepted{}, err
	}
	return result, nil
}
