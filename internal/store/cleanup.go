package store

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/jackc/pgx/v5/pgtype"

	"relay.local/relay/internal/store/db"
)

const (
	MinCleanupRetention = 7 * 24 * time.Hour
	MaxCleanupBatch     = 100
)

// CleanupResult reports aggregate row counts for this tenant and batch.
type CleanupResult struct {
	Mode             string `json:"mode"`
	Events           int64  `json:"events"`
	Deliveries       int64  `json:"deliveries"`
	Attempts         int64  `json:"attempts"`
	ReplayRequests   int64  `json:"replay_requests"`
	AdmissionBuckets int64  `json:"admission_buckets"`
}

// Cleanup processes at most batch whole event histories and batch expired
// admission buckets. A dry run takes the same locks but writes nothing.
func (s *Store) Cleanup(ctx context.Context, tenant pgtype.UUID, retention time.Duration, batch int32, apply bool) (CleanupResult, error) {
	if !tenant.Valid || retention < MinCleanupRetention || batch < 1 || batch > MaxCleanupBatch {
		return CleanupResult{}, errors.New("invalid cleanup settings")
	}
	result := CleanupResult{Mode: "dry-run"}
	if apply {
		result.Mode = "apply"
	}
	err := s.withTenant(ctx, tenant, func(ctx context.Context, q *db.Queries) error {
		// Read the clock after obtaining the tenant lock, even if it took
		// time to acquire. Round down through PostgreSQL's microsecond precision.
		now, err := q.CleanupClock(ctx)
		if err != nil {
			return fmt.Errorf("read cleanup clock: %w", err)
		}
		cutoff := pgtype.Timestamptz{Time: now.Time.Add(-retention).Truncate(time.Microsecond), Valid: true}
		eventIDs, err := q.CleanupEligibleEvents(ctx, db.CleanupEligibleEventsParams{TenantID: tenant, Cutoff: cutoff, BatchSize: batch})
		if err != nil {
			return fmt.Errorf("select cleanup events: %w", err)
		}
		result.Events = int64(len(eventIDs))
		if len(eventIDs) > 0 {
			n, err := q.LockCleanupDeliveries(ctx, db.LockCleanupDeliveriesParams{TenantID: tenant, EventIds: eventIDs})
			if err != nil {
				return fmt.Errorf("lock cleanup deliveries: %w", err)
			}
			result.Deliveries = n
			if apply {
				if err := deleteCleanupEvents(ctx, q, tenant, eventIDs, cutoff, &result); err != nil {
					return err
				}
			} else {
				counts, err := q.CleanupChildCounts(ctx, db.CleanupChildCountsParams{TenantID: tenant, EventIds: eventIDs})
				if err != nil {
					return fmt.Errorf("count cleanup children: %w", err)
				}
				result.Attempts = counts.Attempts
				result.ReplayRequests = counts.ReplayRequests
			}
		}
		buckets, err := q.CleanupAdmissionBuckets(ctx, db.CleanupAdmissionBucketsParams{TenantID: tenant, Cutoff: cutoff, BatchSize: batch})
		if err != nil {
			return fmt.Errorf("select cleanup admission buckets: %w", err)
		}
		result.AdmissionBuckets = int64(len(buckets))
		if apply && len(buckets) > 0 {
			n, err := q.DeleteCleanupAdmissionBuckets(ctx, db.DeleteCleanupAdmissionBucketsParams{TenantID: tenant, MinuteStarts: buckets})
			if err != nil {
				return fmt.Errorf("delete cleanup admission buckets: %w", err)
			}
			if n != result.AdmissionBuckets {
				return errors.New("cleanup admission bucket count changed")
			}
		}
		return nil
	})
	if err != nil {
		return CleanupResult{}, err
	}
	return result, nil
}

func deleteCleanupEvents(ctx context.Context, q *db.Queries, tenant pgtype.UUID, eventIDs []pgtype.UUID, cutoff pgtype.Timestamptz, result *CleanupResult) error {
	replays, err := q.DeleteCleanupReplayRequests(ctx, db.DeleteCleanupReplayRequestsParams{TenantID: tenant, EventIds: eventIDs})
	if err != nil {
		return fmt.Errorf("delete cleanup replay requests: %w", err)
	}
	attempts, err := q.DeleteCleanupAttempts(ctx, db.DeleteCleanupAttemptsParams{TenantID: tenant, EventIds: eventIDs})
	if err != nil {
		return fmt.Errorf("delete cleanup attempts: %w", err)
	}
	deliveries, err := q.DeleteCleanupDeliveries(ctx, db.DeleteCleanupDeliveriesParams{TenantID: tenant, EventIds: eventIDs, Cutoff: cutoff})
	if err != nil {
		return fmt.Errorf("delete cleanup deliveries: %w", err)
	}
	if deliveries != result.Deliveries {
		return errors.New("cleanup delivery eligibility changed")
	}
	events, err := q.DeleteCleanupEvents(ctx, db.DeleteCleanupEventsParams{TenantID: tenant, EventIds: eventIDs})
	if err != nil {
		return fmt.Errorf("delete cleanup events: %w", err)
	}
	if events != result.Events {
		return errors.New("cleanup event count changed")
	}
	result.ReplayRequests = replays
	result.Attempts = attempts
	return nil
}
