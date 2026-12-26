# M18 internal laptop capacity

This is a local operating-point test. It does not measure maximum sustainable
capacity, public HTTPS, remote networks, backup overlap or host failure.
Reproduce using [the M18 procedure](../TESTING.md#internal-laptop-capacity-m18).
Only synthetic data is used. The actual managed project remained online.

## Setup

- Windows laptop, Ryzen 7 8845HS, Docker Desktop Linux engine 29.10.1 with
  2 virtual CPUs and 4,111,765,504 bytes of memory. Go 1.27.5, working tree
  based on 72c2949 including local M15 through M18 changes.
- API and worker each limited to 0.5 CPU and 256 MiB, PostgreSQL to 1 CPU
  and 768 MiB. PostgreSQL 18.7, Docker local volume. Default pools of 20
  per role, 16 worker slots, 250 ms polling, 10 second send timeout,
  30 second lease. Admission unchanged at 1,000 events per tenant per
  UTC minute and 10,000 active deliveries.
- Loopback HTTP ingestion with private signed HTTPS dispatch. Each receiver
  uses a separate PostgreSQL inbox and effects table, four pool connections
  and no additional CPU or memory cap. Three databases share the Docker VM.
- Ingestion measures client request through receipt validation. Delivery
  measures event creation through terminal state on the Relay database
  clock, including queueing and finalization. Tail measures last terminal
  time minus last event creation per stream. Samples of active work include
  in-flight deliveries. Oldest due excludes in-flight work. Container samples
  can miss short peaks and do not include host applications.

## 2026-12-26 measurement

One completed run. Times in milliseconds, nearest-rank p50 / p95 / p99.
All requests accepted, zero client errors, missed slots or repeated receipts
within each stream. Stored event body averaged 1,066 bytes.

| Stream | Events / deliveries | Client elapsed (s) | Ingest (ms) | Delivery (ms) | Retries | Tail (ms) |
|---|---:|---:|---|---|---:|---:|
| Warm-up 5/s | 50 / 100 | 9.813 | 10.885 / 14.098 / 46.917 | 51 / 67 / 95 | 0 | 69 |
| Normal 10/s | 600 / 1200 | 59.908 | 7.703 / 12.397 / 23.433 | 38 / 56 / 75 | 0 | 34 |
| Mixed, normal 2/s | 60 / 120 | 29.509 | 9.637 / 16.216 / 51.227 | 7549 / 15012 / 15139 | 0 | 15053 |
| Mixed, slow 8/s | 240 / 240 | 29.886 | 9.487 / 17.829 / 30.152 | 21823 / 28463 / 29780 | 240 | 21722 |

PostgreSQL fsync and synchronous_commit were on. All 950 orders and 710
billing IDs matched the respective inbox and effects tables. All 1,660
deliveries succeeded. No residual queue, OOM or restart. The mixed phase
took about 21 seconds to drain after polling began. The database tail above
is more precise because the last resource sample can delay polling.

| Sample maxima | Normal (20 samples) | Mixed (11 samples) |
|---|---:|---:|
| API CPU / MiB | 8.75% / 16.59 | 2.87% / 15.32 |
| Worker CPU / MiB | 17.68% / 17.77 | 11.97% / 12.80 |
| Relay PostgreSQL CPU / MiB | 25.73% / 67.12 | 14.50% / 68.36 |
| Relay DB sessions including probe | 6 | 7 |
| Active / waiting deliveries | 2 / 2 | 200 / 184 |
| Oldest due (ms) | 18 | 9587 |

## Interpretation

CPU percentages are Docker stats with 100% equal to one core. Keep the
existing limits for this workload. Start with 5 events/s to two responsive
receivers and monitor due age and retries before increasing. The 10/s
point was measured for only one minute. It is not a sustained limit.

The three-second post-commit delay meets the transport's three-second
response-header timeout. The retries are consistent with that boundary.
The test did not classify every attempt individually. Eight such requests
per second would need about 24 concurrent slots even before retries.
Only 16 are shared across destinations. Even normal events slowed down
while API acceptance stayed fast. Do not assume destination isolation.
Persist the inbox and deduplication record before acknowledging promptly,
then process expensive work separately. Retest before increasing concurrency.
