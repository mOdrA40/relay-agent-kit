# Architecture

## Components and layout

```text
producer -> API -> PostgreSQL (events + deliveries + attempts)
                     ^                    |
                     |                    v
                     +---- worker/reaper <- claim due work
                            |      |
                       signer      +-> metrics/logs
                            |
                  HTTPS guarded transport -> customer endpoint
```

One Go module, modular monolith with separate API, worker and admin processes. PostgreSQL is the durable queue; events + deliveries inserted in a single transaction (outbox pattern without broker). No HTTP inside transactions. Keep DB access in `internal/store` (generated sqlc in `internal/store/db`); domains `internal/event`, `internal/delivery`, `internal/endpoint`, `internal/auth`, `internal/webhook` (signing/transport), `internal/httpapi`, `internal/config`, `internal/telemetry`, `internal/worker`; `db/migrations`, `db/queries`, `tests/integration`, `deploy`, `bench`. Create packages only when needed. `cmd` composes concrete implementations; domain logic does not import HTTP handlers or generated types unnecessarily.

## Semantics

202 = durable acceptance, not delivery. Fan-out snapshot includes enabled endpoints with exact type subscriptions at acceptance; endpoint URL is immutable and disabling cancels pending/retry jobs when next claimed (and prevents new work); in-flight attempts may finish. No strict ordering. All retries/replays for one event share `webhook-id` (consumer dedup scoped to subscription). Per-endpoint unique delivery for generation 0; replay creates next generation with fresh delivery ID and same event ID. No successful delivery replay in MVP. Retry after network ambiguity can duplicate; never suppress legitimate retries based solely on sender-side memory.

```text
pending/retry_wait -> in_flight -> succeeded
                          |-----> retry_wait (transient, budget remains)
                          |-----> dead (permanent or exhausted)
                          |-----> cancelled (disabled before dispatch)
expired in_flight -> retry_wait/dead (attempt marked ambiguous)
pending/retry_wait -> cancelled (disabled)
dead -> [new generation pending] (manual replay; original remains dead)
```

Claim with SELECT FOR UPDATE SKIP LOCKED in short transaction, bounded by free worker slots, using DB now. Re-check endpoint enabled at dispatch immediately before send; no guarantee against disable racing with in-flight send. Reserve attempt and set fresh random lease token, lease deadline, attempt count atomically; commit. Lease default 30s > HTTP deadline 10s + finalize margin. No heartbeat necessary for bounded attempts; pause/DB delays can produce stale attempts. Check remaining lease before sending; if insufficient, do not send and let lease recover or mark retry with fencing. Finalize attempt + state in transaction with `state='in_flight' AND lease_token=? AND lease_expires_at > clock_timestamp()`; zero rows means stale, do not overwrite. Reaper uses locks + expired predicate to mark attempt ambiguous and schedule retry/dead, clearing token. Use DB clock and bounded reaper batches. All state transitions lock delivery first, then attempt. No tenant lock on finalize/reaper to avoid inversion; admission serializes publish/replay under tenant row lock and counts active rows, conservative under concurrent completion.

## Retry policy

Defaults: max 8 attempts per generation, 24h delivery lifetime, first attempt immediately. For failed attempt n, full jitter in [0, min(1h, 5s * 2^(n-1))], clamp to positive minimum 1s. `Retry-After` delta-seconds or HTTP-date for 429/503: honor valid delay as minimum up to remaining lifetime; cap at 24h, if beyond deadline mark dead instead of retrying early. 2xx succeeds; network timeout/reset/temporary DNS, HTTP 408/425/429 and 5xx except 501/505 retry; 3xx, other 4xx, 501/505, invalid TLS/security policy permanent. Unclassifiable errors retry within budget except security-policy failures fail closed. No retry after expires_at; overdue pending rows transition dead even without claim. Expired leases consume budget, preserving ambiguous evidence. Distinguish attempt count from actual sends.

## Limits (config defaults, validate at startup)
- API request 256 KiB; data JSON object; max 100 enabled endpoints/tenant; 1,000 accepted new events/minute/tenant; 10,000 active deliveries/tenant; 100 list page max.
- The worker defaults to 16 concurrent attempts per process, a configured poll interval of 250 ms with jitter, and a reaper interval of 1 s. The request timeout is 10 s with connect and TLS timeouts of up to 3 s each. Response reads are capped at 4 KiB and discarded. The API bounds header, read, write, and idle timeouts. The API and worker each default to 20 database connections.
- A shared claim loop fills the available execution slots in batches of up to 64. The idle poll interval is divided by the number of slots to retain the aggregate poll cadence. A database error backs off for the configured polling interval. Committed batches are handed to the execution slots even when shutdown begins during a claim.
- With multiple slots the PostgreSQL worker collects successful sends for up to 2 ms or 64 results per transaction. Slots wait for commit. The writer locks deliveries in tenant and ID order, checks the database clock after locking, and skips stale tokens and expired leases individually. A missing matching attempt aborts the group. Recovery can then repeat successful sends from that group after lease expiry. Other outcomes use individual transactions.
- Per-tenant fixed minute UTC admission counter serialized by tenant lock. Count active deliveries under same lock for publish and replay; reject fan-out atomically if over capacity. Event with zero destinations still counts towards event quota. Replay also consumes same admission counter to prevent abuse. Global fairness is best effort, not strict tenant fairness. Production egress/network isolation required; resource quotas are admission limits, not DDoS defense.
- Retention: terminal history/event/idempotency at least 7 days after last terminal transition, never delete active or partially terminal event; old event replay only while retained. Cleanup dry run default, explicit confirmation, bounded batches.

## Reliability boundaries
Single Postgres instance is a single point of failure. Commit durability relies on DB configuration (synchronous_commit on, persistent volume, backups). No loss promise under disk destruction, misconfiguration, retention or operator action. Endpoint success before DB acknowledgement is indistinguishable from failed send; at-least-once attempts, not exactly-once consumer processing. Measure queue lag, retries and duplicates in fault tests. No external exporter unless approved.
