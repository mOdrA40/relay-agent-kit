# ADR 0006 — Limit a single busy destination in the laptop worker

Accepted for M19, internal single-worker Compose only.

The M18 mixed test sent eight slow deliveries per second. Waiting three
seconds for headers occupied about 24 slots before retries, exceeding all
16 slots. Increasing concurrency alone moves this failure to a higher rate.

Use 32 bounded worker slots, retaining the same CPU, RAM and connection
limits. Double the polling interval to retain the former idle poll rate.
Reserve one eighth of capacity for other destinations by allowing at most
28 outstanding leases per (tenant, endpoint). The one serial claim loop
reserves one delivery per SQL statement. A statement excludes saturated
pairs before LIMIT and SKIP LOCKED. Skipped deliveries keep their due
time and attempt budget. Unfinished leases still count after restart
until reaped. Signing, deadlines, retry classification, lease fencing and
the transaction boundary are unchanged. Standard dispatch passes zero
and continues to batch without the filter.

The cap depends on one claimant seeing the prior statement's commit.
Do not scale the internal worker horizontally. Concurrent claimants could
observe the same capacity. The additional query work and smaller batches
trade throughput for isolation. Two slow endpoints can still occupy all
slots. A fast event routed to the same overloaded endpoint can wait.
Endpoint identity is distinct from host identity. There is no tenant
fairness guarantee. No change to the schema or wire contract is required.

To roll back, stop publishers, let active work finish, retain a verified
backup and restore the previous worker image and Compose configuration
together. Never run both versions against this queue at once.
