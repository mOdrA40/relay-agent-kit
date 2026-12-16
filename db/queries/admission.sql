-- name: ReserveAdmission :one
WITH clock AS MATERIALIZED (
    SELECT clock_timestamp() AS checked_at
), bucket AS (
    SELECT checked_at, date_trunc('minute', checked_at, 'UTC') AS minute_start
    FROM clock
), reservation AS (
    INSERT INTO tenant_admission (tenant_id, minute_start, accepted_count)
    SELECT sqlc.arg(tenant_id), minute_start, 1 FROM bucket
    ON CONFLICT (tenant_id, minute_start) DO UPDATE
    SET accepted_count = tenant_admission.accepted_count + 1
    WHERE tenant_admission.accepted_count < sqlc.arg(rate_limit)
    RETURNING accepted_count
)
SELECT checked_at::timestamptz, minute_start::timestamptz,
       EXISTS (SELECT FROM reservation) AS rate_allowed,
       CASE WHEN sqlc.arg(delivery_count)::bigint > 0 AND EXISTS (SELECT FROM reservation) THEN (
           SELECT count(*) FROM deliveries d
           WHERE d.tenant_id = sqlc.arg(tenant_id) AND d.state IN ('pending', 'retry_wait', 'in_flight')
       ) ELSE 0 END::bigint AS active_count
FROM bucket;
