---
name: relay-go-engineering
description: Implement and review idiomatic Go code for Relay HTTP handlers, workers, configuration, domain logic, concurrency,
  and dependencies. Use for any Go runtime, API, command, or generated-code integration changes.
---

# Go implementation workflow

Read AGENTS.md and docs/STACK.md; inspect nearby conventions first. Pin the supported Go patch and dependencies during M0 with official upstream verification. Use stdlib before third-party libraries, chi for routing, pgxpool for DB, sqlc for SQL. Do not invent dependency versions.

- Compose dependencies in cmd; small consumer-side interfaces for transport, clock and store only where tests or boundaries warrant. Avoid generic repository layers, global singletons and framework DI.
- Every blocking operation gets context and deadline. HTTP server: bound headers, read/write/idle timeouts, body limits, strict JSON, single document. Separate domain errors from HTTP mapping; wrap with `%w`, use errors.Is/As. Never serialize arbitrary internal errors.
- Use fixed worker concurrency, claim only free slots, cancellation-aware polling with jitter; no per-job unbounded goroutines. Stop claim loop on SIGTERM, drain with bounded context, close pool last. No network I/O within a DB transaction.
- Inject deterministic clock/randomness for retry policy; DB clock for lease predicates. Use UTC and explicit duration units. Avoid time.Sleep for synchronization tests; use barriers and bounded polling.
- slog with safe fields; avoid secret/raw payload logging. No hand edits to generated sqlc code. Maintain typed config, fail fast on invalid values. Separate private health/metrics listener from public API.
- Write table-driven tests (errors and boundary conditions); run gofmt, go vet, unit/race and relevant integration through relay-verification. Review allocation or performance only with measurement.
