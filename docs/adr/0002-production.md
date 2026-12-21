# ADR-0002 — Explicit production configuration for self-hosted Relay

Accepted for M8 on 2026-12-21. Extends [ADR-0001](0001-core-decisions.md).

## Context

The development stack provisions a local database, uses local grants and
keeps its worker health-only. Applying an override to that stack risks
carrying development passwords, networks or a plaintext DSN into production.
Relay must start safely with separate database identities and no change to
its queue, tenant, webhook or API contracts.

## Decision

Use a standalone Compose file with an operator-supplied release image,
an external PostgreSQL 18 database, a host TLS reverse proxy and a dedicated
externally managed worker network. No external service is provisioned by
this repository. Worker dispatch requires deliberate activation. The
organization deny list complements a default-deny egress firewall. Explicit
service targeting can activate a [Compose profile](https://docs.docker.com/compose/how-tos/profiles/).
Control access to the Docker daemon and enforce network rules before launch.

In production mode load each process's credentials from restricted files.
Require one role-specific TCP URL, certificate and host verification and a
trusted CA path. Reject ambient pgx overrides. Run migrations separately
from privilege review. Use the same tested column grants for both stacks.
Keep metrics and probes private. Drop capabilities, use a read-only root,
and run the release image as UID 65532.

## Consequences

Operators own secret storage, host permissions, pinned image verification,
TLS termination, DNS, routing, backups and recovery. File values are read
at startup. Rotation requires coordinated restart and key continuity. These
checks cannot attest to network enforcement or the safety of an external
database. Staging must verify the [operator gates](../runbooks/PRODUCTION.md).
The default development stack retains its existing behavior. No new runtime
dependency, schema migration, broker, or alternate outbound transport.
