# Implementation plan

Target: functional, self-hosted MVP in 4–6 weeks part-time as a planning estimate, not a commitment. Sequence is dependency-driven; do not sacrifice correctness to meet the estimate. Each milestone must pass applicable `make check` and integration checks before the next; if a required test is unavailable, record BLOCKED. Review scope against AGENTS.md. Real network delivery must remain disabled until M4.

| ID | Milestone | Suggested effort | Depends on |
|---|---|---|---|
| M0 | Repo foundation | 1–2 days | — |
| M1 | Persistence & tenancy | 2–4 days | M0 |
| M2 | Event ingestion | 2–4 days | M1 |
| M3 | Durable worker | 4–6 days | M2 |
| M4 | Secure HTTP + signing | 3–5 days | M3 |
| M5 | Retry, replay & quotas | 3–5 days | M4 |
| M6 | Observability & ops | 2–4 days | M5 |
| M7 | Fault tests & release | 3–5 days | M6 |
| M8 | Production configuration and security hardening | local verification | M7.1 |
| M9 | Isolated HTTPS staging | local verification | M8 |
| M10 | Monitoring, backup and disaster recovery | local verification | M9 |
| M11 | Final production readiness audit | local verification | M10 |
| M12 | Release packaging and developer experience | local verification | M11 |
| M13 | Self-hosted installation and operational automation | local verification | M12 |
| M14 | Secure internal event delivery | isolated Docker | M13 |

## M0 — Foundation
- Inspect installed Go, Docker, OS, git. Establish module, separate `cmd/relay-api`, `cmd/relay-worker`, `cmd/relay-admin` (CLI for bootstrap/migrations). Health endpoints only; no false readiness.
- Pin Go toolchain and compatible exact dependency/tool versions following STACK. Set up `Makefile`, `.gitignore`, `.env.example` (no usable secrets), sqlc config, Docker multi-stage non-root builds, Compose Postgres + migrate one-shot + API + worker, CI with explicit integration job. Initial no-op tests and build; avoid stub endpoints pretending to work.
- Gates: format, vet, lint, unit/race, build; Compose config parses; clean checkout reproducible; docs identify any missing tools. Create dependency pin record and README run instructions.

## M1 — Persistence and tenant access
- Add forward SQL migrations and schema constraints; generate sqlc; pgxpool and transactions, timeout config, explicit tenant predicates. CLI provisions tenant/API key, generates cryptographic randomness, stores only key digest, emits plaintext once to terminal; revoke keys. Use SHA-256 for high-entropy API keys, no human passwords.
- Implement auth, endpoint create/list/get/disable, encryption of per-endpoint signing secret (AES-256-GCM with fresh nonce and key ID); versioned immutable endpoint URL. Enforce exact event type subscriptions and 100 enabled endpoints cap. Never send network requests on registration.
- Gates: real Postgres migrations from empty DB, constraints and tenant isolation tests, invalid/revoked key, secret returned once, no plaintext in DB/logs, disabled endpoint behavior. SQL migration tests and sqlc drift check.

## M2 — Durable ingestion and fan-out
- Implement publish endpoint, bounded JSON validation and idempotency semantics, stable envelope bytes, tenant row locking (serializes management/publish and quota operations in MVP); insert event and eligible deliveries in same tx. Use DB transaction acceptance timestamp for occurred_at and the immutable envelope. Store request hash over exact incoming bytes; return same event ID/count for identical replay; conflict on different bytes.
- Implement event/get delivery/list attempts with tenant-scoped keyset pagination. Use problem JSON errors. Add contract tests. No outbound dispatch.
- Gates: rollback injected before commit leaves zero event/delivery rows, lost response retry returns original result, concurrent identical key produces one event and one delivery per endpoint, mismatch yields 409, no-subscriber event accepted with zero deliveries, disabled endpoint not selected, no cross-tenant access, payload limit.

## M3 — Durable worker and crash recovery
- Implement claim/attempt row transaction, lease token + DB deadline, bounded workers, poll jitter, token-guarded finalize, expired-lease reaper; fake transport only. Build state transitions and attempt audit log. Implement retry policy as pure function now; M5 extends API and quotas. At claim, reserve an attempt before sending; never send if claim not committed. No transaction across network call. Add signal shutdown/drain; stale finalize cannot overwrite newer state.
- Gates: 10 concurrent workers claim disjoint jobs, worker crash after claim recovers, crash after response before finalize allows duplicate with same ID, reaper records ambiguous attempt and honors max attempts, stale token finalize changes zero rows, no stuck job after expiry, shutdown tested.

