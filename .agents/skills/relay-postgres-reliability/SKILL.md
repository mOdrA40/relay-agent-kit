---
name: relay-postgres-reliability
description: Implement or review PostgreSQL schema, sqlc queries, durable queue claim/finalize/recovery, idempotency, tenant
  isolation, replay, and migration safety. Use whenever persistence, transactions, leases, locks, or delivery state changes.
---

# Durable queue workflow

Read docs/DATA-MODEL.md and docs/ARCHITECTURE.md. Enumerate state transitions and crash points before writing SQL. Use real PostgreSQL for verification.

1. Publish in one transaction: lock tenant; check same-key hash first; enforce quota; snapshot endpoints; insert immutable event and all generation-0 deliveries; commit before 202. Handle ambiguous commit by retry same key. Composite tenant FKs + explicit query predicates.
2. Claim only capacity. Use short transaction selecting due rows `FOR UPDATE SKIP LOCKED`, then update token/deadline/state/count and insert started attempt. Commit before send. Expired pending sweep separate. Recheck enabled/deadline before dispatch.
3. Finalize transaction: delivery first, attempt second. Guard update by tenant, delivery ID, in_flight, matching token and unexpired lease using clock_timestamp(). If zero rows, rollback/no-op. Clear token and set state/next due/terminal time. Never retry HTTP inline after failed finalize.
4. Reaper locks expired rows, marks attempt ambiguous, schedules retry or dead with same bounded budget; no unlocked read-then-update. No stale worker mutations. Replay locks tenant then source; only latest dead generation; duplicate replay key returns original result.
5. Add constraints and indexes with migrations; test from empty/prior schema, never edit applied migrations. Check plan on disposable data. Avoid long-held locks and lock-order inversion.

## SQL shapes (illustrative, adapt generated parameters)
```sql
SELECT id, tenant_id FROM deliveries
WHERE state IN ('pending','retry_wait')
  AND next_attempt_at <= clock_timestamp()
  AND expires_at > clock_timestamp()
  AND attempt_count < max_attempts
ORDER BY next_attempt_at, id
LIMIT $1 FOR UPDATE SKIP LOCKED;
-- same transaction: UPDATE each locked row, INSERT attempt, COMMIT
UPDATE deliveries SET state = $4, lease_token = NULL, lease_expires_at = NULL
WHERE tenant_id = $1 AND id = $2 AND lease_token = $3
  AND state = 'in_flight' AND lease_expires_at > clock_timestamp();
-- illustrative guard only: actual update must set other state-specific fields
```

Test T01–T08, T10–T11, T17–T21 as applicable. Race and fault evidence must use real database; mocks cannot establish locking correctness. Report any residual duplicate window and retention bounds.
