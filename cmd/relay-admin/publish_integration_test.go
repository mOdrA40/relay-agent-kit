//go:build integration

package main

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"relay.local/relay/internal/auth"
	"relay.local/relay/internal/httpapi"
	"relay.local/relay/internal/store"
	"relay.local/relay/internal/webhook"
)

type eventFixture struct {
	ctx          context.Context
	db           *pgxpool.Pool
	worker       *store.Store
	admin        *store.Store
	handler      http.Handler
	a, b, ka, kb string
}

func newEventFixture(t *testing.T) *eventFixture {
	t.Helper()
	ctx, cancel := context.WithTimeout(t.Context(), 90*time.Second)
	t.Cleanup(cancel)
	db, adminURL, apiURL, workerURL := testDB(t, ctx)
	admin, err := store.Open(ctx, adminURL, 5*time.Second, 2)
	requireOK(t, err)
	t.Cleanup(admin.Close)
	manager := store.New(admin)
	create := func(name string) (string, string) {
		tenant, err := manager.CreateTenant(ctx, name)
		requireOK(t, err)
		key, digest := auth.NewKey()
		_, err = manager.CreateKey(ctx, tenant, digest)
		requireOK(t, err)
		return tenant.String(), key
	}
	pool, err := store.Open(ctx, apiURL, 5*time.Second, 20)
	requireOK(t, err)
	t.Cleanup(pool.Close)
	vault, err := webhook.NewVault(base64.StdEncoding.EncodeToString(randomBytes()), "test")
	requireOK(t, err)
	f := &eventFixture{ctx: ctx, db: db, handler: httpapi.New(store.New(pool), vault, 5*time.Second)}
	f.admin = manager
	workerPool, err := store.Open(ctx, workerURL, 5*time.Second, 16)
	requireOK(t, err)
	t.Cleanup(workerPool.Close)
	f.worker = store.New(workerPool)
	f.a, f.ka = create("A")
	f.b, f.kb = create("B")
	return f
}

func (f *eventFixture) serve(w http.ResponseWriter, token, method, path, key, body string) {
	r := httptest.NewRequestWithContext(f.ctx, method, path, strings.NewReader(body))
	r.Header.Set("Authorization", "Bearer "+token)
	r.Header.Set("X-Tenant-ID", f.b)
	r.Header.Set("Content-Type", "application/json")
	if key != "" {
		r.Header.Set("Idempotency-Key", key)
	}
	f.handler.ServeHTTP(w, r)
}

func (f *eventFixture) request(token, method, path, key, body string) *httptest.ResponseRecorder {
	w := httptest.NewRecorder()
	f.serve(w, token, method, path, key, body)
	return w
}

func (f *eventFixture) endpoint(t *testing.T, token, typ string) string {
	t.Helper()
	raw, err := json.Marshal(map[string]any{"url": "https://hooks.relay-demo.com/inbound", "event_types": []string{typ}})
	requireOK(t, err)
	w := f.request(token, "POST", "/v1/endpoints", "", string(raw))
	if w.Code != 201 {
		t.Fatalf("register returned %d", w.Code)
	}
	var out struct{ ID string }
	requireOK(t, json.Unmarshal(w.Body.Bytes(), &out))
	if out.ID == "" {
		t.Fatal("missing endpoint ID")
	}
	return out.ID
}

type receipt struct {
	ID    string `json:"event_id"`
	Count int    `json:"delivery_count"`
}

func accepted(t *testing.T, w *httptest.ResponseRecorder, want int) receipt {
	t.Helper()
	if w.Code != 202 || w.Header().Get("Cache-Control") != "no-store" {
		t.Fatalf("expected non-cacheable acceptance, got %d", w.Code)
	}
	out := receipt{Count: -1}
	dec := json.NewDecoder(w.Body)
	dec.DisallowUnknownFields()
	requireOK(t, dec.Decode(&out))
	if out.ID == "" || out.Count != want {
		t.Fatalf("invalid receipt, delivery count %d want %d", out.Count, want)
	}
	return out
}

const publishBody = `{ "type":"order.created","data":{"large":9007199254740993,"value":"private"}}`

