# M7 release verification

All listed checks are local and use synthetic data. PostgreSQL correctness
tests use the pinned PostgreSQL 18.7 image. Actual receiver HTTP is limited to
isolated TLS fixtures. The Compose lifecycle uses a separate integration-only
binary to simulate receiver outcomes and run the queue across an OS crash.

| Tests | Evidence |
|---|---|
| T01–T03 | `TestConcurrentPublish`, `TestPublishCommitBoundary`. Concurrent duplicate receipts, byte conflict, deferred rollback and lost response after a visible commit. |
| T04–T08 | `TestWorkerConcurrentClaims`, `TestWorkerClaimCommitFailure`, `TestWorkerRecoversExpiredClaims`, `TestWorkerSweepsExpiryAndDisabled`. Compose additionally checks exit 137 after SIGKILL and an ambiguous attempt before recovery. The after-receiver crash uses a controlled boundary in the Go test. |
| T09 | `TestClassify`, `TestRetryAfter`, `TestSendReturnsOnlyBoundedRetryMetadata`, `TestAttemptResultHonorsRetryAfter`. |
| T10–T11 | `TestReplayConcurrencyAndRecovery`, `TestEventReads`, `TestTenantAccess`, `TestSigningSnapshotUsesCurrentRotation`. |
| T12–T13 | `TestTenantAccess`, `TestVault`, `TestSigningSnapshotUsesCurrentRotation`, `TestStandardWebhooksSigningVector`, `TestSigningAuthenticatesRawBodyAndMetadata`, local signed receiver. |
| T14–T15 | `TestInvalidHost`, `TestDialRejectsProhibitedAnswers`, `TestSendUsesOriginalTLSHostAndFreshPinnedSocket`, `TestSendRejectsTLSNameMismatch`. |
| T16 | `TestRejectedPublish`, `TestReplayValidation`, `TestSendLimitsResponseBody`, `TestReleaseCancelsSlowReceiver`, `TestWorkerCancelsBlockedSendAtDrainDeadline`. |
| T17–T18 | `TestPublishWaitsForDisable`, `TestWorkerSweepsExpiryAndDisabled`, `TestSharedAdmissionLimits`. |
| T19 | `TestWorkerDrainsCommittedAttempt`, Compose healthy/start/stop, readiness loss and reconnect after database pause, SIGKILL recovery with DB-clock lease advancement on the disposable row. |
| T20 | `TestRetentionAndQueueMetrics`, including tenant isolation, dry-run, active and partially terminal history, recent attempts and idempotency. |
| T21 | PostgreSQL integration fixture in `access_integration_test.go` upgrades earlier schema versions. Compose tests fresh and repeat migration and pg_dump/pg_restore into a separate disposable database. |
| T22 | `TestAPITelemetryUsesTemplatesAndCountsNewEvents`, `TestDispatchRedactsErrorsAndLeavesUnavailableClaims` and telemetry registry tests. Traces are not configured. |

`make test-fuzz` checks the destination parser, bounded Retry-After parser and the
signature against an independent HMAC reference. These fuzz targets do not open
network connections.

## Dependency review

The runtime dependency graph was enumerated with `go list -deps` and module
license files were checked. chi, pgx and its supporting modules, Goose,
interpolate, xxhash, perks and multierr are MIT-style. Go and x/* modules,
goautoneg and protobuf are BSD-style. The Prometheus modules are Apache-2.0.
sqlc, golangci-lint, govulncheck, Docker base images and k6 are accounted for in
the [dependency lock](../dependency-lock.md). k6 is a separate AGPL-3.0
development tool and is excluded from release images. This review concerns
the runtime module graph and pinned tools. Distribution-specific notices for
OS packages and the organization's licensing of Relay source remain separate.

## Operator boundaries

### M7.1 local review, 21 December 2026

Reviewed the CI, pinned dependencies and Compose settings (M0), tenant
queries and commit boundaries (M1–M2), claims, fencing, signing, HTTP
controls and replay (M3–M5), retention, recovery and observability (M6)
against T01–T22 and release evidence (M7). No runtime dependency or
schema changes were introduced since the prior license review.

One high-impact configuration defect could prevent all sends. A lease
of 16.0005 s passed validation with the default deadlines, then the store
truncated it to 16,000 ms. The database requires strictly more than
16,000 ms left before dispatch. Validation now uses the same millisecond
rounding as the store. `TestLeaseMillisecondHeadroom` covers both rounding
directions and valid configurations. No other critical or high issue
was identified in the reviewed scope.

The old benchmark skipped signing. The [signed matrix](benchmark.md#m71-signed-matrix)
uses the production snapshot, vault and HMAC with an integration-only
receiver. `TestBenchSignedReceiver` checks valid delivery and rejects
invalid key length, event ID and URL. T12–T15 remain the independent
checks for signature correctness and network behavior.

### M9 local HTTPS rehearsal

Use [make staging](../TESTING.md#m9-local-https-staging) to run the
production-mode API with disposable PostgreSQL and verified HTTPS at
ingress and receipt. T09 and T12–T16 now also have a combined test
across the publish, claim, signing, TLS, retry and finalization boundaries.
The independent receiver checks the exact persisted payload, ID and
signature. SQL assertions require the expected attempt outcomes and
minimum retry delay. See [ADR-0003](../adr/0003-local-https-staging.md)
for the boundary between the release processes and the test worker.

### Deployment prerequisites

Local Compose keeps the worker health-only and tests a separate executable.
Before enabling dispatch, apply the production firewall, protected DB login,
TLS and secret requirements in the [operations runbook](../runbooks/OPERATIONS.md).
A local test cannot verify a deployment's egress or live receiver behavior.
The original restore test reuses the PostgreSQL cluster. M10 also
restores to a fresh cluster on the same machine. Neither simulates loss
of the entire host. See the [M11 readiness decision](readiness.md).
