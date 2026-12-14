-- name: CleanupClock :one
SELECT clock_timestamp()::timestamptz;

-- name: CleanupEligibleEvents :many
SELECT e.id
FROM events e
WHERE e.tenant_id = sqlc.arg(tenant_id)
  AND e.created_at < sqlc.arg(cutoff)::timestamptz
  AND NOT EXISTS (
      SELECT 1 FROM deliveries d
      WHERE d.tenant_id = e.tenant_id AND d.event_id = e.id
        AND (d.state NOT IN ('succeeded', 'dead', 'cancelled')
             OR d.terminal_at IS NULL OR d.terminal_at >= sqlc.arg(cutoff)::timestamptz)
  )
  AND NOT EXISTS (
      SELECT 1 FROM deliveries d
      JOIN delivery_attempts a ON a.tenant_id = d.tenant_id AND a.delivery_id = d.id
      WHERE d.tenant_id = e.tenant_id AND d.event_id = e.id
        AND (a.finished_at IS NULL OR a.finished_at >= sqlc.arg(cutoff)::timestamptz)
  )
  AND NOT EXISTS (
      SELECT 1 FROM deliveries d
      JOIN replay_requests r ON r.tenant_id = d.tenant_id
        AND (r.source_delivery_id = d.id OR r.new_delivery_id = d.id)
      WHERE d.tenant_id = e.tenant_id AND d.event_id = e.id
        AND r.created_at >= sqlc.arg(cutoff)::timestamptz
  )
ORDER BY e.created_at, e.id
LIMIT sqlc.arg(batch_size)::integer
FOR UPDATE OF e;

-- name: LockCleanupDeliveries :one
SELECT count(*) FROM (
    SELECT d.id FROM deliveries d
    WHERE d.tenant_id = sqlc.arg(tenant_id) AND d.event_id = ANY(sqlc.arg(event_ids)::uuid[])
    ORDER BY d.id
    FOR UPDATE OF d
) locked;

-- name: CleanupChildCounts :one
WITH selected AS MATERIALIZED (
    SELECT d.id FROM deliveries d
    WHERE d.tenant_id = sqlc.arg(tenant_id) AND d.event_id = ANY(sqlc.arg(event_ids)::uuid[])
)
SELECT (SELECT count(*) FROM delivery_attempts a
        WHERE a.tenant_id = sqlc.arg(tenant_id) AND a.delivery_id IN (SELECT id FROM selected)) AS attempts,
       (SELECT count(*) FROM replay_requests r WHERE r.tenant_id = sqlc.arg(tenant_id)
        AND (r.source_delivery_id IN (SELECT id FROM selected)
             OR r.new_delivery_id IN (SELECT id FROM selected))) AS replay_requests;

-- name: CleanupAdmissionBuckets :many
SELECT minute_start
FROM tenant_admission
WHERE tenant_id = sqlc.arg(tenant_id)
  AND minute_start < sqlc.arg(cutoff)::timestamptz - interval '1 minute'
ORDER BY minute_start
LIMIT sqlc.arg(batch_size)::integer;

-- name: DeleteCleanupReplayRequests :execrows
WITH selected AS MATERIALIZED (
    SELECT d.id FROM deliveries d
    WHERE d.tenant_id = sqlc.arg(tenant_id) AND d.event_id = ANY(sqlc.arg(event_ids)::uuid[])
)
DELETE FROM replay_requests r
WHERE r.tenant_id = sqlc.arg(tenant_id)
  AND (r.source_delivery_id IN (SELECT id FROM selected)
       OR r.new_delivery_id IN (SELECT id FROM selected));

-- name: DeleteCleanupAttempts :execrows
DELETE FROM delivery_attempts a
USING deliveries d
WHERE d.tenant_id = sqlc.arg(tenant_id) AND d.event_id = ANY(sqlc.arg(event_ids)::uuid[])
  AND a.tenant_id = d.tenant_id AND a.delivery_id = d.id;

-- name: DeleteCleanupDeliveries :execrows
DELETE FROM deliveries
WHERE tenant_id = sqlc.arg(tenant_id) AND event_id = ANY(sqlc.arg(event_ids)::uuid[])
  AND state IN ('succeeded', 'dead', 'cancelled')
  AND terminal_at < sqlc.arg(cutoff)::timestamptz;

-- name: DeleteCleanupEvents :execrows
DELETE FROM events
WHERE tenant_id = sqlc.arg(tenant_id) AND id = ANY(sqlc.arg(event_ids)::uuid[]);

-- name: DeleteCleanupAdmissionBuckets :execrows
DELETE FROM tenant_admission
WHERE tenant_id = sqlc.arg(tenant_id) AND minute_start = ANY(sqlc.arg(minute_starts)::timestamptz[]);
