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

## M7 optimization on dev

The optimized runtime groups publish preparation, admission, and fan-out into
three SQL statements after acquiring the tenant lock. A fresh publish with
subscribers previously issued nine statements inside the transaction, including
the tenant lock, and now issues four. Counts exclude authentication and
`BEGIN`/`COMMIT`. The worker claim with one eligible job moves from six
database exchanges to one, including commit. Finalization takes four exchanges
instead of five and still locks the delivery before checking lease expiry.
There is no migration or change in PostgreSQL settings.

At equal 10-second warm-up and 20-second measurement settings, the frozen
M7 commit `74413d1` accepted 220.05 events/s at p95 3,030.80 ms. The optimized
working tree accepted 414.10 events/s at p95 1,329.32 ms. The run
reconciled all 12,123 committed events with successful deliveries. The queue
grew higher during the optimized run and receiver p95 rose from 15.78 to
20.70 seconds under the additional accepted load.

In the optimized short run, 24,756 of 24,759 successful API connection
acquisitions waited for an empty pool. Their cumulative wait was 14,308 seconds
across concurrent requests, or about 578 ms per acquisition. Only 16 of
11,071 worker acquisitions waited for an empty pool. PostgreSQL snapshots
showed runnable backends, transactions waiting on the client, and WAL and row
transaction waits. These measurements support prioritizing database work and
API pool occupancy. They do not isolate the marginal effect of each SQL change
or identify a single PostgreSQL resource as the throughput ceiling.

### Sustained repeats on the optimized runtime

All repeats offered 1,000 events/s in the normal single-endpoint, 1 KiB
profile. Each used a 30-second warm-up, 120-second measurement, up to
150 seconds of drain, and the same host, Docker limits, VU cap, pool sizes,
worker concurrency, tenant count, and durable PostgreSQL settings as the
sustained baseline. Load and verification jobs ran serially. Pool and
PostgreSQL wait diagnostics were enabled.

| Run | Accepted/s | Publish p95 (ms) | Committed events | Successful deliveries | Peak active deliveries sampled | Dropped iterations | Drain (s) |
|---|---:|---:|---:|---:|---:|---:|---:|
| 1 | 366.08 | 1,525.91 | 55,376 | 55,376 | 33,852 | 94,134 | 87.20 |
| 2 | 356.37 | 1,604.64 | 53,684 | 53,684 | 32,177 | 95,826 | 77.24 |
| 3 | 380.18 | 1,570.19 | 57,229 | 57,229 | 35,103 | 92,287 | 93.08 |

Median accepted throughput increased from 256.24 to 366.08 events/s
(42.9%) and median run p95 fell from 2,272.01 to 1,570.19 ms (30.9%).
The optimized runs reconciled all 166,289 committed events to successful
deliveries with one recorded attempt per delivery. No delivery remained or
was dead after drain. The target of 1,000 accepted events/s at p95 below
100 ms was missed. All three runs saturated the VU cap. API connection
acquisitions that waited averaged 626–666 ms. Receiver p95 rose to
91–96 seconds as workers accumulated a backlog under the increased
accepted load.

### Lower offered rates

Each supplemental run used a 10-second warm-up and 20-second measurement.
Storage durability, receiver shape, and API and worker pools matched the
sustained repeats.

| Offered/s | Accepted/s | Publish p95 (ms) | Receiver p95 (ms) | Committed and delivered | Dropped iterations | API acquisitions that waited |
|---|---:|---:|---:|---:|---:|---:|
| 100 | 100.00 | 12.88 | 62.29 | 3,000 | 0 | 0.35% |
| 250 | 250.05 | 32.16 | 246.30 | 7,500 | 0 | 3.16% |
| 500 | 375.20 | 784.95 | 16,615.75 | 11,081 | 3,675 | 99.98% |

The jump in API pool occupancy and publish latency between 250 and 500
offered events/s locates an overload transition in this setup. These short
runs do not establish a sustained capacity threshold. A follow-up benchmark
can isolate the Windows-to-Docker database path by putting both processes on
the same Linux host and measuring per-statement execution and WAL waits
before adjusting pool size or batching.