func TestConcurrentPublish(t *testing.T) {
	f := newEventFixture(t)
	first := f.endpoint(t, f.ka, "order.created")
	second := f.endpoint(t, f.ka, "order.created")
	disabled := f.endpoint(t, f.ka, "order.created")
	f.endpoint(t, f.ka, "Order.created")
	f.endpoint(t, f.kb, "order.created")
	disable := func(id string) {
		if f.request(f.ka, "DELETE", "/v1/endpoints/"+id, "", "").Code != 204 {
			t.Fatal("disable failed")
		}
	}
	disable(disabled)
	const key = "concurrent"
	send := func() *httptest.ResponseRecorder { return f.request(f.ka, "POST", "/v1/events", key, publishBody) }
	start := make(chan struct{})
	results := make(chan *httptest.ResponseRecorder, 50)
	for range cap(results) {
		go func() { <-start; results <- send() }()
	}
	close(start)
	original := accepted(t, <-results, 2)
	for range cap(results) - 1 {
		if accepted(t, <-results, 2) != original {
			t.Fatal("receipt changed across identical requests")
		}
	}
	var count int
	requireOK(t, f.db.QueryRow(f.ctx, "SELECT count(*) FROM events WHERE tenant_id=$1", f.a).Scan(&count))
	if count != 1 {
		t.Fatalf("got %d events", count)
	}
	var eligible int
	requireOK(t, f.db.QueryRow(f.ctx, `SELECT count(*),count(*) FILTER (WHERE endpoint_id IN ($3,$4)
 AND generation=0 AND state='pending' AND attempt_count=0 AND max_attempts=8
 AND next_attempt_at=created_at AND expires_at=created_at+interval '24 hours')
 FROM deliveries WHERE tenant_id=$1 AND event_id=$2`, f.a, original.ID, first, second).Scan(&count, &eligible))
	if count != 2 || eligible != 2 {
		t.Fatal("wrong fan-out snapshot or defaults")
	}
	var body, hash []byte
	var occurred, created time.Time
	requireOK(t, f.db.QueryRow(f.ctx, `SELECT body,request_hash,occurred_at,created_at FROM events
 WHERE tenant_id=$1 AND id=$2 AND idempotency_key=$3`, f.a, original.ID, key).Scan(&body, &hash, &occurred, &created))
	var env struct {
		Type      string
		Timestamp time.Time
		Data      struct {
			Large int64
			Value string
		}
	}
	requireOK(t, json.Unmarshal(body, &env))
	sum := sha256.Sum256([]byte(publishBody))
	if !bytes.Equal(hash, sum[:]) || !occurred.Equal(created) || !env.Timestamp.Equal(occurred) || env.Type != "order.created" || env.Data.Large != 9007199254740993 || env.Data.Value != "private" {
		t.Fatal("envelope, DB timestamp or exact input hash mismatch")
	}
	disable(first)
	if accepted(t, send(), 2) != original {
		t.Fatal("retry re-evaluated subscriptions")
	}
	conflict := f.request(f.ka, "POST", "/v1/events", key, publishBody+" ")
	if conflict.Code != 409 || strings.Contains(conflict.Body.String(), "private") {
		t.Fatal("changed bytes must conflict without exposing payload")
	}
	var after []byte
	requireOK(t, f.db.QueryRow(f.ctx, "SELECT body FROM events WHERE tenant_id=$1 AND id=$2", f.a, original.ID).Scan(&after))
	if !bytes.Equal(after, body) {
		t.Fatal("stored bytes changed")
	}
	if accepted(t, f.request(f.kb, "POST", "/v1/events", key, publishBody), 1).ID == original.ID {
		t.Fatal("idempotency leaked across tenants")
	}
	accepted(t, f.request(f.ka, "POST", "/v1/events", "fresh", publishBody), 1)
	disable(second)
	accepted(t, f.request(f.ka, "POST", "/v1/events", "empty", publishBody), 0)
}

// The peer disappears on the first response write. Observe committed rows
// through an independent connection at the moment the handler announces 202.
type lostResponse struct {
	*httptest.ResponseRecorder
	onStatus func(int)
	failed   bool
}

func (w *lostResponse) WriteHeader(code int)      { w.onStatus(code); w.ResponseRecorder.WriteHeader(code) }
func (w *lostResponse) Write([]byte) (int, error) { w.failed = true; return 0, io.ErrClosedPipe }

func TestPublishCommitBoundary(t *testing.T) {
	f := newEventFixture(t)
	f.endpoint(t, f.ka, "order.created")
	f.endpoint(t, f.ka, "order.created")
	// A deferred failure occurs only after both the event and deliveries were inserted.
	_, err := f.db.Exec(f.ctx, `CREATE FUNCTION fail_at_commit() RETURNS trigger LANGUAGE plpgsql AS $$
 BEGIN RAISE EXCEPTION 'injected commit failure'; END; $$;
 CREATE CONSTRAINT TRIGGER fail_publish AFTER INSERT ON deliveries
 DEFERRABLE INITIALLY DEFERRED FOR EACH ROW EXECUTE FUNCTION fail_at_commit();`)
	requireOK(t, err)
	const key = "retry-after-commit"
	publish := func() *httptest.ResponseRecorder { return f.request(f.ka, "POST", "/v1/events", key, publishBody) }
	w := publish()
	if w.Code != 503 || strings.Contains(w.Body.String(), "injected") {
		t.Fatalf("commit failure status %d", w.Code)
	}
	var events, deliveries int
	requireOK(t, f.db.QueryRow(f.ctx, `SELECT (SELECT count(*) FROM events WHERE tenant_id=$1),
 (SELECT count(*) FROM deliveries WHERE tenant_id=$1)`, f.a).Scan(&events, &deliveries))
	if events != 0 || deliveries != 0 {
		t.Fatal("partial publish survived rollback")
	}
	_, err = f.db.Exec(f.ctx, "ALTER TABLE deliveries DISABLE TRIGGER fail_publish")
	requireOK(t, err)
	var visible receipt
	lost := &lostResponse{ResponseRecorder: httptest.NewRecorder(), onStatus: func(code int) {
		if code != 202 {
			t.Fatalf("unexpected response %d", code)
		}
		requireOK(t, f.db.QueryRow(f.ctx, `SELECT e.id::text,count(d.id) FROM events e
  JOIN deliveries d ON d.tenant_id=e.tenant_id AND d.event_id=e.id
  WHERE e.tenant_id=$1 AND e.idempotency_key=$2 GROUP BY e.id`, f.a, key).Scan(&visible.ID, &visible.Count))
	}}
	f.serve(lost, f.ka, "POST", "/v1/events", key, publishBody)
	if !lost.failed || visible.Count != 2 || accepted(t, publish(), 2) != visible {
		t.Fatal("lost response did not recover original committed receipt")
	}
}

