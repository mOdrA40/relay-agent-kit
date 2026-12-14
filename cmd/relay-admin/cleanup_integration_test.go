//go:build integration

package main

import (
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgtype"
)

func TestRetentionAndQueueMetrics(t *testing.T) {
	f := newEventFixture(t)
	f.endpoint(t, f.ka, "order.created")
	sourceOld, expired := seedDeadDelivery(t, f, "expired")
	oldReplay := parseReplay(t, f.request(f.ka, "POST", replayPath(sourceOld), "old-replay", ""))
	pending := publishWorkerEvent(t, f, f.ka, "pending")
	_, recentTerminal := seedDeadDelivery(t, f, "recent-terminal")
	sourceRecent, recentReplay := seedDeadDelivery(t, f, "recent-replay")
	parseReplay(t, f.request(f.ka, "POST", replayPath(sourceRecent), "recent", ""))
	_, recentAttempt := seedDeadDelivery(t, f, "recent-attempt")
	const noSubs = `{"type":"zero","data":{}}`
	zero := accepted(t, f.request(f.ka, "POST", "/v1/events", "zero", noSubs), 0)
	young := accepted(t, f.request(f.ka, "POST", "/v1/events", "young", noSubs), 0)
	foreign := accepted(t, f.request(f.kb, "POST", "/v1/events", "foreign", noSubs), 0)
	f.endpoint(t, f.ka, "order.created")
	partial := accepted(t, f.request(f.ka, "POST", "/v1/events", "partial", publishBody), 2)

	exec := func(query string, args ...any) {
		t.Helper()
		_, err := f.db.Exec(f.ctx, query, args...)
		requireOK(t, err)
	}
	exec(`UPDATE events SET created_at = now()-interval '15 days' WHERE tenant_id=$1 AND id=$2`, f.a, expired)
	exec(`UPDATE events SET created_at = now()-interval '10 days' WHERE tenant_id=$1 AND id=ANY($2::uuid[])`,
		f.a, []string{pending, recentTerminal, recentReplay, recentAttempt, zero.ID, partial.ID})
	exec(`UPDATE events SET created_at=now()-interval '15 days' WHERE tenant_id=$1 AND id=$2`, f.b, foreign.ID)
	exec(`UPDATE deliveries SET state='dead',terminal_at=now()-interval '9 days',next_attempt_at=NULL
		WHERE tenant_id=$1 AND event_id=ANY($2::uuid[])`, f.a, []string{expired, recentReplay, recentAttempt})
	exec(`UPDATE delivery_attempts a SET finished_at=now()-interval '9 days'
		FROM deliveries d WHERE a.tenant_id=d.tenant_id AND a.delivery_id=d.id
		AND d.tenant_id=$1 AND d.event_id=ANY($2::uuid[])`, f.a, []string{expired, recentReplay})
	exec(`UPDATE replay_requests SET created_at=now()-interval '9 days'
		WHERE tenant_id=$1 AND new_delivery_id=$2`, f.a, oldReplay.DeliveryID)
	exec(`UPDATE deliveries SET state='dead',terminal_at=now()-interval '9 days',next_attempt_at=NULL
		WHERE tenant_id=$1 AND id=(SELECT id FROM deliveries WHERE tenant_id=$1 AND event_id=$2 ORDER BY id LIMIT 1)`, f.a, partial.ID)
	exec(`INSERT INTO tenant_admission(tenant_id,minute_start,accepted_count)
		VALUES($1,date_trunc('minute',clock_timestamp(),'UTC')-interval '10 days',1)`, f.a)

	counts, oldest, err := f.worker.QueueStats(f.ctx)
	requireOK(t, err)
	if counts["pending"] != 2 || counts["dead"] != 7 || oldest < 0 {
		t.Fatalf("unexpected aggregate stats: %v", counts)
	}
	var tenant pgtype.UUID
	requireOK(t, tenant.Scan(f.a))
	preview, err := f.admin.Cleanup(f.ctx, tenant, 168*time.Hour, 1, false)
	requireOK(t, err)
	if preview.Mode != "dry-run" || preview.Events != 1 || preview.Deliveries != 2 || preview.Attempts != 1 ||
		preview.ReplayRequests != 1 || preview.AdmissionBuckets != 1 {
		t.Fatalf("wrong first eligible batch %+v", preview)
	}
	const path = "/v1/events/"
	if w := f.request(f.ka, "GET", path+expired, "", ""); w.Code != 200 {
		t.Fatal("dry run changed the database")
	}
	deleted, err := f.admin.Cleanup(f.ctx, tenant, 168*time.Hour, 1, true)
	requireOK(t, err)
	preview.Mode = "apply"
	if deleted != preview {
		t.Fatalf("unexpected delete counts %+v", deleted)
	}
	if w := f.request(f.ka, "GET", path+expired, "", ""); w.Code != 404 {
		t.Fatal("expired history was not deleted")
	}
	second, err := f.admin.Cleanup(f.ctx, tenant, 168*time.Hour, 100, true)
	requireOK(t, err)
	if second.Events != 1 || second.Deliveries != 0 || second.AdmissionBuckets != 0 {
		t.Fatalf("unexpected second batch %+v", second)
	}
	if w := f.request(f.ka, "GET", path+zero.ID, "", ""); w.Code != 404 {
		t.Fatal("old event without deliveries was not deleted")
	}
	for _, id := range []string{young.ID, pending, recentTerminal, recentAttempt, recentReplay, partial.ID} {
		if w := f.request(f.ka, "GET", path+id, "", ""); w.Code != 200 {
			t.Fatal("cleanup removed a retained event")
		}
	}
	if w := f.request(f.kb, "GET", path+foreign.ID, "", ""); w.Code != 200 {
		t.Fatal("cleanup crossed tenant boundaries")
	}
	if accepted(t, f.request(f.ka, "POST", "/v1/events", "young", noSubs), 0) != young {
		t.Fatal("fresh idempotency was lost")
	}
}
