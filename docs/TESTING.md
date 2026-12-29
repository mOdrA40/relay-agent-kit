# Verification strategy

## M25 checkout permissions

On Windows NTFS use PowerShell 7.2 or later for
`pwsh -NoProfile -File tests/laptop-acl.ps1`. The disposable fixture checks
inherited permissions, protected state, unchanged sibling and parent,
backup identity and digest, full DACL rollback and hard-link rejection.
Keep the live tree separate. [The operator procedure](runbooks/WINDOWS-ACL.md)
uses Audit for read-only verification. Run the M24 fixture as well to
distinguish checkout and parent failures.

## M24 local release review

Run `powershell.exe -NoProfile -NonInteractive -File tests/laptop-readiness.ps1`
from the checkout. The fixture uses synthetic snapshots in memory, including
the exact seven-day boundary, stale or incomplete samples, foreign ownership,
backup expiry, probe failures, aggregate drift, ACL and version blockers.
It must exit 0 without invoking Docker or reading production state.
For a separate read-only review of local evidence see [M24](release/M24.md).
Exit 1 from the live review means a release blocker, even when the fixture passes.

## M21 and M22 on Windows

Use [the observer runbook](runbooks/OBSERVATION.md) for the live schedule.
From the trusted checkout, run `powershell.exe -NoProfile -NonInteractive -File tests/laptop-metrics.ps1`
and `powershell.exe -NoProfile -NonInteractive -File tests/laptop-observe.ps1`.
They simulate service failures, expiry, digest changes, privacy signals, timing,
interruption and daily rollover. The Windows CI job runs both scripts and
`go test -race -count=1 ./...`, including the observer launcher and concurrent
HTTP requests during metrics collection. For local Windows amd64 builds,
select a 64-bit MinGW-w64 compiler via `CC` in the current shell. If Go
cannot open a linked test executable, the package has not run. Check the
Windows job for the same commit and investigate local file access separately.

### Local race tests with Docker Desktop

With Docker Desktop already running in Linux mode, run the following from
PowerShell on the laptop with Git for Windows and Strawberry GCC x64.
The environment changes apply only to the current shell.

```powershell
$env:Path = "$(go env GOROOT)\bin;C:\Program Files\Git\bin;C:\Program Files\Git\usr\bin;C:\Strawberry\c\bin;$env:Path"
$env:CC = 'C:\Strawberry\c\bin\gcc.exe'
mingw32-make test-race-docker
```

The explicit target runs the Linux suite in BuildKit and then builds the
Windows launcher packages and runs their available Windows tests. The
dependency stage may download verified modules. The race stage always
runs afresh with networking disabled and a read-only source mount. BuildKit
retains build cache. No tagged image, Compose stack or volume is required.
Keep the native Windows CI job and `make test-race` for full Windows evidence.
Do not disable antivirus or add exclusions. If local native builds remain
blocked, check the antivirus event history for the specific test executable.

### Live observer verification

The real smoke test uses `observe-task.ps1 run` followed by a scheduled
sample. Check task exit codes, the 2/2/2 totals and no second probe in
the same interval. Compare managed Docker IDs and the live journal before
and after. The Bash probe is Windows-only and needs the running RC2 images.
Neither the isolated smoke nor simulated days prove long-term stability.

## Docker test cleanup

Run `make test-integration` or `make bench` from the repository root.
The Go fixtures use Testcontainers cleanup first. A shell exit trap also
removes containers bearing only the current run's random `relay.test.run`
label and their anonymous volumes. The Windows sizing driver owns this
step when the tools image has no Docker CLI. Its Go caches now use anonymous
volumes, so a new sizing run may need to download and compile modules again.
Direct `go test` runs do not install the outer trap.

Compose, staging and recovery tests remove their own temporary image tags.
Run `sh tests/integration/cleanup.sh` to verify both successful and failing
commands while preserving a separate run's container. A hard kill of the
outer shell or a Docker outage can still leave resources behind. Check
ownership before removing leftovers. Shared BuildKit caches are deliberately
outside these traps. No scheduled global prune runs on the laptop.

### Windows build cache

Before Compose integration, staging, recovery, laptop and journal tests,
the laptop benchmark and the Windows kit drill, Make runs
`relay-cache-maintenance` once per invocation on Windows. It uses the local
`desktop-linux` named pipe only while Docker Desktop is open. No extra
scheduled task, login process or change to the backup/watchdog is needed.
Direct shell calls bypass the Make hook.

