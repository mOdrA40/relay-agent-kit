# M11 final production readiness audit

Reviewed on 2026-12-22 from `9944572` on dev. The scope is a self-hosted
Relay installation on one laptop, with synthetic data. See the
[execution log](../../PROGRESS.md#2026-12-22--m11-final-production-readiness-audit)
for the tested changes, commands and outcomes.

**Customer traffic remains on hold.** This review found no confirmed
critical or high defect remaining in the reviewed paths. The site checks
below require evidence from the actual deployment. Passing on one host
cannot establish those controls or a service level.

## Evidence by milestone

The [T01–T22 map](verification.md) identifies the tests behind each
contract. Test processes and PostgreSQL use disposable data. The normal
release worker has no simulated transport.

| Area | Checks and boundaries |
|---|---|
| M0 | Reviewed pinned tools, CI actions, Docker build inputs, non-root runtime, Compose profiles and migration ordering. Checked clean export, module verification, sqlc drift, lint, build and smoke. Runtime modules and migrations are unchanged since M7.1. See [dependency review](verification.md#dependency-review) and [tool pins](../dependency-lock.md). |
| M1 | T11–T12 and T21 cover role separation, cross-tenant lookup, composite keys, key revocation, encrypted endpoint secrets, blank and prior schema upgrades. |
| M2 | T01–T03, T11, T16–T18 cover concurrent keys, exact request bytes, fan-out rollback, lost receipt, pagination, endpoint disable and admission. A publisher retries an ambiguous response with the same key. |
| M3 | T04–T08 and T19 exercise competing claims, failed commit, crash boundaries, expired tokens, ambiguous attempts, drain and reconnect. The Compose crash test advances the fixture lease. Receivers must deduplicate stable event IDs. |
| M4 | T12–T16 verify signing, rotation, restricted resolution, literal dialing, TLS identity, redirect refusal, timeouts and bounded response processing. Network enforcement remains site-specific. |
| M5 | T08–T10 and T17–T18 cover finite retry budgets, Retry-After, replay races and quotas under the tenant lock. Admission limits do not guarantee fairness. |
| M6 | T19–T22 exercise private probes, redaction, queue collection, cleanup dry run, active history protection, restore and graceful stop. No external trace export. |
| M7 and M7.1 | Reviewed [fault and load evidence](benchmark.md#m71-signed-matrix), reconciled archived results and retained the lease rounding and signed receiver regressions. See capacity limits below. |
| M8 | Production Compose parsing, restricted credentials, grants and isolated PostgreSQL TLS rehearsal include wrong hostname, read-only sessions, asynchronous commit, excess privileges and nonstandard role defaults. |
| M9 | [HTTPS rehearsal](../adr/0003-local-https-staging.md) checks ingress, idempotency, exact body and signature, retry, TLS rejection, blocked destinations and durable attempt totals. Routing overrides exist only in tests. |
| M10 | Promtool exercises eight alerts. Integration scrapes release processes, stops the source and restores encrypted data with new role credentials. The recovered pending delivery must pass signed verification. Grafana import evidence is from M10. |

## Findings and regression checks

Critical and high findings include confirmed tenant isolation failures,
loss of committed work within the durability assumptions, unsafe dispatch,
secret disclosure or service-wide failures under the supported configuration.
The findings below concern operator misconfiguration, observability gaps
or diagnostic exposure during a failed maintenance job.

| ID | Severity | Disposition and remaining limit |
|---|---|---|
| M11-01 | Medium | A primary can accept read-only sessions. The metadata query alone could pass while writes failed. Production API and worker pools now reject read-only transactions on connection and pin schema lookup to the reviewed order. The TLS fixture rejects a read-only API login and exercises both roles with defaults excluding public. Existing connections still need operational monitoring. |
| M11-02 | Medium | Failure counters previously appeared only after their first increment. A first failure could be missed by a range query. `TestAlertCountersStartAtZero` requires zero before the first increment and one afterwards. Failures before the first scrape or during an outage cannot reliably be counted from scrape data alone. |
| M11-03 | Medium | A failed database utility could forward row details to job logs. Backup and restore now suppress raw dump and restore diagnostics. The fixture checks exact generic output on a missing source and a read-only restore, verifies the target remains empty, then restores successfully. Server-side logs require separate protection. No real data disclosure was observed. |

These changes preserve API semantics, grants, queue transitions and signing.
They use the existing [production](../adr/0002-production.md) and
[recovery](../adr/0004-recovery.md) decisions. No new infrastructure or
schema change is required.

## Capacity evidence

Offline review compared [summary.csv](results/m71/summary.csv) to 144
distinct pairs of k6 and database JSON files. Each of 48 combinations
has repetitions 1–3. For each run, compare measured accepts, drops and
publish p95 to k6, then compare profile, rate, payload size, fan-out,
events, attempts, signed attempts and terminal and pending totals to the
reconciliation file. Require events times fan-out to equal succeeded
plus dead plus pending. Database totals include warm-up.

The three two-minute normal runs at 1,000 events/s, 1 KiB and fan-out
one recorded publish p95 of 16.649, 16.553 and 38.419 ms with zero
measurement drops and no backlog after drain. Across all profiles, 6
normal, 36 slow and 9 fault runs still had pending work after drain.
Signing was enabled with a simulated receiver. The older 30-minute
measurement omitted signing. Neither demonstrates sustained production
HTTPS capacity. M11 did not rerun performance workloads.

## Before admitting customer traffic

Record the operator, tested release digest, site, date and sanitized evidence
for each item. Keep admission and dispatch closed if any required check fails.

1. Follow the [production runbook](../runbooks/PRODUCTION.md). Verify image
   provenance, role grants, key continuity, storage durability, private probes,
   TLS ingress, DNS and worker firewall enforcement at the target.
2. Verify a signed canary and deduplication. Measure arrival rate, publish
   p95, drops, oldest due age, drain, WAL and receiver capacity for the
   intended size, fan-out and duration. Define admission limits from that run.
3. Check node exporter coverage, alert routing and resolution delivery.
   Verify scheduled backups, independent archive and key retrieval, and
   [timed recovery](../runbooks/RECOVERY.md) at representative volume
   against agreed recovery objectives.
4. Rehearse rollback with a schema-compatible digest or reviewed forward
   fix. Fence the old database and workers during recovery. Obtain explicit
   authorization before deployment or traffic activation.
