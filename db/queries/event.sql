-- name: PreparePublish :one
SELECT prior.id, prior.request_hash,
       coalesce(prior.initial_delivery_count, 0)::integer AS initial_delivery_count,
       now()::timestamptz AS accepted_at,
       CASE WHEN prior.id IS NULL THEN ARRAY(
           SELECT e.id
           FROM endpoints e JOIN endpoint_subscriptions s
             ON s.tenant_id = e.tenant_id AND s.endpoint_id = e.id
           WHERE e.tenant_id = sqlc.arg(tenant_id) AND e.enabled AND s.event_type = sqlc.arg(event_type)
       ) ELSE ARRAY[]::uuid[] END::uuid[] AS endpoint_ids
FROM (VALUES (1)) AS singleton(n)
LEFT JOIN events prior ON prior.tenant_id = sqlc.arg(tenant_id)
                      AND prior.idempotency_key = sqlc.arg(idempotency_key);

-- name: InsertEventAndDeliveries :one
WITH event AS (
    INSERT INTO events (tenant_id, idempotency_key, request_hash, event_type, body, initial_delivery_count)
    VALUES (sqlc.arg(tenant_id), sqlc.arg(idempotency_key), sqlc.arg(request_hash),
            sqlc.arg(event_type), sqlc.arg(body), sqlc.arg(initial_delivery_count))
    RETURNING tenant_id, id
), fanout AS (
    INSERT INTO deliveries (tenant_id, event_id, endpoint_id)
    SELECT e.tenant_id, e.id, endpoint.id
    FROM event e CROSS JOIN unnest(sqlc.arg(endpoint_ids)::uuid[]) AS endpoint(id)
    RETURNING id
)
SELECT e.id, (SELECT count(*) FROM fanout)::bigint AS delivery_count
FROM event e;

-- name: GetEvent :one
SELECT id, event_type, occurred_at, created_at, initial_delivery_count
FROM events WHERE tenant_id = $1 AND id = $2;
