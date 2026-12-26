-- name: ClaimDueDeliveries :many
WITH due AS MATERIALIZED (
    SELECT d.tenant_id, d.id, d.next_attempt_at, d.state, e.enabled
    FROM (
        SELECT candidate.tenant_id, candidate.id, candidate.next_attempt_at, candidate.endpoint_id, candidate.state
        FROM deliveries candidate
        WHERE candidate.state IN ('pending', 'retry_wait')
          AND candidate.next_attempt_at <= statement_timestamp()
          AND candidate.expires_at > statement_timestamp()
          AND candidate.attempt_count < candidate.max_attempts
          AND (sqlc.arg(endpoint_cap)::integer = 0 OR
               (candidate.tenant_id, candidate.endpoint_id) NOT IN (
                   SELECT busy.tenant_id, busy.endpoint_id
                   FROM deliveries busy
                   WHERE busy.state = 'in_flight'
                   GROUP BY busy.tenant_id, busy.endpoint_id
                   HAVING count(*) >= sqlc.arg(endpoint_cap)::integer
               ))
        ORDER BY candidate.next_attempt_at, candidate.id
        LIMIT sqlc.arg(batch_size)::integer
        FOR UPDATE OF candidate SKIP LOCKED
    ) d
    JOIN endpoints e ON e.tenant_id = d.tenant_id AND e.id = d.endpoint_id
), cancelled AS (
    UPDATE deliveries d
    SET state = 'cancelled', next_attempt_at = NULL,
        last_error_code = 'endpoint_disabled', terminal_at = clock_timestamp(),
        updated_at = clock_timestamp()
    FROM due
    WHERE NOT due.enabled AND d.tenant_id = due.tenant_id AND d.id = due.id
      AND d.state = due.state
), reserved AS (
    UPDATE deliveries d
    SET state = 'in_flight', attempt_count = d.attempt_count + 1,
        lease_token = gen_random_uuid(),
        lease_expires_at = clock_timestamp() + sqlc.arg(lease_ms)::bigint * interval '1 millisecond',
        next_attempt_at = NULL, updated_at = clock_timestamp()
    FROM due
    WHERE due.enabled AND d.tenant_id = due.tenant_id AND d.id = due.id
      AND d.state = due.state
      AND d.expires_at > clock_timestamp() AND d.attempt_count < d.max_attempts
    RETURNING d.tenant_id, d.id, d.event_id, d.endpoint_id, d.lease_token, d.attempt_count,
              due.next_attempt_at
), started AS (
    INSERT INTO delivery_attempts (tenant_id, delivery_id, attempt_no, lease_token)
    SELECT tenant_id, id, attempt_count, lease_token FROM reserved
    RETURNING tenant_id, delivery_id
)
SELECT r.tenant_id, r.id, r.event_id, r.endpoint_id, r.lease_token, r.attempt_count, e.body
FROM reserved r
JOIN started a ON a.tenant_id = r.tenant_id AND a.delivery_id = r.id
JOIN events e ON e.tenant_id = r.tenant_id AND e.id = r.event_id
ORDER BY r.next_attempt_at, r.id;

-- name: DispatchEnabled :one
SELECT e.enabled
FROM deliveries d
JOIN endpoints e ON e.tenant_id = d.tenant_id AND e.id = d.endpoint_id
WHERE d.tenant_id = sqlc.arg(tenant_id) AND d.id = sqlc.arg(id)
  AND d.state IS NOT DISTINCT FROM 'in_flight' AND d.lease_token = sqlc.arg(token)
  AND least(d.lease_expires_at, d.expires_at) >
      clock_timestamp() + sqlc.arg(minimum_ms)::bigint * interval '1 millisecond';

-- name: LoadSigningSnapshot :one
SELECT e.url, e.master_key_id, e.signing_key_version, e.nonce, e.encrypted_secret
FROM deliveries d
JOIN endpoints e ON e.tenant_id = d.tenant_id AND e.id = d.endpoint_id
WHERE d.tenant_id = sqlc.arg(tenant_id) AND d.id = sqlc.arg(id)
  AND d.event_id = sqlc.arg(event_id) AND d.endpoint_id = sqlc.arg(endpoint_id)
  AND d.state IS NOT DISTINCT FROM 'in_flight' AND d.lease_token = sqlc.arg(token)
  AND e.enabled AND least(d.lease_expires_at, d.expires_at) >
      clock_timestamp() + sqlc.arg(minimum_ms)::bigint * interval '1 millisecond';

