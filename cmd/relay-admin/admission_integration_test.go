//go:build integration

package main

import (
	"fmt"
	"net/http/httptest"
	"strconv"
	"strings"
	"testing"
)

func TestSharedAdmissionLimits(t *testing.T) {
	f := newEventFixture(t)
	endpoint := f.endpoint(t, f.ka, "order.created")
	f.endpoint(t, f.kb, "order.created")
	source, _ := seedDeadDelivery(t, f, "quota-source")

	// Each seeded active delivery has its own original event.
	_, err := f.db.Exec(f.ctx, `WITH seeded AS (
	INSERT INTO events(tenant_id,idempotency_key,request_hash,event_type,body,initial_delivery_count)
	SELECT $1,'fixture-'||n,decode(repeat('00',32),'hex'),'order.created','{}',1
	FROM generate_series(1,9999) AS n RETURNING tenant_id,id)
	INSERT INTO deliveries(tenant_id,event_id,endpoint_id) SELECT tenant_id,id,$2 FROM seeded`, f.a, endpoint)
	requireOK(t, err)
	start := make(chan struct{})
	results := make(chan int, 8)
	for i := range 8 {
		go func() {
			<-start
			results <- f.request(f.ka, "POST", "/v1/events", fmt.Sprintf("cap-%d", i), publishBody).Code
		}()
	}
	close(start)
	statuses := map[int]int{}
	for range 8 {
		statuses[<-results]++
	}
	if statuses[202] != 1 || statuses[429] != 7 {
		t.Fatalf("unexpected active cap results %v", statuses)
	}
	if w := f.request(f.ka, "POST", replayPath(source), "blocked", ""); w.Code != 429 || w.Header().Get("Retry-After") != "" {
		t.Fatal("replay bypassed active limit or emitted an unknown reset")
	}
	var active, charged int
	requireOK(t, f.db.QueryRow(f.ctx, `SELECT
	(SELECT count(*) FROM deliveries WHERE tenant_id=$1 AND state IN ('pending','retry_wait','in_flight')),
	(SELECT sum(accepted_count) FROM tenant_admission WHERE tenant_id=$1)`, f.a).Scan(&active, &charged))
	if active != 10000 || charged != 2 {
		t.Fatal("active cap or quota rollback was not atomic")
	}
	accepted(t, f.request(f.kb, "POST", "/v1/events", "tenant-b", publishBody), 1)

	const noSubs = `{"type":"no.subscribers","data":{}}`
	prior := accepted(t, f.request(f.ka, "POST", "/v1/events", "zero-fanout", noSubs), 0)
	requireOK(t, f.db.QueryRow(f.ctx, `SELECT sum(accepted_count) FROM tenant_admission WHERE tenant_id=$1`, f.a).Scan(&charged))
	if charged != 3 {
		t.Fatal("zero-fanout publish did not use the shared minute allowance")
	}
	// Saturate every bucket this test can cross without relying on sleeps.
	_, err = f.db.Exec(f.ctx, `INSERT INTO tenant_admission(tenant_id,minute_start,accepted_count)
	SELECT $1,date_trunc('minute',clock_timestamp(),'UTC') + n*interval '1 minute',1000
	FROM generate_series(0,2) AS n ON CONFLICT(tenant_id,minute_start) DO UPDATE SET accepted_count=1000`, f.a)
	requireOK(t, err)
	assertRateLimit := func(w *httptest.ResponseRecorder) {
		t.Helper()
		delay, err := strconv.Atoi(w.Header().Get("Retry-After"))
		if w.Code != 429 || err != nil || delay < 1 || delay > 60 {
			t.Fatalf("invalid rate limit response, status %d", w.Code)
		}
	}
	assertRateLimit(f.request(f.ka, "POST", "/v1/events", "quota-zero", noSubs))
	if accepted(t, f.request(f.ka, "POST", "/v1/events", "zero-fanout", noSubs), 0) != prior {
		t.Fatal("idempotent publish was charged again")
	}
	if w := f.request(f.ka, "POST", "/v1/events", "zero-fanout", noSubs+" "); w.Code != 409 {
		t.Fatal("quota masked idempotency conflict")
	}
	assertRateLimit(f.request(f.ka, "POST", replayPath(source), "rate-replay", ""))
	accepted(t, f.request(f.kb, "POST", "/v1/events", "tenant-b-second", publishBody), 1)
	var leaked int
	requireOK(t, f.db.QueryRow(f.ctx, `SELECT count(*) FROM events WHERE tenant_id=$1 AND
	(idempotency_key='quota-zero' OR idempotency_key LIKE 'cap-%')`, f.a).Scan(&leaked))
	if leaked != 1 {
		t.Fatal("quota refusal left event rows behind")
	}
	if w := f.request(f.ka, "GET", "/v1/deliveries?state=dead", "", ""); w.Code != 200 || !strings.Contains(w.Body.String(), source) {
		t.Fatal("dead delivery missing from filtered listing")
	}
}
