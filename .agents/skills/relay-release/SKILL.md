---
name: relay-release
description: Build or review Relay CI, Docker Compose, migration rollout, metrics, operational configuration, retention, backup/restore,
  and release readiness. Use for infrastructure, deployment files, runbooks, release gates, or operational changes.
---

# Release workflow

Read docs/runbooks/OPERATIONS.md, docs/STACK.md, PLAN.md and PROGRESS.md. Keep changes local until explicit deployment/push authorization.

- Pin tools, dependencies, images/digests and CI actions; verify compatibility and licenses. Use non-root minimal runtime image, no credentials in layers, least privilege, separate migration role and one-shot migration. Do not expose PostgreSQL or metrics publicly.
- Validate config/timeouts/pool bounds; keep logs/metrics cardinality bounded, no secrets or raw URLs. No default external trace exporter. Configure TLS ingress and egress isolation; report what cannot be verified locally.
- Test clean Compose startup, readiness and shutdown, data durability across worker restart, backup/restore on disposable database. No destructive down migrations or volume deletion without approval. Retention dry-run first, terminal only, preserve idempotency/replay window.
- Use relay-verification for release gate. Run fault and benchmark profiles with exact evidence. Document known limitations, actual performance, rollback and recovery. If any critical/high finding remains, mark release blocked. Do not describe as deployed, production-ready or SLA-backed without proof.
