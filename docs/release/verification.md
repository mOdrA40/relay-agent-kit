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
| T21 | Compose fresh migrations, prior-version upgrade fixture, repeat migration and pg_dump/pg_restore into a separate disposable database. |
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

Local Compose keeps the worker health-only and tests a separate executable.
Before enabling dispatch, apply the production firewall, protected DB login,
TLS and secret requirements in the [operations runbook](../runbooks/OPERATIONS.md).
A local test cannot verify a deployment's egress or live receiver behavior.
Restore rehearsal preserves grants and queue data in a separate disposable
database on the same PostgreSQL cluster. It does not restore a whole host.
