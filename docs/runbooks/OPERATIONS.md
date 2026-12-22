# Operations runbook

For production, use the [M8 deployment procedure](PRODUCTION.md).
The direct credential environment variables and local grants below apply
to development. Production requires role-specific credential files.

## M6 local upgrade

Back up the database and keep the master key and its ID separately. Stop the
API and worker, rebuild the image, and run the local migrator once to apply
the latest role grants. Start both services after the migrator exits zero.

```sh
docker compose stop api worker
docker compose build migrate
docker compose run --rm migrate
docker compose up -d --wait --wait-timeout 90 api worker
```

Outside Compose, apply equivalent grants before bringing up the processes. The
default Compose worker still runs in health-only mode. No trace exporter is
configured.

## Retention and cleanup

Run a dry-run for one tenant first and review the counts. A dry-run is the
default. The lower bound for retention is 168 hours. The batch size bounds
candidate events and old admission buckets per run. Cleanup skips active or
partially terminal events and keeps recent idempotency receipts. It can also
remove old admission buckets for the selected tenant. The apply flag authorizes
deletion, so use it after review and with a verified recovery point.

```sh
relay-admin cleanup --tenant TENANT_UUID --dry-run --retention 168h --batch 100
relay-admin cleanup --tenant TENANT_UUID --apply --retention 168h --batch 100
```

Once an event has been removed, its publish idempotency key can be accepted as
new work. Keep retention aligned with the maximum time clients can retry and
receivers can deduplicate. Check dry-run results again after concurrent traffic
or configuration changes. Repeat bounded runs when needed.

## Backup and restore rehearsal

Use the [M10 recovery runbook](RECOVERY.md) for encrypted archives,
monitoring, instance replacement and restore into an empty database.
The original same-cluster test below remains a separate regression check.

The Compose integration test takes a custom-format logical backup with
`pg_dump` inside the disposable PostgreSQL container and restores it with
`pg_restore --exit-on-error --single-transaction` into a separate empty
database on the same instance. The test verifies the queued fixture after
worker restart, the restored event and delivery, migration metadata, role
grants, and a cross-tenant foreign-key refusal. The test instance shares
roles with the restore target and uses only synthetic data.

For an isolated recovery drill, provision the version-pinned PostgreSQL
instance, roles, and credentials first. Restore into an empty database with
dispatch off. Check migration version, ownership, grants, representative
events and deliveries, and decryption with the matching master key before
re-enabling workers. Estimate the event loss window since the backup and
coordinate webhook deduplication with receivers. Keep encrypted backups and
master keys in separate protected locations. Measure production recovery time
and retention separately.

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
is no strict per-tenant fairness in dispatch. Use bounded M6 cleanup for
historical minute buckets.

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
`DATABASE_URL_FILE`, `RELAY_MASTER_KEY_B64_FILE` and `RELAY_MASTER_KEY_ID` via private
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

Use `.env.example` to find variable names. Supply the role-specific
`DATABASE_URL`, a base64-encoded 32-byte `RELAY_MASTER_KEY_B64`, and
`RELAY_MASTER_KEY_ID` through private deployment configuration. API settings
include `RELAY_HTTP_ADDR` and a private `RELAY_METRICS_ADDR`. The API and
dispatch worker accept `RELAY_DB_MAX_CONNS` (default 20, range 1–128) and
`RELAY_DB_TIMEOUT` (default 5s). The dispatch worker also accepts
`RELAY_WORKER_CONCURRENCY`, `RELAY_LEASE_TTL`, `RELAY_HTTP_TIMEOUT`, and
`RELAY_POLL_INTERVAL`. Startup rejects invalid settings and a lease that
cannot accommodate the send deadline and finalization margin. The lease
rounded down to milliseconds must strictly exceed the sum of the HTTP
timeout, DB timeout and one second rounded up to milliseconds. Allow
additional time for the claim transaction, queue handoff and signing read.

Size the pool budget across all API and worker replicas and reserve capacity
for PostgreSQL administration and migrations. Start PostgreSQL, run the one-shot
migration, then start the API and worker. Terminate TLS at a trusted proxy.
SIGTERM stops new worker claims and drains in-flight work with a bound. The
reaper can recover unfinished leases. Use ephemeral test credentials and the
isolated test receiver for local demonstrations.

## Metrics and alerts

Probe `/healthz`, `/readyz`, and scrape `/metrics` on the private listener at
`RELAY_METRICS_ADDR`. Keep the scraper in the same trust boundary as the
process. Liveness does not depend on PostgreSQL. API and dispatch readiness
check database access and the applied schema. The local health-only worker
does not report itself ready for dispatch. Logs are structured JSON with
bounded fields and no application secrets. Prometheus label values are
bounded and exclude tenant, event and endpoint IDs, URLs and upstream errors.
Watch sustained due lag and DB failures, dead jobs, lease expirations, disk and
connection saturation. Tune thresholds after measuring representative load.

| Metric | Scope and use |
|---|---|
| `relay_events_accepted_total` | New event commits on the API process. Idempotent repeats do not increment it. |
| `relay_http_request_duration_seconds` | API request duration by route template, HTTP method, and status class. |
| `relay_delivery_attempts_total` | Worker finalizations by outcome. |
| `relay_delivery_duration_seconds` | Worker time to process finalized claims. |
| `relay_worker_in_flight` | In-flight claims on the worker process. |
| `relay_worker_reaped_total` | Combined recovered leases and expired queued deliveries on the worker. |
| `relay_db_errors_total` | DB failures recorded by the process where they occurred. |
| `relay_delivery_queue_depth` | Global queue counts by delivery state. |
| `relay_delivery_oldest_due_seconds` | Database-clock lag of the oldest eligible due delivery. |
| `relay_delivery_queue_stats_up` | Whether queue statistics were collected on this scrape. |

Queue gauges come from dispatch workers. Process counters reset on restart. For
a shared database, use one queue scrape or aggregate database-wide gauges across
replicas with a maximum. Add process counters and histograms across replicas
only after accounting for resets.

## Recovery

- Queue grows: inspect worker health, due lag, DB pool, endpoint timeouts and retry distribution; reduce admission or scale workers after checking DB. Never delete queue to hide lag.
- Worker crash: restart; observe expired lease processing and ambiguous attempts; don't manually reset tokens. Consumer dedups stable webhook-id.
- DB outage: API returns 503; retry same key. Worker stops new sends when claim/lease cannot be verified. Recover DB, inspect migrations and queue, resume. If restoring backups, document potential event loss since backup and duplicate deliveries.
- Endpoint failing: inspect sanitized status/error code, contact endpoint owner, fix destination by new endpoint if URL changed; replay latest dead only after review. Old event IDs remain same.
- Key leak: revoke API key or rotate endpoint signing key immediately; review audit metadata; coordinated consumer change; rotate master key only with explicit re-encryption plan, retain previous key for ciphertext/backup restore.

## Release checklist

Pin images and tool versions; build non-root image, no secrets in layers; verify runtime egress isolation; TLS proxy; DB backups encrypted and restore rehearsal; migration forward tested, rollback plan (restore/forward fix, not destructive down by default); CI and security gates green; publish actual benchmark and known limitations; obtain explicit approval before remote deploy/push. No public SaaS claim, no SLA without measurement. Cleanup dry-run and reviewed; terminal-only retention >=7d. Never run `docker compose down -v` on persistent data unless explicitly approved.
