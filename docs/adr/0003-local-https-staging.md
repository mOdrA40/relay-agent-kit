# ADR-0003 — Local HTTPS staging without an outbound network

Accepted for M9 on 2026-12-21. Extends [ADR-0002](0002-production.md).

## Context

The M7.1 matrix signs requests but simulates receiver outcomes. M8 starts
the release API and dispatch process with verified PostgreSQL TLS. The
missing evidence is an actual HTTPS request, including authenticated
ingress, persisted bytes, signature validation and receiver-driven retry.
Production policy correctly rejects loopback webhook destinations.

## Decision

Continue the disposable M8 rehearsal inside Docker with network disabled.
Keep the release API running. Stop the ordinary dispatch process before
creating any endpoints. A race-instrumented Go test binary starts an
HTTPS reverse proxy, the real queue worker and signer, and a TLS receiver.
It reads restricted fixture credentials for the matching roles. The
issuer and receiver keys are temporary. No trust store on the host changes.

Only files ending in _test.go behind both integration and staging build
tags can inject DNS responses, a receiver trust root and a loopback socket
into Sender. The socket is reachable only after normal policy and address
pinning checks. Hostname, TLS certificate validation, request construction,
HMAC, retry classification, fencing and SQL remain on the application code
path. Neither the application image nor its CLI exposes a routing switch.

## Consequences

The laptop can exercise real TLS and HTTP status handling without public
traffic, host routing changes, elevated network privileges or a permanent
test CA. The ingress proxy and network substitutes are test fixtures.
Ordinary release worker readiness is checked separately. This gate does
not establish real DNS, external firewall enforcement, deployment secrets,
remote capacity, sustained throughput or disaster recovery. Confirm these
in the target environment before exposing customer traffic.