The automatic sweep considers private, reclaimable BuildKit records last
used at least seven days ago. It recognizes specific Relay build commands
and their immediate Go build parent only when all observed children match.
It rechecks each full ID and applies the BuildKit age filter on deletion.
Unknown steps, shared layers and generic module caches can remain.
This is retention by age, not a disk quota. Subsequent builds can take longer.
The sweep never manages images, containers, networks or volumes.

- Preview aged records with `powershell.exe -NoProfile -File deploy/laptop/build-cache.ps1 -Automatic`.
- Run the same policy with `mingw32-make relay-cache-maintenance`.
- Omitting `-Automatic` previews eligible records of every age. Adding
  `-Apply` to that manual command also removes recent eligible cache.
- Run `powershell.exe -NoProfile -File tests/laptop-build-cache.ps1` for
  simulated policy and command checks without contacting a daemon.

Keep the current and rollback image tags, both managed configuration
directories and their named PostgreSQL volumes. A retired local profile
with its containers removed has zero volume links. Global volume pruning
could destroy that database. To reuse the old profile, review its matching
source revision, configuration and backup before rebuilding it.

## M17 laptop

Run `make test-laptop` with a free 172.30.84.0/24 subnet. It uses a
disposable project, checks runtime resource limits, kills only fixture
containers and tests restart guards, tenant persistence, authenticated
archives, stale receipts and explicit operator stop. On Windows additionally
run `powershell.exe -NoProfile -File tests/laptop-tasks.ps1` for task XML
and ownership checks with an in-memory scheduler, then
`bash tests/integration/laptop-windows.sh` for the PowerShell entry point
with private temporary storage on subnet .85. The Windows fixture ages only
its own enable marker, checks catch-up without a pending file, decrypts both
archive members and requires an unchanged receipt and one archive after a
late trigger and another watchdog run. The dispatcher tests cover the 03:00
boundary, contention, invalid receipts, offline manual requests and retry.
Use `bash tests/integration/internal-recovery.sh` separately for a synthetic
restore on subnet .82 with a new cluster and a pending delivery. Neither test restarts Windows
or Docker Desktop. Check actual registration and logon separately using
the [laptop runbook](runbooks/LAPTOP.md).

## M15 and M16 internal delivery and recovery

Run `make test-internal` with Docker Linux, Compose, Git Bash or Bash,
GNU utilities, OpenSSL 3 and Go. The disposable .81 network exercises
two PostgreSQL-backed consumers. Check the inbox and effect rows after
an interrupted response, receiver restart, concurrent redelivery, a
constraint failure after inbox insertion, tampering and a database outage.
The receiver probe uses synthetic keys inside the isolated network only.

Run `make test-internal-recovery` on a free .82 subnet. The fixture keeps
the source volume, rejects unsafe backups and restore inputs, and checks
the target cluster identifier, private files, queue, credentials and
signed delivery after explicit start. No existing checkout state is used.
The receiver starts empty because the test event has never been delivered.
See the [internal recovery procedure](runbooks/INTERNAL-RECOVERY.md)
before recovering an installation with prior delivery history.

## M13 managed installation

Use `make test-local` from the source checkout. It copies build inputs
to a private temporary directory, creates a new project on an ephemeral
loopback port and cleans up only that fixture. It exercises repeated
setup, conflicting ambient settings, interactive-key safeguards, a
persisted tenant across restarts, failed diagnostics while stopped,
configuration mismatch, lock contention and encrypted archive checks.
Use the [operator guide](runbooks/LOCAL.md) for the terminal-only key
workflow. The independent-cluster restore remains part of M10 integration.

## M12 local release candidate

Use `make release-smoke` on an amd64 host with Linux containers.
It builds and rechecks three archives, verifies checksums, checks the exact
standard ZIP contents and builds the internal commands from the extracted
laptop kit. On Windows also run `mingw32-make release-laptop-windows`
to exercise PowerShell extraction, setup, backup and project guards in
an isolated directory on 172.30.85.0/24 with no task registration.
The standard smoke test runs extracted Linux binaries and example in an
isolated PostgreSQL fixture. Require one event after two 202 responses,
no deliveries without subscriptions and HTTP 401 after revocation.
The fixture seeds a synthetic key digest because normal key creation
requires a terminal. No production authentication setting changes.
On Windows also run the [native version checks](release/INSTALL.md).
The [release notes](release/rc.md) explain build inputs and limitations.

