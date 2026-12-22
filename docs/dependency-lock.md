# M0 and M1 dependency record — 2026-12-14

The runtime module is `relay.local/relay`. Exact module checksums are in go.sum.
Go 1.27.5 is selected by go.mod, Make and the builder. Release and support checks
used [Go history](https://go.dev/doc/devel/release#go1.27.5) and the
[PostgreSQL version table](https://www.postgresql.org/support/versioning/).

| Component | Pin | License and use |
|---|---|---|
| Go | 1.27.5 | BSD-3-Clause, builder and runtime standard library |
| [pgx](https://github.com/jackc/pgx/tree/v5.13.0) | v5.13.0 | MIT, PostgreSQL driver and sqlc types |
| [chi](https://pkg.go.dev/github.com/go-chi/chi/v5@v5.5.0) | v5.5.0 | MIT, M1 public router |
| [Prometheus client_golang](https://github.com/prometheus/client_golang/releases/tag/v1.25.0) | v1.25.0 | Apache-2.0, M6 private metrics, supports Go 1.27 |
| [x/term](https://pkg.go.dev/golang.org/x/term@v0.47.0) | v0.47.0 | BSD-3-Clause, interactive credential output |
| [Testcontainers and PostgreSQL module](https://pkg.go.dev/github.com/testcontainers/testcontainers-go/modules/postgres@v0.45.0) | v0.45.0 | MIT, integration builds only |
| [Moby API](https://pkg.go.dev/github.com/moby/moby/api@v1.56.1) | v1.56.1 | Apache-2.0, test port binding only |
| [setup-go](https://github.com/actions/setup-go/tree/v6.5.0) | v6.5.0 at 924ae3a1cded613372ab5595356fb5720e22ba16 | MIT, integration job only |
| [Goose](https://github.com/pressly/goose/tree/v3.30.2) | v3.30.2 | MIT, embedded in relay-admin |
| PostgreSQL | 18.7-bookworm | PostgreSQL License, local DB |
| [sqlc](https://github.com/sqlc-dev/sqlc/releases/tag/v1.31.1) | v1.31.1 | MIT, generation only |
| [golangci-lint](https://github.com/golangci/golangci-lint/releases/tag/v2.16.0) | v2.16.0 | GPL-3.0, development only, built with Go 1.27.4 |
| [govulncheck](https://pkg.go.dev/golang.org/x/vuln/cmd/govulncheck@v1.11.0) | v1.11.0 | BSD-3-Clause, build with Go 1.27.5 |
| [checkout](https://github.com/actions/checkout/tree/v6.1.0) | v6.1.0 at d23441a48e516b6c34aea4fa41551a30e30af803 | MIT, CI only |
| [k6](https://github.com/grafana/k6/releases/tag/v2.4.0) | v2.4.0 | AGPL-3.0, external benchmark tool only |

The M7 Windows amd64 k6 release ZIP was checked against upstream SHA-256
`aaa90b3afc336faf90172c7addf45c4f41305f6f188e3d564f79466e80ac68e3`.

The go.mod indirect dependencies pgpassfile, pgservicefile, puddle, interpolate
and multierr use MIT. x/sync and x/text use BSD-3-Clause. Checked their module
license files. This covers M0 module selection, not a distribution license audit
of every OS package or future dependency. M1 adds pgxpool from the existing
driver and the direct modules listed above. Their module licenses were checked.
Go 1.27.5 satisfies chi's Go 1.24 and Testcontainers' Go 1.26 requirements.
The Testcontainers and Moby packages are excluded from application builds.
Their transitive graph is locked by go.mod/go.sum. Full distribution license
review remains a release task.

M6 adds the pinned Prometheus client. Its new dependencies were checked in
their module license files. The Prometheus modules and yaml/v2 use Apache-2.0,
goautoneg and protobuf use BSD-style licenses, and beorn7/perks uses MIT.

Docker Hub manifest list digests resolved with docker buildx imagetools inspect:

- golang:1.27.5-bookworm `sha256:d4287285014a0f2664e06158c254c19ac707abbdc2120e66cf6a5b6b6d29ed8f`
- postgres:18.7-bookworm `sha256:e742a2668255221388004f3a42b6150a2103f5054ab3a4a93ae9e4f01e551c35`

The tools target uses Linux amd64 release archives checked against upstream
SHA-256 values in Dockerfile and Go checksum verification for govulncheck.
The final scratch image contains the three static binaries and the CA bundle
copied from the pinned builder image. Docker Engine
29.10.1 and Compose 5.8.1 were observed locally. Compose must support
`!override`, `!reset` and `up --wait`. Host tools and GitHub runner images
are environment prerequisites. The vulnerability database is intentionally live.

## M10 operations and verification

- [Prometheus and promtool](https://prometheus.io/download/) share
  `prom/prometheus:v3.17.0@sha256:a6f2ddb4d32d78318cb4b13444db5bc15121785be19b74599ae1067a9a20761c`
  ([Apache-2.0](https://github.com/prometheus/prometheus/blob/v3.17.0/LICENSE)).
  The executable pin lives in `deploy/monitoring/image.txt`.
- The one-time local dashboard import used [Grafana 13.4.0](https://github.com/grafana/grafana/releases/tag/v13.4.0)
  at `grafana/grafana:13.4.0@sha256:0dcf4655bb133fe9f477dadc16c89b28d3da234b4598221ea693c391ac0d68b2`
  ([AGPL-3.0](https://grafana.com/licensing/)). No Grafana binary is bundled.
- Recovery uses the pinned PostgreSQL image above with PostgreSQL 18.7
  clients and OpenSSL 3.0.22 (Apache-2.0). Bash, coreutils and util-linux
  flock are Linux operator prerequisites. The Relay runtime image is unchanged.
