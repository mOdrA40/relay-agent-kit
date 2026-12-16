# Implementation progress

Status as of 2026-12-16: M7 local correctness and security gates passed. The measured performance target was missed. Local Compose remains health-only for the worker.

| Milestone | Status | Evidence / blocker |
|---|---|---|
| M0 Foundation | PASS | Local Windows and Linux checks, PostgreSQL 18.7 Compose integration below |
| M1 Persistence + tenants | PASS | Linux make check and PostgreSQL integration passed. Windows native race linker limitation below. |
| M2 Ingestion + fan-out | PASS | Linux make check and PostgreSQL 18.7 integration passed |
| M3 Delivery + recovery | PASS | Linux make check, PostgreSQL 18.7 race suite and Compose passed |
| M4 Secure outbound + signing | PASS | Linux make check, TLS fixtures, PostgreSQL race tests and Compose passed |
| M5 Retry + replay + quotas | PASS | Linux make check, PostgreSQL 18.7 race and Compose integration passed |
| M6 Observability + operational hardening | PASS | Linux make check, PostgreSQL race integration and Compose restore rehearsal passed |
| M7 Verification + release | PASS (local gates) | Compose lifecycle, PostgreSQL race, fuzz, build and review passed. Performance target missed and matrix coverage is reported below. |

## Evidence log (append, do not fabricate)

- Date / milestone / task:
- Scope and files:
- Decisions and deviations:
- Commands, exit status, test counts or artifacts:
- Skipped checks and reason:
- Open defects and risks:
- Next task:

### 2026-12-14 — M0 Foundation

- Initialized previously unversioned workspace with git init. No commit, push or deployment. Reviewed changes using a temporary Git index and exported source with git checkout-index for clean runs. Normal index untouched.
- Added cmd/relay-{api,worker,admin}, internal/health, db/migrations, db/queries, generated internal/store/db, module and tool pins, Makefile, Dockerfile, Compose, deploy/init.sql, tests/integration/m0.sh and CI. See README and docs/dependency-lock.md for versions and commands.
- Private stdlib health listeners return 200 for liveness and 503 for readiness. No runtime database credentials for API or worker. Goose baseline executes SELECT 1 under a dedicated non-superuser. Only Goose metadata exists. Compose tests the binaries directly. Tenant schema and Go DB integration tests follow in M1.
- Windows amd64, Git 2.55.0.windows.3, GNU Make 3.82.90 (mingw32-make), Git sh, Go 1.27.5. Initial mingw32-make -k check exited 2 when govulncheck detected the older Go on PATH. Prepending the selected GOROOT/bin fixed it. Used 64-bit Strawberry GCC for race because PATH default GCC targets 32-bit. Docker Desktop initially offline and pull interrupted by EOF. Restart and rebuild succeeded with Engine 29.10.1 and Compose 5.8.1.
- mingw32-make generate check exited 0. Docker tools build and Linux amd64 make check on clean source exited 0. Includes gofmt, sqlc drift, go vet, golangci-lint (0 issues), unit and race tests, govulncheck (no vulnerabilities found), all three builds, go mod tidy -diff, go mod verify and go list -m all. go test -count=1 -json ./... recorded 22 passing test and subtest entries (7 top-level). A temporary extra query in a clean copy made generate-check exit 2 as expected. Removing the fixture restored exit 0.
- docker compose config -q and mingw32-make test-integration on clean source exited 0. Real PostgreSQL 18.7 on tmpfs, version 1 applied once, second migrate logged applied=0, make smoke passed for both processes, UID/GID 65532, both stopped with exit 0. Test stack removed without touching persistent DB volumes.
- Remote GitHub Actions not executed. No real webhook traffic. M6 recovery drills and M7 benchmarks are out of scope. Next task after review is M1 persistence and tenant access.

### 2026-12-14 — M1 Persistence and tenant access

