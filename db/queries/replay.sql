-- name: LookupReplay :one
SELECT d.id, d.event_id, d.generation
FROM replay_requests r
JOIN deliveries d ON d.tenant_id = r.tenant_id AND d.id = r.new_delivery_id
WHERE r.tenant_id = $1 AND r.source_delivery_id = $2 AND r.idempotency_key = $3;

-- name: LockReplaySource :one
SELECT d.event_id, d.endpoint_id, d.generation, d.state, e.enabled,
    NOT EXISTS (
        SELECT 1 FROM deliveries newer
        WHERE newer.tenant_id = d.tenant_id AND newer.event_id = d.event_id
          AND newer.endpoint_id = d.endpoint_id AND newer.generation > d.generation
    ) AS latest
FROM deliveries d
JOIN endpoints e ON e.tenant_id = d.tenant_id AND e.id = d.endpoint_id
WHERE d.tenant_id = $1 AND d.id = $2
FOR NO KEY UPDATE OF d;

-- name: InsertReplayDelivery :one
INSERT INTO deliveries (tenant_id, event_id, endpoint_id, generation)
VALUES ($1, $2, $3, $4)
RETURNING id;

-- name: RecordReplay :exec
INSERT INTO replay_requests (tenant_id, source_delivery_id, idempotency_key, new_delivery_id)
VALUES ($1, $2, $3, $4);