## M11 readiness audit

Use the [audit evidence and site checklist](release/readiness.md).
`make check` includes the alert counter baseline regression.
`make test-integration` includes the production role and recovery failure
tests. Run `make monitoring-check` separately for the rule expressions.
The matrix is historical evidence and is not a timing gate.

## M10 monitoring and independent cluster restore

Run `make monitoring-check` and `make recovery` on Linux or their
`mingw32-make` equivalents on Windows. The latter includes M8 and M9.
CI runs the alert tests and includes recovery in `make test-integration`.
The recovery rehearsal starts an isolated Prometheus sharing the
fixture's network namespace to verify live API and worker metrics.
It verifies a failed dump leaves the last success metric unchanged.
The synthetic source stops and a fresh cluster must have a different
system identifier. A committed post-backup marker must be absent.
The original queued event must retain its ID, exact bytes and key.
After the signed confirmation, the combined fixture must contain two
events, seven terminal deliveries and eight attempts. See the
[runbook](runbooks/RECOVERY.md) for negative cases and timing boundaries.

## M9 local HTTPS staging

Run `make staging` from the repository root with GNU Make, a POSIX shell,
awk and Docker Linux. On Windows, use Git Bash tools and `mingw32-make`.
The build uses the pinned Go image and the PostgreSQL digest from
`compose.yaml`. The standalone run does not require a pre-existing stack,
external account, host CA change or host port. The same rehearsal runs
inside `make test-integration` in CI. No staging service is deployed.

The disposable PostgreSQL container has networking disabled except loopback.
M8 first checks the ordinary release processes. Once the release worker
stops, a separate race-enabled Go test binary starts the worker using the
production queue, configuration checks, vault, signer and HTTPS sender.
The release API remains live behind a local test TLS proxy. See
[ADR-0003](adr/0003-local-https-staging.md) for test-only DNS, trust and
socket substitution. The receiver checks SNI, Host, method, media type,
timestamp freshness, stable ID and HMAC independently. The test compares
every received body to the stored bytes. No external DNS answer is used.

The client rejects an untrusted ingress certificate. Metrics and probes
return 404 through the proxy. Unauthenticated access returns 401. The
same publish key and bytes return the same 202 receipt twice. A changed
body with that key returns 409. The database must contain just one event.

| Destination | Expected observation | Delivery |
|---|---|---|
| Success | One signed HTTPS request, 204 | succeeded |
| Retry | 503, at least one second delay, fresh signature timestamp and 204 | succeeded |
| Redirect | 302 with no follow-up request | dead |
| Wrong TLS name | One rejected handshake, no HTTP request | dead |
| Mixed DNS | Public and loopback answers rejected before dial | dead |
| Organization deny list | Pinned candidate denied before dial | dead |

Require five dials, four signed HTTP requests, six terminal deliveries
and seven durable attempts. The script exits nonzero on disagreement.
It also rejects tampered signatures, changed bytes, duplicate headers
and stale timestamps using a fixed independent reference vector.
The cluster, certificates and temporary credentials live only in the
disposable fixture. On failure inspect the failed check and Docker
availability, then rerun the standalone command with fresh state.
No latency or capacity claim follows from this functional test.

## Earlier regression coverage

M8 runs as part of `make test-integration`. The standard Compose harness
checks the production service profiles, rejects an empty deny list and
exercises the operator grant script in a rolled-back transaction. The
TLS fixture copies the standard binaries to a PostgreSQL container with
no external network and a fresh cluster on temporary storage. It checks
hostname mismatch, rejection of local grant mode, migration, admin access,
unsafe role defaults, TLS sessions, readiness and shutdown. Its M9 extension
sends only loopback webhooks. The operator's ingress and firewall remain
outside these tests. Unit tests
cover secret sources, redaction, file bounds, role and URL validation.

M7 extends the Compose smoke test through publish, delivery success, retry,
dead state, replay, SIGKILL and recovery. Run `make test-fuzz` for bounded
fuzzing and use the [release matrix](release/verification.md) for evidence.

M6 exercises structured log redaction, bounded metric labels, cleanup dry-run
and deletion under the admin role, and a local TLS receiver that verifies and
deduplicates a signed event. The Compose smoke test rehearses pg_dump and
pg_restore on disposable PostgreSQL, then verifies liveness and readiness
diverge after stopping the DB. No production data or external telemetry is used.

