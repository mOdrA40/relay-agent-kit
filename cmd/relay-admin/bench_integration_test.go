//go:build integration

package main

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"runtime/pprof"
	"slices"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"relay.local/relay/internal/auth"
	"relay.local/relay/internal/httpapi"
	"relay.local/relay/internal/store"
	"relay.local/relay/internal/webhook"
	"relay.local/relay/internal/worker"
)

func benchNumber(t *testing.T, name string, fallback, low, high int) int {
	t.Helper()
	raw := os.Getenv(name)
	if raw == "" {
		return fallback
	}
	n, err := strconv.Atoi(raw)
	if err != nil || n < low || n > high {
		t.Fatalf("invalid %s", name)
	}
	return n
}

func benchPoolDelta(before, after *pgxpool.Stat) map[string]any {
	return map[string]any{
		"acquires":                 after.AcquireCount() - before.AcquireCount(),
		"acquire_ms_total":         (after.AcquireDuration() - before.AcquireDuration()).Seconds() * 1000,
		"empty_pool_acquires":      after.EmptyAcquireCount() - before.EmptyAcquireCount(),
		"empty_pool_wait_ms_total": (after.EmptyAcquireWaitTime() - before.EmptyAcquireWaitTime()).Seconds() * 1000,
		"canceled_acquires":        after.CanceledAcquireCount() - before.CanceledAcquireCount(),
	}
}

type benchPGWait struct {
	Role  string
	State string
	Event string
	Count int64
}

func sampleBenchPGWaits(ctx context.Context, db *pgxpool.Pool) ([]benchPGWait, error) {
	rows, err := db.Query(ctx, `SELECT usename, state,
		coalesce(wait_event_type || '/' || wait_event, 'none'), count(*)
		FROM pg_stat_activity
		WHERE datname = current_database()
		AND usename IN ('relay_api', 'relay_worker')
		AND state IN ('active', 'idle in transaction', 'idle in transaction (aborted)')
		GROUP BY 1, 2, 3`)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, pgx.RowToStructByPos[benchPGWait])
}

// Only the network and remote receiver are simulated. The worker still reads
// the fenced snapshot and decrypts the current endpoint key on every attempt.
type benchReceiver struct {
	claim   store.Claim
	receive worker.TransportFunc
	signed  *atomic.Int64
}

func (r benchReceiver) Send(ctx context.Context, url, id string, body, secret []byte) (webhook.Response, error) {
	if webhook.ValidateURL(url) != nil || len(secret) != 32 || id != r.claim.EventID.String() {
		return webhook.Response{}, webhook.ErrDestination
	}
	sig := webhook.BenchmarkSignature(secret, id, time.Now().Unix(), body)
	if len(sig) != 47 || !strings.HasPrefix(sig, "v1,") {
		return webhook.Response{}, webhook.ErrDestination
	}
	r.signed.Add(1)
	return r.receive(ctx, r.claim)
}

