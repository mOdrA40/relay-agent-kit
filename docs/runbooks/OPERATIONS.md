# Operations runbook (implementation target)

## M5 local upgrade and admission

Back up PostgreSQL and retain role credentials and the master key. Stop the
API and worker, rebuild the migration image, run `docker compose run --rm migrate`,
then restart. Migration 00004 creates the replay and admission tables and builds
an index over active deliveries. Schedule the migration during a maintenance
window when upgrading a large existing queue. Outside Compose, apply equivalent
grants before starting the API. API and dispatch readiness require schema version 4.

Each tenant gets 1,000 new publish and replay requests per fixed UTC minute and
10,000 active deliveries. Existing queues above the cap can drain. Zero-fanout
events consume only the minute allowance. Duplicate receipts bypass both limits.
HTTP 429 with `event_rate_limit` includes a rounded-up reset in seconds.
`active_delivery_limit` has no predictable reset. Worker slots are shared by
all tenants in the process. Total concurrency grows with replicas and there
is no strict per-tenant fairness in dispatch. Historical minute buckets remain
until the bounded cleanup workflow in a later milestone.

Replay only the latest dead generation on an enabled endpoint. Check the old
attempts first. Replay keeps the event ID so a receiver may deduplicate it
even if the delivery reaches the receiver again.

## M4 guarded dispatch

Before enabling dispatch, place the worker on a network that restricts egress.
Permit TCP 443 only to approved public destinations. Block internal, private,
link-local, metadata and organization service networks at the firewall. Allow
database and DNS traffic only to their explicitly approved hosts and ports.
Check the effective IPv4 and IPv6 policies, including routes through gateways
or other containers. Use `RELAY_EGRESS_DENY_CIDRS` for additional organization
ranges, as a comma-separated list of canonical prefixes. This supplements the
firewall. Egress rules are deployment-specific and are not verified by local CI.

Run the local grant step on upgrade to grant access to the signing columns, or
apply equivalent grants in a separately managed deployment. Provision a
dedicated, least-privilege database login for the dispatch process. Inject its
`DATABASE_URL`, `RELAY_MASTER_KEY_B64` and `RELAY_MASTER_KEY_ID` via private
deployment configuration. Start `relay-worker dispatch` explicitly after
provisioning. The local Compose worker stays on its internal network and the
`relay_worker` role remains NOLOGIN there. Readiness on the private listener
checks PostgreSQL and schema version.

Schedule signing secret rotation in a maintenance window. The CLI commits
the new signing version atomically. The sender emits one signature per
request. A worker that already read the old secret may still use it, so
receivers should be ready to verify either key during the transition when
possible. If a receiver can only use one key, pause dispatch and drain in-flight
work before rotating, update the receiver, then restart. Preserve the event ID
and verify the exact raw request bytes. Deduplicate within the subscription
scope and enforce a timestamp tolerance on the receiver.

M5 applies Retry-After on 429 and 503. A receiver delay beyond the delivery
lifetime ends the retry budget without scheduling an earlier attempt.

## M3 worker and local upgrade

The standard Compose worker stays in health-only mode. M3 changes queries
and role grants using the existing schema. A new volume provisions
`relay_worker` with NOLOGIN. For an existing Compose volume that lacks this
role, run the following once with the local DB administrator before rebuilding
and restarting the stack. If the role already exists, check that it has NOLOGIN
and the expected schema access.

```sh
docker compose exec -T postgres psql -v ON_ERROR_STOP=1 -U postgres -d relay \
  -c 'CREATE ROLE relay_worker NOLOGIN; GRANT CONNECT ON DATABASE relay TO relay_worker; GRANT USAGE ON SCHEMA public TO relay_worker;'
docker compose build migrate
docker compose run --rm migrate
docker compose up -d --wait --wait-timeout 90 api worker
```

The tagged `integration` build provides `relay-worker simulate` for a
disposable PostgreSQL database with an authorized test login. It records
synthetic HTTP 204 outcomes and changes delivery state. Keep it away from
databases with real events. The standard binary rejects this command.
The worker uses 16 slots by default, a 30-second DB lease, and a 21-second
drain deadline. Cancellation stops new claims and reaping. In-flight work
may finish during drain. After the deadline, cooperative operations are
cancelled and the reaper can recover unfinished claims as ambiguous.
Duplicate attempts after ambiguous outcomes keep the same event ID and bytes.

## M1 local upgrade from an existing M0 volume

Keep the original database and migration passwords. Back up the database.
Add independent random hex values for API_PASSWORD and ADMIN_PASSWORD to
the existing private .env, plus RELAY_MASTER_KEY_ID and a base64-encoded
32-byte RELAY_MASTER_KEY_B64. Back up the master key separately from the DB.
Do not regenerate it on restart. The init directory only runs on new volumes.
On an M0 volume with neither new role present, run once from the project root:

```sh
docker compose up -d --wait postgres
docker compose exec -T postgres psql -v ON_ERROR_STOP=1 -U postgres -d relay -f /docker-entrypoint-initdb.d/02-roles.sql
docker compose build migrate
docker compose up -d --wait --wait-timeout 90 api worker
```