M5 covers T09, T10, replay isolation in T11, and T18. Local TLS fixtures test
Retry-After delta seconds and HTTP dates. PostgreSQL tests race replay requests
with identical and distinct keys, simulate a lost response, exercise the
last active delivery slot, and verify rate-cap responses and tenant independence.

M4 uses official signing vectors, independent HMAC checks, controlled resolver
and dialer fakes, and an isolated TLS receiver. PostgreSQL tests verify the
current secret version after rotation and ensure stale, disabled and foreign
claims cannot read signing material. CI sends no requests to public receivers.

M3 exercises T04–T08 with PostgreSQL 18.7. Crash cases stop at the operation
boundary and advance the lease on the disposable database. The worker-loop
test observes committed attempt history from a separate connection before a
simulated send returns, then verifies finalization while draining. Compose
checks that the standard image rejects simulation and that its worker role
cannot log in.

`make test-integration` runs the tagged Testcontainers suite in cmd/relay-admin and a separate Compose smoke test. Testcontainers uses a loopback port with random credentials and explicit test cleanup. The Make target disables the Ryuk sidecar. Check for orphaned test containers if forcibly interrupted. Compose uses a separate tmpfs database and checks blank migration, role, repeat migration, health, unauthenticated API and shutdown. The Go tests cover a baseline upgrade, constraints, scoped credentials, encryption, rollback, disabled endpoints, pagination and concurrent admission. The database restore rehearsal uses a second database in the disposable cluster.

Unit tests are table-driven; inject clock/randomness and fake HTTP transport. Real PostgreSQL integration tests (Testcontainers) verify locking, constraints, transactions, migrations, and concurrent behavior. No mock DB substitutes. Use context deadlines and synchronization barriers rather than arbitrary sleeps; isolate DB per suite; clean containers. Test network via controlled fake resolver/dialer and local TLS fixture, never external services in CI.

| ID | Required scenario | Expected invariant |
|---|---|---|
| T01 | concurrent identical publish keys (50 calls) | one event, one generation-0 delivery per eligible endpoint, same response |
| T02 | same key different bytes | 409; original untouched |
| T03 | failure before commit / lost response after commit | rollback all or retry sees committed event, no partial fanout |
| T04 | 10 worker goroutines/processes claim concurrently | no simultaneous valid claim token per delivery |
| T05 | kill worker after claim, before HTTP | lease expires; ambiguous attempt; retries within budget |
| T06 | receiver commits side effect, worker dies before finalize | duplicate possible, same webhook-id; sample receiver dedups |
| T07 | stale finalize after reaper/new claim | zero rows mutated; new attempt remains authoritative |
| T08 | repeated crashes/expiry | no unlimited attempts; terminal dead after budget/deadline |
| T09 | HTTP 2xx/3xx/4xx/5xx, timeout, Retry-After | correct classification and bounded jitter; no redirect |
| T10 | replay race, repeated key, lost replay response | only one next generation; same key stable; old attempts intact |
| T11 | foreign endpoint/event/delivery/attempt/replay access | 404, no info leak; composite FK rejects mismatched tenant |
| T12 | invalid/revoked API keys, secret encryption and rotation | access denied; no plaintext persisted, tamper fails |
| T13 | signature vector, changed raw bytes/timestamp/id | independent HMAC verification; tamper rejected |
| T14 | prohibited IPv4/v6/mapped/CGNAT/metadata, mixed DNS | fail closed; dial not reached |
| T15 | DNS rebinding, redirect, proxy environment, TLS mismatch | only validated literal dial; no secondary requests; TLS checked |
| T16 | oversized payload/response, invalid JSON, slow endpoint | bounded memory/time, appropriate error |
| T17 | disabled endpoint, concurrent publish/disable | serialized snapshot; disabled pending cancelled; in-flight documented |
| T18 | tenant quotas under concurrent publish/replay | atomic reject with no partial writes, tenant independence |
| T19 | shutdown, DB unavailable, reconnect | no new claims after drain; leased work recoverable; readiness truthful |
| T20 | cleanup with active and terminal events | no deletion of active or within retention; dry run safe |
| T21 | migration from blank and prior schema, backup restore | data and constraints preserved; no unapproved destructive actions |
| T22 | logs, metrics, traces | no payload/token/URL/secret leakage, bounded label cardinality |

