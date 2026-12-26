//go:build integration

package main

import (
	"testing"

	"relay.local/relay/internal/store"
)

func TestSingleWorkerSkipsSaturatedEndpointAndResumes(t *testing.T) {
	f := newEventFixture(t)
	f.endpoint(t, f.ka, "order.created")
	f.endpoint(t, f.kb, "order.created")
	claim := func(want string) store.Claim {
		t.Helper()
		items, err := f.worker.ClaimSingleWorker(f.ctx, workerTestLease, 1)
		requireOK(t, err)
		if len(items) != 1 || items[0].EventID.String() != want {
			t.Fatal("unexpected reservation")
		}
		assertReserved(t, f, items[0])
		return items[0]
	}
	first := claim(publishWorkerEvent(t, f, f.ka, "busy"))
	waiting := publishWorkerEvent(t, f, f.ka, "waiting")
	items, err := f.worker.ClaimSingleWorker(f.ctx, workerTestLease, 1)
	requireOK(t, err)
	if len(items) != 0 {
		t.Fatal("claimed beyond endpoint limit")
	}
	claim(publishWorkerEvent(t, f, f.kb, "other"))
	assertDeliveryStatus(t, f, f.a, waiting, "pending", 0)
	applied, err := f.worker.Finalize(f.ctx, first, store.Result{Outcome: "success", HTTPStatus: 204})
	requireOK(t, err)
	if !applied {
		t.Fatal("failed to release slot")
	}
	claim(waiting)
}

func TestWorkerClaimOrderedBatchSkipsLockedHead(t *testing.T) {
	f := newEventFixture(t)
	f.endpoint(t, f.ka, "order.created")
	endpoint := f.endpoint(t, f.kb, "order.created")
	locked := publishWorkerEvent(t, f, f.ka, "locked-head")
	disabled := publishWorkerEvent(t, f, f.kb, "disabled-next")
	for _, key := range []string{"tie-a", "tie-b", "tie-c"} {
		publishWorkerEvent(t, f, f.ka, key)
	}
	if w := f.request(f.kb, "DELETE", "/v1/endpoints/"+endpoint, "", ""); w.Code != 204 {
		t.Fatalf("disable returned %d", w.Code)
	}

	// Force a tie across the batch boundary, independent of the publish clock.
	_, err := f.db.Exec(f.ctx, `
		UPDATE deliveries SET next_attempt_at = statement_timestamp() - CASE
			WHEN tenant_id=$1 AND event_id=$2 THEN interval '3 minutes'
			WHEN tenant_id=$3 AND event_id=$4 THEN interval '2 minutes'
			ELSE interval '1 minute' END
		WHERE tenant_id IN ($1, $3)`, f.a, locked, f.b, disabled)
	requireOK(t, err)
	var tied []string
	requireOK(t, f.db.QueryRow(f.ctx, `
		SELECT array_agg(event_id::text ORDER BY id) FROM deliveries
		WHERE tenant_id=$1 AND event_id<>$2`, f.a, locked).Scan(&tied))
	if len(tied) != 3 {
		t.Fatalf("expected three tied deliveries, got %d", len(tied))
	}

	blocker, err := f.db.Begin(f.ctx)
	requireOK(t, err)
	defer func() { _ = blocker.Rollback(f.ctx) }()
	var lockedID string
	requireOK(t, blocker.QueryRow(f.ctx, `
		SELECT id::text FROM deliveries WHERE tenant_id=$1 AND event_id=$2 FOR UPDATE`,
		f.a, locked).Scan(&lockedID))

	// The disabled row consumes one candidate slot. The locked row consumes none.
	claims, err := f.worker.Claim(f.ctx, 3, workerTestLease)
	requireOK(t, err)
	if len(claims) != 2 {
		t.Fatalf("expected two reservations and one cancellation, got %d reservations", len(claims))
	}
	for i, claim := range claims {
		if claim.EventID.String() != tied[i] || claim.TenantID.String() != f.a {
			t.Fatalf("unexpected delivery at batch position %d", i)
		}
		assertReserved(t, f, claim)
	}
	assertDeliveryStatus(t, f, f.b, disabled, "cancelled", 0)
	assertDeliveryStatus(t, f, f.a, tied[2], "pending", 0)
	requireOK(t, blocker.Rollback(f.ctx))
	if claimOne(t, f).ID.String() != lockedID {
		t.Fatal("unlocked head lost priority over the remaining tied delivery")
	}
}
