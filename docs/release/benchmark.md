# M7 benchmark report

The [M7.1 signed matrix](#m71-signed-matrix) supersedes the earlier
capacity evidence. The [30-minute run](#passing-measurement) at p95
34.13 ms simulated transport **before** signing. Only the M7.1 runs
include key lookup, decryption and HMAC. All receivers were simulated.

## M7.1 signed matrix

On 21 December 2026, the three normal 1 KiB, single-endpoint measurements
at 1,000 offered events/s met the two-minute goal. Publish p95 was
16.649, 16.553 and 38.419 ms at 120,001, 120,000 and 120,001 measured
202 responses. All three recorded zero measured drops, errors, 429s
and outstanding deliveries after drain. Simulated receiver p95 was
37.04, 36.02 and 104.19 ms. The publish target concerns API acceptance.
No 30-minute signed measurement was made.

[Summary CSV](results/m71/summary.csv) has one row per run. Use its
`run` field to locate the corresponding `-k6.json` and
`-reconciliation.json` in [raw results](results/m71/). Publish counts,
latency and drops exclude warm-up. Database totals include warm-up.
Each run used a fresh disposable database. After up to 120 s drain the
worker stopped claiming and finished outstanding claims before counting.

| Profile | Runs | Events | Expected deliveries | Succeeded | Pending | Runs with pending | Measured drops |
|---|---:|---:|---:|---:|---:|---:|---:|
| Normal | 48 | 3,320,562 | 9,959,350 | 8,230,442 | 1,728,908 | 6 | 4,480 |
| Slow | 48 | 3,326,943 | 9,980,231 | 2,546,449 | 7,433,782 | 36 | 1,670 |
| Fault | 48 | 3,310,293 | 9,935,089 | 7,612,264 | 2,322,825 | 9 | 10,396 |

All 29,874,670 expected deliveries reconciled. There were zero dead
rows, duplicate successful receipts, measured 429s or other measured
request errors. Across 19,183,384 reserved attempts, 583,561 were retries
and 19,182,805 reached signing. A reservation does not imply a send.
The 11,485,515 outstanding deliveries remained in disposable databases
at measurement end. Their eventual outcomes are unknown. Dropped k6
iterations represent unscheduled requests. No zero-loss claim extends
to unsubmitted requests or work after fixture teardown.

Normal backlog remained after drain in all six 1,000/s five-endpoint runs.
At five endpoints this input demands 5,000 deliveries/s. With a 500 ms
receiver and 128 slots, the ideal ceiling is 256 deliveries/s before
overhead. Size admission against delivery demand and receiver latency.

Reproduce from the M7.1 revision (base `f19030a` plus the worker
validation and signed fixture changes). Windows 11, Ryzen 7 8845HS,
15.3 GiB visible, Docker data on D: NVMe, WSL2 8 vCPUs and 6 GB,
Linux amd64 Go 1.27.5, k6 2.4.0 and PostgreSQL 18.7 on the same laptop.
The [sustained profile](../../bench/README.md) kept durable commits,
1 GB shared buffers and an 8 GB WAL target. On a Linux fixture with
Docker access and k6 on PATH run the following sequentially.

```sh
RELAY_BENCH_DIAGNOSTICS=1 RELAY_BENCH_SUSTAINED_DB=1 \
RELAY_BENCH_SHARED_BUFFERS_MB=1024 RELAY_BENCH_MAX_WAL_GB=8 \
RELAY_BENCH_API_POOL=64 RELAY_BENCH_WORKER_POOL=24 RELAY_BENCH_WORKER_SLOTS=128 \
RELAY_BENCH_WARMUP=30 RELAY_BENCH_DURATION=120 RELAY_BENCH_DRAIN=120 sh bench/matrix.sh
```

The recorded runs used equivalent individual `make bench` calls, resumed
after Docker interruptions. An unsigned pilot, three interrupted attempts
and one PostgreSQL fixture startup error were excluded and replaced.
All 48 combinations have three distinct signed results. The slow profile
adds 500 ms and the fault profile returns 503 on roughly 10% of first
attempts. Network DNS, TLS and remote HTTP are outside these timings.

## Historical measurements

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

## Same-host Linux CPU and WAL profiling

On 16 December 2026 the API handler, worker, k6 and PostgreSQL ran on the
same Linux kernel in Docker Desktop's WSL2 VM. The Go fixture and k6 shared
a host-networked tools container. PostgreSQL used a separate container on
the same host, reached through its Linux loopback-published port. The VM
had 2 vCPUs and 3.83 GiB RAM. Docker used the overlayfs storage driver,
and PostgreSQL data lived in a disposable volume at `/var/lib/postgresql`.
PostgreSQL 18.7 kept fsync, synchronous commit and full-page writes enabled.
The fixture used Go 1.27.5, k6 2.4.0, a simulated receiver, 80 synthetic
tenants, a 1 KiB request, one endpoint, and a 500-VU cap for the target rate.

The instrumented Linux baseline used runtime commit `31c0836` and accepted
366.03 events/s at p95 1,587.13 ms over 120 seconds. All 54,987 committed
events delivered successfully. The load window consumed 200.44 CPU-seconds
in PostgreSQL, 34.20 sampled CPU-seconds in the Go fixture and 31.80
CPU-seconds in k6. A point sample during load measured 1.32 cores for
PostgreSQL and 0.62 cores for the fixture and k6 combined. PostgreSQL
generated 209.74 MB of WAL and recorded 27,567 WAL fsyncs with 109.15 seconds
of cumulative fsync time, averaging 3.96 ms per operation. The backend
samples included 266 active WALWrite lock observations across the two
roles. The shared CPU budget and WAL synchronization both contributed to
pressure at this load. An observed fsync time is aggregate backend I/O
time and may overlap CPU work in other processes.
In the baseline Go profile, Linux syscalls accounted for 39% of sampled
flat CPU time. The pgx query path accounted for 38% cumulatively. These
profile categories can overlap.

During load, 21,075 of 21,480 attempt-history updates were HOT. That
left little reason to tune the table fillfactor in this iteration.
The worker now uses a shared claim loop and batches only up to its free
execution slots. The normal default still has 16 delivery slots. Grouping
claims reduces transaction and queue-scan work while preserving the
same row locks, lease tokens, and separate durable publish boundary.

### Matched short runs and pool sizing

Each run offered 1,000 events/s for 25 seconds after a 10-second warm-up.
The following database totals include load and drain. CPU and WAL per event
use committed events, all of which delivered successfully.

| Variant | API / worker pool | Accepted/s | Publish p95 (ms) | Committed and delivered | Claim calls | PostgreSQL CPU ms/event | WAL bytes/event |
|---|---:|---:|---:|---:|---:|---:|---:|
| Baseline | 20 / 20 | 346.48 | 1,640.95 | 12,283 | 12,461 | 6.23 | 5,194 |
| Batched claims | 20 / 20 | 600.56 | 992.54 | 20,616 | 3,074 | 3.84 | 5,092 |
| Batched claims | 8 / 8 | 533.64 | 1,181.00 | 17,998 | 2,671 | 3.09 | 5,098 |

The matched 20/20 runs reduced aggregate elapsed SQL time for claim from
251.65 to 23.95 seconds. During the load window, shared buffer hits from
claim fell from 10.08 million to 1.59 million, with three shared block reads
in each run. WAL fsyncs increased from 10,611 to 18,166 with
the higher committed volume. WAL bytes per event moved about 2%, so most
of the observed efficiency gain was in execution work rather than WAL
volume. The 8/8 run used less PostgreSQL CPU per event and drained faster,
with lower accepted throughput and higher publish p95 than 20/20. The
sustained repeats use 20/20 to match the baseline.

An exploratory 120-second batched run before the final cancellation check
accepted 570.23 events/s at p95 1,183.76 ms. It delivered all 90,403 committed
events in the load and drain windows. The sampled peak was 69,045 active
deliveries, and drain took 112.90 seconds. PostgreSQL used 180.37 CPU-seconds
during load and 321.56 through drain. Total WAL was 459.73 MB through drain,
or 5,085 bytes per committed event, compared with 5,146 bytes in the Linux
baseline. The higher arrival rate raised total WAL despite similar work per
event. Receiver p95 rose from 91.17 to 132.61 seconds under the larger backlog.

### Final repeat runs

Each repeat offered 1,000 events/s with a 30-second warm-up, 120-second
measurement, and up to 300 seconds for drain. CPU and WAL per event use
load plus drain. The baseline used a 150-second drain limit and the same
load window. All windows completed drain within both limits in the rows below.

| Run | Accepted/s | Publish p95 (ms) | Committed and delivered | Dropped iterations | Drain (s) | PostgreSQL CPU ms/event | WAL bytes/event |
|---|---:|---:|---:|---:|---:|---:|---:|
| Linux baseline | 366.03 | 1,587.13 | 54,987 | 94,533 | 72.43 | 5.69 | 5,146 |
| 1 | 501.43 | 1,202.15 | 76,115 | 73,398 | 77.11 | 3.52 | 5,081 |
| 2 | 524.14 | 1,196.39 | 83,629 | 65,884 | 130.15 | 4.28 | 5,116 |
| 3 | 514.08 | 1,156.67 | 78,574 | 70,980 | 101.09 | 3.57 | 5,095 |

The 25-second, 500-offered/s probe accepted 487.64/s at publish p95
556.74 ms. All 17,106 committed events delivered successfully after a
22.94-second drain.

The final median was 514.08 accepted events/s and 1,196.39 ms publish p95.
Against the single Linux sustained baseline, throughput rose 40.4% and
p95 fell 24.6%. All 238,318 committed events delivered successfully, with
zero dead or pending at the end of drain. Receiver p95 was 114–133 seconds
and the largest sampled backlog was 63,848 deliveries. The 1,000/s and
100 ms target remains unmet. The local run demonstrates improvement on
two shared vCPUs under durable writes. A follow-up can run PostgreSQL on
dedicated durable storage with more CPU and move k6 to a separate host
to quantify the remaining CPU and WAL limits. [Raw summaries](results/)

## Sizing on 8-vCPU Linux with Windows k6

On 17 December 2026 the Relay API and worker and PostgreSQL 18.7 ran
under Docker Desktop on an 8-vCPU WSL2 VM with a 4 GiB memory limit.
Native Windows k6 2.4.0 used the Windows loopback port published to the
benchmark API. Both systems shared the same Ryzen 7 8845HS laptop
with 8 physical cores and 16 logical processors. This layout measures the
effect of giving the Linux service more CPU while moving k6 outside its VM
budget. The CPU count, driver location and network path differ from the
2-vCPU Linux baseline.

The fixture used a simulated receiver, one endpoint per event, 1,024-byte
requests, the existing 20/20 connection pools and 16 worker slots. PostgreSQL
kept fsync, synchronous commit and full-page writes enabled. Queue stability
is evaluated during the load window from sampled active delivery depth,
with post-load reconciliation recorded separately.

The initial connectivity smoke used synthetic data and was discarded after
an exchange-file line ending caused the fixture to exit. During that smoke
Docker initially published PostgreSQL on all interfaces. The fixture
cleaned up the container, and the binding was corrected to loopback before
the passing smoke and all recorded sizing runs. The API and PostgreSQL
host port bindings were inspected during the passing smoke and 500/s run.

Each sizing case warmed up for 30 seconds and measured for 120 seconds, with
up to 300 seconds for drain. The queue column shows the first, last and peak
active-delivery counts sampled during measurement. Each completed window
included 24 samples covering 115 seconds.

| Offered/s | Accepted/s | Publish p95 (ms) | Queue first → last (peak) | Trend (delivery/s) | Drops | Committed and delivered |
|---|---:|---:|---:|---:|---:|---:|
| 500 | 500.01 | 9.19 | 5 → 6 (6) | +0.003 | 0 | 75,000 |
| 750 | 750.01 | 16.33 | 183 → 6 (183) | −0.364 | 0 | 112,499 |
| 1,000 (1) | 1,000.01 | 48.74 | 10 → 38,680 (38,680) | +305.921 | 0 | 150,000 |
| 1,000 (2) | 996.33 | 382.70 | 22,100 → 77,392 (77,392) | +479.841 | 967 | 149,032 |
| 1,000 (3) | 957.75 | 688.97 | 11,508 → 67,184 (67,184) | +501.531 | 5,071 | 144,928 |

The 500 and 750 events/s runs met the publish p95 threshold with stable
queues in their observed two-minute windows. At 1,000 events/s, only the
first repeat met the publish threshold and the queue grew in all repeats.
Those queues took 75.90, 143.22 and 126.79 seconds to drain. Across all five
runs, all 631,459 committed events delivered with zero pending or dead
deliveries after drain. Drops include warm-up and measurement.

The 8-vCPU setup raised the observed ingestion capacity, while delivery
could not keep up in the target runs. Average WAL fsync time during the
three target runs varied from 2.14 to 5.48 ms. These observations support
measuring worker capacity and WAL contention while holding the load and
durability settings constant. The repeated p95 variation does not establish
which factor caused the difference. The original WSL configuration was
restored byte-for-byte and Docker returned to 2 vCPUs. [Raw summaries](results/)

## Worker slot sweep at 1,000 events/s

On 19 December 2026 the sweep started from `b182cd2` on dev. Relay and
PostgreSQL 18.7 used the same 8-vCPU Linux WSL2 VM and native Windows k6
2.4.0 ran on the same physical laptop. Each case used a fresh PostgreSQL
fixture, the normal simulated receiver, one endpoint per 1 KiB request,
and 20 connections each for the API and worker pools. PostgreSQL kept
fsync, synchronous commit and full-page writes enabled. The three
screening runs used 16, 24 and 32 worker slots with a 30-second warm-up
and 120-second measurement at 1,000 offered events/s.

The experiment prioritized configurations that met the accepted rate and
publish p95 targets without dropped iterations or sustained queue growth.
The screening rule treated a fitted slope of up to +0.1 delivery/s as
flat at this sampling resolution.
If none met those targets, the comparison would rank them by estimated
delivery rate, computed as accepted events/s minus the positive part of
the fitted queue slope. This estimate uses sampled queue depth. WAL
totals cover the load window, including warm-up. The chosen configuration
would then run three more times.

| Case | Slots | Accepted/s | Publish p95 (ms) | Queue first → last | Queue trend (delivery/s) | WAL (MB) | Mean WAL fsync (ms) |
|---|---:|---:|---:|---:|---:|---:|---:|
| Screen | 16 | 1,000.01 | 21.82 | 13 → 58,776 | +541.30 | 685.88 | 1.67 |
| Screen | 24 | 1,000.00 | 17.16 | 10 → 39,016 | +285.71 | 713.54 | 1.57 |
| Screen | 32 | 1,000.01 | 15.98 | 11 → 25 | +0.05 | 794.28 | 1.59 |
| Repeat 1 | 32 | 1,000.01 | 14.10 | 7 → 20 | +0.104 | 793.79 | 1.57 |
| Repeat 2 | 32 | 1,000.00 | 16.70 | 9 → 18,236 | +90.00 | 757.36 | 1.61 |
| Repeat 3 | 32 | 999.53 | 62.11 | 11 → 227 | +1.17 | 798.98 | 3.30 |

The 32-slot screen was the only setting that met the joint screening
criterion and was selected for three repeats. Worker acquisitions waiting
for a pool connection rose from 0.008% at 16 slots to 0.917% at 24 and
2.269% at 32. The additional slots increased the opportunity to use the
fixed 20-connection pool. WAL generated during load increased from
685.88 to 794.28 decimal MB as more delivery work completed in that
window. Finalization SQL calls during load rose from 91,695 to 149,999.
Mean WAL fsync time stayed within 1.57–1.67 ms in the screens.

All three repeats met the publish p95 threshold. Repeat 1 reached a
sampled peak of 60 active deliveries and its slope of +0.104 was just
above the +0.100 screening tolerance. Repeat 2 had 118 active deliveries
at roughly 90 seconds into measurement and 18,236 at the last sample.
Its claim SQL averaged 2.01 ms versus 1.03 ms in repeat 1,
and worker acquisitions that waited rose from 1.96% to 4.56%.
Repeat 3 reached a sampled peak of 431 active deliveries and recorded
57 dropped iterations. In that repeat 8.71% of worker acquisitions
waited for the pool and mean WAL fsync time reached 3.30 ms. These
load-wide averages can guide follow-up but leave the cause of the
late queue growth unresolved.

All six runs finished with 899,935 committed events and the same number
of successful deliveries, with zero pending or dead after drain.
32 slots was the strongest tested setting and recorded the lowest publish
p95 in screening. One repeat still showed substantial queue growth.
The evidence for sustained 1,000 events/s across ingest and delivery
remains inconsistent. The original WSL configuration was restored
byte-for-byte and Docker returned to 2 vCPUs. [Raw summaries](results/)

## Five-minute trial with 32 slots and a 24-connection worker pool

On 19 December 2026 the trial started from `a791819` on dev. Relay and
PostgreSQL 18.7 ran in the same 8-vCPU WSL2 VM with native Windows k6
2.4.0 on the same laptop. The API pool stayed at 20 connections and
the worker used 32 slots with a 24-connection pool. The fixture used a
simulated receiver, one endpoint per 1 KiB request, 30 seconds of warm-up,
300 seconds at 1,000 offered events/s, and up to 600 seconds for drain.
PostgreSQL kept fsync, synchronous commit and full-page writes enabled.

The two conditional repeats require the first trial to meet the publish
p95 threshold of 100 ms with at least 299,999 accepted events, zero
measurement-phase drops or rejected requests, and a reconciled drain.
For the queue check, the final-minute mean must be within 100 deliveries
above the first-minute mean, and the increase within the final minute
must also be at most 100 deliveries. That tolerance is one tenth of a
second of offered traffic. The trial needs at least 58 measurement
samples and 10 samples in each end window. k6 exports the drop counter
separately for the measured scenario. [k6 tagged metric configuration](https://grafana.com/docs/k6/latest/using-k6/thresholds/#set-thresholds-for-specific-tags)

The benchmark accepted **985.15 events/s** at **290.27 ms publish p95**
and recorded **4,455** dropped iterations during measurement. There were
zero measured HTTP errors or quota rejections. The queue grew from 14
to 31,053 active deliveries. Its first-minute and last-minute means were
9.5 and 25,733.6. All 325,543 committed events delivered after 20.98
seconds of drain. The performance target missed and the two conditional
repeats were skipped.

| Measurement interval | Queue at end | Queue increase | Simulated receiver deliveries/s | Mean claim SQL (ms) | Worker pool acquisitions that waited | Mean WAL fsync (ms) |
|---|---:|---:|---:|---:|---:|---:|
| 44.16–49.16 s | 7 | −2 | 999.8 | 0.97 | 0.07% | 1.54 |
| 119.16–124.16 s | 4,953 | +2,619 | 479.8 | 24.10 | 8.12% | 1.86 |
| 179.16–184.16 s | 12,425 | +1,860 | 589.6 | 5.80 | 18.01% | 3.94 |

WAL generated during load was 2.046 decimal GB, with 152,507 fsyncs
averaging 1.98 ms. The largest sampled queue increase coincided with
slower claim SQL. A later growth interval also had higher worker
connection waits and longer WAL fsyncs. These observations point to
capturing the claim execution plan as delivery depth increases. The
readings are cumulative statistics sampled at five-second intervals.
The preceding 20-connection runs lasted 120 seconds, so a matched trial
would be needed to isolate the effect of pool size. [Raw summaries](results/)

## Live execution plans for ClaimDueDeliveries

On 19 December 2026 the profiling run started from `74f347d` on dev.
It used the same 8-vCPU Linux WSL2 VM, 32 worker slots, 24 worker pool
connections, 20 API pool connections, and native Windows k6. The normal
simulated receiver, one endpoint per 1 KiB event, 30-second warm-up,
300-second measurement at 1,000 offered events/s, and durable PostgreSQL
18.7 settings matched the preceding five-minute trial.

The worker role logged actual execution plans with `auto_explain` at a
1% sample rate. The fixture discarded SQL text and parameters and kept
the plan nodes, row counts, loops and buffers. Worker heavyweight waits
were logged at a 20 ms threshold. Independent 100 ms polling sampled
wait occupancy, with ongoing heavyweight wait age as a lower bound.
A wait can escape sampling, and lightweight lock occupancy remains
distinct from elapsed heavyweight lock wait. Per-node timing was disabled
to reduce instrumentation overhead. [PostgreSQL auto_explain](https://www.postgresql.org/docs/18/auto-explain.html)

The first run accepted 945.66 events/s at p95 644.56 ms and finished
with 84,632 active deliveries in the last measurement sample. It delivered
all 313,696 committed events. The retained container log only yielded
claim plans from 130.67 seconds on the fixture clock, so the run provides
wait samples and late plans. The second run uses a reserved log budget
on the disposable PostgreSQL container to preserve the early plans.
A separate PostgreSQL control held a table lock long enough for the worker
claim to wait. The collector reported 44.211 ms after releasing the lock.

The second run accepted 1,000 events/s at p95 25.13 ms with zero
measured drops. During its largest five-second increase, the queue
grew from 137 to 2,565. Its last measurement sample held 8,165 active
deliveries. It delivered all 329,997 committed events after 7.80 seconds
of drain. The fixture retained 596 actual claim plans through drain.

| Measurement window | Plans with returned deliveries | Queue range | Claim duration p50 / p95 (ms) | Due scan rows p50 / p95 | Reservation scan rows p50 / p95 | Root shared hits p95 |
|---|---:|---:|---:|---:|---:|---:|
| Before buildup, 0–60 s | 127 | 8–37 | 0.89 / 2.06 | 4 / 12 | 4 / 12 | 429 |
| Around largest increase, 229.60–259.60 s | 21 | 26–3,864 | 4.24 / 37.63 | 18 / 2,594 | 18 / 2,594 | 7,040 |
| Last minute, 240–300 s | 42 | 2,565–8,165 | 5.34 / 18.95 | 14 / 25 | 14 / 25 | 1,316 |

Scan rows approximate actual scan output plus rows removed by filters or
recheck, multiplied by executor loops. They omit invisible MVCC tuples.
The early plans used `deliveries_due` for the delivery scan. In the growth
window 12 of 21 nonempty plans used `deliveries_active_by_tenant` in both
selection and reservation. The selection took a hash join and sorted
candidates ahead of `LockRows` and `LIMIT`. The slowest sample processed
approximately 3,900 rows at each of the two delivery scan nodes, returned
15 deliveries, and took 47.88 ms. Nine other plans in that window used
`deliveries_due` with a nested-loop selection and
`deliveries_tenant_id_unique` for reservation. This scan amplification
is a concrete target for a follow-up query experiment. The samples show
association with queue growth and leave the exact trigger for the plan
change unresolved. [PostgreSQL EXPLAIN](https://www.postgresql.org/docs/18/sql-explain.html)

The retained run saw zero completed heavyweight lock waits at the
20 ms threshold and zero heavyweight lock observations across 3,000
measurement polls. Of 2,642 active-claim observations, 1,190 were
`LWLock/WALWrite` and 245 were `IO/WalSync`. These are occupancy counts.
The first run additionally showed one `Lock/extend` observation without
a measurable wait age. The data show sizeable WAL-related wait
occupancy alongside the query-plan variation.

## Claim selection A/B on 20 December 2026

A used the SQL at `ccea3cb`. B moved ordered selection, row locking with
`SKIP LOCKED` and the capacity limit into a subquery before the endpoint
join. The composite endpoint foreign key ensures one match. Disabled
endpoints still consume a candidate slot and are cancelled. PostgreSQL
remained free to select the index. To reproduce B in a separate clean
checkout of `e1f41a0`, run `git apply bench/claim-before-join.patch` and `make generate`.
Run each variant with the following command from its own checkout.

```powershell
./bench/sizing-windows.ps1 -Rate 1000 -Duration 300 -WorkerSlots 32 -WorkerPool 24 -ClaimProfile
```

The six runs used two source exports and ran in the order below with a fresh durable
PostgreSQL 18.7 fixture per run. Relay and PostgreSQL shared Linux WSL2
(8 vCPUs, 4 GiB), with Windows k6 on the same laptop. The API pool had
20 connections. Each measurement followed a 30 s warm-up with the same
1 KiB payload, one simulated destination, and 1% plan sampling as above.
The UTC prefixes identify the [result files](results/) for each run.
Depth is the first and last of 60 five-second active delivery samples.
The last was also the peak in every run. Queue age was not sampled.

| Run (UTC) | Accepted/s | Publish p95 ms | Measured drops | Depth | Fitted growth/s | Drain s | WAL B/event | Mean WAL fsync ms |
|---|---:|---:|---:|---:|---:|---:|---:|---:|
| A1 023555 | 1000.003 | 73.85 | 0 | 12 → 59,786 | 231.86 | 53.58 | 6,531 | 1.956 |
| B1 024247 | 998.703 | 106.12 | 390 | 17 → 27,287 | 84.95 | 20.60 | 7,284 | 1.904 |
| A2 024906 | 980.290 | 531.80 | 5,914 | 15 → 46,897 | 165.39 | 59.33 | 6,503 | 2.753 |
| B2 025609 | 887.427 | 873.98 | 33,773 | 9 → 39,375 | 135.08 | 51.81 | 6,805 | 5.059 |
| A3 030304 | 997.500 | 360.71 | 751 | 1,260 → 29,435 | 96.94 | 22.21 | 6,569 | 1.958 |
| B3 030925 | 985.807 | 476.29 | 4,258 | 19 → 28,473 | 87.69 | 19.90 | 6,558 | 1.883 |

Publish p95 covers accepted measurement requests. k6 recorded zero
measurement 429s and other response errors. WAL bytes per committed
event and fsync milliseconds per sync use the complete load and drain
counters including warm-up. All 1,933,976 committed events delivered.

| Run | Nonempty samples | Selection used deliveries_due | Ordered index scan without sort | Claim p95 ms | Estimated selection rows p95 |
|---|---:|---:|---:|---:|---:|
| A1 | 293 | 253 | 112 | 11.04 | 61 |
| B1 | 324 | 267 | 267 | 10.25 | 213 |
| A2 | 356 | 97 | 57 | 6.41 | 327 |
| B2 | 205 | 205 | 205 | 7.74 | 23 |
| A3 | 310 | 310 | 167 | 12.62 | 2,579 |
| B3 | 400 | 145 | 145 | 8.27 | 20 |

The measurement phase in each claim analysis counts sampled plans
returning deliveries using the scan estimate described above. An index
scan feeding a hash join can still require sorting. B2 avoided that sort
in every observed selection and also had the slowest fsync and publish
times. B3 used the active index and a sort in 255 samples. Plan choice,
WAL waits and workload varied together, leaving their causal shares open.

Keep A as the default. B accepted fewer events and had higher publish p95
in all three pairs, so the smaller final queues alone cannot establish a
worker speedup. Both variants accumulated work in every run. Neither
qualified for the conditional 30-minute test requiring three stable runs
at 1,000/s, publish p95 below 100 ms, zero measured drops and full drain
reconciliation. Next, compare WAL sync latency and worker completion
rate in matched intervals at equal accepted load.

## M7 isolation and sustained throughput, 20 December 2026

The source baseline was `e1f41a0` on dev. Each run used a fresh durable
PostgreSQL 18.7 instance and Go 1.27.5 in Docker Desktop on Linux WSL2
(8 vCPUs, 4 GiB configured). Native Windows k6 2.4.0 shared the same
Ryzen 7 8845HS laptop. All runs offered 1,000 events/s across 80 tenants,
one simulated destination per 1 KiB event. The transport simulates success
without public HTTPS, DNS, signing or external latency. The UTC start
prefixes identify [k6 and reconciliation files](results/). Queue depth
includes scheduled and in-flight deliveries. Samples are five seconds apart
and can miss shorter spikes. Publish p95 covers accepted measurement
requests. Event totals include warm-up and any commits with lost responses.

### Isolation

With 32 slots, API pool 20 and worker pool 24, each short run had 15 s
warm-up and 60 s measurement. The split run (132947) held the worker
until publishing ended. Publish reached 1,000.017/s at p95 9.43 ms.
The worker then drained 74,999 deliveries in 45.22 s, about 1,658/s
including reconciliation. These separate rates do not establish sustained
capacity while both roles share PostgreSQL.

| Concurrent run | Publish p95 ms | Finalize calls | PostgreSQL CPU s | WAL B/event | WAL syncs during load |
|---|---:|---:|---:|---:|---:|
| Original 133204 | 33.95 | 74,973 | 215.42 | 4,998 | 37,731 |
| Batched success 133348 | 13.17 | 10,038 | 176.66 | 4,913 | 44,473 |

The batch reduced transaction overhead. PostgreSQL still had to flush WAL
frequently. WAL bytes per committed event include drain. CPU and statement
calls cover load. Each short variant ran once.

### Longer screens

All screens below used 30 s warm-up and 300 s measurement. The worker
pool stayed at 24. The first screen introduced 512 MB shared buffers,
4 GB max WAL size, a 10-minute checkpoint timeout and LZ4 WAL compression.
The following four screens also used open_datasync, wal_init_zero off,
1,000 microseconds commit delay and one sibling. With open_datasync,
durable writes include synchronization in the write timing. Starting
at 134721 k6 preallocated 1,000 VUs and allowed up to 2,000 during
measurement after the original 500 VU limit caused drops.

| UTC | Slots / API pool | Accepted/s | Publish p95 ms | Drops | Peak / last active | Mean WAL write ms |
|---|---:|---:|---:|---:|---:|---:|
| 133526 | 64 / 20 | 997.660 | 143.71 | 702 | 28,305 / 33 | 0.09 |
| 134118 | 64 / 20 | 999.640 | 19.97 | 109 | 53 / 41 | 3.56 |
| 134721 | 64 / 20 | 1,000 | 15.10 | 0 | 46 / 33 | 3.33 |
| 135306 | 64 / 20 | 792.177 | 2,732.74 | 62,348 | 66 / 55 | 8.83 |
| 135908 | 64 / 48 | 977.343 | 2,184.13 | 6,798 | 111,215 / 111,215 | 10.85 |

Two failure modes appeared. At 135306 the API pool had 458,058 acquisitions
that waited, up from 11,799 at 134721. WALWrite dominated sampled active
API waits while the queue stayed small. At 135908 a live generic EXPLAIN
estimated one candidate and chose the active tenant index for selection,
cancellation and reservation. The slowest claim reached 878 ms as the
queue accumulated. Increasing the API pool alone did not clear that backlog.

The next profile used fdatasync, 96 slots, pools 48/24 and a worker role
with enable_sort and jit off. The claim locked an ordered batch before
the endpoint join and rechecked the locked state by tenant and ID. The
three 300 s runs at 140723, 141314 and 141913 reached 1,000/s with zero
drops and p95 of 23.60, 23.07 and 24.51 ms. The oldest active sample
peaked at 312 ms. The longer trial exposed another unstable plan. A live
generic EXPLAIN showed the batch locking join scanning the active tenant
index. The run was stopped after about eight minutes under host memory
pressure with 142,644 active deliveries and oldest age 142.67 s.
That interrupted run has no completed k6 or reconciliation report.

Ordering the batch first and locking each delivery via a lateral lookup
produced a composite tenant/ID index condition in EXPLAIN on the same
database. With 32 results per transaction, 143432 still fell to 982.203/s
at p95 1,916.09 ms with 5,339 drops, 39,428 active at the end and mean
WAL fsync of 9.69 ms. The final profile raised both batch limits to 64
and worker slots to 128. These changes were tested together. The screens
do not isolate a causal share for each setting or establish a hardware limit.

### 128-slot validation

Use the [sustained database profile](../../bench/README.md) with 48 API
connections and 24 worker connections. The settings are opt-in. The
production connection limits and PostgreSQL role defaults remain operator
choices. More slots increase concurrent delivery work and a failed success
batch can leave up to 64 attempts for lease recovery.

| UTC start | Accepted/s | Publish p95 ms | Measurement drops | Active first / peak / last | Oldest peak ms | Fitted growth/s | WAL B/event | Mean fsync ms |
|---|---:|---:|---:|---:|---:|---:|---:|---:|
| 144116 | 1,000 | 19.49 | 0 | 21 / 166 / 37 | 170 | -0.004 | 5,029 | 3.54 |
| 144707 | 1,000.003 | 41.25 | 0 | 27 / 1,036 / 84 | 929 | 0.236 | 5,075 | 3.99 |
| 145257 | 1,000 | 18.76 | 0 | 28 / 122 / 38 | 144 | 0.008 | 5,043 | 3.56 |

The three five-minute runs delivered all 989,695 committed events after
drain. During the first 30-minute measurement at 145844, k6 recorded
1,795,829 measured acceptances (997.68/s), 4,171 drops and publish p95
346.74 ms. A live observation near the end showed 25,737 active deliveries.
The fixture failed with SQLSTATE 57014 during the full history count under
the five-second statement timeout. Only the k6 summary is available for
that run. It cannot establish delivery reconciliation.

The fixture now polls for active rows with EXISTS and counts history once
in a read-only transaction with a local 120 s statement timeout. The
application timeouts are unchanged. Drain seconds exclude that final count
in subsequent runs. The 13,000-event smoke passed. A retry starting at
153046 was interrupted before it produced a summary (container exit 137).

### Completed 30-minute repeat on 21 December 2026

The [k6 summary](results/20261221T021300.506608928-normal-k6.json) and
[reconciliation](results/20261221T021300.506608928-normal-reconciliation.json)
cover the same 128-slot profile, with the revised post-load counting.
The fixture exited 0. This run missed the sustained target. It accepted
1,799,961 measurement requests in 1,800 seconds (999.978/s) at publish
p50/p95/p99 of 11.21/104.71/477.29 ms. There were 40 missed iterations,
zero measured 429s and zero other measured response errors. All 1,829,959
committed events including warm-up had one successful delivery each, with
zero dead or pending. The simulated receiver p95 was 157.11 ms.

All 360 measurement samples were present. Active deliveries started at
28, peaked at 938 and ended at 36. The oldest recorded active age peaked
at 723 ms and ended at 47 ms. Separate manual SQL probes occasionally
showed a slightly negative wall-clock age. The stored samples in this
run were all positive. The depth slope was +0.054 deliveries/s. Spikes
cleared, but sustained stability needs more evidence. Mean depth in
successive five-minute blocks rose from 28.6, 27.1 and 22.7 to 56.0,
79.6 and 108.0. Within the first and last blocks, mean WAL fsync rose
from 3.54 to 5.97 ms using the first and last counters in each block.

PostgreSQL completed three checkpoints, emitted 10,747,165,937 WAL bytes
(5,873 per committed event) and averaged 3.83 ms per fsync. Sampled
active API backends showed 3,134 LWLock/WALWrite observations and 232
IO/WalSync observations. The API pool recorded 244,713 acquisitions that
waited. These counts measure contention and do not attribute individual
request latency. The worker executed 155,576 success statements for
1,829,959 deliveries. Repeating with isolated storage and a separate load
generator would help distinguish storage contention from host scheduling.

## 2026-12-21 laptop storage and endurance follow-up

Both runs used the same Windows laptop with Docker Desktop on WSL2,
temporarily set to 8 vCPUs and 6 GB. Linux k6 2.4.0 shared the VM with
the Go fixture and PostgreSQL 18.7. The earlier Windows k6 result used
4 GB and 48 API connections, so it cannot isolate the effect of RAM.
The [Linux command](../../bench/README.md) uses 64 API connections,
128 worker slots, 24 worker connections, a simulated normal receiver,
one delivery per 1 KiB publish, 30 s warm-up and 1,800 s at 1,000/s.
Both runs kept synchronous commit, full-page writes and fsync on.

The Docker data disk was on D:. In a separate Windows probe, 512
sequential 8 KiB writes with a flush to disk after each write took
0.31/0.48 ms median/p95 on C: and 1.11/1.32 ms on D:. These probes
exclude the VM and concurrent database workload. In a disposable
PostgreSQL container, `pg_test_fsync -s 2` reported 1.359 ms for one
8 KiB write with fdatasync and 1.189 ms for two. The corresponding
open_datasync times were 1.378 and 3.015 ms. Kept fdatasync and the
existing Docker disk location.

The first [k6 run](results/20261221T025430.980381382-normal-k6.json)
and [reconciliation](results/20261221T025430.980381382-normal-reconciliation.json)
used 1 GB shared buffers and a 4 GB WAL target. The fixture exited 0
but missed the goal at 993.186 accepted/s, p95 82.46 ms, p99 2,255.14 ms,
12,264 drops and two measured errors. Active depth peaked at 14,366
and oldest age at 16.324 s. All 1,817,734 committed events delivered.
PostgreSQL recorded three checkpoints, 5,879 WAL bytes/event and mean
WAL fsync of 6.214 ms. Available VM memory bottomed at 2,250 MiB.
VM counters increased by 82,794 swap-out pages, 23,635 swap-in pages
and 9,060 major faults. These are kernel-wide observations.

At about 1.7 million events a generic plan for `DispatchEnabled` used
`deliveries_expired_lease` with only the delivery ID as index condition.
The in-flight predicate written as `IS NOT DISTINCT FROM` instead
selected `deliveries_tenant_id_unique` on tenant and delivery IDs.
Applied this equivalent check to both dispatch and signing lookups.
The tenant, token, expiry and endpoint checks are unchanged. This
planner choice can vary with statistics and PostgreSQL version.
The second run also increased the WAL target to 8 GB, so end-to-end
changes cannot be attributed to the SQL change alone.

### Passing measurement

[Linux k6 summary](results/20261221T032641.663506107-normal-k6.json)
and [database reconciliation](results/20261221T032641.663506107-normal-reconciliation.json)
record 1,800,000 HTTP 202 responses over 1,800 s (1,000/s), publish
p50/p95/p99 13.74/34.13/92.40 ms, zero drops in either phase, zero
measured 429s and zero other measured errors. Receiver end-to-end
p95 was 83.71 ms. The fixture exited 0. Including warm-up, 1,829,999
events committed and all delivered in 1,829,999 attempts with no dead
or pending rows. The combined k6 202 count was six below the database
count. Warm-up stops with zero grace, so in-flight requests may commit
without a client observation. The measured phase had no shortfall.
Delivery throughput including startup, warm-up and drain was 993.38/s.

The 360 five-second queue samples had no sampling errors. Active depth
started at 21 and ended at 26 with a fitted slope of +0.0067 deliveries/s.
Oldest active age ended at 36 ms. The queue recovered under load.
These are sampled peaks. A manual live query also saw 434 active rows
and 31 about eleven seconds later.

| Minutes | Mean active | Peak sampled active | Max oldest age (ms) | Mean WAL fsync (ms) |
|---|---:|---:|---:|---:|
| 0–5 | 24.95 | 61 | 109 | 3.36 |
| 5–10 | 48.23 | 265 | 314 | 4.75 |
| 10–15 | 70.27 | 215 | 225 | 10.48 |
| 15–20 | 63.32 | 209 | 314 | 8.61 |
| 20–25 | 41.35 | 354 | 203 | 5.04 |
| 25–30 | 43.55 | 325 | 140 | 5.78 |

WAL means use differences between the first and last counters in each
block. Across load and drain, mean WAL fsync was 5.521 ms with two
completed checkpoints and 5,679 WAL bytes per event. PostgreSQL CPU
fell from 5,136 to 3,908 seconds. Mean `DispatchEnabled` shared block
hits fell from 194.61 to 6.48 per call and execution time from 0.837
to 0.047 ms. The VM had at least 2,692 MiB available at sample times,
31,190 swap-out pages, 5,128 swap-in pages and 5,761 major faults.
The larger WAL target requires disk headroom. This single successful
local run covers synthetic traffic on a shared laptop. It does not
establish performance for real HTTPS endpoints or the restored 2-vCPU,
4 GB WSL configuration.