Run `go test ./...`, `go test -race ./...`, `go test -tags=integration -count=1 ./...` (choose consistent build tags in M0; also run integration race for queue tests), `go vet ./...`, `govulncheck ./...`, fuzz parser/signing/policy inputs for bounded time, `sqlc generate` drift, pinned lint. CI must fail if required integration suite is skipped. Report command, environment, exit and relevant counts. Tests that need Docker fail/mark gate blocked rather than silently skip in CI.

## Internal laptop capacity (M18)

Run `make bench-laptop` from the repository root with Docker already active,
Go, Bash, OpenSSL and the prerequisites of `make test-internal`. On Windows
use Git Bash and `mingw32-make bench-laptop`. Reserve 172.30.85.0/24.
The driver creates a disposable managed project, a random loopback port,
a tenant with synthetic credentials and two isolated HTTPS receivers with
their own PostgreSQL volumes. It does not install tasks or use live routes.
Do not run concurrently with other heavy tests. Check fixture cleanup if
the outer process is interrupted.

The fixed-rate driver sends 1,024-byte HTTP bodies. Each stream allows 32
outstanding calls and fails on missed slots, bad receipts, repeated IDs,
unexpected fan-out or HTTP errors. Warm up with 50 events at 5/s. Measure
600 at 10/s to both receivers, then simultaneously send 60 at 2/s to both
and 240 at 8/s to orders only. Orders waits three seconds after the first
commit for each slow event. Each phase must drain within the 90-second
polling budget. Compare sorted event IDs per endpoint with
both inbox and effect tables. Check all seven containers for restarts and
OOM. See [local results](release/laptop-capacity.md) for interpretation.

### M19 regression gate

The same command now also gates normal mixed-load p95 below two seconds
per receiver and adds a 12-second burst of 14 slow events/s to orders and
2 normal events/s to both. Check the UTC admission window first. Require
an observed sample of 28 orders leases with more due orders pending,
no sampled endpoint above 28 leases and billing p95 below two seconds
during saturation. Reconcile again at 1,142 events and 1,876 deliveries.
The saturation bound applies to one worker, not an arbitrary replica set.
The latency threshold is a local regression check, not a public SLA.

Run `make test-integration`, `make test-laptop`, `make test-internal-recovery`
and `powershell.exe -NoProfile -File tests/laptop-tasks.ps1` separately.
Include `go test -race -tags=internaldelivery ./cmd/relay-worker ./internal/registry ./internal/cmd/apply`
because the default binaries do not include the private sender.

## Git journal and removable backup (M20)

`make test-journal` uses temporary Git commits, a dedicated tenant and
isolated subnet 172.30.86.0/24. It checks repeat sync, credential and
receipt recovery from a copied archive, fresh storage and a new signed
delivery after restore. `go test -race ./internal/cmd/journal` exercises
concurrent deduplication and malformed or unsigned requests.
`powershell.exe -NoProfile -File tests/laptop-offline.ps1` uses disposable
certificates, real CMS encryption and simulated disk discovery. This test
cannot certify a physical USB copy. See [operator steps](runbooks/JOURNAL.md).

## Benchmark (M7)

Record CPU/RAM/OS, Go/PG patch, DB settings, pool, worker count, disk, payload, fanout, receiver delay, source commit, run parameters. Use isolated receiver and DB; test 1 endpoint and 5 endpoints/event separately, 1KiB and 64KiB. Warm up 30s, measure 2–5 min, drain, repeat >=3. Run normal, slow (e.g. 500ms), and failure (e.g. 10% 503) profiles. Use k6 open-model arrival rates 100/250/500/1000 events/s with quotas explicitly adjusted in isolated benchmark config. Track accepted rate, end-to-end delivery rate, p50/p95/p99 ingestion and dispatch latency, queue lag/depth, retry/duplicate rates, CPU/RAM and DB connections. Check event counts/delivery state reconciliation after drain. Benchmark target: 1000 accepted events/s sustained for 2 min, single endpoint, 1KiB, p95 ingestion <100ms and no loss of committed events; not a guarantee, disclose misses and saturated resource. Separate correctness from performance; never bypass durable commit, quotas, signing or security to hit score. If using isolated test transport, label that profile clearly; do not equate with production HTTPS performance.
