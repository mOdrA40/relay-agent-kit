//go:build integration

package main

import (
	"context"
	"slices"
	"testing"
	"time"

	"relay.local/relay/internal/store"
)

func TestWorkerFinalizeSuccesses(t *testing.T) {
	f := newEventFixture(t)
	f.endpoint(t, f.ka, "order.created")
	f.endpoint(t, f.kb, "order.created")
	publishWorkerEvent(t, f, f.ka, "batch-a")
	a := claimOne(t, f)
	publishWorkerEvent(t, f, f.kb, "batch-b")
	b := claimOne(t, f)

	mismatch := b
	mismatch.Attempt++
	oversized := make([]store.Claim, 65)
	statuses := make([]int32, len(oversized))
	for i := range oversized {
		oversized[i] = a
		oversized[i].ID.Bytes[0] = byte(i)
		statuses[i] = 204
	}
	for _, tc := range []struct {
		name     string
		claims   []store.Claim
		statuses []int32
	}{
		{"empty", nil, nil},
		{"too many", oversized, statuses},
		{"length mismatch", []store.Claim{a, b}, []int32{204}},
		{"duplicate", []store.Claim{a, a}, []int32{201, 202}},
		{"invalid status", []store.Claim{a, b}, []int32{204, 300}},
		{"missing matching attempt", []store.Claim{a, mismatch}, []int32{204, 200}},
	} {
		if applied, err := f.worker.FinalizeSuccesses(f.ctx, tc.claims, tc.statuses); err == nil || slices.Contains(applied, true) {
			t.Fatalf("%s: applied = %v, err = %v", tc.name, applied, err)
		}
		assertReserved(t, f, a)
		assertReserved(t, f, b)
	}

	publishWorkerEvent(t, f, f.ka, "wrong-token")
	c := claimOne(t, f)
	stale := c
	stale.Token = a.Token
	publishWorkerEvent(t, f, f.kb, "wrong-tenant")
	d := claimOne(t, f)
	foreign := d
	foreign.TenantID = a.TenantID
	applied, err := f.worker.FinalizeSuccesses(f.ctx, []store.Claim{b, stale, a, foreign}, []int32{201, 202, 204, 200})
	requireOK(t, err)
	if !slices.Equal(applied, []bool{true, false, true, false}) {
		t.Fatalf("batch results out of input order or incorrect fences: %v", applied)
	}
	assertReserved(t, f, c)
	assertReserved(t, f, d)
	for i, claim := range []store.Claim{b, a} {
		var status int32
		requireOK(t, f.db.QueryRow(f.ctx, `
			SELECT a.http_status FROM deliveries d JOIN delivery_attempts a
			  ON d.tenant_id=a.tenant_id AND d.id=a.delivery_id
			WHERE d.tenant_id=$1 AND d.id=$2 AND d.state='succeeded'
			  AND d.lease_token IS NULL AND d.lease_expires_at IS NULL
			  AND a.lease_token=$3 AND a.attempt_no=$4 AND a.outcome='success'
			  AND a.finished_at=d.terminal_at AND a.duration_ms>=0`,
			claim.TenantID, claim.ID, claim.Token, claim.Attempt).Scan(&status))
		if status != []int32{201, 204}[i] {
			t.Fatalf("wrong HTTP status for position %d: %d", i, status)
		}
	}

	// Two workers race to record the same results in opposite order.
	type result struct {
		applied []bool
		err     error
	}
	start := make(chan struct{})
	done := make(chan result, 2)
	for _, claims := range [][]store.Claim{{c, d}, {d, c}} {
		go func() {
			<-start
			applied, err := f.worker.FinalizeSuccesses(f.ctx, claims, []int32{200, 200})
			done <- result{applied, err}
		}()
	}
	close(start)
	winners := 0
	for range 2 {
		r := <-done
		requireOK(t, r.err)
		if len(r.applied) != 2 || r.applied[0] != r.applied[1] {
			t.Fatalf("overlapping batches produced partial result: %v", r.applied)
		}
		if r.applied[0] {
			winners++
		}
	}
	if winners != 1 {
		t.Fatalf("successful batches = %d, want 1", winners)
	}
}

func TestWorkerFinalizeSuccessesRechecksLeaseAfterLock(t *testing.T) {
	f := newEventFixture(t)
	f.endpoint(t, f.ka, "order.created")
	publishWorkerEvent(t, f, f.ka, "expire-during-lock")
	c := claimOne(t, f)
	tx, err := f.db.Begin(f.ctx)
	requireOK(t, err)
	defer func() { _ = tx.Rollback(f.ctx) }()
	_, err = tx.Exec(f.ctx, "SELECT id FROM deliveries WHERE tenant_id=$1 AND id=$2 FOR UPDATE", c.TenantID, c.ID)
	requireOK(t, err)

	ctx, cancel := context.WithTimeout(f.ctx, 4*time.Second)
	defer cancel()
	done := make(chan error, 1)
	var applied []bool
	go func() {
		var err error
		applied, err = f.worker.FinalizeSuccesses(ctx, []store.Claim{c}, []int32{204})
		done <- err
	}()
	tick := time.NewTicker(10 * time.Millisecond)
	defer tick.Stop()
	waiting := false
	for !waiting {
		select {
		case <-ctx.Done():
			t.Fatal("worker did not wait on the locked delivery")
		case err := <-done:
			t.Fatalf("finalization returned before unlocking: %v", err)
		case <-tick.C:
			requireOK(t, tx.QueryRow(ctx, `SELECT EXISTS (
				SELECT FROM pg_stat_activity WHERE datname=current_database()
				AND usename='relay_worker' AND pg_backend_pid()=ANY(pg_blocking_pids(pid)))`).Scan(&waiting))
		}
	}
	// The deadline falls after the worker began its statement but before it acquires the lock.
	_, err = tx.Exec(ctx, `UPDATE deliveries SET lease_expires_at=clock_timestamp()
		WHERE tenant_id=$1 AND id=$2 AND lease_token=$3`, c.TenantID, c.ID, c.Token)
	requireOK(t, err)
	requireOK(t, tx.Commit(ctx))
	requireOK(t, <-done)
	if !slices.Equal(applied, []bool{false}) {
		t.Fatalf("expired lease finalized after lock wait: %v", applied)
	}
	assertDeliveryStatus(t, f, f.a, c.EventID.String(), "in_flight", 1)
	var outcome string
	requireOK(t, f.db.QueryRow(ctx, `SELECT outcome FROM delivery_attempts
		WHERE tenant_id=$1 AND delivery_id=$2 AND lease_token=$3`, c.TenantID, c.ID, c.Token).Scan(&outcome))
	if outcome != "started" {
		t.Fatalf("expired worker changed attempt outcome to %s", outcome)
	}
}