- Rechecked M0 from its isolated export with mingw32-make check test-integration, exit 0. Reviewed the M1 source and sqlc output using a separate Git index. No commit, deployment, customer credentials or outbound webhooks.
- Added migration 00002, tenant and endpoint queries, generated pgx bindings, tenant-locked transactions and pool deadlines. Added internal/auth, internal/httpapi, internal/webhook, API startup and private readiness, provisioning and rotation commands, DB roles, Compose and tagged CI tests. Updated README, runbook, contracts and dependency record.
- CLI secrets require a terminal. SHA-256 covers the full high-entropy API token. AES-256-GCM authenticates tenant ID, endpoint ID, signing version and master key ID. Cursor HMAC is scoped to the endpoint list and tenant. Static registration never dials. No event tables, worker processing or delivery behavior.
- Host go test -count=1 -json ./... exited 0 (23 top-level, 38 including subtests). mingw32-make generate generate-check fmt-check, go vet -tags=integration ./..., golangci-lint run --build-tags=integration ./..., go mod verify, go mod tidy -diff and govulncheck -tags=integration ./... exited 0. No vulnerability reported. The Testcontainers and Moby test packages are absent from go list -deps ./cmd/....
- First Compose HTTP check failed (exit 1) because an internal-only Docker network did not publish a host port. Added a separate API bridge with masquerading disabled. Only the API port is mapped to host loopback. Host mingw32-make test-integration then exited 0. No production firewall assurance.
- Testcontainers with PostgreSQL 18.7 verified migration 1 to 2, repeat migration, role restrictions, SHA-256 digest, AES-GCM round trip and rotation, missing/foreign/revoked credentials, composite FK and URL immutability, rollback of invalid subscription, soft disable and cursor scope. With 99 enabled endpoints, eight concurrent creates yielded one 201 and seven 429. A different tenant could still create. TESTCONTAINERS_RYUK_DISABLED=true go test -race -tags=integration -count=1 -timeout=3m -run TestTenantAccess ./cmd/relay-admin exited 0.
- Windows mingw32-make -k check and serial retry exited 2. The Windows linker received Access is denied opening the race executable for internal/httpapi in TEMP. Other native race packages passed. No system security settings changed.
- Linux amd64 docker run with the pinned tools image and clean source export, make check exited 0 including all race tests, sqlc drift, lint, govulncheck and build. Final clean export mingw32-make test-integration exited 0, including the rollback test and the Compose non-TTY key refusal check (zero rows created). Temporary test containers and networks were removed. No remote GitHub Actions run. Full release and production network checks remain future work.
- Next after review is M2 durable ingestion and fan-out. M1 ends here.

### 2026-12-14 — M2 Durable ingestion and fan-out

- Implemented on local branch dev from M1 commit 8c0b2af. Migration 00003 adds events, deliveries and delivery_attempts. Existing migrations are unchanged. Updated sqlc, pgx store, API routes and contracts, DB grants, Compose and operator docs. Dependency and tool pins are unchanged.
- Publish locks the tenant row, checks the SHA-256 of the original request, and inserts the event and eligible deliveries in one transaction. The stored envelope uses the DB transaction timestamp and preserves JSON number precision. Status 202 is written after commit. Delivery and attempt cursors are bound to tenant and filters or parent delivery. Get endpoints expose metadata only.
- Rechecked M1 on its exported source with Linux make check and Windows go test -tags=integration -count=1 -run TestTenantAccess ./cmd/relay-admin. Both exited 0.
- On Windows, go test -race -tags=integration -count=1 -timeout=3m ./cmd/relay-admin exited 0. The suite covers 50 concurrent identical publishes, byte mismatch, zero subscribers, disabled endpoints, shared tenant locking, rollback at commit, discarded response and same-key retry, metadata projections, pagination and tenant foreign keys. The commit failure is injected with a deferred trigger on disposable PostgreSQL. The lost response test simulates a failed write after independent verification of committed rows. It does not induce an ambiguous COMMIT connection failure.
- go vet -tags=integration ./..., golangci-lint run --build-tags=integration ./..., and govulncheck -tags=integration ./... exited 0. No lint issues or vulnerabilities were reported. HTTP unit tests cover 256 KiB accepted and 256 KiB plus one byte rejected.
- Linux make check on an exported source tree exited 0, including format, sqlc generation drift, vet/lint, unit/race, vulnerability scan, build and module verification. Windows mingw32-make test-integration exited 0, including PostgreSQL 18.7, blank Compose migration, repeat migration, unauthenticated API, health and shutdown. Remote GitHub Actions was not run. No remotes are configured. M3 follows on dev.

### 2026-12-14 — M3 Durable worker and crash recovery

