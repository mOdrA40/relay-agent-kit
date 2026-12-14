# ADR-0001 — MVP architecture

Status: accepted for this kit; changes require human review. Date: 2026-12-10.

- PostgreSQL queue instead of Kafka/RabbitMQ/Redis: atomic fan-out in a single durable transaction, fewer failure modes, simpler deployment. Trade-off: polling/write amplification, shared DB bottleneck. Reconsider only after profiling representative load.
- At-least-once, no ordering: unavoidable ambiguity between HTTP success and local commit; stable event ID and consumer deduplication. Reconsidering exactly-once claims is not allowed without precise end-to-end protocol.
- Lease + fencing token, bounded attempts: no long locks during HTTP. Crashes may consume attempt budget or duplicate sends; explicit ambiguous state recorded in history.
- Immutable destination URL and exact bytes: simpler replay/audit and signature correctness. New URL means new endpoint; disabled jobs cancel, in-flight may finish. No dynamic routing/ordering.
- Standard Webhooks HMAC, per-endpoint secret, HTTPS guarded transport: interoperability and security; secret distribution/rotation documented, no asymmetric signing yet.
- Shared-schema multi-tenancy with explicit tenant predicates and composite FKs: modest operational complexity; add RLS after review. Tenant lock serializes publish and quota/endpoint changes; hotspot trade-off acknowledged.
- Modular Go service, no frontend: focus on core correctness. Optional traces, Prometheus and logs. No premature distributed infrastructure.
