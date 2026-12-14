-- name: CreateTenant :one
INSERT INTO tenants (name) VALUES ($1) RETURNING id;

-- name: CreateKey :one
INSERT INTO api_keys (tenant_id, token_digest) VALUES ($1, $2) RETURNING id;

-- name: RevokeKey :execrows
UPDATE api_keys SET revoked_at = coalesce(revoked_at, clock_timestamp())
WHERE tenant_id = $1 AND id = $2;

-- name: Authenticate :one
-- This unique digest lookup establishes the tenant before any object access.
SELECT tenant_id FROM api_keys WHERE token_digest = $1 AND revoked_at IS NULL;

-- name: LockTenant :one
SELECT id FROM tenants WHERE id = $1 FOR NO KEY UPDATE;
