package store

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"

	"relay.local/relay/internal/store/db"
)

type Delivery struct {
	ID            pgtype.UUID `json:"id"`
	EventID       pgtype.UUID `json:"event_id"`
	EndpointID    pgtype.UUID `json:"endpoint_id"`
	Generation    int32       `json:"generation"`
	State         string      `json:"state"`
	AttemptCount  int32       `json:"attempt_count"`
	MaxAttempts   int32       `json:"max_attempts"`
	NextAttemptAt *time.Time  `json:"next_attempt_at"`
	LastErrorCode *string     `json:"last_error_code"`
	CreatedAt     time.Time   `json:"created_at"`
	UpdatedAt     time.Time   `json:"updated_at"`
}

type Attempt struct {
	ID         pgtype.UUID `json:"id"`
	AttemptNo  int32       `json:"attempt_no"`
	StartedAt  time.Time   `json:"started_at"`
	FinishedAt *time.Time  `json:"finished_at"`
	Outcome    string      `json:"outcome"`
	HTTPStatus *int32      `json:"http_status"`
	ErrorCode  *string     `json:"error_code"`
	DurationMS *int32      `json:"duration_ms"`
}

func delivery(row db.GetDeliveryRow) Delivery {
	d := Delivery{ID: row.ID, EventID: row.EventID, EndpointID: row.EndpointID,
		Generation: row.Generation, State: row.State, AttemptCount: row.AttemptCount, MaxAttempts: row.MaxAttempts,
		CreatedAt: row.CreatedAt.Time.UTC(), UpdatedAt: row.UpdatedAt.Time.UTC()}
	if row.NextAttemptAt.Valid {
		next := row.NextAttemptAt.Time.UTC()
		d.NextAttemptAt = &next
	}
	if row.LastErrorCode.Valid {
		d.LastErrorCode = &row.LastErrorCode.String
	}
	return d
}

func (s *Store) GetDelivery(ctx context.Context, tenant, id pgtype.UUID) (Delivery, error) {
	ctx, cancel := context.WithTimeout(ctx, s.timeout)
	defer cancel()
	row, err := s.queries.GetDelivery(ctx, db.GetDeliveryParams{TenantID: tenant, ID: id})
	if errors.Is(err, pgx.ErrNoRows) {
		return Delivery{}, ErrNotFound
	}
	if err != nil {
		return Delivery{}, fmt.Errorf("get delivery: %w", err)
	}
	return delivery(row), nil
}

func (s *Store) ListDeliveries(ctx context.Context, tenant pgtype.UUID, state string, eventID pgtype.UUID, before *Cursor, limit int32) ([]Delivery, error) {
	if limit < 1 || limit > 101 {
		return nil, errors.New("invalid page size")
	}
	params := db.ListDeliveriesParams{TenantID: tenant, State: state, EventID: eventID, PageSize: limit}
	if before != nil {
		params.BeforeTime = pgtype.Timestamptz{Time: before.CreatedAt, Valid: true}
		params.BeforeID = before.ID
	}
	ctx, cancel := context.WithTimeout(ctx, s.timeout)
	defer cancel()
	rows, err := s.queries.ListDeliveries(ctx, params)
	if err != nil {
		return nil, fmt.Errorf("list deliveries: %w", err)
	}
	items := make([]Delivery, len(rows))
	for i, row := range rows {
		items[i] = delivery(db.GetDeliveryRow(row))
	}
	return items, nil
}

func attempt(row db.ListAttemptsRow) Attempt {
	a := Attempt{ID: row.ID, AttemptNo: row.AttemptNo, StartedAt: row.StartedAt.Time.UTC(), Outcome: row.Outcome}
	if row.FinishedAt.Valid {
		finished := row.FinishedAt.Time.UTC()
		a.FinishedAt = &finished
	}
	if row.HttpStatus.Valid {
		a.HTTPStatus = &row.HttpStatus.Int32
	}
	if row.ErrorCode.Valid {
		a.ErrorCode = &row.ErrorCode.String
	}
	if row.DurationMs.Valid {
		a.DurationMS = &row.DurationMs.Int32
	}
	return a
}

func (s *Store) ListAttempts(ctx context.Context, tenant, deliveryID pgtype.UUID, before, limit int32) ([]Attempt, error) {
	if limit < 1 || limit > 101 || before < 0 {
		return nil, errors.New("invalid attempt page")
	}
	ctx, cancel := context.WithTimeout(ctx, s.timeout)
	defer cancel()
	// An empty page is valid only if the caller owns the parent delivery.
	if _, err := s.GetDelivery(ctx, tenant, deliveryID); err != nil {
		return nil, err
	}
	rows, err := s.queries.ListAttempts(ctx, db.ListAttemptsParams{TenantID: tenant, DeliveryID: deliveryID, BeforeNo: before, PageSize: limit})
	if err != nil {
		return nil, fmt.Errorf("list attempts: %w", err)
	}
	items := make([]Attempt, len(rows))
	for i, row := range rows {
		items[i] = attempt(row)
	}
	return items, nil
}
