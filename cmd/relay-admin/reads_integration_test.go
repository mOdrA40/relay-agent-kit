//go:build integration

package main

import (
	"bytes"
	"encoding/json"
	"errors"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgconn"
)

// Check the exact public projection, including required nullable fields.
// This also catches accidental exposure of the stored body or lease token.
func checkFields(t *testing.T, obj map[string]any, fields string) {
	t.Helper()
	names := strings.Fields(fields)
	if len(obj) != len(names) {
		t.Fatalf("got %d fields, want %d", len(obj), len(names))
	}
	for _, name := range names {
		if _, ok := obj[name]; !ok {
			t.Fatalf("missing field %s", name)
		}
	}
}

func TestEventReads(t *testing.T) {
	f := newEventFixture(t)
	const typ = "order.created"
	epA := f.endpoint(t, f.ka, typ)
	f.endpoint(t, f.ka, typ)
	epB := f.endpoint(t, f.kb, typ)
	publish := func(token, key string, count int) string {
		t.Helper()
		w := f.request(token, "POST", "/v1/events", key, `{"type":"order.created","data":{"private":"payload-marker"}}`)
		return accepted(t, w, count).ID
	}
	event := publish(f.ka, "first", 2)
	other := publish(f.ka, "second", 2)
	foreign := publish(f.kb, "first", 1)

	get := func(token, path string, want int) map[string]any {
		t.Helper()
		w := f.request(token, "GET", path, "", "")
		if w.Code != want || bytes.Contains(w.Body.Bytes(), []byte("payload-marker")) {
			t.Fatalf("unexpected read response: status %d, expected %d without private data", w.Code, want)
		}
		var obj map[string]any
		requireOK(t, json.Unmarshal(w.Body.Bytes(), &obj))
		if want >= 400 {
			checkFields(t, obj, "type title status code request_id")
			if obj["status"] != float64(want) || w.Header().Get("Content-Type") != "application/problem+json" {
				t.Fatal("invalid problem response")
			}
		}
		return obj
	}
	page := func(token, path string, count int) ([]map[string]any, string) {
		t.Helper()
		obj := get(token, path, 200)
		checkFields(t, obj, "items next_cursor")
		items, ok := obj["items"].([]any)
		if !ok || len(items) != count {
			t.Fatalf("expected array of %d items, got %d", count, len(items))
		}
		rows := make([]map[string]any, count)
		for i, v := range items {
			rows[i], ok = v.(map[string]any)
			if !ok {
				t.Fatal("page item is not an object")
			}
		}
		if obj["next_cursor"] == nil {
			return rows, ""
		}
		cursor, ok := obj["next_cursor"].(string)
		if !ok || cursor == "" {
			t.Fatal("invalid cursor representation")
		}
		return rows, url.QueryEscape(cursor)
	}

	meta := get(f.ka, "/v1/events/"+event, 200)
	checkFields(t, meta, "id type occurred_at created_at delivery_count")
	if meta["id"] != event || meta["type"] != typ || meta["delivery_count"] != 2.0 {
		t.Fatal("incorrect event metadata")
	}
	for _, field := range []string{"created_at", "occurred_at"} {
		raw, _ := meta[field].(string)
		_, err := time.Parse(time.RFC3339Nano, raw)
		if err != nil || !strings.HasSuffix(raw, "Z") {
			t.Fatalf("%s is not a UTC timestamp", field)
		}
	}
	get(f.kb, "/v1/events/"+event, 404)
	get(f.ka, "/v1/events/"+foreign, 404)

	const deliveries = "/v1/deliveries"
	const deliveryFields = "id event_id endpoint_id generation state attempt_count max_attempts next_attempt_at last_error_code created_at updated_at"
	// Both fan-out rows have one transaction timestamp. The second page must
	// use the UUID tie-breaker rather than skipping the timestamp entirely.
	filter := deliveries + "?limit=1&state=pending&event_id=" + event
	first, cursor := page(f.ka, filter, 1)
	if cursor == "" {
		t.Fatal("missing delivery cursor")
	}
	second, end := page(f.ka, filter+"&cursor="+cursor, 1)
	id, _ := first[0]["id"].(string)
	nextID, _ := second[0]["id"].(string)
	if end != "" || nextID == "" || id <= nextID || first[0]["created_at"] != second[0]["created_at"] {
		t.Fatal("incorrect keyset order for tied timestamps")
	}
	for _, item := range []map[string]any{first[0], second[0]} {
		checkFields(t, item, deliveryFields)
		if item["event_id"] != event || item["state"] != "pending" || item["generation"] != 0.0 || item["attempt_count"] != 0.0 || item["last_error_code"] != nil {
			t.Fatal("wrong initial delivery metadata")
		}
	}
	get(f.ka, deliveries+"?event_id="+other+"&state=pending&cursor="+cursor, 400)
	get(f.ka, deliveries+"?event_id="+event+"&state=dead&cursor="+cursor, 400)
	get(f.kb, filter+"&cursor="+cursor, 400)
	page(f.kb, deliveries+"?event_id="+event, 0)
	own, _ := page(f.kb, deliveries, 1)
	if own[0]["event_id"] != foreign || own[0]["endpoint_id"] != epB {
		t.Fatal("foreign item in delivery list")
	}
	path := deliveries + "/" + id
	detail := get(f.ka, path, 200)
	checkFields(t, detail, deliveryFields)
	if detail["id"] != id || detail["endpoint_id"] != first[0]["endpoint_id"] {
		t.Fatal("delivery detail mismatch")
	}
	get(f.kb, path, 404)
	attempts := path + "/attempts"
	get(f.ka, deliveries+"/00000000-0000-4000-8000-000000000000/attempts", 404)
	if _, end := page(f.ka, attempts, 0); end != "" {
		t.Fatal("cursor on empty attempt list")
	}

	// M2 does not run a worker. Seed two finished retries directly to exercise
	// the history projection without making a network call.
	_, err := f.db.Exec(f.ctx, `UPDATE deliveries SET state='retry_wait', attempt_count=2,
		last_error_code='upstream_503' WHERE tenant_id=$1 AND id=$2`, f.a, id)
	requireOK(t, err)
	const addAttempt = `INSERT INTO delivery_attempts
		(id,tenant_id,delivery_id,attempt_no,lease_token,started_at,finished_at,outcome,http_status,error_code,duration_ms)
		VALUES (gen_random_uuid(),$1,$2,$3,gen_random_uuid(),now()-interval '1 second',now(),'retryable',503,'upstream_503',1000)`
	for i := 1; i <= 2; i++ {
		_, err = f.db.Exec(f.ctx, addAttempt, f.a, id, i)
		requireOK(t, err)
	}
	pending, _ := page(f.ka, deliveries+"?event_id="+event+"&state=pending", 1)
	retrying, _ := page(f.ka, deliveries+"?state=retry_wait", 1)
	if pending[0]["id"] != nextID || retrying[0]["id"] != id || retrying[0]["attempt_count"] != 2.0 {
		t.Fatal("delivery filters did not reflect updated state")
	}
	get(f.kb, attempts, 404)
	last, position := page(f.ka, attempts+"?limit=1", 1)
	if position == "" {
		t.Fatal("missing attempt cursor")
	}
	earlier, end := page(f.ka, attempts+"?limit=1&cursor="+position, 1)
	if end != "" || last[0]["attempt_no"] != 2.0 || earlier[0]["attempt_no"] != 1.0 {
		t.Fatal("wrong attempt order")
	}
	for _, item := range []map[string]any{last[0], earlier[0]} {
		checkFields(t, item, "id attempt_no started_at finished_at outcome http_status error_code duration_ms")
		if item["outcome"] != "retryable" || item["http_status"] != 503.0 || item["error_code"] != "upstream_503" || item["duration_ms"] != 1000.0 {
			t.Fatal("incorrect attempt projection")
		}
	}
	get(f.ka, deliveries+"/"+nextID+"/attempts?cursor="+position, 400)
	get(f.ka, attempts+"?cursor="+cursor, 400)

	// Each referenced UUID exists, but belongs to a different tenant.
	rejectFK := func(query string, args ...any) {
		t.Helper()
		_, err := f.db.Exec(f.ctx, query, args...)
		var pg *pgconn.PgError
		if !errors.As(err, &pg) || pg.Code != "23503" {
			t.Fatal("missing composite tenant foreign key")
		}
	}
	const addDelivery = `INSERT INTO deliveries (tenant_id,event_id,endpoint_id) VALUES ($1,$2,$3)`
	rejectFK(addDelivery, f.a, foreign, epA)
	rejectFK(addDelivery, f.a, event, epB)
	rejectFK(addAttempt, f.b, id, 3)
}