- Continued on dev from dc4f5ee. Re-ran the M2 tagged PostgreSQL suite from a clean export with `go test -tags=integration -count=1 -timeout=3m ./cmd/relay-admin`, exit 0.
- Added queue queries, generated sqlc, a scoped pgx store, a bounded worker and retry policy. Queue transitions use the existing schema without a new migration. The worker role is NOLOGIN in local Compose and receives only the columns needed by the queue. No dependency changes.
- The claim transaction reserves the delivery and inserts its started attempt before returning work. Finalization checks DB time after obtaining the delivery lock. Reaping first handles expired leases and then overdue queued work in separate bounded selections. Retry uses bounded full jitter and the original attempt budget and lifetime.
- Standard binaries have no sending transport and reject simulation. The integration-tagged worker can use an in-process synthetic 204 transport on disposable data. No external webhook requests. Drain stops new claims, gives in-flight work time to finish, and cancels cooperative operations once its deadline expires.
- Tagged vet, lint, govulncheck and the tagged simulation build exited 0. Lint reported zero issues and govulncheck reported no vulnerabilities.
- Linux `make check` from an isolated source export exited 0, including generation drift, format, vet/lint, unit/race, vulnerability scan, build and module verification. Windows `go test -race -tags=integration -count=1 -timeout=3m ./cmd/relay-admin` exited 0 (61.932s). It covered 10 simultaneous claimers, a locked row skipped during claim, rollback on claim commit failure, recovery of reserved and sent-but-unfinalized attempts, stable event ID and bytes, stale and foreign fencing, expiry, disabled endpoints and draining a committed attempt. Crash tests stop at operation boundaries and advance DB leases. They do not kill an OS process.
- Windows `mingw32-make test-integration` exited 0. Compose verified migration, liveness, shutdown, a NOLOGIN worker role and rejection of simulation by the standard image. Remote GitHub Actions and production dispatch were not exercised. M4 is the next milestone on dev.

### 2026-12-14 — M4 Secure outbound transport and webhook signing

- Continued on dev from 9de7eb3. Re-ran the M3 PostgreSQL worker race tests from a clean export with `go test -race -tags=integration -count=1 -run '^TestWorker' ./cmd/relay-admin`, exit 0.
- Added HTTPS transport and signing, an atomic lease-scoped signing snapshot, worker wiring, CA roots from the pinned builder image, and egress and rotation instructions. No migration or dependency change. The existing tenant-scoped CLI rotates the signing secret atomically and dispatch uses the version read from the database.
- Enabled explicit `relay-worker dispatch` with the dedicated role in configured environments. Compose remains health-only with a NOLOGIN worker role. The transport applies HTTPS/443, verifies TLS against the original host, validates all resolved addresses and pins one literal, blocks configured CIDRs, ignores proxies, does not follow redirects or reuse connections, and bounds headers and response-body reads.
- The official Standard Webhooks PHP vector and an independent HMAC reference passed. Local TLS and resolver fixtures exercised URL/DNS policy, changing DNS answers, TLS name mismatch, redirect and proxy controls, exact stored body, timestamp refresh, response bounds, and sanitized transport errors. No network requests to public receivers. The fixture deliberately maps the validated literal to a local test socket using private test dependencies.
- Tagged vet, lint and govulncheck exited 0. Lint reported zero issues and govulncheck reported no vulnerabilities. Production egress firewall and actual public delivery were not exercised.
- Linux `make check` on a clean export exited 0, including generation drift, vet and lint, unit and race, build and module verification. Windows `go test -race -tags=integration -count=1 -timeout=3m ./cmd/relay-admin` exited 0 (64.869s). The rotation suite verified that an already-claimed delivery reads the new key and that stale, disabled, foreign and insufficient lease claims cannot read signing material. Windows `mingw32-make test-integration` exited 0 and built the scratch image with CA roots. GitHub Actions remote was not run. M5 follows on dev.

### 2026-12-14 — M5 Retry policy, replay and admission limits

- Continued on dev from 84e44c8. Re-ran the M4 PostgreSQL signing snapshot test from a clean export with `go test -race -tags=integration -count=1 -run '^TestSigningSnapshot' ./cmd/relay-admin`, exit 0.
- Added forward migration 00004, sqlc queries and scoped grants. Publish and replay share tenant-locked admission at 1,000 new requests per UTC minute and 10,000 active deliveries per tenant. Existing idempotency receipts are checked before reserving capacity. Rejections leave no event, delivery or admission charge. The active limit does not block zero-fanout events. Replay requires the latest dead generation on an enabled endpoint and keeps the event ID, original attempts and payload. Dead deliveries use the existing state filter.
- HTTPS transport parses Retry-After for 429 and 503 as delta seconds or an HTTP-date and passes only bounded delay metadata. The worker honors the greater of jitter and receiver delay. PostgreSQL enforces expiry and attempt budget. The bounded worker pool is shared across tenants per process and makes no strict fairness guarantee.
- Linux `make check` on the exported source exited 0. Tagged vet, pinned lint and govulncheck exited 0. The native Windows HTTP race invocation hit an access error for its temporary executable. Building it explicitly with `go test -race -c -o .tools/m5-http-race.exe ./internal/httpapi` and executing that binary passed. The first direct invocation had an unquoted flag and the quoted rerun passed.
- Full Windows PostgreSQL race suite exited 0 (85.354s). A focused race rerun with final replay/admission assertions exited 0 (21.585s). It verified same-key and distinct-key replay races, unchanged attempt history, cross-tenant refusal, disabled endpoint refusal, lost response recovery, rate cap and idempotency, independent tenant limits, and eight publishes contending for the last active slot (one 202 and seven 429). Retry-After fixture and deadline checks passed.
- Windows `mingw32-make test-integration` exited 0. Compose verified migration 00004 on a fresh database, repeat migration and health-only worker startup/shutdown. No public webhook traffic, remote CI run or deployment. M6 is next on dev.

