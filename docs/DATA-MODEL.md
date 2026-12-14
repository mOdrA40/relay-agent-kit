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

Claim: begin; select due rows in deterministic due/id order `FOR UPDATE SKIP LOCKED` LIMIT free slots with state pending/retry_wait, attempt_count < max_attempts and expires_at > DB time; cancel disabled rows under row lock (no new attempt), otherwise update state, increment count, set token and deadline, insert started attempt; commit; send outside transaction. Use separate bounded sweep for expired pending and expired leases, with matching row locks; budget exhaustion yields dead. Example SQL shapes in skill; no DB locks during external I/O.

Finalize: begin; guarded update on tenant/id/state/token/unexpired lease; if affected 1, update matching attempt, clear lease, set next due or terminal time; commit. If zero rollback/no-op; reaper owns resolution. Lock order delivery then attempt everywhere. On retry next due beyond expiry mark dead. DB error after send leaves lease for recovery, never retry HTTP inline.

Replay: authenticate, lock tenant then source delivery; check replay_requests first for idempotency. Only latest dead generation and enabled endpoint; check quota; insert next generation with new expiry/attempt budget, same event, insert replay request, increment counter, commit; return new ID. Competing keys: only one can create a generation; later key gets 409 because source no longer latest. Preserve old attempt history. Cleanup must lock tenant then terminal event/deliveries in bounded batches, respect active and retention conditions and delete children before parents, including replay metadata; no destructive production action without approval.

## Tenant model
API keys map to tenant. Queries require tenant_id even for UUIDs. Worker global claim is a trusted internal exception; after claim all access is scoped using claimed tenant. Separate DB roles where practical; RLS optional later, not a substitute for query scoping. No caller-supplied tenant id in public API.
