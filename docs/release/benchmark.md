# M7 benchmark report

Run date 16 December 2026, Asia/Jakarta. Runtime baseline d94e8df on dev,
with M7 fixture and benchmark changes in the working tree. The application
ran on Windows 11 with Go 1.27.5, k6 2.4.0, an AMD Ryzen 7 8845HS
(8 cores, 16 logical processors) and about 15.3 GiB visible host memory.
PostgreSQL 18.7 ran in Docker Desktop 29.10.1 with 2 vCPUs, about 3.83 GiB
of Docker memory and overlayfs. The database used disposable container
storage with fsync, synchronous commit and full-page writes enabled. The
API and worker pools each allow 20 connections. The fixture uses 16 slots,
normal admission limits, and synthetic tenants to distribute load.

The benchmark measures the API handler and PostgreSQL transactions on a
loopback listener without application logs or private metrics collection.
Delivery uses the isolated, in-process fake receiver. The benchmark does
not include outbound TLS, signing or public network latency. The initial
exploratory run with Testcontainers' default fsync disabled was stopped and
is excluded from the release results.

## Sustained target runs

The three 1,000 events/s runs each used one endpoint and a 1 KiB request
with 30 seconds of warm-up and 120 seconds of measurement.

| Run | Accepted/s | Publish p95 (ms) | Committed events | Successful deliveries | Remaining | Dropped iterations | Drain (s) |
|---|---:|---:|---:|---:|---:|---:|---:|
| 1 | 256.24 | 2,434.62 | 35,506 | 35,506 | 0 | 113,998 | 48.23 |
| 2 | 270.53 | 2,210.85 | 40,643 | 40,643 | 0 | 108,865 | 55.32 |
| 3 | 251.72 | 2,272.01 | 39,462 | 39,462 | 0 | 110,047 | 53.08 |

All three profiles hit the 500 VU cap and missed the target. PostgreSQL
reconciled 115,611 committed events to the same number of successful
deliveries across the three runs. Targets are not timing gates.

Concurrent verification jobs briefly overlapped the first run's warm-up.
Measured responses showed no 429s or other errors on the first run.

PostgreSQL recorded 35,506 events, including one more commit than the
35,505 202s observed by the load generator. All 35,506 deliveries
succeeded, with 35,506 attempts and zero remaining after 48.23 seconds of
drain. The sampled peak was 14,949 active deliveries and 40 database
connections. The Go CPU profile attributed 85.88% of sampled flat time to
runtime.cgocall on Windows. An observation during drain showed PostgreSQL
at 111% container CPU with lock and WAL waits and runnable backends. The
client reached its VU cap as requests backed up, and these observations do
not isolate a single causal bottleneck. Raw summaries and Go profiles use
the layout in the [benchmark guide](../../bench/README.md).

## Supplemental profiles

These are short coverage runs, with parts overlapping verification jobs on
the same host. Counts include warm-up where stated. Rates and publish percentiles
are measured-phase results. End-to-end latency ends at the simulated receiver.
All queues drained completely.

| Profile and offered events/s | Warm-up / measure | Fan-out / request | Accepted/s | Publish p50 / p95 / p99 (ms) | Receiver p95 (ms) | Events / successful deliveries / attempts | Dropped iterations |
|---|---:|---:|---:|---:|---:|---:|---:|
| Slow 100 | 1 s / 3 s | 5 / 64 KiB | 100.33 | 29 / 367 / 532 | 56,805 | 345 / 1,725 / 1,725 | 14 |
| Fault 250 | 2 s / 8 s | 5 / 1 KiB | 174.00 | 588 / 1,742 / 1,884 | 40,094 | 1,521 / 7,605 / 8,383 | 858 |
| Normal 500 | 2 s / 8 s | 1 / 64 KiB | 182.75 | 1,453 / 1,735 / 1,799 | 1,542 | 1,785 / 1,785 / 1,785 | 2,970 |

The fault fixture induced 778 extra attempts for 7,605 deliveries
(10.23%). These results document pressure and retry behavior on the fixture.
They do not represent three sustained repetitions of every profile and shape.

The full Cartesian matrix was not run. The benchmark runner supports it for
longer profiling sessions. Raw k6 and reconciliation outputs are in
[results](results/). Go CPU profiles
stay in the local run directories. Counts include both definitely observed
202 responses and separately tallied database commits, since a client can
stop waiting while a transaction commits.