### 2026-12-14 — M6 Observability and operations

- Continued on dev from 530bd2c. Rechecked M5 replay and admission from a clean export under PostgreSQL race detection, exit 0 (11.695s).
- Added private Prometheus metrics with fixed allowlists and a bounded aggregate queue scrape on the dispatch worker. API acceptance metrics count only new committed events. Worker reaped metrics combine expired leases and overdue work. Added JSON logs, private probe commands and validated pool, timeout, log level and worker settings. Prometheus client pinned to v1.25.0. Optional OTel tracing was omitted. No public telemetry exporter or new schema migration.
- Added tenant-scoped cleanup under an existing authorized admin role. Dry-run is the default, `--apply` is explicit, and retention is at least 168 hours. One transaction locks the tenant and removes a bounded number of complete terminal event groups and expired admission buckets. Child rows are removed before parents. Existing volumes must reapply local role grants. No retention was run on real data.
- Tagged vet, lint and govulncheck exited 0. PostgreSQL 18.7 native race suite exited 0 (84.393s). Focused `TestRetentionAndQueueMetrics` race rerun with the final fixture exited 0 (7.945s). It verifies dry-run, the bounded batch, event groups with active siblings, foreign data, fresh idempotency, recent attempt/replay history and queue metrics under the limited worker role.
- Linux `make check` from an isolated export exited 0, including formatting, sqlc drift, vet/lint, unit and race, vulnerability scan, build and module verification. The TLS demo receiver verified signature validation and event deduplication in-process. No vulnerability was reported.
- Windows `mingw32-make test-integration` exited 0. Compose confirmed private probes and absent public metrics, durable pending state after worker restart, liveness and readiness diverging when PostgreSQL stopped, and clean shutdown. A pg_dump/pg_restore rehearsal used a separate database within disposable PostgreSQL and verified event bytes, queued delivery, migration metadata, grants and a composite tenant foreign key. No remote CI, production deployment, public webhook traffic or production restore. M7 follows on dev.

### 2026-12-16 — M7 Release candidate verification

- Continued on dev from d94e8df. Rechecked the M6 tagged PostgreSQL race suite, exit 0 (61.405s). No runtime feature or migration change. Added a tagged Compose lifecycle fixture, bounded fuzz tests, a local receiver cancellation test, benchmark tooling, CI jobs and release checklists.
- Linux `make check` on the final code export exited 0. Tagged vet, golangci-lint and govulncheck exited 0 with no lint issues or vulnerabilities reported. Windows PostgreSQL full integration race exited 0 (85.970s). `make test-fuzz` exited 0 for URL policy, Retry-After and HMAC reference. Runtime Go dependency license files were reviewed.
- `mingw32-make test-integration` on a clean export exited 0. Compose published and delivered synthetic events, observed retry and dead states, replayed successfully, and recovered a claim after a tagged worker process was killed with exit 137. Fixture lease advancement plus recovery took 8 seconds. Compose also restored the disposable backup and recovered readiness after PostgreSQL resumed.
- An exploratory k6 run was stopped after finding fsync disabled by the test module default. The benchmark now verifies durability settings. The first sustained run offered 1,000/s and accepted 256.24/s at p95 2,434.62 ms. The queue drained all 35,506 committed deliveries. The local CPU and PostgreSQL profile observations are recorded in docs/release/benchmark.md.
- All six recorded k6 runs exited 0 with durable PostgreSQL settings. The three sustained target runs accepted 251.72–270.53/s at p95 2,210.85–2,434.62 ms. The slow 100/s, fault 250/s and 64 KiB normal 500/s profiles are supplemental short runs. All recorded deliveries finished. Raw summaries are under docs/release/results. The multi-hour Cartesian matrix was not run. No reachable vulnerability was reported by govulncheck. No public traffic, remote CI run or deployment. M7 ends the plan.