-- name: LockInFlight :one
SELECT id FROM deliveries
WHERE tenant_id = sqlc.arg(tenant_id) AND id = sqlc.arg(id)
  AND state = 'in_flight' AND lease_token = sqlc.arg(token)
FOR UPDATE;

-- name: FinishDeliveryAndAttempt :one
WITH timing AS MATERIALIZED (SELECT clock_timestamp() AS finished),
transitioned AS (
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
           THEN d.lease_expires_at <= timing.finished ELSE d.lease_expires_at > timing.finished END
    RETURNING d.tenant_id, d.id, timing.finished
), finished_attempt AS (
    UPDATE delivery_attempts a
    SET outcome = sqlc.arg(outcome), finished_at = t.finished,
        http_status = sqlc.narg(http_status), error_code = sqlc.narg(error_code),
        duration_ms = greatest(0, least(2147483647,
            floor(extract(epoch FROM t.finished - a.started_at) * 1000)))::integer
    FROM transitioned t
    WHERE a.tenant_id = t.tenant_id AND a.delivery_id = t.id
      AND a.lease_token = sqlc.arg(token) AND a.attempt_no = sqlc.arg(attempt_no)
      AND a.outcome = 'started'
    RETURNING a.delivery_id
)
SELECT EXISTS (SELECT 1 FROM transitioned) AS delivery_updated,
       EXISTS (SELECT 1 FROM finished_attempt) AS attempt_updated;

-- name: FinishSuccessfulDeliveries :many
WITH batch AS MATERIALIZED (
    SELECT unnest(sqlc.arg(tenant_ids)::uuid[]) AS tenant_id,
           unnest(sqlc.arg(delivery_ids)::uuid[]) AS delivery_id,
           unnest(sqlc.arg(tokens)::uuid[]) AS token,
           unnest(sqlc.arg(attempt_numbers)::integer[]) AS attempt_no,
           unnest(sqlc.arg(statuses)::integer[]) AS http_status
), ordered AS MATERIALIZED (
    SELECT * FROM batch ORDER BY tenant_id, delivery_id
), locked AS MATERIALIZED (
    SELECT b.tenant_id, b.delivery_id, b.token, b.attempt_no, b.http_status
    FROM ordered b
    CROSS JOIN LATERAL (
        SELECT d.id FROM deliveries d
        WHERE d.tenant_id = b.tenant_id AND d.id = b.delivery_id
          AND d.state IS NOT DISTINCT FROM 'in_flight' AND d.lease_token = b.token
        FOR UPDATE OF d
    ) held
), timing AS MATERIALIZED (
    -- Consume every row lock before checking expiry, including after lock waits.
    SELECT clock_timestamp() AS finished FROM locked HAVING count(*) > 0
), transitioned AS (
    UPDATE deliveries d
    SET state = 'succeeded', terminal_at = timing.finished, updated_at = timing.finished,
        lease_token = NULL, lease_expires_at = NULL, next_attempt_at = NULL, last_error_code = NULL
    FROM locked l CROSS JOIN timing
    WHERE d.tenant_id = l.tenant_id AND d.id = l.delivery_id
      AND d.state IS NOT DISTINCT FROM 'in_flight' AND d.lease_token = l.token
      AND d.lease_expires_at > timing.finished
    RETURNING d.tenant_id, d.id, l.token, l.attempt_no, l.http_status, timing.finished
), finished_attempt AS (
    UPDATE delivery_attempts a
    SET outcome = 'success', finished_at = t.finished, http_status = t.http_status,
        error_code = NULL, duration_ms = greatest(0, least(2147483647,
            floor(extract(epoch FROM t.finished - a.started_at) * 1000)))::integer
    FROM transitioned t
    WHERE a.tenant_id = t.tenant_id AND a.delivery_id = t.id
      AND a.lease_token = t.token AND a.attempt_no = t.attempt_no AND a.outcome = 'started'
    RETURNING a.tenant_id, a.delivery_id
)
SELECT t.tenant_id, t.id, (a.delivery_id IS NOT NULL)::boolean AS attempt_updated
FROM transitioned t
LEFT JOIN finished_attempt a ON a.tenant_id = t.tenant_id AND a.delivery_id = t.id;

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