## M4 — Secure outbound transport and webhook signing
- Implement HTTPS-only URL policy, dial-time resolver validation and pinned dial, original TLS hostname, redirect rejection, disabled proxy, bounded body and deadlines, egress isolation guidance. No custom user headers. Standard Webhooks symmetric HMAC over exact bytes, fresh timestamp; implement CLI signing secret rotation with explicit no-overlap MVP limitation, atomic secret version read at dispatch; recommend scheduled rotation while consumer accepts both keys. Local isolated fake transport/TLS test fixture only; actual public network calls opt-in and never in CI.
- Gates: signature vectors, tampered payload/timestamp/ID fail, redirect does not send secondary request, mixed DNS and private destinations fail, DNS rebinding regression, TLS mismatch fails, no proxy, bounded response, no log leakage. Production dispatch enabled only after security checks pass.

## M5 — Retry policy, replay, admission limits
- Implement full jitter schedule, Retry-After (429/503), terminal classification, dead delivery listing, manual replay idempotency with new generation preserving original event ID; preserve attempts/history; reject non-dead replay and disabled destinations. Per-tenant admission: durable per-minute publish limit and max queued active deliveries, atomic quota under tenant lock; duplicate keys bypass quotas. Global bounded worker concurrency; document fairness limitations. Explicitly return 429 for quota.
- Gates: deterministic policy tests, 429/503 handling, no infinite retries, deadline exhaustion, replay races and lost responses, disabled endpoint blocks replay, tenant quota independence, no bypass via concurrent calls.

## M6 — Observability and operations
- slog JSON logs, Prometheus metrics with bounded cardinality, health/readiness, optional OTel traces (no default external export), graceful stop, pool sizing, startup config validation. Add cleanup CLI (dry-run, retention rules, terminal only, bounded batch), local demo receiver via isolated test fixture. Update operator runbook, migration/backup rehearsal.
- Gates: metrics scrape without IDs/URLs/secrets labels, logs scrubbed, health semantics, config failures, clean start/stop, backup restore to disposable DB, retention never deletes active jobs or idempotency within retention window.

## M7 — Release candidate
- Full test matrix including faults, security, integration/race, generated drift, vuln/license review. Run reproducible k6 load + fault benchmarks, record hardware/config/version/raw summaries. Test Compose from clean checkout, migrate, publish, success, retry, dead, replay, crash. No live customer traffic.
- Gates: all correctness/security gates green; report actual throughput, latency and recovery results (target not promise); no open critical/high defects; release checklist and known limitations in README. If performance target misses, profile and report, not falsify.

## M8 — Production configuration and security hardening
- Follow [ADR-0002](docs/adr/0002-production.md). Preserve the local health-only worker. Provide a standalone production Compose template for an external PostgreSQL, a trusted TLS ingress and a dedicated restricted dispatch network. Dispatch is opt-in.
- Require file credentials, distinct role URLs, verified database TLS, private probes and an explicit worker deny list in production. Separate migration from operator-reviewed grants. Keep the API, signing, lease and queue contracts unchanged.
- Local gates include malformed configuration and redaction tests, Compose profile validation, database privilege checks, isolated PostgreSQL TLS with hostname rejection, release API and dispatch readiness, shutdown, regression, integration, race, fuzz, lint, generation and vulnerability checks. No throughput change or full matrix rerun required.
- Staging must independently prove ingress and egress controls, deployed secret permissions, signed HTTPS capacity and recovery before customer traffic. Local closure does not authorize deployment.

## M9 — Staging and end-to-end HTTPS validation
- Follow [ADR-0003](docs/adr/0003-local-https-staging.md). Exercise a TLS reverse proxy, release API, TLS PostgreSQL, worker, production signer and HTTPS receiver using only synthetic data on an isolated laptop.
- Require verified TLS in both directions, exact persisted webhook bytes, independent signature checks, stable IDs across retries, idempotent publishing, 503 recovery, no redirect following, blocked DNS and invalid certificate rejection. Reconcile durable events, delivery states, attempts and receiver observations.
- Keep all routing substitutes test-only. Require clean shutdown, regression, integration, race and security checks. No external deployment, public traffic, production authorization or repeated M7 load matrix.

