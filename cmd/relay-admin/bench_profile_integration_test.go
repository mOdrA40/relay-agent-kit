//go:build integration

package main

import (
	"context"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

type benchPGStatement struct {
	Role       string  `json:"role"`
	Name       string  `json:"statement"`
	Calls      int64   `json:"calls"`
	ExecMS     float64 `json:"total_exec_ms"`
	WALBytes   int64   `json:"wal_bytes"`
	BufferHits int64   `json:"shared_block_hits"`
	BlockReads int64   `json:"shared_blocks_read"`
}

type benchPGSnapshot struct {
	cpuSeconds *float64
	wal        map[string]float64
	tables     map[string]benchPGUpdates
	statements []benchPGStatement
}

type benchPGUpdates struct {
	Updates int64 `json:"updates"`
	HOT     int64 `json:"hot_updates"`
}

func snapshotBenchPG(ctx context.Context, db *pgxpool.Pool) (benchPGSnapshot, error) {
	var snapshot benchPGSnapshot
	// Metrics come from the disposable PostgreSQL instance's own cgroup.
	// A missing counter leaves CPU usage unset.
	err := db.QueryRow(ctx, `SELECT
		coalesce((regexp_match(pg_read_file('/sys/fs/cgroup/cpu.stat', 0, 4096, true),
		                      'usage_usec ([0-9]+)'))[1]::double precision / 1000000,
		         trim(pg_read_file('/sys/fs/cgroup/cpuacct/cpuacct.usage', 0, 64, true))::double precision / 1000000000),
		jsonb_build_object(
			'checkpoints', (SELECT num_done FROM pg_stat_checkpointer),
			'bytes', wal_bytes, 'records', wal_records, 'full_page_images', wal_fpi, 'buffers_full', wal_buffers_full,
			'writes', io.writes, 'write_ms', io.write_time, 'fsyncs', io.fsyncs, 'fsync_ms', io.fsync_time),
		(SELECT jsonb_object_agg(relname, jsonb_build_object('updates', n_tup_upd, 'hot_updates', n_tup_hot_upd))
		 FROM pg_stat_user_tables
		 WHERE schemaname = 'public' AND relname IN ('deliveries', 'delivery_attempts', 'tenant_admission'))
		FROM pg_stat_wal CROSS JOIN LATERAL (
			SELECT coalesce(sum(writes), 0) AS writes, coalesce(sum(write_time), 0) AS write_time,
			       coalesce(sum(fsyncs), 0) AS fsyncs, coalesce(sum(fsync_time), 0) AS fsync_time
			FROM pg_stat_io WHERE object = 'wal'
		) AS io`).Scan(&snapshot.cpuSeconds, &snapshot.wal, &snapshot.tables)
	if err != nil {
		return benchPGSnapshot{}, err
	}

	// Group only by fixed role and operation labels. Unknown statements
	// contribute to "other" without returning their SQL or query IDs.
	rows, err := db.Query(ctx, `
		WITH statements AS (
			SELECT r.rolname::text AS role, s.*,
			       lower(ltrim(regexp_replace(ltrim(s.query), '^([[:blank:]]*--[^\n]*\n)+', ''))) AS sql_body
			FROM pg_stat_statements s JOIN pg_roles r ON r.oid = s.userid
			WHERE s.dbid = (SELECT oid FROM pg_database WHERE datname = current_database())
			AND r.rolname IN ('relay_api', 'relay_worker') AND s.toplevel
		), labelled AS (
			SELECT *, CASE
				WHEN sql_body LIKE 'select tenant_id from api_keys %' THEN 'Authenticate'
				WHEN sql_body LIKE 'select id from tenants %' THEN 'LockTenant'
				WHEN sql_body LIKE 'select prior.id,%' THEN 'PreparePublish'
				WHEN starts_with(sql_body, 'with clock as materialized') THEN 'ReserveAdmission'
				WHEN starts_with(sql_body, 'with event as (') THEN 'InsertEventAndDeliveries'
				WHEN starts_with(sql_body, 'with due as materialized') THEN 'ClaimDueDeliveries'
				WHEN starts_with(sql_body, 'select e.enabled') THEN 'DispatchEnabled'
				WHEN starts_with(sql_body, 'select id from deliveries') THEN 'LockInFlight'
				WHEN starts_with(sql_body, 'with timing as materialized') THEN 'FinishDeliveryAndAttempt'
				WHEN starts_with(sql_body, 'with batch as materialized') THEN 'FinishSuccessfulDeliveries'
				WHEN starts_with(sql_body, 'select tenant_id, id, lease_token, attempt_count') THEN 'ExpiredInFlight'
				WHEN starts_with(sql_body, 'with unavailable as materialized') THEN 'SweepUnavailableDeliveries'
				WHEN starts_with(sql_body, 'select e.url, e.master_key_id') THEN 'LoadSigningSnapshot'
				WHEN sql_body = 'begin' OR starts_with(sql_body, 'begin ') THEN 'begin'
				WHEN sql_body IN ('commit', 'rollback') THEN sql_body
				ELSE 'other'
			END AS label
			FROM statements
		)
		SELECT role, label, sum(calls)::bigint, sum(total_exec_time), sum(wal_bytes)::bigint,
		       sum(shared_blks_hit)::bigint, sum(shared_blks_read)::bigint
		FROM labelled GROUP BY role, label ORDER BY role, label`)
	if err != nil {
		return benchPGSnapshot{}, err
	}
	snapshot.statements, err = pgx.CollectRows(rows, pgx.RowToStructByPos[benchPGStatement])
	return snapshot, err
}

func benchPGDelta(before, after benchPGSnapshot) map[string]any {
	prior := make(map[[2]string]benchPGStatement, len(before.statements))
	for _, statement := range before.statements {
		prior[[2]string{statement.Role, statement.Name}] = statement
	}
	statements := make([]benchPGStatement, 0, len(after.statements))
	for _, statement := range after.statements {
		base := prior[[2]string{statement.Role, statement.Name}]
		statement.Calls -= base.Calls
		if statement.Calls == 0 {
			continue
		}
		statement.ExecMS -= base.ExecMS
		statement.WALBytes -= base.WALBytes
		statement.BufferHits -= base.BufferHits
		statement.BlockReads -= base.BlockReads
		statements = append(statements, statement)
	}
	wal := make(map[string]float64, len(after.wal))
	for key, value := range after.wal {
		wal[key] = value - before.wal[key]
	}
	tables := make(map[string]benchPGUpdates, len(after.tables))
	for name, counts := range after.tables {
		base := before.tables[name]
		tables[name] = benchPGUpdates{Updates: counts.Updates - base.Updates, HOT: counts.HOT - base.HOT}
	}
	result := map[string]any{"wal": wal, "statements": statements, "tables": tables}
	if before.cpuSeconds != nil && after.cpuSeconds != nil {
		result["container_cpu_seconds"] = *after.cpuSeconds - *before.cpuSeconds
	}
	return result
}
