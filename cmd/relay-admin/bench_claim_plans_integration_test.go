//go:build integration

package main

import (
	"bufio"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"regexp"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"
	tc "github.com/testcontainers/testcontainers-go"

	"relay.local/relay/internal/store"
)

type benchClaimPlanNode struct {
	NodeType         string               `json:"Node Type"`
	Relation         string               `json:"Relation Name,omitempty"`
	Index            string               `json:"Index Name,omitempty"`
	CTE              string               `json:"CTE Name,omitempty"`
	Subplan          string               `json:"Subplan Name,omitempty"`
	PlanRows         float64              `json:"Plan Rows"`
	ActualRows       float64              `json:"Actual Rows"`
	ActualLoops      float64              `json:"Actual Loops"`
	RowsFiltered     float64              `json:"Rows Removed by Filter,omitempty"`
	RowsJoinFiltered float64              `json:"Rows Removed by Join Filter,omitempty"`
	RowsRechecked    float64              `json:"Rows Removed by Index Recheck,omitempty"`
	IndexSearches    int64                `json:"Index Searches,omitempty"`
	SharedHit        int64                `json:"Shared Hit Blocks,omitempty"`
	SharedRead       int64                `json:"Shared Read Blocks,omitempty"`
	TempRead         int64                `json:"Temp Read Blocks,omitempty"`
	TempWritten      int64                `json:"Temp Written Blocks,omitempty"`
	Plans            []benchClaimPlanNode `json:"Plans,omitempty"`
}

type benchClaimPlanSample struct {
	ElapsedMS   int64              `json:"elapsed_ms"`
	ExecutionMS float64            `json:"execution_ms"`
	Plan        benchClaimPlanNode `json:"plan"`
}

type benchClaimLockWait struct {
	ElapsedMS int64   `json:"elapsed_ms"`
	WaitMS    float64 `json:"wait_ms"`
	Mode      string  `json:"mode"`
}

type benchClaimProfile struct {
	PlanSampleRate float64                `json:"plan_sample_rate"`
	LockMinLogMS   int                    `json:"lock_min_log_ms"`
	Plans          []benchClaimPlanSample `json:"plans"`
	LockWaits      []benchClaimLockWait   `json:"claim_acquired_lock_waits"`
}

func configureBenchClaimProfile(ctx context.Context, db *pgxpool.Pool) error {
	// Profile the fixture's actual worker sessions without changing query
	// behavior or logging parameters from other roles.
	_, err := db.Exec(ctx, `
		ALTER ROLE relay_worker SET session_preload_libraries = 'auto_explain';
		ALTER ROLE relay_worker SET auto_explain.log_min_duration = '0ms';
		ALTER ROLE relay_worker SET auto_explain.log_analyze = 'on';
		ALTER ROLE relay_worker SET auto_explain.log_buffers = 'on';
		ALTER ROLE relay_worker SET auto_explain.log_timing = 'off';
		ALTER ROLE relay_worker SET auto_explain.log_format = 'json';
		ALTER ROLE relay_worker SET auto_explain.log_parameter_max_length = '0';
		ALTER ROLE relay_worker SET auto_explain.sample_rate = '0.01';
		ALTER ROLE relay_worker SET log_parameter_max_length = '0';
		ALTER ROLE relay_worker SET log_lock_waits = 'on';
		ALTER ROLE relay_worker SET deadlock_timeout = '20ms';
		ALTER ROLE relay_worker SET log_min_error_statement = 'log';
	`)
	return err
}

func readBenchClaimProfile(ctx context.Context, pg tc.Container, clock time.Time) (benchClaimProfile, error) {
	logs, err := pg.Logs(ctx)
	if err != nil {
		return benchClaimProfile{}, err
	}
	defer func() { _ = logs.Close() }()
	return parseBenchClaimProfile(logs, clock)
}

var (
	benchPGLogPrefix = regexp.MustCompile(`^(\d{4}-\d{2}-\d{2} \d{2}:\d{2}:\d{2}\.\d{3} UTC) \[(\d+)\] ([A-Z]+):\s*(.*)$`)
	benchPlanLog     = regexp.MustCompile(`^duration: ([0-9.]+) ms\s+plan:$`)
	benchAcquiredLog = regexp.MustCompile(`^process \d+ acquired ([A-Za-z]+Lock) on .+ after ([0-9.]+) ms(?: at character \d+)?$`)
)

