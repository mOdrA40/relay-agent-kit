-- name: DueDeliveries :many
SELECT d.tenant_id, d.id, d.event_id, d.endpoint_id, e.enabled
FROM deliveries d
JOIN endpoints e ON e.tenant_id = d.tenant_id AND e.id = d.endpoint_id
WHERE d.state IN ('pending', 'retry_wait')
  AND d.next_attempt_at <= statement_timestamp()
  AND d.expires_at > statement_timestamp()
  AND d.attempt_count < d.max_attempts
ORDER BY d.next_attempt_at, d.id
LIMIT sqlc.arg(batch_size)::integer
FOR UPDATE OF d SKIP LOCKED;

-- name: CancelQueuedDelivery :execrows
UPDATE deliveries SET state = 'cancelled', next_attempt_at = NULL,
    last_error_code = 'endpoint_disabled', terminal_at = clock_timestamp(),
    updated_at = clock_timestamp()
WHERE tenant_id = $1 AND id = $2 AND state IN ('pending', 'retry_wait');

-- name: ReserveDelivery :one
UPDATE deliveries SET state = 'in_flight', attempt_count = attempt_count + 1,
    lease_token = gen_random_uuid(),
    lease_expires_at = clock_timestamp() + sqlc.arg(lease_ms)::bigint * interval '1 millisecond',
    next_attempt_at = NULL, updated_at = clock_timestamp()
WHERE tenant_id = sqlc.arg(tenant_id) AND id = sqlc.arg(id)
  AND state IN ('pending', 'retry_wait')
  AND expires_at > clock_timestamp() AND attempt_count < max_attempts
RETURNING lease_token, attempt_count;

-- name: BeginDeliveryAttempt :exec
INSERT INTO delivery_attempts (tenant_id, delivery_id, attempt_no, lease_token)
VALUES ($1, $2, $3, $4);

-- name: DeliveryBody :one
SELECT body FROM events WHERE tenant_id = $1 AND id = $2;

-- name: DispatchEnabled :one
SELECT e.enabled
FROM deliveries d
JOIN endpoints e ON e.tenant_id = d.tenant_id AND e.id = d.endpoint_id
WHERE d.tenant_id = sqlc.arg(tenant_id) AND d.id = sqlc.arg(id)
  AND d.state = 'in_flight' AND d.lease_token = sqlc.arg(token)
  AND least(d.lease_expires_at, d.expires_at) >
      clock_timestamp() + sqlc.arg(minimum_ms)::bigint * interval '1 millisecond';

-- name: LoadSigningSnapshot :one
SELECT e.url, e.master_key_id, e.signing_key_version, e.nonce, e.encrypted_secret
FROM deliveries d
JOIN endpoints e ON e.tenant_id = d.tenant_id AND e.id = d.endpoint_id
WHERE d.tenant_id = sqlc.arg(tenant_id) AND d.id = sqlc.arg(id)
  AND d.event_id = sqlc.arg(event_id) AND d.endpoint_id = sqlc.arg(endpoint_id)
  AND d.state = 'in_flight' AND d.lease_token = sqlc.arg(token)
  AND e.enabled AND least(d.lease_expires_at, d.expires_at) >
      clock_timestamp() + sqlc.arg(minimum_ms)::bigint * interval '1 millisecond';

-- name: LockInFlight :one
SELECT id FROM deliveries
WHERE tenant_id = sqlc.arg(tenant_id) AND id = sqlc.arg(id)
  AND state = 'in_flight' AND lease_token = sqlc.arg(token)
FOR UPDATE;

-- name: FinishDelivery :execrows
WITH timing AS MATERIALIZED (SELECT clock_timestamp() AS finished)
UPDATE deliveries d
SET state = CASE
        WHEN sqlc.arg(outcome)::text = 'success' THEN 'succeeded'
        WHEN sqlc.arg(outcome)::text = 'cancelled' THEN 'cancelled'
        WHEN sqlc.arg(outcome)::text IN ('retryable', 'ambiguous')
          AND d.attempt_count < d.max_attempts
          AND timing.finished + sqlc.arg(delay_ms)::bigint * interval '1 millisecond' < d.expires_at
          THEN 'retry_wait'
        ELSE 'dead'
    END,
    next_attempt_at = CASE
        WHEN sqlc.arg(outcome)::text IN ('retryable', 'ambiguous')
          AND d.attempt_count < d.max_attempts
          AND timing.finished + sqlc.arg(delay_ms)::bigint * interval '1 millisecond' < d.expires_at
          THEN timing.finished + sqlc.arg(delay_ms)::bigint * interval '1 millisecond'
    END,
    terminal_at = CASE
        WHEN NOT (sqlc.arg(outcome)::text IN ('retryable', 'ambiguous')
          AND d.attempt_count < d.max_attempts
          AND timing.finished + sqlc.arg(delay_ms)::bigint * interval '1 millisecond' < d.expires_at)
          THEN timing.finished
    END,
    lease_token = NULL, lease_expires_at = NULL,
    last_error_code = sqlc.narg(error_code)::text, updated_at = timing.finished
FROM timing
WHERE d.tenant_id = sqlc.arg(tenant_id) AND d.id = sqlc.arg(id)
  AND d.state = 'in_flight' AND d.lease_token = sqlc.arg(token)
  AND CASE WHEN sqlc.arg(outcome)::text = 'ambiguous'
       THEN d.lease_expires_at <= timing.finished ELSE d.lease_expires_at > timing.finished END;

-- name: FinishDeliveryAttempt :execrows
WITH timing AS MATERIALIZED (SELECT clock_timestamp() AS finished)
UPDATE delivery_attempts a
SET outcome = sqlc.arg(outcome), finished_at = timing.finished,
    http_status = sqlc.narg(http_status), error_code = sqlc.narg(error_code),
    duration_ms = greatest(0, least(2147483647,
        floor(extract(epoch FROM timing.finished - a.started_at) * 1000)))::integer
FROM timing
WHERE a.tenant_id = sqlc.arg(tenant_id) AND a.delivery_id = sqlc.arg(delivery_id)
  AND a.lease_token = sqlc.arg(token) AND a.attempt_no = sqlc.arg(attempt_no)
  AND a.outcome = 'started';

-- name: ExpiredInFlight :many
SELECT tenant_id, id, lease_token, attempt_count FROM deliveries
WHERE state = 'in_flight' AND lease_expires_at <= statement_timestamp()
ORDER BY lease_expires_at, id
LIMIT sqlc.arg(batch_size)::integer
FOR UPDATE SKIP LOCKED;

-- name: SweepUnavailableDeliveries :execrows
WITH unavailable AS MATERIALIZED (
    SELECT tenant_id, id FROM deliveries
    WHERE state IN ('pending', 'retry_wait')
      AND (expires_at <= statement_timestamp() OR attempt_count >= max_attempts)
    ORDER BY expires_at, id
    LIMIT sqlc.arg(batch_size)::integer
    FOR UPDATE SKIP LOCKED
)
UPDATE deliveries d
SET state = 'dead', next_attempt_at = NULL, terminal_at = clock_timestamp(),
    updated_at = clock_timestamp(),
    last_error_code = CASE WHEN d.expires_at <= statement_timestamp()
                           THEN 'delivery_expired' ELSE 'attempts_exhausted' END
FROM unavailable u
WHERE d.tenant_id = u.tenant_id AND d.id = u.id;