## M10 — Monitoring, backup and disaster recovery
- Follow [ADR-0004](docs/adr/0004-recovery.md). Validate private API and worker scrapes, actionable alert rules and a dashboard. Add encrypted logical backups with an independent integrity receipt, a success timestamp and a guarded empty-database restore.
- Rehearse source shutdown and restore into a newly initialized PostgreSQL cluster with new role credentials. Verify schema, grants, pending work, attempts, idempotency, original bytes, signing key recovery, probe behavior and signed HTTPS delivery. Reject altered archives, wrong keys and populated targets. Record observed recovery timings and data outside the snapshot.
- Run monitoring checks, recovery, correctness, integration, race, fuzz and security gates locally. No customer data, external alerts, deployment, production schedule activation, destructive restore or benchmark matrix. Verify off-host retention, notification routing and representative recovery objectives separately.

## M11 — Final production readiness audit
- Review M0–M10 against the contracts, T01–T22, release checklist and evidence. Record findings, severity, disposition, residual risks and a separate decision for local verification and live traffic.
- Fix confirmed critical/high findings within existing contracts. Require regression evidence, clean build, generation, lint, vulnerability, monitoring, integration, fault, recovery, race and fuzz checks. Block release on unresolved critical/high defects or failed required checks.
- Reuse the historical M7 evidence with its original limitations. No performance rerun, external deployment, customer data or VPS. Site-specific verification remains an operator gate.

## M12 — Release packaging and developer experience
- Prepare v0.1.0-rc.1 for local evaluation. Provide a shared offline version flag, Linux and Windows amd64 binaries, allowlisted ZIP contents, dependency notices, SHA-256 checksums and a repeatable build check.
- Document installation, local publishing with idempotency, upgrade and rollback boundaries. Test the sample, version flags, archive integrity, reproducibility, release image and existing correctness, integration, monitoring, race, vulnerability and fuzz gates.
- Keep the M11 traffic hold. No VPS, public publication, tag, customer traffic or repeat of the performance matrix.

## M13 — Self-hosted installation and operational automation
- Prepare v0.1.0-rc.2. Provide one-command local installation from source, independent generated credentials, a dedicated persistent PostgreSQL volume, automatic forward migration and repeatable startup. Preserve existing manual stacks and keep dispatch disabled.
- Support start, stop, restart, diagnosis, interactive tenant/key administration, on-demand encrypted backup and documented scheduling, recovery, upgrade and rollback. Never overwrite existing secrets, silently replace a missing volume or print credentials in diagnostics.
- Exercise a disposable install, failure paths, restart persistence, backup integrity, package checks and the existing correctness, monitoring, integration, race, vulnerability and fuzz gates. No VPS, public release, production activation, scheduler installation or load matrix rerun.

## M14 — Secure internal event delivery
- Prepare v0.2.0-rc.1 and follow [ADR-0005](docs/adr/0005-internal-delivery.md). Keep public-only dispatch in standard binaries. Isolate the opt-in local internal worker, API, database, keys and networks from M13 and production.
- Bind operator-managed subscriptions to tenant, canonical HTTPS URL, fixed service IP and a private CA. Apply configuration without rebuilding Relay. No arbitrary network destinations, public fallback, TLS bypass or tenant-controlled endpoint writes.
- Verify two Docker services, no rebuild on addition, tenant isolation, signing, denial, retry, dead/replay, crash recovery, targeted measurements, existing correctness and release gates. No VPS, public deployment or full benchmark matrix.

## M15 — Persistent example receiver
- Keep the isolated M14 profile and production sender unchanged. Give each example receiver its own PostgreSQL database. Commit a unique inbox entry and the simulated business change together before success.
- Verify duplicate, concurrent, restart, rollback, outage and signature failure paths with disposable data. Retain the M14 delivery and isolation checks. Do not promise exactly-once delivery.

## M16 — Full internal Relay recovery
- Back up the quiesced Relay database and private operator state as one encrypted recovery point. Require an independent trusted digest, a separate recovery key and a clean target. Never overwrite a managed installation or automatically resume dispatch.
- Rehearse a new volume, credential and certificate continuity, restored signed delivery and rejection of corrupt or misdirected restores. Receiver data has a separate lifecycle. Keep the M11 site gates closed.

## M17 — Single-laptop operational hardening
- Harden the managed internal stack only. Bound CPU, memory, processes and logs. Reconcile failed containers only while Docker is active, without starting Docker Desktop or reviving an intentional stop, incomplete apply, restore or manual backup. No public deployment or production policy changes.
- Schedule encrypted M16 backups and provide local diagnostics. Verify isolated failures, volume durability, backup recovery, negative guards and Windows scheduling. Record actual host activation and reboot evidence separately from simulations. M18 capacity and M19 audit remain separate.

