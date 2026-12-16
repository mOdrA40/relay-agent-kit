//go:build integration

package main

import (
	"bytes"
	"fmt"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgtype"

	"relay.local/relay/internal/store"
)

const workerTestLease = 30 * time.Second

func claimOne(t *testing.T, f *eventFixture) store.Claim {
	t.Helper()
	claims, err := f.worker.Claim(f.ctx, 1, workerTestLease)
	requireOK(t, err)
	if len(claims) != 1 {
		t.Fatalf("claim count = %d, want 1", len(claims))
	}
	return claims[0]
}

func publishWorkerEvent(t *testing.T, f *eventFixture, token, key string) string {
	t.Helper()
	return accepted(t, f.request(token, "POST", "/v1/events", key, publishBody), 1).ID
}

func deliveryStatus(t *testing.T, f *eventFixture, tenant, eventID string) (string, int32) {
	t.Helper()
	var state string
	var count int32
	requireOK(t, f.db.QueryRow(f.ctx,
		"SELECT state, attempt_count FROM deliveries WHERE tenant_id=$1 AND event_id=$2",
		tenant, eventID).Scan(&state, &count))
	return state, count
}

func assertDeliveryStatus(t *testing.T, f *eventFixture, tenant, eventID, want string, attempts int32) {
	t.Helper()
	state, count := deliveryStatus(t, f, tenant, eventID)
	if state != want || count != attempts {
		t.Fatalf("delivery status = (%s, %d), want (%s, %d)", state, count, want, attempts)
	}
}

func assertReserved(t *testing.T, f *eventFixture, claim store.Claim) {
	t.Helper()
	// f.db is a different pool and role, so an uncommitted reservation is invisible.
	var reserved bool
	requireOK(t, f.db.QueryRow(f.ctx, `
		SELECT EXISTS (
			SELECT FROM deliveries d JOIN delivery_attempts a
			ON a.tenant_id=d.tenant_id AND a.delivery_id=d.id
			WHERE d.tenant_id=$1 AND d.id=$2 AND d.event_id=$3 AND d.endpoint_id=$4
			  AND d.state='in_flight' AND d.lease_token=$5 AND a.lease_token=$5
			  AND d.lease_expires_at>clock_timestamp() AND a.outcome='started'
			  AND a.finished_at IS NULL AND a.attempt_no=$6 AND d.attempt_count=$6
		)`, claim.TenantID, claim.ID, claim.EventID, claim.EndpointID, claim.Token, claim.Attempt).Scan(&reserved))
	if !reserved {
		t.Fatal("claim returned before the matching delivery lease and attempt were committed")
	}
}

func TestWorkerConcurrentClaims(t *testing.T) {
	f := newEventFixture(t)
	f.endpoint(t, f.ka, "order.created")
	f.endpoint(t, f.kb, "order.created")

	const workers = 10
	owners := make(map[string]string, workers+1)
	for i := range workers + 1 {
		token, tenant := f.ka, f.a
		if i%2 != 0 {
			token, tenant = f.kb, f.b
		}
		owners[publishWorkerEvent(t, f, token, fmt.Sprintf("parallel-%d", i))] = tenant
	}

	// Leave the earliest row locked to distinguish SKIP LOCKED from waiting on
	// the first row. Roll it back after all ten claims finish.
	blocker, err := f.db.Begin(f.ctx)
	requireOK(t, err)
	defer func() { _ = blocker.Rollback(f.ctx) }()
	var locked pgtype.UUID
	requireOK(t, blocker.QueryRow(f.ctx, `
		SELECT id FROM deliveries WHERE state='pending'
		ORDER BY next_attempt_at,id LIMIT 1 FOR UPDATE`).Scan(&locked))

	type result struct {
		claims []store.Claim
		err    error
	}
	start := make(chan struct{})
	results := make(chan result, workers)
	for range workers {
		go func() {
			<-start
			claims, err := f.worker.Claim(f.ctx, 1, workerTestLease)
			results <- result{claims, err}
		}()
	}
	close(start)
	seenIDs := make(map[pgtype.UUID]bool, workers)
	seenTokens := make(map[pgtype.UUID]bool, workers)
	for range workers {
		res := <-results
		requireOK(t, res.err)
		if len(res.claims) != 1 {
			t.Fatalf("worker claimed %d rows, want 1", len(res.claims))
		}
		c := res.claims[0]
		if c.ID == locked || seenIDs[c.ID] || seenTokens[c.Token] || !c.Token.Valid {
			t.Fatal("claim overlaps another worker or the explicitly locked row")
		}
		if owners[c.EventID.String()] != c.TenantID.String() || c.Attempt != 1 || len(c.Body) == 0 {
			t.Fatal("claim event and tenant scope or initial attempt is incorrect")
		}
		seenIDs[c.ID], seenTokens[c.Token] = true, true
		assertReserved(t, f, c)
	}

	requireOK(t, blocker.Rollback(f.ctx))
	if c := claimOne(t, f); c.ID != locked {
		t.Fatal("the row skipped while locked was not claimable after rollback")
	}
	rows, err := f.worker.Claim(f.ctx, 1, workerTestLease)
	requireOK(t, err)
	if len(rows) != 0 {
		t.Fatal("worker claimed a delivery with an active lease")
	}
}

