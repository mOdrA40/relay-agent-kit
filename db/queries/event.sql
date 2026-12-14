-- name: LookupPublish :one
SELECT id, request_hash, initial_delivery_count FROM events
WHERE tenant_id = $1 AND idempotency_key = $2;

-- name: AcceptanceTime :one
SELECT now()::timestamptz AS accepted_at;

-- name: EligibleEndpoints :many
SELECT e.id
FROM endpoints e JOIN endpoint_subscriptions s
  ON s.tenant_id = e.tenant_id AND s.endpoint_id = e.id
WHERE e.tenant_id = $1 AND e.enabled AND s.event_type = $2;

-- name: InsertEvent :one
INSERT INTO events (tenant_id, idempotency_key, request_hash, event_type, body, initial_delivery_count)
VALUES ($1, $2, $3, $4, $5, $6)
RETURNING id;

-- name: InsertDeliveries :execrows
INSERT INTO deliveries (tenant_id, event_id, endpoint_id)
SELECT sqlc.arg(tenant_id)::uuid, sqlc.arg(event_id)::uuid, unnest(sqlc.arg(endpoint_ids)::uuid[]);

-- name: GetEvent :one
SELECT id, event_type, occurred_at, created_at, initial_delivery_count
FROM events WHERE tenant_id = $1 AND id = $2;
