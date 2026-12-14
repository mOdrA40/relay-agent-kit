# Operations runbook (implementation target)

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
