-- name: AdmissionClock :one
WITH clock AS MATERIALIZED (SELECT clock_timestamp() AS checked_at)
SELECT checked_at::timestamptz, date_trunc('minute', checked_at, 'UTC')::timestamptz AS minute_start
FROM clock;

-- name: ReserveAdmission :one
INSERT INTO tenant_admission (tenant_id, minute_start, accepted_count)
VALUES ($1, $2, 1)
ON CONFLICT (tenant_id, minute_start) DO UPDATE
SET accepted_count = tenant_admission.accepted_count + 1
WHERE tenant_admission.accepted_count < sqlc.arg(rate_limit)
RETURNING accepted_count;

-- name: ActiveDeliveryCount :one
SELECT count(*) FROM deliveries
WHERE tenant_id = $1 AND state IN ('pending', 'retry_wait', 'in_flight');