func TestWorkerClaimCommitFailure(t *testing.T) {
	f := newEventFixture(t)
	f.endpoint(t, f.ka, "order.created")
	eventID := publishWorkerEvent(t, f, f.ka, "rollback-claim")
	_, err := f.db.Exec(f.ctx, `
		CREATE FUNCTION fail_reservation() RETURNS trigger LANGUAGE plpgsql AS $$
		BEGIN RAISE EXCEPTION 'injected reservation commit failure'; END; $$;
		CREATE CONSTRAINT TRIGGER fail_reservation AFTER INSERT ON delivery_attempts
		DEFERRABLE INITIALLY DEFERRED FOR EACH ROW EXECUTE FUNCTION fail_reservation();`)
	requireOK(t, err)

	claims, err := f.worker.Claim(f.ctx, 1, workerTestLease)
	if err == nil || len(claims) != 0 {
		t.Fatal("claim must return no jobs when reservation fails at commit")
	}
	assertDeliveryStatus(t, f, f.a, eventID, "pending", 0)
	var attempts int
	requireOK(t, f.db.QueryRow(f.ctx, "SELECT count(*) FROM delivery_attempts").Scan(&attempts))
	if attempts != 0 {
		t.Fatal("claim commit failure left an attempt")
	}
	_, err = f.db.Exec(f.ctx, "ALTER TABLE delivery_attempts DISABLE TRIGGER fail_reservation")
	requireOK(t, err)
	assertReserved(t, f, claimOne(t, f))
}