func isBenchClaimSQL(sql string) bool {
	sql = strings.TrimSpace(sql)
	if strings.HasPrefix(sql, "execute ") {
		_, sql, _ = strings.Cut(sql, ": ")
	}
	for strings.HasPrefix(sql, "--") {
		_, sql, _ = strings.Cut(sql, "\n")
		sql = strings.TrimSpace(sql)
	}
	return strings.HasPrefix(sql, "WITH due AS MATERIALIZED (")
}

func parseBenchClaimProfile(logs io.Reader, clock time.Time) (benchClaimProfile, error) {
	report := benchClaimProfile{PlanSampleRate: 0.01, LockMinLogMS: 20, Plans: []benchClaimPlanSample{}, LockWaits: []benchClaimLockWait{}}
	scanner := bufio.NewScanner(logs)
	scanner.Buffer(make([]byte, 64*1024), 1024*1024)
	pending := map[string]benchClaimLockWait{}
	var currentPlan *benchClaimPlanSample
	var body strings.Builder
	finishPlan := func() error {
		if currentPlan == nil {
			return nil
		}
		var record struct {
			Query string             `json:"Query Text"`
			Plan  benchClaimPlanNode `json:"Plan"`
		}
		data := strings.TrimSpace(body.String())
		decoder := json.NewDecoder(strings.NewReader(data))
		if strings.HasPrefix(data, "[") {
			if _, err := decoder.Token(); err != nil {
				return fmt.Errorf("decode sampled claim plan array: %w", err)
			}
		}
		if err := decoder.Decode(&record); err != nil {
			return fmt.Errorf("decode sampled worker plan: %w", err)
		}
		if isBenchClaimSQL(record.Query) {
			currentPlan.Plan = record.Plan
			report.Plans = append(report.Plans, *currentPlan)
		}
		body.Reset()
		currentPlan = nil
		return nil
	}
	for scanner.Scan() {
		line := scanner.Text()
		match := benchPGLogPrefix.FindStringSubmatch(line)
		if match == nil {
			if currentPlan != nil {
				body.WriteString(line)
				body.WriteByte('\n')
			}
			continue
		}
		if err := finishPlan(); err != nil {
			return report, err
		}
		stamp, err := time.Parse("2006-01-02 15:04:05.000 MST", match[1])
		if err != nil {
			return report, fmt.Errorf("parse worker profile timestamp: %w", err)
		}
		pid, level, message := match[2], match[3], match[4]
		elapsed := stamp.Sub(clock).Milliseconds()
		switch level {
		case "LOG":
			delete(pending, pid)
			if m := benchPlanLog.FindStringSubmatch(message); m != nil {
				ms, err := strconv.ParseFloat(m[1], 64)
				if err != nil {
					return report, fmt.Errorf("parse plan duration: %w", err)
				}
				currentPlan = &benchClaimPlanSample{ElapsedMS: elapsed, ExecutionMS: ms}
			} else if m := benchAcquiredLog.FindStringSubmatch(message); m != nil {
				ms, err := strconv.ParseFloat(m[2], 64)
				if err != nil {
					return report, fmt.Errorf("parse lock wait duration: %w", err)
				}
				pending[pid] = benchClaimLockWait{ElapsedMS: elapsed, WaitMS: ms, Mode: m[1]}
			}
		case "STATEMENT":
			if lock, ok := pending[pid]; ok {
				// sqlc puts its name comment on the first statement line.
				if message == "-- name: ClaimDueDeliveries :many" ||
					strings.HasSuffix(message, ": -- name: ClaimDueDeliveries :many") ||
					isBenchClaimSQL(message) {
					report.LockWaits = append(report.LockWaits, lock)
				}
				delete(pending, pid)
			}
		}
	}
	if err := scanner.Err(); err != nil {
		return report, fmt.Errorf("read PostgreSQL profile logs: %w", err)
	}
	if err := finishPlan(); err != nil {
		return report, err
	}
	return report, nil
}

