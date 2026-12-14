-- Applied explicitly by Compose, never implicitly to production roles.
GRANT SELECT (id), UPDATE (name) ON tenants TO relay_api, relay_admin;
GRANT SELECT (tenant_id, token_digest, revoked_at) ON api_keys TO relay_api;
GRANT SELECT (id, tenant_id, url, enabled, created_at, disabled_at),
      INSERT (id, tenant_id, url, signing_key_version, master_key_id, encrypted_secret, nonce),
      UPDATE (enabled, disabled_at) ON endpoints TO relay_api;
GRANT SELECT, INSERT ON endpoint_subscriptions TO relay_api;
GRANT SELECT (version_id, is_applied) ON goose_db_version TO relay_api;
GRANT INSERT (name) ON tenants TO relay_admin;
GRANT INSERT (tenant_id, token_digest), SELECT (id, tenant_id, revoked_at), UPDATE (revoked_at)
      ON api_keys TO relay_admin;
GRANT SELECT (id, tenant_id, signing_key_version),
      UPDATE (signing_key_version, master_key_id, encrypted_secret, nonce)
      ON endpoints TO relay_admin;
-- Trusted maintenance CLI. No access to event bodies, token digests or signing ciphertext.
GRANT SELECT (id, tenant_id, created_at), UPDATE (id), DELETE ON events TO relay_admin;
GRANT SELECT (id, tenant_id, event_id, state, terminal_at), UPDATE (updated_at), DELETE ON deliveries TO relay_admin;
GRANT SELECT (tenant_id, delivery_id, finished_at), DELETE ON delivery_attempts TO relay_admin;
GRANT SELECT (tenant_id, source_delivery_id, new_delivery_id, created_at), DELETE ON replay_requests TO relay_admin;
GRANT SELECT (tenant_id, minute_start), DELETE ON tenant_admission TO relay_admin;
GRANT INSERT (tenant_id, idempotency_key, request_hash, event_type, body, initial_delivery_count),
      SELECT (id, tenant_id, idempotency_key, request_hash, event_type, occurred_at, created_at, initial_delivery_count)
      ON events TO relay_api;
GRANT INSERT (tenant_id, event_id, endpoint_id, generation),
      UPDATE (updated_at),
      SELECT (id, tenant_id, event_id, endpoint_id, generation, state, attempt_count,
              max_attempts, next_attempt_at, last_error_code, created_at, updated_at)
      ON deliveries TO relay_api;
GRANT SELECT (tenant_id, source_delivery_id, idempotency_key, new_delivery_id),
      INSERT (tenant_id, source_delivery_id, idempotency_key, new_delivery_id)
      ON replay_requests TO relay_api;
GRANT SELECT (tenant_id, minute_start, accepted_count),
      INSERT (tenant_id, minute_start, accepted_count), UPDATE (accepted_count)
      ON tenant_admission TO relay_api;
GRANT SELECT (id, tenant_id, delivery_id, attempt_no, started_at, finished_at,
              outcome, http_status, error_code, duration_ms)
      ON delivery_attempts TO relay_api;
GRANT SELECT (version_id, is_applied) ON goose_db_version TO relay_worker;
GRANT SELECT (id, tenant_id, enabled, url, signing_key_version, master_key_id, encrypted_secret, nonce)
      ON endpoints TO relay_worker;
GRANT SELECT (id, tenant_id, body) ON events TO relay_worker;
GRANT SELECT (id, tenant_id, event_id, endpoint_id, state, attempt_count, max_attempts,
              next_attempt_at, expires_at, lease_token, lease_expires_at),
      UPDATE (state, attempt_count, next_attempt_at, lease_token, lease_expires_at,
              last_error_code, terminal_at, updated_at) ON deliveries TO relay_worker;
GRANT INSERT (tenant_id, delivery_id, attempt_no, lease_token),
      SELECT (tenant_id, delivery_id, lease_token, attempt_no, outcome, started_at),
      UPDATE (outcome, finished_at, http_status, error_code, duration_ms)
      ON delivery_attempts TO relay_worker;