func TestWorkerRecoversExpiredClaims(t *testing.T) {
	f := newEventFixture(t)
	f.endpoint(t, f.ka, "order.created")
	eventID := publishWorkerEvent(t, f, f.ka, "recover-claim")
	_, err := f.db.Exec(f.ctx, "UPDATE deliveries SET max_attempts=3 WHERE tenant_id=$1 AND event_id=$2", f.a, eventID)
	requireOK(t, err)

	expire := func(c store.Claim) {
		t.Helper()
		tag, err := f.db.Exec(f.ctx, `
			UPDATE deliveries SET lease_expires_at=clock_timestamp()-interval '1 second'
			WHERE tenant_id=$1 AND id=$2 AND lease_token=$3`, c.TenantID, c.ID, c.Token)
		requireOK(t, err)
		if tag.RowsAffected() != 1 {
			t.Fatal("test did not expire the intended lease")
		}
	}
	recoverClaim := func(c store.Claim, state string) {
		t.Helper()
		n, err := f.worker.Reap(f.ctx, 1, func(int32) time.Duration { return time.Second })
		requireOK(t, err)
		if n != 1 {
			t.Fatalf("reap count = %d, want 1", n)
		}
		assertDeliveryStatus(t, f, f.a, eventID, state, c.Attempt)
		var outcome string
		var finished bool
		requireOK(t, f.db.QueryRow(f.ctx, `
			SELECT outcome, finished_at IS NOT NULL FROM delivery_attempts
			WHERE tenant_id=$1 AND delivery_id=$2 AND lease_token=$3 AND attempt_no=$4`,
			c.TenantID, c.ID, c.Token, c.Attempt).Scan(&outcome, &finished))
		if outcome != "ambiguous" || !finished {
			t.Fatal("reaper did not finalize the expired attempt as ambiguous")
		}
	}
	makeDue := func(c store.Claim) {
		t.Helper()
		_, err := f.db.Exec(f.ctx, `
			UPDATE deliveries SET next_attempt_at=clock_timestamp()-interval '1 second'
			WHERE tenant_id=$1 AND id=$2 AND state='retry_wait'`, c.TenantID, c.ID)
		requireOK(t, err)
	}

	success := store.Result{Outcome: "success", HTTPStatus: 200}
	first := claimOne(t, f)
	assertReserved(t, f, first)
	_, valid, err := f.worker.Dispatchable(f.ctx, first, workerTestLease)
	requireOK(t, err)
	if valid {
		t.Fatal("dispatch accepted a lease with insufficient remaining time")
	}
	foreign := first
	requireOK(t, foreign.TenantID.Scan(f.b))
	if ok, err := f.worker.Finalize(f.ctx, foreign, success); err != nil || ok {
		t.Fatalf("foreign tenant finalized with the live token = %v, error = %v", ok, err)
	}
	// Simulate process loss immediately after claiming, without a send or finalize.
	expire(first)
	if ok, err := f.worker.Finalize(f.ctx, first, success); err != nil || ok {
		t.Fatalf("expired lease before reaping finalized = %v, error = %v", ok, err)
	}
	recoverClaim(first, "retry_wait")
	makeDue(first)

	second := claimOne(t, f)
	assertReserved(t, f, second)
	if second.ID != first.ID || second.Token == first.Token || second.Attempt != 2 {
		t.Fatal("recovery failed to renew the fence and reserve the next attempt")
	}
	if ok, err := f.worker.Finalize(f.ctx, first, success); err != nil || ok {
		t.Fatalf("stale token finalized a newer lease = %v, error = %v", ok, err)
	}
	assertReserved(t, f, second)

	// Simulate a receiver observing a successful send, followed by the loss of
	// the process before the worker could store the response.
	var receiver []store.Claim
	send := func(c store.Claim) {
		t.Helper()
		enabled, valid, err := f.worker.Dispatchable(f.ctx, c, time.Second)
		requireOK(t, err)
		if !enabled || !valid {
			t.Fatal("expected live claim ready for fake receiver")
		}
		receiver = append(receiver, c)
	}
	send(second)
	expire(second)
	recoverClaim(second, "retry_wait")
	makeDue(second)
	third := claimOne(t, f)
	send(third)
	if receiver[0].EventID.String() != eventID || receiver[0].EventID != receiver[1].EventID ||
		receiver[0].ID != receiver[1].ID || receiver[0].Token == receiver[1].Token ||
		third.Attempt != 3 || !bytes.Equal(receiver[0].Body, receiver[1].Body) {
		t.Fatal("duplicate send changed the stable event ID or envelope, or reused the fence")
	}
	expire(third)
	recoverClaim(third, "dead")
	claims, err := f.worker.Claim(f.ctx, 1, workerTestLease)
	requireOK(t, err)
	if len(claims) != 0 {
		t.Fatal("delivery remained claimable after consuming its attempt budget")
	}
}

