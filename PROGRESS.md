# Implementation progress

Status as of 2026-12-14: M0 verified locally. Private health and baseline migration only. No business API or outbound delivery.

| Milestone | Status | Evidence / blocker |
|---|---|---|
| M0 Foundation | PASS | Local Windows and Linux checks, PostgreSQL 18.7 Compose integration below |
| M1 Persistence + tenants | Pending | M0 |
| M2 Ingestion + fan-out | Pending | M1 |
| M3 Delivery + recovery | Pending | M2 |
| M4 Secure outbound + signing | Pending | M3; real outbound remains disabled until M4 |
| M5 Retry + replay + quotas | Pending | M4 |
| M6 Observability + operational hardening | Pending | M5 |
| M7 Verification + release | Pending | M6 |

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
