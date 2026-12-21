# Local load and fault benchmark

Use k6 2.4.0 on PATH, Go 1.27.5, Docker and GNU Make. On Windows use Git Bash
on PATH and mingw32-make bench. The benchmark provisions synthetic tenants,
random credentials and PostgreSQL. k6 can only address its loopback fixture.
PostgreSQL must have fsync, synchronous commit and full-page writes enabled.
Tenant shards keep offered traffic within the per-tenant minute quota.

| Environment variable | Default | Description |
|---|---:|---|
| RELAY_BENCH_RATE | 100 | Offered events per second |
| RELAY_BENCH_WARMUP | 30 | Warm-up seconds |
| RELAY_BENCH_DURATION | 120 | Measurement seconds |
| RELAY_BENCH_FANOUT | 1 | Endpoints per event, up to 5 |
| RELAY_BENCH_PAYLOAD | 1024 | Publish request bytes, up to 65536 |
| RELAY_BENCH_PROFILE | normal | normal, slow (500 ms) or fault (roughly 10% first-attempt 503) |
| RELAY_BENCH_DRAIN | 120 | Maximum seconds to drain before reporting remaining work |
| RELAY_BENCH_API_POOL | 20 | Maximum API PostgreSQL connections for pool tuning experiments |
| RELAY_BENCH_WORKER_POOL | 20 | Maximum worker PostgreSQL connections for pool tuning experiments |
| RELAY_BENCH_WORKER_SLOTS | 16 | Concurrent delivery slots in the benchmark fixture, from 1 to 128 |
| RELAY_BENCH_DIAGNOSTICS | 0 | Set to 1 for connection pool and PostgreSQL wait diagnostics |

```sh
RELAY_BENCH_RATE=1000 RELAY_BENCH_FANOUT=1 RELAY_BENCH_PAYLOAD=1024 make bench
RELAY_BENCH_RATE=100 RELAY_BENCH_FANOUT=5 RELAY_BENCH_PAYLOAD=65536 RELAY_BENCH_PROFILE=slow make bench
RELAY_BENCH_RATE=250 RELAY_BENCH_FANOUT=5 RELAY_BENCH_PROFILE=fault make bench
```

Run one profile at a time. Repeat the selected rates and payload/fan-out
combinations described in the [test plan](../docs/TESTING.md). The load driver
uses k6 constant arrival rate. Its dropped iterations include warm-up and
measurement. Each scenario preallocates one second of arrivals with
a minimum of 20 VUs. Measurement allows up to twice that number.
Drops can occur when in-flight requests
occupy all VUs. The throughput metric counts measurement-phase 202s. The API
handler is real, the listener belongs to the test fixture, and the receiver
network is simulated. Starting with M7.1, every simulated send uses
the worker's fenced signing snapshot, vault decryption, URL validation
and production HMAC function. No DNS, TLS or HTTP round trip is included.
Earlier reports without `signed_attempts` skipped signing. Receiver latency ends at simulated receipt, before
finalization. Delivery throughput includes warm-up and drain.

Use `sh bench/matrix.sh` for the full matrix with three runs per combination.
The full matrix takes several hours. To select a subset, set
`RELAY_MATRIX_PROFILES`, `RELAY_MATRIX_RATES`, `RELAY_MATRIX_FANOUTS` or
`RELAY_MATRIX_PAYLOADS` to space-separated lists.

Each run writes k6.json, reconciliation.json and a Go CPU profile under
.tools/m7-bench. DB connections and queue depth are sampled every five seconds.
Counters are reconciled with durable PostgreSQL rows after drain. Outstanding
work is reported separately. At the drain deadline the worker stops claiming
and finishes in-flight work before reconciliation. `retry_attempts` counts
reserved attempts after the first. `duplicate_receipts` counts successful
receipts beyond the first per delivery ID, so fan-out does not count as
duplication. `signed_attempts` includes simulated 503s.
CPU profiles cover the Go fixture process and omit
k6 and PostgreSQL. Report host and Docker resources, load-generator drops and
concurrent workload when using these results as release evidence.

