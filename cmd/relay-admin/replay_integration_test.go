//go:build integration

package main

import (
	"encoding/json"
	"net/http/httptest"
	"testing"
)

type replayReceipt struct {
	DeliveryID string `json:"delivery_id"`
	EventID    string `json:"event_id"`
	Generation int    `json:"generation"`
}

func parseReplay(t *testing.T, w *httptest.ResponseRecorder) replayReceipt {
	t.Helper()
	if w.Code != 202 || w.Header().Get("Cache-Control") != "no-store" {
		t.Fatalf("unexpected replay status %d", w.Code)
	}
	var out replayReceipt
	dec := json.NewDecoder(w.Body)
	dec.DisallowUnknownFields()
	requireOK(t, dec.Decode(&out))
	if out.DeliveryID == "" || out.EventID == "" || out.Generation < 1 {
		t.Fatal("invalid replay receipt")
	}
	return out
}

func replayPath(id string) string { return "/v1/deliveries/" + id + "/replay" }

func seedDeadDelivery(t *testing.T, f *eventFixture, key string) (id, event string) {
	t.Helper()
	event = publishWorkerEvent(t, f, f.ka, key)
	requireOK(t, f.db.QueryRow(f.ctx, `UPDATE deliveries
	SET state='dead',terminal_at=now(),next_attempt_at=NULL,attempt_count=1
	WHERE tenant_id=$1 AND event_id=$2 RETURNING id::text`, f.a, event).Scan(&id))
	_, err := f.db.Exec(f.ctx, `INSERT INTO delivery_attempts(tenant_id,delivery_id,attempt_no,lease_token,outcome,finished_at)
	VALUES($1,$2,1,gen_random_uuid(),'permanent',now())`, f.a, id)
	requireOK(t, err)
	return
}

func TestReplayConcurrencyAndRecovery(t *testing.T) {
	f := newEventFixture(t)
	endpoint := f.endpoint(t, f.ka, "order.created")
	source, event := seedDeadDelivery(t, f, "original")
	path := replayPath(source)
	if w := f.request(f.kb, "POST", path, "foreign", ""); w.Code != 404 {
		t.Fatalf("foreign replay returned %d", w.Code)
	}
	run := func(keys []string, path string) []*httptest.ResponseRecorder {
		start := make(chan struct{})
		results := make(chan *httptest.ResponseRecorder, len(keys))
		for _, key := range keys {
			go func() { <-start; results <- f.request(f.ka, "POST", path, key, "{}") }()
		}
		close(start)
		out := make([]*httptest.ResponseRecorder, 0, len(keys))
		for range keys {
			out = append(out, <-results)
		}
		return out
	}
	var first replayReceipt
	for i, w := range run([]string{"same", "same", "same", "same", "same", "same", "same", "same"}, path) {
		r := parseReplay(t, w)
		if i == 0 {
			first = r
		}
		if r != first || r.DeliveryID == source || r.EventID != event || r.Generation != 1 {
			t.Fatal("identical replay produced an inconsistent generation")
		}
	}
	if w := f.request(f.ka, "POST", replayPath(first.DeliveryID), "pending", ""); w.Code != 409 {
		t.Fatalf("non-dead replay returned %d", w.Code)
	}
	if w := f.request(f.ka, "POST", path, "late-key", ""); w.Code != 409 {
		t.Fatalf("old generation replay returned %d", w.Code)
	}
	var history, deliveries, keys, fresh int
	requireOK(t, f.db.QueryRow(f.ctx, `SELECT
	(SELECT count(*) FROM delivery_attempts WHERE tenant_id=$1 AND delivery_id=$2 AND outcome='permanent'),
	(SELECT count(*) FROM deliveries WHERE tenant_id=$1 AND event_id=$3),
	(SELECT count(*) FROM replay_requests WHERE tenant_id=$1 AND source_delivery_id=$2),
	(SELECT count(*) FROM deliveries WHERE tenant_id=$1 AND event_id=$3 AND generation=1 AND state='pending'
	 AND max_attempts=8 AND attempt_count=0 AND next_attempt_at=created_at AND expires_at=created_at+interval '24 hours')`,
		f.a, source, event).Scan(&history, &deliveries, &keys, &fresh))
	if history != 1 || deliveries != 2 || keys != 1 || fresh != 1 {
		t.Fatal("replay changed history or duplicated generation")
	}
	second, _ := seedDeadDelivery(t, f, "distinct-key-race")
	statuses := map[int]int{}
	for _, w := range run([]string{"r1", "r2", "r3", "r4", "r5", "r6", "r7", "r8"}, replayPath(second)) {
		statuses[w.Code]++
	}
	if statuses[202] != 1 || statuses[409] != 7 {
		t.Fatalf("unexpected distinct-key race %v", statuses)
	}

	third, thirdEvent := seedDeadDelivery(t, f, "lost-response")
	var visible replayReceipt
	lost := &lostResponse{ResponseRecorder: httptest.NewRecorder(), onStatus: func(status int) {
		if status != 202 {
			t.Fatalf("replay response %d", status)
		}
		requireOK(t, f.db.QueryRow(f.ctx, `SELECT d.id::text,d.event_id::text,d.generation
		FROM replay_requests r JOIN deliveries d ON d.tenant_id=r.tenant_id AND d.id=r.new_delivery_id
		WHERE r.tenant_id=$1 AND r.source_delivery_id=$2 AND r.idempotency_key='lost'`, f.a, third).
			Scan(&visible.DeliveryID, &visible.EventID, &visible.Generation))
	}}
	f.serve(lost, f.ka, "POST", replayPath(third), "lost", "")
	if !lost.failed || visible.EventID != thirdEvent || parseReplay(t, f.request(f.ka, "POST", replayPath(third), "lost", "{}")) != visible {
		t.Fatal("lost response retry did not recover committed replay")
	}
	fourth, _ := seedDeadDelivery(t, f, "disabled")
	if w := f.request(f.ka, "DELETE", "/v1/endpoints/"+endpoint, "", ""); w.Code != 204 {
		t.Fatal("disable failed")
	}
	if w := f.request(f.ka, "POST", replayPath(fourth), "blocked", ""); w.Code != 409 {
		t.Fatalf("disabled replay returned %d", w.Code)
	}
	if parseReplay(t, f.request(f.ka, "POST", replayPath(third), "lost", "")) != visible {
		t.Fatal("disable changed an existing receipt")
	}
	var charged int
	requireOK(t, f.db.QueryRow(f.ctx, "SELECT sum(accepted_count) FROM tenant_admission WHERE tenant_id=$1", f.a).Scan(&charged))
	if charged != 7 {
		t.Fatal("four publishes and three successful replays should consume seven admissions")
	}
	_, err := f.db.Exec(f.ctx, `INSERT INTO tenant_admission (tenant_id, minute_start, accepted_count)
	SELECT $1,date_trunc('minute',clock_timestamp(),'UTC') + n*interval '1 minute',1000
	FROM generate_series(0,2) n ON CONFLICT (tenant_id,minute_start) DO UPDATE SET accepted_count=1000`, f.a)
	requireOK(t, err)
	if parseReplay(t, f.request(f.ka, "POST", replayPath(third), "lost", "")) != visible {
		t.Fatal("replay receipt was lost when the minute allowance was exhausted")
	}
}
