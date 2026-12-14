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

const (
	maxEventsPerMinute  = 1000
	maxActiveDeliveries = 10000
)

// QuotaError identifies a tenant admission limit. RetryAfter is populated
// only when PostgreSQL knows when the fixed-minute allowance will reset.
type QuotaError struct {
	Code       string
	RetryAfter time.Duration
}

func (e *QuotaError) Error() string { return "tenant admission limit reached" }

// reserveAdmission must run after the tenant lock and idempotency lookup,
// in the transaction that inserts the new work. Rejection or a later write
// failure rolls back the provisional reservation along with any other writes.
func reserveAdmission(ctx context.Context, q *db.Queries, tenant pgtype.UUID, deliveries int64) error {
	clock, err := q.AdmissionClock(ctx)
	if err != nil {
		return fmt.Errorf("read admission clock: %w", err)
	}
	if _, err := q.ReserveAdmission(ctx, db.ReserveAdmissionParams{
		TenantID:    tenant,
		MinuteStart: clock.MinuteStart,
		RateLimit:   maxEventsPerMinute,
	}); errors.Is(err, pgx.ErrNoRows) {
		return &QuotaError{
			Code:       "event_rate_limit",
			RetryAfter: clock.MinuteStart.Time.Add(time.Minute).Sub(clock.CheckedAt.Time),
		}
	} else if err != nil {
		return fmt.Errorf("reserve admission: %w", err)
	}

	// A publish with no subscribers still uses the per-minute allowance.
	// It does not add to the active queue, which may already be over the
	// limit after an upgrade from a version with no queue cap.
	if deliveries == 0 {
		return nil
	}
	active, err := q.ActiveDeliveryCount(ctx, tenant)
	if err != nil {
		return fmt.Errorf("count active deliveries: %w", err)
	}
	if active+deliveries > maxActiveDeliveries {
		return &QuotaError{Code: "active_delivery_limit"}
	}
	return nil
}
