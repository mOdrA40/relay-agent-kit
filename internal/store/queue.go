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
	return s.claimDue(ctx, limit, lease, 0)
}

// ClaimSingleWorker is for one serial claim loop only. One reservation per
// statement means its next snapshot sees the previous reservation. Existing
// leases (including those awaiting reaping after a crash) consume capacity.
func (s *Store) ClaimSingleWorker(ctx context.Context, lease time.Duration, endpointCap int32) ([]Claim, error) {
	if endpointCap < 1 || endpointCap > 128 {
		return nil, errors.New("invalid endpoint capacity")
	}
	return s.claimDue(ctx, 1, lease, endpointCap)
}

func (s *Store) claimDue(ctx context.Context, limit int32, lease time.Duration, endpointCap int32) ([]Claim, error) {
	if limit < 1 || limit > maxQueueBatch || lease < time.Millisecond || lease > 24*time.Hour {
		return nil, errors.New("invalid claim batch or lease")
	}
	ctx, cancel := context.WithTimeout(ctx, s.timeout)
	defer cancel()
	// sqlc drains the result and checks the protocol error before returning,
	// including an error from the single statement's implicit commit.
	rows, err := s.queries.ClaimDueDeliveries(ctx, db.ClaimDueDeliveriesParams{
		BatchSize: limit, LeaseMs: lease.Milliseconds(), EndpointCap: endpointCap,
	})
	if err != nil {
		return nil, fmt.Errorf("claim due deliveries: %w", err)
	}
	claims := make([]Claim, 0, len(rows))
	for _, row := range rows {
		claims = append(claims, Claim{
			TenantID: row.TenantID, ID: row.ID, EventID: row.EventID, EndpointID: row.EndpointID,
			Token: row.LeaseToken, Attempt: row.AttemptCount, Body: row.Body,
		})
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

// FinalizeSuccesses commits a bounded group of 2xx results. Each stale lease
// returns false in input order. Missing attempt history aborts the entire group.
func (s *Store) FinalizeSuccesses(ctx context.Context, claims []Claim, statuses []int32) ([]bool, error) {
	n := len(claims)
	if n == 0 || n > 64 || len(statuses) != n {
		return nil, errors.New("invalid success batch size")
	}
	type deliveryKey struct{ tenant, id pgtype.UUID }
	positions := make(map[deliveryKey]int, n)
	params := db.FinishSuccessfulDeliveriesParams{
		TenantIds: make([]pgtype.UUID, n), DeliveryIds: make([]pgtype.UUID, n),
		Tokens: make([]pgtype.UUID, n), AttemptNumbers: make([]int32, n), Statuses: statuses,
	}
	for i, claim := range claims {
		if statuses[i] < 200 || statuses[i] >= 300 {
			return nil, errors.New("invalid success status")
		}
		key := deliveryKey{claim.TenantID, claim.ID}
		if _, exists := positions[key]; exists {
			return nil, errors.New("duplicate delivery in success batch")
		}
		positions[key] = i
		params.TenantIds[i] = claim.TenantID
		params.DeliveryIds[i] = claim.ID
		params.Tokens[i] = claim.Token
		params.AttemptNumbers[i] = claim.Attempt
	}

	ctx, cancel := context.WithTimeout(ctx, s.timeout)
	defer cancel()
	applied := make([]bool, n)
	err := pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		rows, err := s.queries.WithTx(tx).FinishSuccessfulDeliveries(ctx, params)
		if err != nil {
			return fmt.Errorf("finish successful deliveries: %w", err)
		}
		for _, row := range rows {
			if !row.AttemptUpdated {
				return errors.New("matching started attempt missing")
			}
			applied[positions[deliveryKey{row.TenantID, row.ID}]] = true
		}
		return nil
	})
	if err != nil {
		return nil, fmt.Errorf("finalize success batch: %w", err)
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
	updated, err := q.FinishDeliveryAndAttempt(ctx, db.FinishDeliveryAndAttemptParams{
		Outcome: result.Outcome, DelayMs: (result.Delay + time.Millisecond - 1).Milliseconds(), ErrorCode: code,
		TenantID: c.TenantID, ID: c.ID, Token: c.Token, AttemptNo: c.Attempt,
		HttpStatus: pgtype.Int4{Int32: result.HTTPStatus, Valid: result.HTTPStatus != 0},
	})
	if err != nil {
		return false, fmt.Errorf("finish delivery and attempt: %w", err)
	}
	if !updated.DeliveryUpdated {
		return false, nil
	}
	if !updated.AttemptUpdated {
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
