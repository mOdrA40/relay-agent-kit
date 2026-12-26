# ADR-0005 — Configuration-driven delivery in an isolated local Docker project

Accepted for M14, 2026-12-22. Local evaluation only.

## Context

A developer needs to add a private receiver without rebuilding Relay. The
standard destination policy rejects non-public networks. Allowing an API
caller to supply private hosts, or adding a runtime switch to that sender,
would give tenants a path to other services on the operator's network.

## Decision

Build the internal API, worker and one-shot reconciler only in the
`internal-runtime` target with the `internaldelivery` tag. The worker and
reconciler require local mode. Standard images and standard binary ZIPs have
no internal transport. RC2 ships a separate local laptop source kit that
builds the internal target in Docker. Production policy, schema v4 and public API are unchanged.

Use a dedicated Compose project with its own PostgreSQL, roles, signing
master key, tenants and private CA. Workers never share a queue with the
public stack. Only the internal worker joins both the private DB network and
the internal receiver bridge. Only the API publishes a loopback port.
A local Docker administrator is trusted. Do not attach untrusted containers.

Endpoint mutations are operator-only in this profile. Apply validates a
snapshot before pausing the API and worker. Lock tenants in UUID order and
reconcile subscriptions in one database transaction. Write new secret files
exclusively before commit. An ambiguous commit can leave orphan files.
Retain them for recovery. Start services only after installing the snapshot.
A marker blocks ordinary restart during incomplete application. A host and
database cannot share one atomic commit. Retry apply after correcting failures.

On every attempt match the claim tenant and exact URL, require all DNS
answers to equal the configured IPv4 on the dedicated /24, then dial that
literal on 443. Verify the original hostname against the local CA only.
Keep standard signing, no redirects, no proxy and bounded retries.
No public fallback. The operator must control the CA, names and IP assignments.

## Consequences

Adding a service requires an HTTPS receiver, DNS alias, fixed address,
signing key mount and registry entry. Apply causes brief downtime. An
unchanged URL and subscription retain the endpoint ID and key, including
when its IP changes. Drain before reassigning addresses or changing subscriptions.
Removed or replaced endpoints are disabled. Historical rows are retained.
New subscriptions do not backfill events. Publishers targeting both stacks
need separate credentials and independent admissions. There is no atomic
cross-stack fan-out. M15 replaced the example consumer's volatile map with
a dedicated PostgreSQL inbox. See the [operator procedure](../runbooks/INTERNAL.md).
