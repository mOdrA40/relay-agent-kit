# Relay v0.2.0-rc.1 release notes

Local evaluation candidate for Linux and Windows amd64. No remote
publication, Git tag, installer, certificate installation or service
registration is part of this process.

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
- Each ZIP includes [installation instructions](INSTALL.md), API and
  OpenAPI files, a [local Go example](../../examples/publish/README.md)
  and notices from the Go toolchain and runtime dependency modules.
  The packages omit PostgreSQL, CA bundles, demo credentials, integration
  workers, monitoring services and development tools.
- Use a trusted checkout for the [Compose quickstart](../runbooks/LOCAL.md).
  The ZIP alone does not provision a database. Production mode still
  requires the [operator controls](../runbooks/PRODUCTION.md). Windows
  support here covers native CLI checks and local development. The
  deployment and recovery procedures target Linux.

## Build and review

Start with a clean source tree and a trusted Go 1.27.5 installation.
Run `make check`, `make monitoring-check`, `make test-integration`, the
integration race job, `make test-fuzz` and `make release-smoke`. Packaging
uses the standard library, the pinned module graph and read-only module
resolution. Cold caches can require network access to retrieve dependencies.
No credentials or real webhook addresses are needed.

`make release` builds both targets with CGO disabled, GOAMD64=v1,
trimmed paths and VCS embedding disabled. It stages files under dist
and publishes the directory only after both archives and SHA256SUMS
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
