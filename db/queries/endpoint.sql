-- name: CountEnabledEndpoints :one
SELECT count(*) FROM endpoints WHERE tenant_id = $1 AND enabled;

-- name: RecoverySigningMaterial :one
SELECT signing_key_version, nonce, encrypted_secret FROM endpoints
WHERE tenant_id = $1 AND id = $2 AND url = $3 AND master_key_id = $4 AND enabled;

-- name: CreateEndpoint :one
INSERT INTO endpoints (tenant_id, id, url, signing_key_version, master_key_id, encrypted_secret, nonce)
VALUES ($1, $2, $3, $4, $5, $6, $7)
RETURNING created_at;

-- name: Subscribe :exec
INSERT INTO endpoint_subscriptions (tenant_id, endpoint_id, event_type)
SELECT sqlc.arg(tenant_id)::uuid, sqlc.arg(endpoint_id)::uuid, unnest(sqlc.arg(event_types)::text[]);

-- name: DisableEndpoint :execrows
UPDATE endpoints SET enabled = false, disabled_at = coalesce(disabled_at, clock_timestamp())
WHERE tenant_id = $1 AND id = $2;

-- name: LockSigningVersion :one
SELECT signing_key_version FROM endpoints WHERE tenant_id = $1 AND id = $2 FOR UPDATE;

-- name: RotateSecret :exec
UPDATE endpoints SET signing_key_version = $3, master_key_id = $4, encrypted_secret = $5, nonce = $6
WHERE tenant_id = $1 AND id = $2;

-- name: GetEndpoint :one
SELECT e.id, e.url, e.enabled, e.created_at,
    ARRAY(SELECT s.event_type FROM endpoint_subscriptions s
          WHERE s.tenant_id = e.tenant_id AND s.endpoint_id = e.id ORDER BY s.event_type)::text[] AS event_types
FROM endpoints e WHERE e.tenant_id = $1 AND e.id = $2;

-- name: ListEndpoints :many
SELECT e.id, e.url, e.enabled, e.created_at,
    ARRAY(SELECT s.event_type FROM endpoint_subscriptions s
          WHERE s.tenant_id = e.tenant_id AND s.endpoint_id = e.id ORDER BY s.event_type)::text[] AS event_types
FROM endpoints e
WHERE e.tenant_id = sqlc.arg(tenant_id)
  AND (sqlc.narg(before_time)::timestamptz IS NULL
       OR (e.created_at, e.id) < (sqlc.narg(before_time)::timestamptz, sqlc.narg(before_id)::uuid))
ORDER BY e.created_at DESC, e.id DESC
LIMIT sqlc.arg(page_size)::integer;
