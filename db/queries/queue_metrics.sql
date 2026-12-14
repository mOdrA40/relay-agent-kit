-- name: QueueCounts :many
SELECT state, count(*)::bigint AS depth FROM deliveries GROUP BY state;

-- name: OldestDueSeconds :one
SELECT coalesce((
    SELECT extract(epoch FROM (statement_timestamp() - d.next_attempt_at))
    FROM deliveries d
    JOIN endpoints e ON e.tenant_id=d.tenant_id AND e.id=d.endpoint_id
    WHERE d.state IN ('pending','retry_wait') AND d.next_attempt_at <= statement_timestamp()
      AND d.expires_at > statement_timestamp() AND d.attempt_count < d.max_attempts AND e.enabled
    ORDER BY d.next_attempt_at, d.id LIMIT 1
), 0)::double precision AS seconds;