If either role already exists, inspect membership and privileges before
proceeding. Never drop roles or remove the volume to retry. Local Compose runs
`migrate --local-grants` after role bootstrap. It reapplies the limited grants
in cmd/relay-admin/grants.sql even when Goose has nothing left to apply.
Outside Compose, `migrate` does not grant permissions. Assign equivalent
privileges to separately provisioned roles. The API requires schema version 3.
The API pool has 20 connections, admin operations have two. RELAY_DB_TIMEOUT
defaults to 5s (1ms to 10s) for the API request context, pool acquisition,
connection and statement limits. The health listener remains loopback-only.
CLI management operations have a 30s overall deadline and 5s DB deadlines.

Treat the terminal as sensitive. Use `key create TENANT_UUID`, switch clients,
then `key revoke TENANT_UUID KEY_UUID`. Keep the key UUID for revocation.
`endpoint rotate-secret TENANT_UUID ENDPOINT_UUID` replaces the encrypted
secret and increments its signing version in one transaction. No dual signing
or master-key re-encryption is provided. Preserve the original master key and
ID for restores. Access to the Docker daemon implies access to local secrets.
Do not use the development network or plaintext DB URLs in production.

## Upgrade from M1 to M2

Back up the database and retain the existing role credentials and master key.
For local Compose, stop the old API and worker, rebuild the migration image,
and run the migrator before starting the new API and worker.

```sh
docker compose stop api worker
docker compose build migrate
docker compose run --rm migrate
docker compose up -d --wait --wait-timeout 90 api worker
```

Migration 00003 adds the event and delivery tables. Existing roles can be
reused. Outside Compose, apply the M2 grants after migration and before starting
the API. Jobs remain pending in M2. The publish admission limits are scheduled
for M5, so keep ingestion limited to development traffic.

## Configuration and startup

M0 creates `.env.example` with names and descriptions, no real secrets. `DATABASE_URL`, `RELAY_MASTER_KEY_B64` (32 bytes decoded; prefer secret file support), `RELAY_MASTER_KEY_ID`, `RELAY_HTTP_ADDR`, `RELAY_METRICS_ADDR`, `RELAY_WORKER_CONCURRENCY`, `RELAY_LEASE_TTL`, `RELAY_HTTP_TIMEOUT`, `RELAY_POLL_INTERVAL`, `RELAY_MAX_ATTEMPTS`, `RELAY_DELIVERY_TTL`, `RELAY_MAX_EVENTS_PER_MINUTE`, `RELAY_MAX_ACTIVE_DELIVERIES`, `RELAY_RETENTION`, `RELAY_LOG_LEVEL`, optional OTel exporter explicitly opt-in. Fail startup on invalid or missing required values; never print secret config. Defaults per ARCHITECTURE; validate lease > total request + margin. Set DB statement and pool-acquire deadlines. API binds internally behind TLS, metrics/health private.

Start PostgreSQL, wait readiness, run migration one-shot using admin CLI and separate DB role; then start API + worker. `relay-admin tenant create`, `key create/revoke`, `endpoint rotate-secret`, `cleanup --dry-run` are intended commands, exact CLI flags implemented/documented per milestone. No seed credentials in production. For demo use ephemeral generated credentials, isolated test receiver, no production SSRF bypass. Workers are stateless except DB. Scale via replicas, account for total DB connection budget. Stop claiming on SIGTERM, finish bounded in-flight, then release process; uncompleted leases recover.

## Metrics and alerts

Prometheus names proposed: `relay_events_accepted_total`, `relay_delivery_attempts_total{outcome}`, `relay_delivery_duration_seconds`, `relay_delivery_queue_depth{state}`, `relay_delivery_oldest_due_seconds`, `relay_lease_expirations_total`, `relay_http_request_duration_seconds{route,method,status_class}`, `relay_db_errors_total{operation}`, `relay_worker_in_flight`. Bounded labels only; no tenant/event/endpoint IDs, URL, raw error. Alert on old due jobs >60s sustained, sustained DB failures, dead rate increase, lease expirations, queue growth, disk and connection saturation. Treat thresholds as starting points and tune after benchmark.

## Recovery

- Queue grows: inspect worker health, due lag, DB pool, endpoint timeouts and retry distribution; reduce admission or scale workers after checking DB. Never delete queue to hide lag.
- Worker crash: restart; observe expired lease processing and ambiguous attempts; don't manually reset tokens. Consumer dedups stable webhook-id.
- DB outage: API returns 503; retry same key. Worker stops new sends when claim/lease cannot be verified. Recover DB, inspect migrations and queue, resume. If restoring backups, document potential event loss since backup and duplicate deliveries.
- Endpoint failing: inspect sanitized status/error code, contact endpoint owner, fix destination by new endpoint if URL changed; replay latest dead only after review. Old event IDs remain same.
- Key leak: revoke API key or rotate endpoint signing key immediately; review audit metadata; coordinated consumer change; rotate master key only with explicit re-encryption plan, retain previous key for ciphertext/backup restore.

## Release checklist

Pin images and tool versions; build non-root image, no secrets in layers; verify runtime egress isolation; TLS proxy; DB backups encrypted and restore rehearsal; migration forward tested, rollback plan (restore/forward fix, not destructive down by default); CI and security gates green; publish actual benchmark and known limitations; obtain explicit approval before remote deploy/push. No public SaaS claim, no SLA without measurement. Cleanup dry-run and reviewed; terminal-only retention >=7d. Never run `docker compose down -v` on persistent data unless explicitly approved.
