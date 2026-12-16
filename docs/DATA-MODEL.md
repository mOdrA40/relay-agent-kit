# Data model and transactions

M1 implements tenants, api_keys, endpoints and endpoint_subscriptions in migration 00002. M2 adds events, deliveries and delivery_attempts in migration 00003. M5 adds replay_requests, tenant_admission and the active delivery index in migration 00004. Use `timestamptz`, UUID IDs, bytea for exact body/digests/secret ciphertext, text checks for states and explicitly named constraints. Composite `(tenant_id,id)` unique keys on tenant-owned parents and composite FKs for children. Do not cascade-delete live deliveries. Keep migrations ordered, sqlc-generated queries reviewed. Use DB `clock_timestamp()` for lease comparisons and `now()` for transaction time as appropriate.

| Table | Fields / constraints |
|---|---|
| tenants | id PK, name, created_at |
| api_keys | id PK, tenant_id FK, token_digest bytea UNIQUE (32 bytes), created_at, revoked_at nullable; index tenant_id |
| endpoints | id PK, tenant_id FK, immutable url, enabled, signing_key_version, master_key_id, encrypted_secret bytea, nonce bytea, created_at, disabled_at; UNIQUE(tenant_id,id); no plaintext |
| endpoint_subscriptions | tenant_id, endpoint_id, event_type; PK(tenant_id,endpoint_id,event_type), composite endpoint FK; index(tenant_id,event_type,endpoint_id) |
| events | id PK, tenant_id FK, idempotency_key text, request_hash bytea (32 bytes), event_type, occurred_at, body bytea, initial_delivery_count >=0, created_at; UNIQUE(tenant_id,id), UNIQUE(tenant_id,idempotency_key) |
| deliveries | id PK, tenant_id, event_id, endpoint_id, generation int >=0, state, attempt_count int >=0, max_attempts >0, next_attempt_at, expires_at, lease_token nullable, lease_expires_at nullable, last_error_code nullable, terminal_at nullable, created_at, updated_at; UNIQUE(tenant_id,id), UNIQUE(tenant_id,event_id,endpoint_id,generation); composite FKs to event/endpoint; CHECK lease columns both non-null iff in_flight, terminal_at iff terminal, attempt_count <= max_attempts |
| delivery_attempts | id PK, tenant_id, delivery_id, attempt_no >0, lease_token unique, started_at, finished_at nullable, outcome (started/success/retryable/permanent/ambiguous/cancelled), http_status nullable, error_code nullable, duration_ms nullable; UNIQUE(tenant_id,delivery_id,attempt_no), composite delivery FK; CHECK started iff finished_at null |
| replay_requests | tenant_id, source_delivery_id, idempotency_key, new_delivery_id, created_at; PK(tenant_id,source_delivery_id,idempotency_key); composite delivery FKs; only latest dead generation eligible, duplicate existing replay returns original new delivery |
| tenant_admission | tenant_id FK, minute_start timestamptz, accepted_count >=0; PK(tenant_id,minute_start); cleanup stale buckets |

Indexes: due partial `(next_attempt_at,id)` where pending/retry_wait; expired lease partial `(lease_expires_at,id)` where in_flight; active `(tenant_id,state)` partial where nonterminal; tenant event/delivery listing `(tenant_id,created_at DESC,id DESC)`; delivery attempts `(tenant_id,delivery_id,attempt_no)`; terminal retention index. Use EXPLAIN ANALYZE on disposable benchmark DB before tuning. Do not add redundant indexes blindly.

## Transactions

Publish: authenticate; validate size/shape; begin; lock tenant row; lookup idempotency before quotas; same hash return original ID/count; different hash 409; select matching enabled endpoints (endpoint management also takes tenant lock); verify quota; insert event including immutable serialized envelope and initial count; bulk insert generation 0 deliveries; increment admission; commit; respond 202. If commit outcome unknown return generic 503 and instruct same-key retry. Do not acknowledge on precommit. Request bytes hash includes whitespace; tell caller exact byte retry.

The tenant lock uses its own statement. At READ COMMITTED the next statement sees a preceding writer's committed
idempotency receipt or subscription changes. One statement reads the receipt, eligible endpoints for a fresh key,
and transaction timestamp. Admission reserves the minute bucket and checks the active-delivery count in one
statement. A final statement inserts the event and uses its returned tenant and event IDs to create the fan-out.
The transaction rolls back if the number of inserted deliveries differs from the snapshot.

Claim runs in one implicitly committed SQL statement. It selects eligible rows in due/id order with
`FOR UPDATE SKIP LOCKED` up to the available slots, cancels disabled destinations, and sets a token and deadline on
remaining jobs. Claim records started attempts and returns their payloads. The worker consumes the complete
database result, including commit errors, before sending. Separate bounded sweeps handle expired pending jobs
and expired leases under row locks. Budget exhaustion yields dead.

Finalize locks the delivery before evaluating PostgreSQL time. One statement applies the state transition and
updates the matching started attempt. A transition commits only when both writes succeed. The delivery update
is scoped by tenant, ID, current state, token and lease expiry. Stale workers leave recovery to the reaper. All state
transitions lock delivery before attempt. If the next due time would exceed the delivery lifetime, the delivery is
marked dead. A database error after send leaves the lease for recovery. The worker never retries HTTP inline.

Replay: authenticate, lock tenant then source delivery; check replay_requests first for idempotency. Only latest dead generation and enabled endpoint; check quota; insert next generation with new expiry/attempt budget, same event, insert replay request, increment counter, commit; return new ID. Competing keys: only one can create a generation; later key gets 409 because source no longer latest. Preserve old attempt history. Cleanup must lock tenant then terminal event/deliveries in bounded batches, respect active and retention conditions and delete children before parents, including replay metadata; no destructive production action without approval.

## Tenant model
API keys map to tenant. Queries require tenant_id even for UUIDs. Worker global claim is a trusted internal exception; after claim all access is scoped using claimed tenant. Separate DB roles where practical; RLS optional later, not a substitute for query scoping. No caller-supplied tenant id in public API.
