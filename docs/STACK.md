# Stack and dependency policy

Research snapshot: 2026-12-10. Go official release history shows 1.27.5 (2026-12-08); use that supported patch as baseline or a newer verified security patch. PostgreSQL 18 stable major; resolve current supported minor and image digest at M0. See [dependency-lock.md](dependency-lock.md) for M0 versions and PROGRESS.md for observed checks. Do not invent pins. Record exact tested versions in `docs/dependency-lock.md`, `go.mod`, `go.sum`, tool configuration and container tags/digests; no floating `latest` in CI. Prefer standard library; no dependency solely to avoid a few readable lines.

| Role | Decision / module | Use |
|---|---|---|
| Runtime | Go 1.27.5 baseline | `net/http`, `context`, `log/slog`, `encoding/json`, `crypto/rand`, `crypto/hmac`, `crypto/sha256`, `crypto/aes`, `crypto/cipher`, `crypto/tls`, `net/netip`, `os/signal` |
| HTTP router | `github.com/go-chi/chi/v5` | routing/middleware, no heavy web framework |
| PostgreSQL | `github.com/jackc/pgx/v5` + `pgxpool` | pool, transactions, typed errors |
| SQL generation | `github.com/sqlc-dev/sqlc/cmd/sqlc` | CLI dev tool, `sql_package: pgx/v5`; generated code committed |
| Migrations | `github.com/pressly/goose/v3` | SQL migrations; CLI or admin command, not every replica startup |
| UUID | `github.com/google/uuid` | UUIDv4, or DB `gen_random_uuid()` if no app dependency needed; choose one approach consistently |
| Metrics | `github.com/prometheus/client_golang` | isolated registry, histogram/counters/gauges |
| Trace (M6 optional) | `go.opentelemetry.io/otel`, `go.opentelemetry.io/otel/sdk`, `go.opentelemetry.io/contrib/instrumentation/net/http/otelhttp` | explicit opt-in exporter if approved; omit otherwise |
| Unit tests | `testing`, `httptest`, `testing/fstest` as needed | stdlib first, table-driven, fuzz and race |
| Integration | `github.com/testcontainers/testcontainers-go/modules/postgres` | real Postgres 18, same major as deployment |
| Assertion helper | `github.com/stretchr/testify` optional | only if improves integration clarity |
| Lint | golangci-lint v2 CLI | pin compatible release with Go baseline; enable targeted linters (errcheck, staticcheck, govet, ineffassign, unused) |
| Vulnerabilities | `golang.org/x/vuln/cmd/govulncheck` | scan code and dependencies; distinguish unreachable findings, fail on unresolved reachable vulnerabilities per release gate |
| Load | k6 CLI | separate load profiles, no performance claims without artifacts |
| Runtime packaging | Docker Compose, PostgreSQL 18 | non-root app containers, persistent DB volume, restricted egress |
| CI | GitHub Actions | pin actions to reviewed full commit SHA, minimal permissions, no secrets in untrusted PR |

Tooling: use Go tool directives when supported by the selected version, or a dedicated version-pinned install script. Pin sqlc, goose, golangci-lint, govulncheck, k6 and base images; ensure `make generate` uses the pinned binary. `go mod tidy` and `go mod verify`; commit `go.sum`; validate `go list -m all`, licenses and `govulncheck ./...`. Do not auto-install via curl pipe to shell. Verify upstream toolchain compatibility before setting CI. No Redis, Kafka, NATS, Kubernetes, ORM or dependency injection framework in MVP.

## Source links (upstream)
- Go releases: https://go.dev/doc/devel/release ; stdlib: https://pkg.go.dev/std
- chi: https://github.com/go-chi/chi ; pgx: https://github.com/jackc/pgx ; sqlc: https://docs.sqlc.dev/ ; goose: https://github.com/pressly/goose
- PostgreSQL locking: https://www.postgresql.org/docs/current/sql-select.html ; supported versions: https://www.postgresql.org/support/versioning/
- Standard Webhooks: https://github.com/standard-webhooks/standard-webhooks/blob/main/spec/standard-webhooks.md
- OWASP SSRF: https://cheatsheetseries.owasp.org/cheatsheets/Server_Side_Request_Forgery_Prevention_Cheat_Sheet.html ; webhook security: https://cheatsheetseries.owasp.org/cheatsheets/Webhook_Security_Cheat_Sheet.html
- Testcontainers: https://golang.testcontainers.org/modules/postgres/ ; Prometheus: https://github.com/prometheus/client_golang ; OTel: https://opentelemetry.io/docs/languages/go/
- govulncheck: https://go.dev/doc/security/vuln/ ; golangci-lint: https://golangci-lint.run/ ; k6: https://grafana.com/docs/k6/latest/
- Agent workflows: https://developers.openai.com/blog/skills-agents-sdk ; https://agentskills.io/specification
