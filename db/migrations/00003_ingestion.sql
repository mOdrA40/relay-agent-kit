-- +goose Up
CREATE TABLE events (
    id uuid DEFAULT gen_random_uuid() CONSTRAINT events_pk PRIMARY KEY,
    tenant_id uuid NOT NULL CONSTRAINT events_tenant_fk REFERENCES tenants(id),
    idempotency_key text COLLATE "C" NOT NULL CONSTRAINT events_key_check
        CHECK (idempotency_key ~ '^[!-~]{1,128}$'),
    request_hash bytea NOT NULL CONSTRAINT events_hash_check CHECK (octet_length(request_hash) = 32),
    event_type text COLLATE "C" NOT NULL CONSTRAINT events_type_check
        CHECK (char_length(event_type) BETWEEN 1 AND 128
               AND event_type ~ '^[a-zA-Z0-9_]+([.][a-zA-Z0-9_]+)*$'),
    occurred_at timestamptz NOT NULL DEFAULT now(),
    body bytea NOT NULL CONSTRAINT events_body_check CHECK (octet_length(body) > 0),
    initial_delivery_count integer NOT NULL CONSTRAINT events_count_check CHECK (initial_delivery_count >= 0),
    created_at timestamptz NOT NULL DEFAULT now(),
    CONSTRAINT events_tenant_id_unique UNIQUE (tenant_id, id),
    CONSTRAINT events_idempotency_unique UNIQUE (tenant_id, idempotency_key)
);
CREATE INDEX events_by_tenant ON events (tenant_id, created_at DESC, id DESC);

CREATE TABLE deliveries (
    id uuid DEFAULT gen_random_uuid() CONSTRAINT deliveries_pk PRIMARY KEY,
    tenant_id uuid NOT NULL CONSTRAINT deliveries_tenant_fk REFERENCES tenants(id),
    event_id uuid NOT NULL,
    endpoint_id uuid NOT NULL,
    generation integer NOT NULL DEFAULT 0 CONSTRAINT deliveries_generation_check CHECK (generation >= 0),
    state text NOT NULL DEFAULT 'pending' CONSTRAINT deliveries_state_check
        CHECK (state IN ('pending', 'retry_wait', 'in_flight', 'succeeded', 'dead', 'cancelled')),
    attempt_count integer NOT NULL DEFAULT 0,
    max_attempts integer NOT NULL DEFAULT 8,
    next_attempt_at timestamptz DEFAULT now(),
    expires_at timestamptz NOT NULL DEFAULT (now() + interval '24 hours'),
    lease_token uuid,
    lease_expires_at timestamptz,
    last_error_code text,
    terminal_at timestamptz,
    created_at timestamptz NOT NULL DEFAULT now(),
    updated_at timestamptz NOT NULL DEFAULT now(),
    CONSTRAINT deliveries_tenant_id_unique UNIQUE (tenant_id, id),
    CONSTRAINT deliveries_generation_unique UNIQUE (tenant_id, event_id, endpoint_id, generation),
    CONSTRAINT deliveries_event_fk FOREIGN KEY (tenant_id, event_id) REFERENCES events(tenant_id, id),
    CONSTRAINT deliveries_endpoint_fk FOREIGN KEY (tenant_id, endpoint_id) REFERENCES endpoints(tenant_id, id),
    CONSTRAINT deliveries_budget_check CHECK (max_attempts > 0 AND attempt_count BETWEEN 0 AND max_attempts),
    CONSTRAINT deliveries_lease_check CHECK (
        (lease_token IS NOT NULL) = (state = 'in_flight')
        AND (lease_expires_at IS NOT NULL) = (state = 'in_flight')),
    CONSTRAINT deliveries_terminal_check CHECK (
        (terminal_at IS NOT NULL) = (state IN ('succeeded', 'dead', 'cancelled'))),
    CONSTRAINT deliveries_due_check CHECK (
        state NOT IN ('pending', 'retry_wait') OR next_attempt_at IS NOT NULL)
);
CREATE INDEX deliveries_by_tenant ON deliveries (tenant_id, created_at DESC, id DESC);
CREATE INDEX deliveries_due ON deliveries (next_attempt_at, id) WHERE state IN ('pending', 'retry_wait');
CREATE INDEX deliveries_expired_lease ON deliveries (lease_expires_at, id) WHERE state = 'in_flight';

CREATE TABLE delivery_attempts (
    id uuid DEFAULT gen_random_uuid() CONSTRAINT delivery_attempts_pk PRIMARY KEY,
    tenant_id uuid NOT NULL CONSTRAINT delivery_attempts_tenant_fk REFERENCES tenants(id),
    delivery_id uuid NOT NULL,
    attempt_no integer NOT NULL CONSTRAINT delivery_attempts_number_check CHECK (attempt_no > 0),
    lease_token uuid NOT NULL CONSTRAINT delivery_attempts_token_unique UNIQUE,
    started_at timestamptz NOT NULL DEFAULT now(),
    finished_at timestamptz,
    outcome text NOT NULL DEFAULT 'started' CONSTRAINT delivery_attempts_outcome_check
        CHECK (outcome IN ('started', 'success', 'retryable', 'permanent', 'ambiguous', 'cancelled')),
    http_status integer,
    error_code text,
    duration_ms integer CONSTRAINT delivery_attempts_duration_check CHECK (duration_ms >= 0),
    CONSTRAINT delivery_attempts_delivery_fk FOREIGN KEY (tenant_id, delivery_id) REFERENCES deliveries(tenant_id, id),
    CONSTRAINT delivery_attempts_number_unique UNIQUE (tenant_id, delivery_id, attempt_no),
    CONSTRAINT delivery_attempts_finish_check CHECK ((outcome = 'started') = (finished_at IS NULL))
);
