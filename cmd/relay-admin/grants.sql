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