With diagnostics enabled, `reconciliation.json` includes acquisition counts
and cumulative wait times for the API and worker pools from k6 launch through
exit. Wait times sum across concurrent requests. PostgreSQL backend counts
sum five-second snapshots by role, state and wait event. The `none` category
means no PostgreSQL wait event was reported at sampling time. These counts
estimate relative occupancy and cannot measure the duration of individual waits.
The diagnostic samples also record cumulative WAL bytes, fsyncs, worker pool
waits, claim execution time, finalization calls and simulated receiver
successes on the queue sample clock. Differences between adjacent samples
show activity over that interval. PostgreSQL statistics can lag, and a
finalization call alone cannot establish durable delivery.

For same-host Linux measurements, run `make bench` with Go, k6 and the
Docker daemon on the same Linux host. On Docker Desktop the Linux fixture
can also run inside the Docker VM using a trusted Go tools container with
`--network host`, the Docker socket mounted at `/var/run/docker.sock`,
and `TESTCONTAINERS_HOST_OVERRIDE=127.0.0.1`. Mount the source and the verified
Linux k6 binary into that container. PostgreSQL still uses a disposable
container with a dynamically assigned loopback port.

```sh
RELAY_BENCH_DIAGNOSTICS=1 RELAY_BENCH_RATE=1000 RELAY_BENCH_WARMUP=30 \
  RELAY_BENCH_DURATION=120 RELAY_BENCH_DRAIN=300 make bench
```