func TestBenchClaimProfileLogParser(t *testing.T) {
	logs := `2026-12-19 12:00:00.021 UTC [58] LOG:  duration: 1.509 ms  plan:
	{"Query Text":"-- name: ClaimDueDeliveries :many\nWITH due AS MATERIALIZED ( SELECT $1 )",
	 "Plan":{"Node Type":"Nested Loop","Actual Rows":2,"Plans":[{"Node Type":"Index Scan","Relation Name":"deliveries","Index Name":"deliveries_due","Plan Rows":8,"Actual Rows":4,"Actual Loops":2,"Rows Removed by Filter":3,"Shared Hit Blocks":10}]}}
2026-12-19 12:00:00.024 UTC [58] LOG:  duration: 2.609 ms  plan:
	{"Query Text":"SELECT 123", "Plan":{"Node Type":"Result","Actual Rows":1}}
2026-12-19 12:00:00.030 UTC [59] LOG:  process 59 acquired ShareLock on transaction 101 after 25.125 ms at character 130
2026-12-19 12:00:00.030 UTC [60] LOG:  process 60 acquired ShareLock on transaction 100 after 24.420 ms
2026-12-19 12:00:00.030 UTC [60] STATEMENT:  SELECT 999
2026-12-19 12:00:00.030 UTC [59] STATEMENT:  -- name: ClaimDueDeliveries :many
	WITH due AS MATERIALIZED (
`
	clock := time.Date(2026, 12, 19, 12, 0, 0, 0, time.UTC)
	report, err := parseBenchClaimProfile(strings.NewReader(logs), clock)
	if err != nil {
		t.Fatal(err)
	}
	if len(report.Plans) != 1 || len(report.LockWaits) != 1 {
		t.Fatalf("wrong claim counts %+v", report)
	}
	claim, lock := report.Plans[0], report.LockWaits[0]
	if claim.ElapsedMS != 21 || claim.ExecutionMS != 1.509 || lock.ElapsedMS != 30 || lock.WaitMS != 25.125 || lock.Mode != "ShareLock" {
		t.Fatalf("wrong profile values %+v %+v", claim, lock)
	}
	node := claim.Plan.Plans[0]
	if node.Relation != "deliveries" || node.Index != "deliveries_due" || node.ActualLoops != 2 || node.ActualRows != 4 || node.RowsFiltered != 3 {
		t.Fatalf("wrong scan values %+v", node)
	}
}

func TestBenchClaimProfileRecordsCompletedLockWait(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), 45*time.Second)
	defer cancel()
	db, _, _, workerURL, postgresContainer := testBenchDB(t, ctx, false, "", true)
	requireOK(t, configureBenchClaimProfile(ctx, db))
	workerPool, err := store.Open(ctx, workerURL, 5*time.Second, 1)
	requireOK(t, err)
	defer workerPool.Close()

	tx, err := db.Begin(ctx)
	requireOK(t, err)
	defer func() { _ = tx.Rollback(ctx) }()
	_, err = tx.Exec(ctx, "LOCK TABLE deliveries IN ACCESS EXCLUSIVE MODE")
	requireOK(t, err)

	started := time.Now()
	result := make(chan error, 1)
	go func() {
		_, err := store.New(workerPool).Claim(ctx, 1, 30*time.Second)
		result <- err
	}()
	ticker := time.NewTicker(10 * time.Millisecond)
	defer ticker.Stop()
	found := false
	for !found {
		select {
		case err := <-result:
			t.Fatalf("claim returned before the lock was released: %v", err)
		case <-ctx.Done():
			t.Fatal("claim lock wait was not observed")
		case <-ticker.C:
			observed, err := readBenchClaimWaits(ctx, db)
			requireOK(t, err)
			for _, wait := range observed {
				if wait.Kind == "Lock" && wait.WaitedMS >= 40 {
					found = true
				}
			}
		}
	}
	requireOK(t, tx.Commit(ctx))
	select {
	case err := <-result:
		requireOK(t, err)
	case <-ctx.Done():
		t.Fatal("claim did not finish after release")
	}
	report, err := readBenchClaimProfile(ctx, postgresContainer, started)
	requireOK(t, err)
	if len(report.LockWaits) == 0 || report.LockWaits[0].WaitMS < 20 {
		t.Fatalf("completed claim lock wait was not logged: %+v", report.LockWaits)
	}
	t.Logf("sampled completed heavyweight wait %.3f ms", report.LockWaits[0].WaitMS)
}
