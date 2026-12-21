//go:build integration

package main

import (
	"context"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"
)

// Counters are cumulative. Differences between successive samples describe
// activity between observations, which can be wider than a single tick.
type benchIntervalSample struct {
	Host               *benchHostResources `json:"linux_host,omitempty"`
	ElapsedMS          int64               `json:"elapsed_ms"`
	WALBytes           int64               `json:"wal_bytes"`
	WALWrites          int64               `json:"wal_writes"`
	WALWriteMS         float64             `json:"wal_write_ms"`
	WALFsyncs          int64               `json:"wal_fsyncs"`
	WALFsyncMS         float64             `json:"wal_fsync_ms"`
	WorkerAcquires     int64               `json:"worker_acquires"`
	WorkerWaitAcquires int64               `json:"worker_wait_acquires"`
	WorkerWaitMS       float64             `json:"worker_wait_ms"`
	ClaimCalls         int64               `json:"claim_calls"`
	ClaimExecMS        float64             `json:"claim_exec_ms"`
	FinishCalls        int64               `json:"finish_calls"`
	ReceiverSuccesses  int                 `json:"receiver_successes"`
}

func sampleBenchInterval(ctx context.Context, db, workerPool *pgxpool.Pool, elapsed time.Duration) (benchIntervalSample, error) {
	pool := workerPool.Stat()
	sample := benchIntervalSample{
		Host:               sampleBenchHostResources(),
		ElapsedMS:          elapsed.Milliseconds(),
		WorkerAcquires:     pool.AcquireCount(),
		WorkerWaitAcquires: pool.EmptyAcquireCount(),
		WorkerWaitMS:       pool.EmptyAcquireWaitTime().Seconds() * 1000,
	}
	err := db.QueryRow(ctx, `SELECT wal_bytes::bigint,
		(SELECT coalesce(sum(writes), 0)::bigint FROM pg_stat_io WHERE object = 'wal'),
		(SELECT coalesce(sum(write_time), 0) FROM pg_stat_io WHERE object = 'wal'),
		(SELECT coalesce(sum(fsyncs), 0)::bigint FROM pg_stat_io WHERE object = 'wal'),
		(SELECT coalesce(sum(fsync_time), 0) FROM pg_stat_io WHERE object = 'wal'),
		stats.claim_calls, stats.claim_exec_ms, stats.finish_calls
	FROM pg_stat_wal CROSS JOIN (
		SELECT
			coalesce(sum(calls) FILTER (WHERE starts_with(sql_body, 'with due as materialized')), 0)::bigint AS claim_calls,
			coalesce(sum(total_exec_time) FILTER (WHERE starts_with(sql_body, 'with due as materialized')), 0) AS claim_exec_ms,
			coalesce(sum(calls) FILTER (WHERE starts_with(sql_body, 'with timing as materialized')
				OR starts_with(sql_body, 'with batch as materialized')), 0)::bigint AS finish_calls
		FROM (
			SELECT calls, total_exec_time,
				lower(ltrim(regexp_replace(ltrim(query), '^([[:blank:]]*--[^\n]*\n)+', ''))) AS sql_body
			FROM pg_stat_statements
			WHERE dbid = (SELECT oid FROM pg_database WHERE datname = current_database())
				AND userid = (SELECT oid FROM pg_roles WHERE rolname = 'relay_worker') AND toplevel
		) AS worker_statements
	) AS stats`).Scan(&sample.WALBytes, &sample.WALWrites, &sample.WALWriteMS, &sample.WALFsyncs, &sample.WALFsyncMS,
		&sample.ClaimCalls, &sample.ClaimExecMS, &sample.FinishCalls)
	return sample, err
}