Diagnostics enable `pg_stat_statements` and I/O timing on the disposable
instance. The report includes WAL bytes, WAL writes and fsync time, elapsed
execution time by known SQL operation, and HOT update counts. PostgreSQL CPU
comes from the container's Linux cgroup when available. k6 CPU comes from its
process usage. The Go profile samples the API and worker together. Statement
execution time and WAL I/O time can add up across concurrent backends.
See the PostgreSQL 18 references for
[`pg_stat_statements`](https://www.postgresql.org/docs/18/pgstatstatements.html) and
[I/O and WAL statistics](https://www.postgresql.org/docs/18/monitoring-stats.html).

## Sizing with a Windows load generator

When only one physical machine is available, `sizing-windows.ps1` runs
Relay and PostgreSQL on Docker Desktop's 8-vCPU Linux VM and runs k6 on
Windows. This removes k6 from the Linux VM CPU budget. Both systems still
share physical CPU, memory and storage. The script uses the local Go tools
image `relay-m0-tools` by default and a verified Windows k6 binary at
`.tools/k6.exe`. Override them with `-ToolsImage` and `-K6Exe`.

```powershell
./bench/sizing-windows.ps1 -Rate 500
./bench/sizing-windows.ps1 -Rate 750
1..3 | ForEach-Object { ./bench/sizing-windows.ps1 -Rate 1000 }
```

To compare worker concurrency at a fixed load, pass `-WorkerSlots`.
The sizing runner uses 20 connections per pool by default. Pass
`-WorkerPool` to vary only the worker pool.

```powershell
foreach ($slots in 16, 24, 32) {
    ./bench/sizing-windows.ps1 -Rate 1000 -WorkerSlots $slots
}
./bench/sizing-windows.ps1 -Rate 1000 -WorkerSlots 32 -WorkerPool 24 -Duration 300 -Drain 600
```

Add `-ClaimProfile` to collect plans from actual claim executions at a
1% sample rate. The fixture enables PostgreSQL `auto_explain` for the
synthetic worker role and records actual rows, loops and buffers with
per-node timing disabled. It polls active claims every 100 ms and
captures completed heavyweight lock waits logged at the 20 ms threshold.
The sanitized `claim-profile.json` lives next to the reconciliation report
and uses the same elapsed time origin. Active wait counts estimate
occupancy, and sub-threshold waits can escape both methods. Profiling
adds overhead. The disposable PostgreSQL container has a separate bounded
log retention setting for this mode. [PostgreSQL auto_explain reference](https://www.postgresql.org/docs/18/auto-explain.html)

```powershell
./bench/sizing-windows.ps1 -Rate 1000 -WorkerSlots 32 -WorkerPool 24 -Duration 300 -Drain 600 -ClaimProfile
```

The script checks the Linux CPU count and Windows k6 version. Each run
creates a dedicated Docker network for the API and PostgreSQL, publishes
the API to Windows loopback, and removes the run's containers and network.
Synthetic k6 keys are exchanged in the ignored `.tools` directory and
deleted when the script exits. The script leaves the WSL VM configuration
to the operator. WSL CPU settings apply to the whole VM and take effect
after it restarts. [Microsoft WSL configuration reference](https://learn.microsoft.com/en-us/windows/wsl/wsl-config)

The reconciliation file records raw queue samples taken every five seconds.
The measurement window begins when the fixture receives the first
measurement-phase request. The window summary includes sampled first,
last and peak active deliveries, sample coverage, and the fitted trend
in deliveries per second. Interpret the trend with the raw samples and
check for missing observations. Successful drain verifies committed
delivery outcomes separately from queue stability under load.

Each queue sample also records the age in milliseconds of the oldest active
delivery since creation, including in-flight and scheduled retry work.
Use `-SplitPhases` (`RELAY_BENCH_SPLIT=1`) for a short isolation test. Only
the publisher runs during load. The worker starts after load statistics
are captured. Divide completed deliveries by drain seconds for a conservative
worker rate including reconciliation. Split runs deliberately accumulate
work and do not qualify for the sustained target.

For longer measurements the sizing runner accepts up to 1,800 seconds.
`-SustainedDB` (`RELAY_BENCH_SUSTAINED_DB=1` with diagnostics) gives the
disposable database 512 MB shared buffers, a 4 GB WAL size target, a
10-minute checkpoint timeout and LZ4 WAL compression. It also sets
`wal_init_zero=off`, `wal_sync_method=fdatasync`, `commit_delay=1000`
and `commit_siblings=1`. The disposable worker role uses `enable_sort=off`
to favor ordered scans and `jit=off` to avoid compilation of short queries.
Inspect the plans before using role-wide planner settings on another workload.
[PostgreSQL WAL settings](https://www.postgresql.org/docs/18/runtime-config-wal.html)

Allow extra disk space for WAL and recovery time after a crash. The report records actual
settings. Fsync, full-page writes and synchronous commit remain required.

```powershell
./bench/sizing-windows.ps1 -Rate 1000 -WorkerSlots 32 -WorkerPool 24 -Warmup 15 -Duration 60 -SplitPhases
./bench/sizing-windows.ps1 -Rate 1000 -WorkerSlots 128 -WorkerPool 24 -ApiPool 48 -Duration 300 -SustainedDB
```

For the Linux laptop endurance profile, run Linux k6 on the fixture's PATH
with a Docker daemon accessible to the fixture and the following settings.

```sh
RELAY_BENCH_DIAGNOSTICS=1 RELAY_BENCH_SUSTAINED_DB=1 \
RELAY_BENCH_SHARED_BUFFERS_MB=1024 RELAY_BENCH_MAX_WAL_GB=8 \
RELAY_BENCH_API_POOL=64 RELAY_BENCH_WORKER_POOL=24 RELAY_BENCH_WORKER_SLOTS=128 \
RELAY_BENCH_RATE=1000 RELAY_BENCH_WARMUP=30 RELAY_BENCH_DURATION=1800 \
RELAY_BENCH_DRAIN=300 make bench
```

Only the sustained diagnostics profile reads the buffer and WAL overrides.
The ranges are 128–2048 MB and 1–16 GB respectively. Defaults remain
512 MB and 4 GB. The fixture records the effective PostgreSQL settings.
On Linux, interval samples include `linux_host` when procfs supplies all
counters. Memory is in KiB. Subtract successive `pgmajfault`, `pswpin`
and `pswpout` readings for major faults and swap pages across the visible
kernel, including unrelated processes in the VM.
