# Implementation progress

Status as of 2026-12-14: M1 verified locally. Endpoint management is available. No event ingestion or outbound delivery.

| Milestone | Status | Evidence / blocker |
|---|---|---|
| M0 Foundation | PASS | Local Windows and Linux checks, PostgreSQL 18.7 Compose integration below |
| M1 Persistence + tenants | PASS | Linux make check and PostgreSQL integration passed. Windows native race linker limitation below. |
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
