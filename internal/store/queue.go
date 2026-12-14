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

type Claim struct {
	TenantID, ID, EventID, EndpointID, Token pgtype.UUID
	Attempt                                  int32
	Body                                     []byte
}

type Result struct {
	Outcome    string
	Code       string
	HTTPStatus int32
	Delay      time.Duration
}

const maxQueueBatch = 100

// Claim returns reserved attempts only after their transaction commits.
// Disabled destinations encountered in the due batch are cancelled in place.
func (s *Store) Claim(ctx context.Context, limit int32, lease time.Duration) ([]Claim, error) {
	if limit < 1 || limit > maxQueueBatch || lease < time.Millisecond || lease > 24*time.Hour {
		return nil, errors.New("invalid claim batch or lease")
	}
	ctx, cancel := context.WithTimeout(ctx, s.timeout)
	defer cancel()
	var claims []Claim
	err := pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		q := s.queries.WithTx(tx)
		rows, err := q.DueDeliveries(ctx, limit)
		if err != nil {
			return fmt.Errorf("lock due deliveries: %w", err)
		}
		claims = make([]Claim, 0, len(rows))
		for _, row := range rows {
			if !row.Enabled {
				if _, err := q.CancelQueuedDelivery(ctx, db.CancelQueuedDeliveryParams{
					TenantID: row.TenantID, ID: row.ID,
				}); err != nil {
					return fmt.Errorf("cancel queued delivery: %w", err)
				}
				continue
			}
			reserved, err := q.ReserveDelivery(ctx, db.ReserveDeliveryParams{
				TenantID: row.TenantID, ID: row.ID, LeaseMs: lease.Milliseconds(),
			})
			if errors.Is(err, pgx.ErrNoRows) {
				// The lifetime can expire between selecting and reserving the row.
				continue
			}
			if err != nil {
				return fmt.Errorf("reserve delivery: %w", err)
			}
			if err := q.BeginDeliveryAttempt(ctx, db.BeginDeliveryAttemptParams{
				TenantID: row.TenantID, DeliveryID: row.ID, AttemptNo: reserved.AttemptCount, LeaseToken: reserved.LeaseToken,
			}); err != nil {
				return fmt.Errorf("insert started attempt: %w", err)
			}
			body, err := q.DeliveryBody(ctx, db.DeliveryBodyParams{TenantID: row.TenantID, ID: row.EventID})
			if err != nil {
				return fmt.Errorf("read delivery body: %w", err)
			}
			claims = append(claims, Claim{
				TenantID: row.TenantID, ID: row.ID, EventID: row.EventID, EndpointID: row.EndpointID,
				Token: reserved.LeaseToken, Attempt: reserved.AttemptCount, Body: body,
			})
		}
		return nil
	})
	if err != nil {
		return nil, fmt.Errorf("claim transaction: %w", err)
	}
	return claims, nil
}

// Dispatchable checks the current lease and destination immediately before use.
// A disable or process pause can still race with a subsequent send.
func (s *Store) Dispatchable(ctx context.Context, c Claim, minRemaining time.Duration) (enabled bool, valid bool, err error) {
	if minRemaining < 0 || minRemaining > 24*time.Hour {
		return false, false, errors.New("invalid dispatch margin")
	}
	ctx, cancel := context.WithTimeout(ctx, s.timeout)
	defer cancel()
	enabled, err = s.queries.DispatchEnabled(ctx, db.DispatchEnabledParams{
		TenantID: c.TenantID, ID: c.ID, Token: c.Token,
		MinimumMs: (minRemaining + time.Millisecond - 1).Milliseconds(),
	})
	if errors.Is(err, pgx.ErrNoRows) {
		return false, false, nil
	}
	if err != nil {
		return false, false, fmt.Errorf("check dispatch eligibility: %w", err)
	}
	return enabled, true, nil
}