func TestPublishRollsBackIncompleteFanout(t *testing.T) {
	f := newEventFixture(t)
	f.endpoint(t, f.ka, "order.created")
	skipped := f.endpoint(t, f.ka, "order.created")
	_, err := f.db.Exec(f.ctx, `CREATE FUNCTION skip_delivery() RETURNS trigger LANGUAGE plpgsql AS $$
 BEGIN IF NEW.endpoint_id = TG_ARGV[0]::uuid THEN RETURN NULL; END IF; RETURN NEW; END; $$;`)
	requireOK(t, err)
	_, err = f.db.Exec(f.ctx, "CREATE TRIGGER skip_delivery BEFORE INSERT ON deliveries FOR EACH ROW EXECUTE FUNCTION skip_delivery('"+skipped+"')")
	requireOK(t, err)
	const key = "incomplete-fanout"
	publish := func() *httptest.ResponseRecorder { return f.request(f.ka, "POST", "/v1/events", key, publishBody) }
	if w := publish(); w.Code != 503 {
		t.Fatalf("incomplete fan-out status %d", w.Code)
	}
	var events, deliveries, buckets int
	requireOK(t, f.db.QueryRow(f.ctx, `SELECT (SELECT count(*) FROM events WHERE tenant_id=$1),
 (SELECT count(*) FROM deliveries WHERE tenant_id=$1),
 (SELECT count(*) FROM tenant_admission WHERE tenant_id=$1)`, f.a).Scan(&events, &deliveries, &buckets))
	if events != 0 || deliveries != 0 || buckets != 0 {
		t.Fatalf("incomplete publish changed state (events=%d deliveries=%d admission buckets=%d)", events, deliveries, buckets)
	}
	_, err = f.db.Exec(f.ctx, "DROP TRIGGER skip_delivery ON deliveries")
	requireOK(t, err)
	accepted(t, publish(), 2)
}

// Hold the same tenant lock used by endpoint management. Wait for PostgreSQL
// to confirm the publisher is blocked before committing the disable.
func TestPublishWaitsForDisable(t *testing.T) {
	f := newEventFixture(t)
	id := f.endpoint(t, f.ka, "order.created")
	tx, err := f.db.Begin(f.ctx)
	requireOK(t, err)
	defer func() { _ = tx.Rollback(f.ctx) }()
	_, err = tx.Exec(f.ctx, "SELECT id FROM tenants WHERE id=$1 FOR NO KEY UPDATE", f.a)
	requireOK(t, err)
	_, err = tx.Exec(f.ctx, "UPDATE endpoints SET enabled=false, disabled_at=now() WHERE tenant_id=$1 AND id=$2", f.a, id)
	requireOK(t, err)
	result := make(chan *httptest.ResponseRecorder, 1)
	go func() { result <- f.request(f.ka, "POST", "/v1/events", "ordered", publishBody) }()
	ctx, cancel := context.WithTimeout(f.ctx, 4*time.Second)
	defer cancel()
	tick := time.NewTicker(10 * time.Millisecond)
	defer tick.Stop()
	for {
		select {
		case <-ctx.Done():
			t.Fatal("publisher did not wait for tenant lock")
		case <-result:
			t.Fatal("publisher returned before disable committed")
		case <-tick.C:
			var waiting bool
			requireOK(t, tx.QueryRow(ctx, `SELECT EXISTS (SELECT FROM pg_stat_activity WHERE datname=current_database()
      AND usename='relay_api' AND pg_backend_pid()=ANY(pg_blocking_pids(pid)))`).Scan(&waiting))
			if waiting {
				requireOK(t, tx.Commit(ctx))
				accepted(t, <-result, 0)
				return
			}
		}
	}
}