func TestWorkerSweepsExpiryAndDisabled(t *testing.T) {
	f := newEventFixture(t)
	epA := f.endpoint(t, f.ka, "order.created")
	epB := f.endpoint(t, f.kb, "order.created")
	pendingDisabled := publishWorkerEvent(t, f, f.ka, "disable-before-claim")
	if w := f.request(f.ka, "DELETE", "/v1/endpoints/"+epA, "", ""); w.Code != 204 {
		t.Fatalf("disable returned %d", w.Code)
	}

	pendingExpired := publishWorkerEvent(t, f, f.kb, "expire-before-claim")
	pendingEnabled := publishWorkerEvent(t, f, f.kb, "enabled-in-mixed-batch")
	// The job isn't due. A sweep must still make it terminal.
	_, err := f.db.Exec(f.ctx, `
		UPDATE deliveries SET expires_at=clock_timestamp()-interval '1 second',
		    next_attempt_at=clock_timestamp()+interval '1 hour'
		WHERE tenant_id=$1 AND event_id=$2`, f.b, pendingExpired)
	requireOK(t, err)

	claims, err := f.worker.Claim(f.ctx, 5, workerTestLease)
	requireOK(t, err)
	if len(claims) != 1 || claims[0].EventID.String() != pendingEnabled {
		t.Fatal("the worker did not reserve only the eligible delivery in the mixed batch")
	}
	assertReserved(t, f, claims[0])
	incorrectAttempt := claims[0]
	incorrectAttempt.Attempt++
	success := store.Result{Outcome: "success", HTTPStatus: 200}
	if ok, err := f.worker.Finalize(f.ctx, incorrectAttempt, success); err == nil || ok {
		t.Fatalf("finalization with a mismatched attempt = %v, error = %v", ok, err)
	}
	assertReserved(t, f, claims[0])
	if ok, err := f.worker.Finalize(f.ctx, claims[0], success); err != nil || !ok {
		t.Fatalf("finalization with the matching attempt = %v, error = %v", ok, err)
	}
	assertDeliveryStatus(t, f, f.b, pendingEnabled, "succeeded", 1)
	_, err = f.worker.Reap(f.ctx, 5, func(int32) time.Duration { return time.Second })
	requireOK(t, err)
	assertDeliveryStatus(t, f, f.a, pendingDisabled, "cancelled", 0)
	assertDeliveryStatus(t, f, f.b, pendingExpired, "dead", 0)

	lifetime := publishWorkerEvent(t, f, f.kb, "retry-beyond-lifetime")
	claim := claimOne(t, f)
	_, err = f.db.Exec(f.ctx, `
		UPDATE deliveries SET expires_at=clock_timestamp()+interval '1 second'
		WHERE tenant_id=$1 AND id=$2 AND lease_token=$3`, claim.TenantID, claim.ID, claim.Token)
	requireOK(t, err)
	ok, err := f.worker.Finalize(f.ctx, claim, store.Result{
		Outcome: "retryable", HTTPStatus: 503, Delay: 10 * time.Second,
	})
	requireOK(t, err)
	if !ok {
		t.Fatal("failed to finalize retry whose delay exceeds delivery lifetime")
	}
	assertDeliveryStatus(t, f, f.b, lifetime, "dead", 1)

	inFlight := publishWorkerEvent(t, f, f.kb, "disable-after-claim")
	c := claimOne(t, f)
	if w := f.request(f.kb, "DELETE", "/v1/endpoints/"+epB, "", ""); w.Code != 204 {
		t.Fatalf("disable returned %d", w.Code)
	}
	enabled, valid, err := f.worker.Dispatchable(f.ctx, c, time.Second)
	requireOK(t, err)
	if enabled || !valid {
		t.Fatal("dispatch should see that an otherwise valid claim now targets a disabled endpoint")
	}
	ok, err = f.worker.Finalize(f.ctx, c, store.Result{Outcome: "cancelled", Code: "endpoint_disabled"})
	requireOK(t, err)
	if !ok {
		t.Fatal("current lease could not record cancellation")
	}
	assertDeliveryStatus(t, f, f.b, inFlight, "cancelled", 1)
}