func (s *Store) Finalize(ctx context.Context, c Claim, result Result) (bool, error) {
	switch result.Outcome {
	case "success", "retryable", "permanent", "cancelled":
	default:
		return false, errors.New("invalid attempt outcome")
	}
	if !validResult(result) {
		return false, errors.New("invalid attempt metadata")
	}
	ctx, cancel := context.WithTimeout(ctx, s.timeout)
	defer cancel()
	var applied bool
	err := pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		q := s.queries.WithTx(tx)
		// Check DB time only after obtaining the row lock, so a wait cannot
		// allow a lease that expired in the meantime to finalize.
		_, err := q.LockInFlight(ctx, db.LockInFlightParams{TenantID: c.TenantID, ID: c.ID, Token: c.Token})
		if errors.Is(err, pgx.ErrNoRows) {
			return nil
		}
		if err != nil {
			return fmt.Errorf("lock delivery for finalize: %w", err)
		}
		applied, err = finishAttempt(ctx, q, c, result)
		return err
	})
	if err != nil {
		return false, fmt.Errorf("finalize transaction: %w", err)
	}
	return applied, nil
}

func validResult(result Result) bool {
	if result.Delay < 0 || result.Delay > 24*time.Hour || len(result.Code) > 64 ||
		(result.HTTPStatus != 0 && (result.HTTPStatus < 100 || result.HTTPStatus > 599)) {
		return false
	}
	for i := range len(result.Code) {
		c := result.Code[i]
		if c != '_' && (c < 'a' || c > 'z') && (c < '0' || c > '9') {
			return false
		}
	}
	return true
}

// finishAttempt is called under the delivery row lock before touching the attempt.
func finishAttempt(ctx context.Context, q *db.Queries, c Claim, result Result) (bool, error) {
	code := pgtype.Text{String: result.Code, Valid: result.Code != ""}
	n, err := q.FinishDelivery(ctx, db.FinishDeliveryParams{
		Outcome: result.Outcome, DelayMs: (result.Delay + time.Millisecond - 1).Milliseconds(), ErrorCode: code,
		TenantID: c.TenantID, ID: c.ID, Token: c.Token,
	})
	if err != nil {
		return false, fmt.Errorf("transition delivery: %w", err)
	}
	if n == 0 {
		return false, nil
	}
	n, err = q.FinishDeliveryAttempt(ctx, db.FinishDeliveryAttemptParams{
		TenantID: c.TenantID, DeliveryID: c.ID, Token: c.Token, AttemptNo: c.Attempt, Outcome: result.Outcome,
		ErrorCode: code, HttpStatus: pgtype.Int4{Int32: result.HTTPStatus, Valid: result.HTTPStatus != 0},
	})
	if err != nil {
		return false, fmt.Errorf("finish attempt history: %w", err)
	}
	if n != 1 {
		return false, errors.New("matching started attempt missing")
	}
	return true, nil
}

// Reap handles at most limit rows of each kind, preserving the attempt budget
// charged at claim. The callback computes retry delay without blocking.
func (s *Store) Reap(ctx context.Context, limit int32, retry func(attempt int32) time.Duration) (int, error) {
	if limit < 1 || limit > maxQueueBatch || retry == nil {
		return 0, errors.New("invalid reaper batch or retry function")
	}
	ctx, cancel := context.WithTimeout(ctx, s.timeout)
	defer cancel()
	var total int
	err := pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		q := s.queries.WithTx(tx)
		rows, err := q.ExpiredInFlight(ctx, limit)
		if err != nil {
			return fmt.Errorf("lock expired leases: %w", err)
		}
		for _, row := range rows {
			result := Result{Outcome: "ambiguous", Code: "lease_expired", Delay: retry(row.AttemptCount)}
			if !validResult(result) {
				return errors.New("invalid reaper delay")
			}
			c := Claim{TenantID: row.TenantID, ID: row.ID, Token: row.LeaseToken, Attempt: row.AttemptCount}
			applied, err := finishAttempt(ctx, q, c, result)
			if err != nil {
				return err
			}
			if applied {
				total++
			}
		}
		n, err := q.SweepUnavailableDeliveries(ctx, limit)
		if err != nil {
			return fmt.Errorf("sweep queued deliveries: %w", err)
		}
		total += int(n)
		return nil
	})
	if err != nil {
		return 0, fmt.Errorf("reap transaction: %w", err)
	}
	return total, nil
}
