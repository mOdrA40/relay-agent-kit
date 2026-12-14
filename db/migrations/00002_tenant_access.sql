-- +goose Up
CREATE TABLE tenants (
    id uuid DEFAULT gen_random_uuid() CONSTRAINT tenants_pk PRIMARY KEY,
    name text NOT NULL CONSTRAINT tenants_name_check CHECK (btrim(name) <> ''),
    created_at timestamptz NOT NULL DEFAULT now()
);

CREATE TABLE api_keys (
    id uuid DEFAULT gen_random_uuid() CONSTRAINT api_keys_pk PRIMARY KEY,
    tenant_id uuid NOT NULL CONSTRAINT api_keys_tenant_fk REFERENCES tenants(id),
    token_digest bytea NOT NULL CONSTRAINT api_keys_digest_unique UNIQUE
        CONSTRAINT api_keys_digest_check CHECK (octet_length(token_digest) = 32),
    created_at timestamptz NOT NULL DEFAULT now(),
    revoked_at timestamptz
);
CREATE INDEX api_keys_tenant_idx ON api_keys (tenant_id);

CREATE TABLE endpoints (
    id uuid CONSTRAINT endpoints_pk PRIMARY KEY,
    tenant_id uuid NOT NULL CONSTRAINT endpoints_tenant_fk REFERENCES tenants(id),
    url text NOT NULL CONSTRAINT endpoints_url_check
        CHECK (char_length(url) BETWEEN 9 AND 2048 AND url ~* '^https://'),
    enabled boolean NOT NULL DEFAULT true,
    signing_key_version integer NOT NULL CONSTRAINT endpoints_version_check CHECK (signing_key_version > 0),
    master_key_id text NOT NULL CONSTRAINT endpoints_master_check CHECK (btrim(master_key_id) <> ''),
    encrypted_secret bytea NOT NULL CONSTRAINT endpoints_secret_check CHECK (octet_length(encrypted_secret) = 48),
    nonce bytea NOT NULL CONSTRAINT endpoints_nonce_check CHECK (octet_length(nonce) = 12),
    created_at timestamptz NOT NULL DEFAULT now(),
    disabled_at timestamptz,
    CONSTRAINT endpoints_enabled_check CHECK (enabled = (disabled_at IS NULL)),
    CONSTRAINT endpoints_tenant_id_unique UNIQUE (tenant_id, id)
);
CREATE INDEX endpoints_by_tenant ON endpoints (tenant_id, created_at DESC, id DESC);
CREATE INDEX endpoints_enabled_by_tenant ON endpoints (tenant_id) WHERE enabled;

-- +goose StatementBegin
CREATE FUNCTION reject_endpoint_retarget() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
    RAISE EXCEPTION 'endpoint identity and destination are immutable' USING ERRCODE = '23514';
END;
$$;
-- +goose StatementEnd
CREATE TRIGGER endpoints_immutable
    BEFORE UPDATE OF id, tenant_id, url ON endpoints
    FOR EACH ROW WHEN (OLD.id IS DISTINCT FROM NEW.id OR OLD.tenant_id IS DISTINCT FROM NEW.tenant_id
                       OR OLD.url IS DISTINCT FROM NEW.url)
    EXECUTE FUNCTION reject_endpoint_retarget();

CREATE TABLE endpoint_subscriptions (
    tenant_id uuid NOT NULL,
    endpoint_id uuid NOT NULL,
    event_type text COLLATE "C" NOT NULL CONSTRAINT endpoint_subscriptions_type_check
        CHECK (char_length(event_type) BETWEEN 1 AND 128
               AND event_type ~ '^[a-zA-Z0-9_]+([.][a-zA-Z0-9_]+)*$'),
    CONSTRAINT endpoint_subscriptions_pk PRIMARY KEY (tenant_id, endpoint_id, event_type),
    CONSTRAINT endpoint_subscriptions_endpoint_fk FOREIGN KEY (tenant_id, endpoint_id)
        REFERENCES endpoints (tenant_id, id)
);
CREATE INDEX endpoint_subscriptions_by_type ON endpoint_subscriptions (tenant_id, event_type, endpoint_id);