func TestK6Benchmark(t *testing.T) {
	if os.Getenv("RELAY_BENCH") != "1" {
		t.Skip("opt-in load benchmark")
	}
	rate := benchNumber(t, "RELAY_BENCH_RATE", 100, 1, 1000)
	duration := benchNumber(t, "RELAY_BENCH_DURATION", 120, 1, 1800)
	split := benchNumber(t, "RELAY_BENCH_SPLIT", 0, 0, 1) == 1
	warmup := benchNumber(t, "RELAY_BENCH_WARMUP", 30, 1, 60)
	fanout := benchNumber(t, "RELAY_BENCH_FANOUT", 1, 1, 5)
	size := benchNumber(t, "RELAY_BENCH_PAYLOAD", 1024, 1024, 65536)
	drain := benchNumber(t, "RELAY_BENCH_DRAIN", 120, 1, 600)
	apiConnections := int32(benchNumber(t, "RELAY_BENCH_API_POOL", 20, 1, 64))
	workerConnections := int32(benchNumber(t, "RELAY_BENCH_WORKER_POOL", 20, 1, 64))
	workerConfig := worker.DefaultConfig()
	workerConfig.Concurrency = benchNumber(t, "RELAY_BENCH_WORKER_SLOTS", workerConfig.Concurrency, 1, 128)
	diagnostics := benchNumber(t, "RELAY_BENCH_DIAGNOSTICS", 0, 0, 1) == 1
	claimProfile := benchNumber(t, "RELAY_BENCH_CLAIM_PROFILE", 0, 0, 1) == 1
	if claimProfile && !diagnostics {
		t.Fatal("claim profiling requires benchmark diagnostics")
	}
	dockerNetwork := os.Getenv("RELAY_BENCH_DOCKER_NETWORK")
	listenPort := benchNumber(t, "RELAY_BENCH_CONTAINER_PORT", 0, 1, 65535)
	if (dockerNetwork == "") != (listenPort == 0) {
		t.Fatal("benchmark Docker network and container port must be set together")
	}
	profile := os.Getenv("RELAY_BENCH_PROFILE")
	if profile == "" {
		profile = "normal"
	}
	if profile != "normal" && profile != "slow" && profile != "fault" {
		t.Fatal("invalid benchmark profile")
	}
	version, err := exec.Command("k6", "version").Output()
	requireOK(t, err)
	if fields := strings.Fields(string(version)); len(fields) < 2 || fields[1] != "v2.4.0" {
		t.Fatal("benchmark requires k6 v2.4.0")
	}
	ctx, cancel := context.WithTimeout(t.Context(), time.Duration(warmup+duration+drain+210)*time.Second)
	defer cancel()
	db, adminURL, apiURL, workerURL, postgresContainer := testBenchDB(t, ctx, diagnostics, dockerNetwork, claimProfile)
	if diagnostics {
		_, err = db.Exec(ctx, "CREATE EXTENSION pg_stat_statements")
		requireOK(t, err)
		if benchNumber(t, "RELAY_BENCH_SUSTAINED_DB", 0, 0, 1) == 1 {
			_, err = db.Exec(ctx, "ALTER ROLE relay_worker SET enable_sort = off; ALTER ROLE relay_worker SET jit = off")
			requireOK(t, err)
		}
	}
	if claimProfile {
		requireOK(t, configureBenchClaimProfile(ctx, db))
	}
	var fsync, synchronous, fullPages string
	requireOK(t, db.QueryRow(ctx, "SELECT current_setting('fsync'), current_setting('synchronous_commit'), current_setting('full_page_writes')").Scan(&fsync, &synchronous, &fullPages))
	if fsync != "on" || synchronous != "on" || fullPages != "on" {
		t.Fatal("benchmark requires durable PostgreSQL settings")
	}
	adminPool, err := store.Open(ctx, adminURL, 5*time.Second, 2)
	requireOK(t, err)
	defer adminPool.Close()
	apiPool, err := store.Open(ctx, apiURL, 5*time.Second, apiConnections)
	requireOK(t, err)
	defer apiPool.Close()
	workerPool, err := store.Open(ctx, workerURL, 5*time.Second, workerConnections)
	requireOK(t, err)
	defer workerPool.Close()
	vault, err := webhook.NewVault(base64.StdEncoding.EncodeToString(randomBytes()), "bench-fixture")
	requireOK(t, err)
	handler := httpapi.New(store.New(apiPool), vault, 5*time.Second)
	queueClock := time.Now()
	var measureStarted atomic.Int64
	observedHandler := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodPost && r.URL.Path == "/v1/events" && strings.HasPrefix(r.Header.Get("Idempotency-Key"), "measure-") {
			if measureStarted.Load() == 0 {
				measureStarted.CompareAndSwap(0, time.Since(queueClock).Nanoseconds())
			}
		}
		handler.ServeHTTP(w, r)
	})
	var api *httptest.Server
	if listenPort == 0 {
		api = httptest.NewServer(observedHandler)
	} else {
		listener, err := net.Listen("tcp4", ":"+strconv.Itoa(listenPort))
		requireOK(t, err)
		api = &httptest.Server{Listener: listener, Config: &http.Server{Handler: observedHandler}}
		api.Start()
	}
	defer api.Close()
	apiAddress := api.URL
	if listenPort != 0 {
		apiAddress = "http://127.0.0.1:" + strconv.Itoa(listenPort)
	}
	f := &eventFixture{ctx: ctx, handler: handler}
	admin := store.New(adminPool)
	// Per-tenant peak remains below 1,000/minute at the offered rate.
	keys := make([]string, max(2, (rate*60+749)/750))
	for i := range keys {
		tenant, err := admin.CreateTenant(ctx, fmt.Sprintf("benchmark tenant %d", i))
		requireOK(t, err)
		key, digest := auth.NewKey()
		_, err = admin.CreateKey(ctx, tenant, digest)
		requireOK(t, err)
		keys[i] = key
		for range fanout {
			f.endpoint(t, key, "bench.created")
		}
	}
	dir, err := filepath.Abs(filepath.Join("..", "..", ".tools", "m7-bench", time.Now().UTC().Format("20060102T150405.000000000")+"-"+profile))
	requireOK(t, err)
	requireOK(t, os.MkdirAll(dir, 0o700))
	keyFile := filepath.Join(t.TempDir(), "keys.json")
	encoded, err := json.Marshal(keys)
	requireOK(t, err)
	requireOK(t, os.WriteFile(keyFile, encoded, 0o600))
	outPath := filepath.Join(dir, "k6.json")
	var pgBefore, pgAfter, pgDrained benchPGSnapshot
	if diagnostics {
		pgBefore, err = snapshotBenchPG(ctx, db)
		requireOK(t, err)
	}
	logger := slog.New(slog.NewTextHandler(io.Discard, nil))
	var mu sync.Mutex
	latencies := make([]float64, 0)
	received := make(map[[16]byte]struct{})
	fake := worker.TransportFunc(func(sendCtx context.Context, c store.Claim) (webhook.Response, error) {
		if profile == "slow" {
			delay := time.NewTimer(500 * time.Millisecond)
			defer delay.Stop()
			select {
			case <-delay.C:
			case <-sendCtx.Done():
				return webhook.Response{}, sendCtx.Err()
			}
		}
		if profile == "fault" && c.Attempt == 1 && c.ID.Bytes[0]%10 == 0 {
			return webhook.Response{Status: 503, RetryAfter: time.Second}, nil
		}
		var wire struct {
			Timestamp time.Time `json:"timestamp"`
		}
		if err := json.Unmarshal(c.Body, &wire); err != nil {
			return webhook.Response{}, err
		}
		mu.Lock()
		received[c.ID.Bytes] = struct{}{}
		latencies = append(latencies, float64(time.Since(wire.Timestamp))/float64(time.Millisecond))
		mu.Unlock()
		return webhook.Response{Status: 204}, nil
	})
	queue := store.New(workerPool)
	var signed atomic.Int64
	transport := worker.TransportFunc(func(sendCtx context.Context, c store.Claim) (webhook.Response, error) {
		receiver := benchReceiver{claim: c, receive: fake, signed: &signed}
		return worker.NewSignedTransport(queue, vault, receiver, workerConfig).Send(sendCtx, c)
	})
	process, err := worker.New(queue, transport, workerConfig, logger)
	requireOK(t, err)
	work, cancelWork := context.WithCancel(ctx)
	done := make(chan error, 1)
	startWorker := make(chan struct{})
	if !split {
		close(startWorker)
	}
	go func() {
		select {
		case <-startWorker:
			done <- process.Run(work)
		case <-work.Done():
			done <- nil
		}
	}()
	stopWorker := sync.OnceFunc(func() { cancelWork(); requireOK(t, <-done) })
	defer stopWorker()
	script, err := filepath.Abs(filepath.Join("..", "..", "bench", "publish.js"))
	requireOK(t, err)
	k6 := exec.CommandContext(ctx, "k6", "run", "--quiet", "--no-usage-report", "--summary-export", outPath, script)
	k6.Env = append(os.Environ(),
		"RELAY_BENCH_KEYS="+keyFile, "RELAY_BENCH_ADDR="+apiAddress,
		"RELAY_BENCH_RATE="+strconv.Itoa(rate), "RELAY_BENCH_DURATION="+strconv.Itoa(duration),
		"RELAY_BENCH_WARMUP="+strconv.Itoa(warmup), "RELAY_BENCH_PAYLOAD="+strconv.Itoa(size),
		"NO_PROXY=127.0.0.1,localhost")
	k6.Stdout = os.Stdout
	k6.Stderr = os.Stderr
	cpu, err := os.Create(filepath.Join(dir, "go-cpu.pprof"))
	requireOK(t, err)
	requireOK(t, pprof.StartCPUProfile(cpu))
	loadStarted := time.Now()
	peak := make(chan [3]int64, 1)
	sampleCtx, stopSample := context.WithCancel(ctx)
	defer stopSample()
	var claimWaitDone chan benchClaimWaitProfile
	if claimProfile {
		claimWaitDone = make(chan benchClaimWaitProfile, 1)
		go func() { claimWaitDone <- sampleBenchClaimWaits(sampleCtx, db, queueClock) }()
	}
	pgWaits := make(map[string]int64)
	var pgSamples, pgSampleErrors int
	var queueSamples []benchQueueSample
	var intervalSamples []benchIntervalSample
	var queueSampleErrors int
	var intervalSampleErrors int
	go func() {
		var maxSample [3]int64
		ticker := time.NewTicker(5 * time.Second)
		defer ticker.Stop()
		defer func() { peak <- maxSample }()
		for {
			select {
			case <-sampleCtx.Done():
				return
			case <-ticker.C:
				var connections, queueDepth, oldestMS int64
				sampledAt := time.Since(queueClock)
				if err := db.QueryRow(sampleCtx, `SELECT
				  (SELECT count(*) FROM pg_stat_activity WHERE datname=current_database()),
				  count(*), coalesce(extract(epoch FROM statement_timestamp()-min(created_at))*1000,0)::bigint
				  FROM deliveries WHERE state IN ('pending','retry_wait','in_flight')`).Scan(&connections, &queueDepth, &oldestMS); err == nil {
					maxSample[0] = max(maxSample[0], connections)
					maxSample[1] = max(maxSample[1], queueDepth)
					queueSamples = append(queueSamples, benchQueueSample{ElapsedMS: sampledAt.Milliseconds(), Active: queueDepth, OldestMS: oldestMS})
				} else if sampleCtx.Err() == nil {
					queueSampleErrors++
				}
				var ms runtime.MemStats
				runtime.ReadMemStats(&ms)
				maxSample[2] = max(maxSample[2], int64(ms.HeapAlloc))
				if diagnostics {
					mu.Lock()
					receiverSuccesses := len(latencies)
					mu.Unlock()
					interval, err := sampleBenchInterval(sampleCtx, db, workerPool, sampledAt)
					if err == nil {
						interval.ReceiverSuccesses = receiverSuccesses
						intervalSamples = append(intervalSamples, interval)
					} else if sampleCtx.Err() == nil {
						intervalSampleErrors++
					}
					waits, err := sampleBenchPGWaits(sampleCtx, db)
					if err != nil {
						if sampleCtx.Err() == nil {
							pgSampleErrors++
						}
						continue
					}
					pgSamples++
					for _, wait := range waits {
						pgWaits[wait.Role+"/"+wait.State+"/"+wait.Event] += wait.Count
					}
				}
			}
		}
	}()
	apiBefore, workerBefore := apiPool.Stat(), workerPool.Stat()
	runErr := k6.Run()
	claimLoadEnd := time.Since(queueClock).Milliseconds()
	apiAfter, workerAfter := apiPool.Stat(), workerPool.Stat()
	stopSample()
	sampledPeak := <-peak
	pprof.StopCPUProfile()
	requireOK(t, cpu.Close())
	requireOK(t, runErr)
	if diagnostics {
		pgAfter, err = snapshotBenchPG(ctx, db)
		requireOK(t, err)
	}
	drainStarted := time.Now()
	if split {
		close(startWorker)
	}
	deadline := drainStarted.Add(time.Duration(drain) * time.Second)
	for {
		var active bool
		requireOK(t, db.QueryRow(ctx, `SELECT EXISTS (
			SELECT FROM deliveries WHERE state IN ('pending','retry_wait','in_flight')
		)`).Scan(&active))
		if !active || time.Now().After(deadline) {
			break
		}
		select {
		case <-ctx.Done():
			t.Fatal("benchmark context ended")
		case <-time.After(500 * time.Millisecond):
		}
	}
	drainSeconds := time.Since(drainStarted).Seconds()
	// Finish already claimed work before taking the receiver and SQL counts.
	stopWorker()
	// Count history just once. A large fixture can take longer to scan than
	// the normal per-statement timeout. Only this read-only transaction gets it.
	var total, want, succeeded, dead, remaining, attempts, retries int
	requireOK(t, pgx.BeginTxFunc(ctx, db, pgx.TxOptions{AccessMode: pgx.ReadOnly}, func(tx pgx.Tx) error {
		if _, err := tx.Exec(ctx, "SET LOCAL statement_timeout = '120s'"); err != nil {
			return err
		}
		return tx.QueryRow(ctx, `SELECT e.events, e.expected, d.succeeded, d.dead, d.remaining,
			a.attempts, a.retries
			FROM (SELECT count(*) AS events, coalesce(sum(initial_delivery_count),0) AS expected FROM events) e
			CROSS JOIN (SELECT count(*) AS attempts, count(*) FILTER (WHERE attempt_no > 1) AS retries FROM delivery_attempts) a
			CROSS JOIN (SELECT count(*) FILTER(WHERE state='succeeded') AS succeeded,
				count(*) FILTER(WHERE state='dead') AS dead,
				count(*) FILTER(WHERE state NOT IN ('dead','succeeded','cancelled')) AS remaining
				FROM deliveries) d`).Scan(&total, &want, &succeeded, &dead, &remaining, &attempts, &retries)
	}))
	if diagnostics {
		pgDrained, err = snapshotBenchPG(ctx, db)
		requireOK(t, err)
	}
	mu.Lock()
	samples := slices.Clone(latencies)
	mu.Unlock()
	slices.Sort(samples)
	var percentiles []float64
	if len(samples) > 0 {
		for _, p := range []int{50, 95, 99} {
			percentiles = append(percentiles, samples[(len(samples)*p-1)/100])
		}
	}
	raw, err := os.ReadFile(outPath)
	requireOK(t, err)
	var summary struct {
		Metrics map[string]struct {
			Count int     `json:"count,omitempty"`
			P50   float64 `json:"p(50),omitempty"`
			P95   float64 `json:"p(95),omitempty"`
			P99   float64 `json:"p(99),omitempty"`
		}
	}
	requireOK(t, json.Unmarshal(raw, &summary))
	accepted := summary.Metrics["relay_accepted"].Count
	measured := summary.Metrics["relay_measured_accepted"].Count
	result := map[string]any{
		"rate": rate, "seconds": duration, "warmup_seconds": warmup, "profile": profile, "payload_bytes": size, "fanout": fanout,
		"tenants": len(keys), "k6": strings.TrimSpace(string(version)), "go": runtime.Version(), "host_cpus": runtime.NumCPU(),
		"goos": runtime.GOOS, "goarch": runtime.GOARCH, "gomaxprocs": runtime.GOMAXPROCS(0),
		"accepted": accepted, "accepted_per_second": float64(measured) / float64(duration), "events": total, "expected_deliveries": want, "pg": "18.7",
		"succeeded": succeeded, "dead": dead, "pending": remaining, "attempts": attempts, "drain_seconds": drainSeconds,
		"receiver_e2e_ms_p50_p95_p99": percentiles, "api_pool": apiConnections, "worker_pool": workerConnections,
		"worker_slots": workerConfig.Concurrency,
	}
	if commit, err := exec.Command("git", "rev-parse", "HEAD").Output(); err == nil {
		result["base_commit"] = strings.TrimSpace(string(commit))
	}
	var memory runtime.MemStats
	runtime.ReadMemStats(&memory)
	result["signed_attempts"] = signed.Load()
	result["retry_attempts"] = retries
	result["duplicate_receipts"] = len(samples) - len(received)
	result["go_heap_bytes_after_drain"] = memory.HeapAlloc
	result["receiver_success_samples"] = len(samples)
	result["delivery_per_second_including_warmup_and_drain"] = float64(succeeded) / time.Since(loadStarted).Seconds()
	result["sampled_peak_pg_connections"] = sampledPeak[0]
	result["sampled_peak_active_deliveries"] = sampledPeak[1]
	result["queue_sampling"] = summarizeBenchQueue(queueSamples, time.Duration(measureStarted.Load()), time.Duration(duration)*time.Second, queueSampleErrors)
	result["sampled_peak_go_heap_bytes"] = sampledPeak[2]
	result["accepted_latency_ms"] = summary.Metrics["relay_publish_ms"]
	result["measured_429"] = summary.Metrics["relay_measured_limited"].Count
	result["measured_other_errors"] = summary.Metrics["relay_measured_errors"].Count
	result["dropped_iterations"] = summary.Metrics["dropped_iterations"].Count
	result["measured_dropped_iterations"] = summary.Metrics["dropped_iterations{scenario:measure}"].Count
	if diagnostics {
		details := map[string]any{
			"api_pool":                 benchPoolDelta(apiBefore, apiAfter),
			"worker_pool":              benchPoolDelta(workerBefore, workerAfter),
			"pg_samples":               pgSamples,
			"pg_sample_errors":         pgSampleErrors,
			"pg_backend_sample_counts": pgWaits,
			"pg_load":                  benchPGDelta(pgBefore, pgAfter),
			"pg_load_and_drain":        benchPGDelta(pgBefore, pgDrained),
			"interval_samples":         intervalSamples,
			"interval_sample_errors":   intervalSampleErrors,
		}
		if split {
			details["pg_worker_only"] = benchPGDelta(pgAfter, pgDrained)
		}
		if dockerNetwork == "" {
			details["k6_process_cpu_seconds"] = (k6.ProcessState.UserTime() + k6.ProcessState.SystemTime()).Seconds()
		}
		result["diagnostics"] = details
	}
	result["fsync"] = fsync
	result["split_phases"] = split
	var settings map[string]string
	requireOK(t, db.QueryRow(ctx, `SELECT jsonb_object_agg(name, current_setting(name))
		FROM pg_settings WHERE name IN ('shared_buffers','max_wal_size','checkpoint_timeout','wal_compression',
			'wal_init_zero','wal_sync_method','commit_delay','commit_siblings')`).Scan(&settings))
	result["pg_settings"] = settings
	result["synchronous_commit"] = synchronous
	result["full_page_writes"] = fullPages
	if claimProfile {
		profile, err := readBenchClaimProfile(ctx, postgresContainer, queueClock)
		requireOK(t, err)
		artifact, err := json.Marshal(struct {
			LoadEndMS int64                 `json:"load_end_ms"`
			Logged    benchClaimProfile     `json:"logged"`
			Waits     benchClaimWaitProfile `json:"wait_samples"`
		}{claimLoadEnd, profile, <-claimWaitDone})
		requireOK(t, err)
		requireOK(t, os.WriteFile(filepath.Join(dir, "claim-profile.json"), artifact, 0o600))
	}
	report, err := json.MarshalIndent(result, "", "  ")
	requireOK(t, err)
	requireOK(t, os.WriteFile(filepath.Join(dir, "reconciliation.json"), report, 0o600))
	t.Logf("results: %s", dir)
	t.Logf("%s", report)
	if signed.Load() == 0 || int64(len(samples)) > signed.Load() || succeeded > len(received) ||
		total < accepted || want != total*fanout || succeeded+dead+remaining != want {
		t.Fatal("database reconciliation failed")
	}
	if total == 0 {
		t.Fatal("benchmark committed no events")
	}
}
