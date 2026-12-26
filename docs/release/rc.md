# Relay v0.2.0-rc.2 release notes

Local evaluation candidate for Linux and Windows amd64. No remote
publication, Git tag, installer, certificate installation or service
registration is part of this process.

## Changes since v0.2.0-rc.1

The separate [Windows laptop kit](LAPTOP-INSTALL.md) includes selected
Docker build sources, managed PowerShell and Bash entry points, recovery
and scheduling scripts and a Windows GUI task launcher. No Git history,
live configuration, Docker image, private credentials or customer data
are bundled. For Git journal publishing, use a trusted checkout with
the original local dev branch. The two standard ZIPs remain separate.

The internal profile adds encrypted state recovery, a semi-automatic
watchdog, scheduled backups, offline export and bounded per-endpoint
concurrency in a single dispatcher. Docker startup is manual. RC2 keeps
the existing schema and API. Use the producing revision for recovery.
Keep the RC1 checkout and image until a fresh RC2 backup is verified.
Existing installations are not upgraded by packaging.

## Windows laptop measurements on 2026-12-26

One local `mingw32-make bench-laptop` run used synthetic signed HTTPS,
two receivers, PostgreSQL 18.7 and Docker Desktop with 2 vCPUs and
3.83 GiB RAM. The live RC1 project remained online and other integration
checks ran concurrently. All 1,142 events and 1,876 delivery IDs matched
the receivers' persistent inboxes and effects. No backlog, OOM or restart
remained at reconciliation. These measurements do not establish an SLA.

| Profile | Events | Deliveries | Delivery p95 (ms) | Retries |
|---|---:|---:|---:|---:|
| Warm-up | 50 | 100 | 952 | 0 |
| Normal, 10/s for one minute | 600 | 1,200 | 294 | 0 |
| Mixed, normal | 60 | 120 | 137 | 0 |
| Mixed, slow | 240 | 240 | 7,697 | 233 |
| Saturation, normal | 24 | 48 | 5,342 | 0 |
| Saturation, slow | 168 | 168 | 13,426 | 163 |

The slow receiver delays its first response by three seconds after commit.
Normal deliveries in the mixed phase reached p95 of 138 ms at orders and
123 ms at billing. At saturation, orders occupied 28 slots with up to 59
due requests observed waiting. Normal deliveries to orders reached p95 of
5,399 ms while billing stayed at 72 ms. The queue drained in 13 seconds
after the burst. Keep the [initial operating point](laptop-audit.md) of
5 events/s to two responsive receivers. Monitor retries and due age.

## Changes since v0.1.0-rc.2

The source checkout adds [isolated internal delivery](../runbooks/INTERNAL.md)
for local Docker evaluations. Run `make test-internal` to check a disposable
two-receiver installation. Standard packages exclude the internal transport
and registry CLI. Do not use standard binaries with the internal database.

## Earlier local releases

RC.1 introduced versioned ZIPs and the idempotent publish sample.
RC.2 added [local Compose automation](../runbooks/LOCAL.md) in the source
checkout. Use `make setup`, `make start` and `make doctor` to provision
and check the local stack. Use `make tenant` and `make key` interactively.
Manage services with `make stop`, `make start` and `make restart`.
For `make backup`, set `RELAY_BACKUP_CERT` to the public recovery
certificate and `RELAY_BACKUP_DIR` to a private output directory.
Keep the recovery private key and Relay master key separately protected.
The default local worker remains health-only.

## Contents and compatibility

- The three release executables use the same embedded version from
  `internal/version/VERSION`. A standalone `--version` needs no credentials.
  The admin executable embeds forward migrations through schema version 4.
  The HTTP contract remains API v1. OpenAPI's document version is independent
  of the binary prerelease identifier.
- Each standard ZIP includes [installation instructions](INSTALL.md), API and
  OpenAPI files, a [local Go example](../../examples/publish/README.md)
  and notices from the Go toolchain and runtime dependency modules.
  The packages omit PostgreSQL, CA bundles, demo credentials, integration
  workers, monitoring services and development tools.
- Use a trusted checkout for the [Compose quickstart](../runbooks/LOCAL.md).
  Standard ZIPs alone do not provision a database. Production mode still
  requires the [operator controls](../runbooks/PRODUCTION.md). Windows
  support for standard ZIPs covers native CLI checks and local development.
  For the internal Windows profile use the separate laptop kit.

## Build and review

Start with a clean Git checkout, Git on PATH and a trusted Go 1.27.5 installation.
Run `make check`, `make monitoring-check`, `make test-integration`, the
integration race job, `make test-fuzz` and `make release-smoke`. On Windows
run `mingw32-make release-laptop-windows` against the extracted kit. Packaging
uses the standard library, the pinned module graph and read-only module
resolution. Cold caches can require network access to retrieve dependencies.
No credentials or real webhook addresses are needed.

`make release` builds both targets with CGO disabled, GOAMD64=v1,
trimmed paths and VCS embedding disabled. It stages files under dist
and publishes the directory only after all three archives and SHA256SUMS
are complete. ZIP order, modes and timestamps are fixed. A pre-existing
candidate must match the rebuild byte for byte. To check an existing
directory without creating a missing one, run `go run ./tools/release -check`.
Use the same toolchain distribution and checkout for reproduction.
Keep the source commit, checksums and test evidence together outside
the package. Never overwrite a distributed revision with different bytes.

## Release limits

The [M11 traffic hold](readiness.md) remains in force. No new load or
external HTTPS capacity claim is made. Review the [recovery plan](../runbooks/RECOVERY.md)
before upgrading. Receivers must tolerate duplicates and reordering.
Before any public distribution, obtain authorization, establish Relay's
distribution license, review third-party notices and provide authenticated
artifact provenance. The local checksums are unsigned. A version string
alone cannot identify a particular source commit.
