//go:build integration

package main

import (
	"context"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"
)

const (
	benchClaimWaitInterval = 100 * time.Millisecond
	benchClaimWaitWidth    = 5 * time.Second
)

type benchClaimWaitProfile struct {
	IntervalMS int64                  `json:"poll_interval_ms"`
	BucketMS   int64                  `json:"bucket_ms"`
	Buckets    []benchClaimWaitBucket `json:"buckets"`
}

type benchClaimWaitBucket struct {
	StartMS            int64          `json:"start_ms"`
	Samples            int            `json:"samples"`
	SampleErrors       int            `json:"sample_errors"`
	ActiveClaimSamples int            `json:"active_claim_samples"`
	ClaimObservations  int            `json:"claim_observations"`
	WaitObservations   map[string]int `json:"wait_observations"`
	MaxSeenLockWaitMS  float64        `json:"max_seen_lock_wait_ms,omitempty"`
}

type benchClaimWaitObservation struct {
	Kind     string
	Event    string
	WaitedMS float64
}

// Samples measure the occupancy of active claim statements at polling
// instants. Observed lock wait age is a lower bound on the duration of an
// unfinished wait. Short waits can fall entirely between samples.
func sampleBenchClaimWaits(ctx context.Context, db *pgxpool.Pool, clock time.Time) benchClaimWaitProfile {
	profile := benchClaimWaitProfile{
		IntervalMS: benchClaimWaitInterval.Milliseconds(),
		BucketMS:   benchClaimWaitWidth.Milliseconds(),
	}
	ticker := time.NewTicker(benchClaimWaitInterval)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return profile
		case <-ticker.C:
			elapsed := time.Since(clock)
			poll, cancel := context.WithTimeout(ctx, 80*time.Millisecond)
			observed, err := readBenchClaimWaits(poll, db)
			cancel()
			if ctx.Err() != nil {
				return profile
			}
			profile.record(elapsed, observed, err != nil)
		}
	}
}

func readBenchClaimWaits(ctx context.Context, db *pgxpool.Pool) ([]benchClaimWaitObservation, error) {
	rows, err := db.Query(ctx, `SELECT coalesce(a.wait_event_type, ''),
		coalesce(a.wait_event, ''),
		CASE WHEN a.wait_event_type = 'Lock' THEN coalesce((
			SELECT max(extract(epoch FROM (clock_timestamp() - l.waitstart)) * 1000)
			FROM pg_locks l WHERE l.pid = a.pid AND NOT l.granted
		), 0)::double precision ELSE 0 END
	FROM pg_stat_activity a
	WHERE a.datname = current_database() AND a.usename = 'relay_worker' AND a.state = 'active'
	  AND (starts_with(a.query, '-- name: ClaimDueDeliveries :many')
	       OR starts_with(lower(ltrim(a.query)), 'with due as materialized'))`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var observed []benchClaimWaitObservation
	for rows.Next() {
		var row benchClaimWaitObservation
		if err := rows.Scan(&row.Kind, &row.Event, &row.WaitedMS); err != nil {
			return nil, err
		}
		observed = append(observed, row)
	}
	return observed, rows.Err()
}

func (p *benchClaimWaitProfile) record(elapsed time.Duration, observed []benchClaimWaitObservation, failed bool) {
	start := elapsed.Truncate(benchClaimWaitWidth).Milliseconds()
	if len(p.Buckets) == 0 || p.Buckets[len(p.Buckets)-1].StartMS != start {
		p.Buckets = append(p.Buckets, benchClaimWaitBucket{StartMS: start, WaitObservations: make(map[string]int)})
	}
	bucket := &p.Buckets[len(p.Buckets)-1]
	if failed {
		bucket.SampleErrors++
		return
	}
	bucket.Samples++
	if len(observed) > 0 {
		bucket.ActiveClaimSamples++
	}
	for _, row := range observed {
		bucket.ClaimObservations++
		key := "none"
		if row.Kind != "" {
			key = row.Kind + "/" + row.Event
		}
		bucket.WaitObservations[key]++
		if row.Kind == "Lock" {
			bucket.MaxSeenLockWaitMS = max(bucket.MaxSeenLockWaitMS, row.WaitedMS)
		}
	}
}

func TestBenchClaimWaitBuckets(t *testing.T) {
	var profile benchClaimWaitProfile
	profile.record(0, nil, false)
	profile.record(time.Second, []benchClaimWaitObservation{
		{Kind: "Lock", Event: "relation", WaitedMS: 22.5},
		{Kind: "LWLock", Event: "WALWrite"},
		{Kind: "IO", Event: "WalSync"},
		{Kind: "Client", Event: "ClientWrite"},
		{},
	}, false)
	profile.record(2*time.Second, nil, true)
	profile.record(5*time.Second, nil, false)
	if len(profile.Buckets) != 2 {
		t.Fatalf("expected two buckets, got %d", len(profile.Buckets))
	}
	first, next := profile.Buckets[0], profile.Buckets[1]
	if first.Samples != 2 || first.ActiveClaimSamples != 1 || first.ClaimObservations != 5 ||
		first.SampleErrors != 1 || first.MaxSeenLockWaitMS != 22.5 || len(first.WaitObservations) != 5 {
		t.Fatalf("unexpected first bucket %+v", first)
	}
	for _, key := range []string{"Lock/relation", "LWLock/WALWrite", "IO/WalSync", "Client/ClientWrite", "none"} {
		if first.WaitObservations[key] != 1 {
			t.Errorf("unexpected count for %s", key)
		}
	}
	if next.StartMS != 5000 || next.Samples != 1 || next.ClaimObservations != 0 {
		t.Fatalf("unexpected second bucket %+v", next)
	}
}
