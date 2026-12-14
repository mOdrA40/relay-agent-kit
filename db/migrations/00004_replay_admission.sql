-- +goose Up
CREATE TABLE replay_requests (
    tenant_id uuid NOT NULL CONSTRAINT replay_requests_tenant_fk REFERENCES tenants(id),
    source_delivery_id uuid NOT NULL,
    idempotency_key text COLLATE "C" NOT NULL CONSTRAINT replay_requests_key_check
        CHECK (idempotency_key ~ '^[!-~]{1,128}$'),
    new_delivery_id uuid NOT NULL,
    created_at timestamptz NOT NULL DEFAULT now(),
    CONSTRAINT replay_requests_pk PRIMARY KEY (tenant_id, source_delivery_id, idempotency_key),
    CONSTRAINT replay_requests_source_fk FOREIGN KEY (tenant_id, source_delivery_id)
        REFERENCES deliveries (tenant_id, id),
    CONSTRAINT replay_requests_new_fk FOREIGN KEY (tenant_id, new_delivery_id)
        REFERENCES deliveries (tenant_id, id),
    CONSTRAINT replay_requests_distinct_check CHECK (source_delivery_id <> new_delivery_id)
);

CREATE INDEX replay_requests_new_delivery ON replay_requests (tenant_id, new_delivery_id);

CREATE TABLE tenant_admission (
    tenant_id uuid NOT NULL CONSTRAINT tenant_admission_tenant_fk REFERENCES tenants(id),
    minute_start timestamptz NOT NULL CONSTRAINT tenant_admission_minute_check
        CHECK (minute_start = date_trunc('minute', minute_start, 'UTC')),
    accepted_count integer NOT NULL CONSTRAINT tenant_admission_count_check CHECK (accepted_count >= 0),
    CONSTRAINT tenant_admission_pk PRIMARY KEY (tenant_id, minute_start)
);

CREATE INDEX deliveries_active_by_tenant ON deliveries (tenant_id)
    WHERE state IN ('pending', 'retry_wait', 'in_flight');