## M18 — Local internal capacity
- Measure the unchanged M17 limits on an isolated project with synthetic signed HTTPS deliveries, two persistent receivers and default admission controls. Compare paced fan-out with mixed normal and slow traffic. Record ingestion and delivery latency, resource samples, queue growth, drain and retry counts.
- Require reconciliation of admitted events, successful deliveries and per-receiver effects, no dropped requests, no container restarts or OOM and a bounded drain. Document a conservative local operating point and contention risk. No production SLA or external capacity claim. M19 audit remains separate.

## M19 — Single-laptop audit and slow receiver isolation
- Limit endpoint concurrency in the single internal dispatcher per ADR 0006. Preserve tenant fences, retry policy, signature validation, quotas and public dispatch semantics. Repeat M18 and overload one receiver. Require normal p95 below 2 seconds on both receivers during the M18 mixed load, and on the unaffected receiver under overload. Verify saturated work stays pending without burning attempts.
- Review local authorization, recovery key pairing, backup age, task scheduling and crash recovery. Exercise real database and isolated recovery gates. Verify local activation and record explicit operating limits and a release decision. No remote deployment, Windows reboot or public traffic.

## M20 — Local project integration and offline recovery
- Use this repository's real dev branch as the first local producer. Publish commit IDs only to a dedicated tenant. Verify signed HTTPS journal receipts, replay safety, restarts and restore. No other repository changes or automatic Docker launch.
- Include journal receipts, publisher identity and cursor in encrypted recovery state. Export a fresh verified archive to explicitly selected independent USB storage without the recovery key. Verify the copy against a separately recorded digest. Distinguish a local rehearsal from physical export and disconnection. No live business integration or device-loss claim without separate evidence.

## Local release candidate v0.2.0-rc.2
- Build reproducible standard archives and a separate Windows laptop kit. Verify the extracted kit on an isolated Compose project, including encrypted backup, project identity rejection and readiness. Document first install, semi-automatic operation, upgrade, recovery and rollback.
- Preserve the active RC1 installation, scheduled tasks and volumes. No automatic live upgrade, public distribution, Windows reboot or physical offline backup claim.

## M21 — Local operational monitoring
- Sample the managed internal installation every 15 minutes in the owner's Windows session. Keep Docker startup manual and use a hidden limited task. Skip maintenance and operator pauses. Persist local daily summaries of service health, resource use, queue age, retries, backup digest and age, certificate expiry and bounded log signals. Do not store raw logs, business data or credentials.
- Verify ownership guards, redaction, scheduler and live read-only health. Never start or restart applications from the observer.

## M22 — Intermittent laptop soak
- Use throwaway synthetic Git commits and isolated PostgreSQL and signed HTTPS journal delivery. Re-submit the second event, match both receipts to successful deliveries and clean up only the fixture. No real tenant writes, automatic promotion or physical backup claim.
- Observe for 7 to 14 elapsed days. Record sampled active time, gaps, delivery and effect totals, service transitions, delayed backups, growth and probe failures. Separate initial activation from the longitudinal release review. Investigate missing receipts, duplicate effects, OOM, crashes, stuck work and secret signals before promotion.

## M23 — Missed laptop backups and recovery
- Detect missed local 03:00 triggers even without a pending marker. Coalesce overdue days after successful reconciliation, serialize Windows tasks, respect pauses and manual Docker startup, and suppress delayed duplicates.
- Verify encrypted backup and isolated PostgreSQL recovery with synthetic data, including refusal of unsafe restores and delivery after restart. Check one live catch-up between regular M22 samples without resetting the soak. Offline media remains deferred.

## M24 — Local stable release preparation
- Evaluate RC2 observation evidence read-only, identify blockers and require human review even when checks pass. Exercise elapsed-time boundaries, gaps, alerts, invalid evidence, ownership and consistent delivery counts with synthetic fixtures.
- Record local security findings, package and version consistency, draft changes and isolated installation, upgrade and rollback checks. No promotion, live modifications, external publication or offline export. Track unresolved risks separately from preparation.

## M25 — Windows checkout permissions
- Back up the checkout DACLs to owner-only local storage, verify restoration in a disposable fixture, restrict write access at the Relay root, and audit descendants. Preserve protected state, task definitions, parent and sibling permissions.
- Verify launcher integrity, Git operations, dashboard read access and automatic M22 sampling without restarting services. Keep shared-parent replacement risk visible in the release review. No release or relocation.

## After MVP (new ADR required)
Endpoint fairness/token buckets, zero-downtime dual-signature rotation, HA database/failover, multi-worker endpoint-specific concurrency, partitioning, broker migration only with measured bottleneck, UI, OpenAPI codegen, SDK, RLS defense-in-depth, multiple regions. No exactly-once promise.
