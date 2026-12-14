-- name: GetDelivery :one
SELECT id, event_id, endpoint_id, generation, state, attempt_count, max_attempts,
       next_attempt_at, last_error_code, created_at, updated_at
FROM deliveries WHERE tenant_id = $1 AND id = $2;

-- name: ListDeliveries :many
SELECT id, event_id, endpoint_id, generation, state, attempt_count, max_attempts,
       next_attempt_at, last_error_code, created_at, updated_at
FROM deliveries
WHERE tenant_id = sqlc.arg(tenant_id)
  AND (sqlc.narg(event_id)::uuid IS NULL OR event_id = sqlc.narg(event_id))
  AND (sqlc.arg(state)::text = '' OR state = sqlc.arg(state))
  AND (sqlc.narg(before_time)::timestamptz IS NULL
       OR (created_at, id) < (sqlc.narg(before_time)::timestamptz, sqlc.narg(before_id)::uuid))
ORDER BY created_at DESC, id DESC
LIMIT sqlc.arg(page_size)::integer;

-- name: ListAttempts :many
SELECT id, attempt_no, started_at, finished_at, outcome, http_status, error_code, duration_ms
FROM delivery_attempts
WHERE tenant_id = sqlc.arg(tenant_id) AND delivery_id = sqlc.arg(delivery_id)
  AND (sqlc.arg(before_no)::integer = 0 OR attempt_no < sqlc.arg(before_no))
ORDER BY attempt_no DESC
LIMIT sqlc.arg(page_size)::integer;
