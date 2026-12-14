package httpapi

import (
	"context"
	"encoding/json/jsontext"
	"encoding/json/v2"
	"errors"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgtype"

	"relay.local/relay/internal/store"
)

type eventSpy struct {
	*spy
	event                       store.Event
	deliveries                  []store.Delivery
	attempts                    []store.Attempt
	key, typ, body, data, state string
	filter                      pgtype.UUID
	beforeNo                    int32
	replayID                    pgtype.UUID
	replayResult                store.ReplayAccepted
	replayCalls                 int
	duplicate                   bool
}

func eventSetup(t *testing.T) (*eventSpy, http.Handler) {
	s, a, h := setup(t)
	tm := time.UnixMicro(123456789).UTC()
	e := &eventSpy{spy: s, event: store.Event{ID: newUUID(), Type: "order.created", OccurredAt: tm, CreatedAt: tm}}
	e.deliveries = []store.Delivery{{ID: newUUID(), EventID: e.event.ID, EndpointID: newUUID(), State: "pending", MaxAttempts: 8, CreatedAt: tm, UpdatedAt: tm}}
	e.replayResult = store.ReplayAccepted{DeliveryID: newUUID(), EventID: e.event.ID, Generation: 1}
	a.events = e
	return e, h
}

func (s *eventSpy) checkScope(ctx context.Context, tid pgtype.UUID) {
	s.t.Helper()
	if _, ok := ctx.Deadline(); !ok || tid != s.tenant {
		s.t.Fatal("missing deadline or incorrect tenant")
	}
}

func (s *eventSpy) Publish(ctx context.Context, tid pgtype.UUID, key, typ string, raw, data []byte) (store.AcceptedEvent, error) {
	s.checkScope(ctx, tid)
	s.key, s.typ, s.body, s.data = key, typ, string(raw), string(data)
	return store.AcceptedEvent{EventID: s.event.ID, Duplicate: s.duplicate}, s.errorOnWrite
}

func (s *eventSpy) GetEvent(ctx context.Context, tid, id pgtype.UUID) (store.Event, error) {
	s.checkScope(ctx, tid)
	if id != s.event.ID {
		return store.Event{}, store.ErrNotFound
	}
	return s.event, nil
}

func (s *eventSpy) GetDelivery(ctx context.Context, tid, id pgtype.UUID) (store.Delivery, error) {
	s.checkScope(ctx, tid)
	if id != s.deliveries[0].ID {
		return store.Delivery{}, store.ErrNotFound
	}
	return s.deliveries[0], nil
}

func (s *eventSpy) ListDeliveries(ctx context.Context, tid pgtype.UUID, state string, event pgtype.UUID, before *store.Cursor, limit int32) ([]store.Delivery, error) {
	s.checkScope(ctx, tid)
	s.state, s.filter, s.before, s.limit = state, event, before, limit
	return s.deliveries, nil
}

func (s *eventSpy) ListAttempts(ctx context.Context, tid, id pgtype.UUID, before, limit int32) ([]store.Attempt, error) {
	if _, err := s.GetDelivery(ctx, tid, id); err != nil {
		return nil, err
	}
	s.beforeNo, s.limit = before, limit
	return s.attempts, nil
}

func (s *eventSpy) Replay(ctx context.Context, tid, id pgtype.UUID, key string) (store.ReplayAccepted, error) {
	s.checkScope(ctx, tid)
	s.replayCalls++
	s.replayID, s.key = id, key
	if id != s.deliveries[0].ID {
		return store.ReplayAccepted{}, store.ErrNotFound
	}
	return s.replayResult, s.errorOnWrite
}

func expectFields(t *testing.T, body []byte, names string) {
	t.Helper()
	var fields map[string]jsontext.Value
	want := strings.Fields(names)
	if json.Unmarshal(body, &fields) != nil || len(fields) != len(want) {
		t.Fatal("response has missing or additional fields")
	}
	for _, name := range want {
		if _, ok := fields[name]; !ok {
			t.Fatalf("missing response field %s", name)
		}
	}
}

func setKey(key string) func(*http.Request) {
	return func(r *http.Request) { r.Header.Add("Idempotency-Key", key) }
}

func TestPublish(t *testing.T) {
	s, h := eventSetup(t)
	const data = `{"nested":[true,{"seq":9007199254740993}],"key":"private"}`
	body := "\n" + `{"type":"order.created", "data":` + data + "}"
	body += strings.Repeat(" ", (256<<10)-len(body))
	key := "!" + strings.Repeat("x", 126) + "~"
	w := s.request(h, "POST", "/v1/events", body, 202, setKey(key))
	expectFields(t, w.Body.Bytes(), "event_id delivery_count")
	if s.body != body || s.typ != "order.created" || s.data != data || s.key != key || !strings.Contains(w.Body.String(), s.event.ID.String()) || !strings.Contains(w.Body.String(), `"delivery_count":0`) {
		t.Fatal("request bytes or acceptance result changed")
	}
	s.errorOnWrite = store.ErrConflict
	s.request(h, "POST", "/v1/events", body, 409, setKey("x"))
	s.errorOnWrite = errors.New("private")
	s.request(h, "POST", "/v1/events", body, 503, setKey("x"))
}

func TestRejectedPublish(t *testing.T) {
	s, h := eventSetup(t)
	const path = "/v1/events"
	const body = `{"type":"ok","data":{}}`
	key := setKey("key")
	for _, invalid := range []string{"", " ", "a b", "a\t", "x\x7f", "é", strings.Repeat("a", 129)} {
		s.request(h, "POST", path, body, 400, setKey(invalid))
	}
	s.request(h, "POST", path, body, 400)
	s.request(h, "POST", path, body, 400, key, key)
	s.request(h, "POST", path+"?tenant_id=x", body, 400, key)
	s.request(h, "POST", path, body, 401, key, func(r *http.Request) { r.Header.Del("Authorization") })
	s.request(h, "POST", path, body, 415, key, func(r *http.Request) { r.Header.Set("Content-Type", "text/plain") })
	s.request(h, "POST", path, body+strings.Repeat(" ", (256<<10)-len(body)+1), 413, key)
	for _, invalid := range []string{
		"", "null", "[]", "{}", body + "{}", body + "x", `{"type":"ok"}`, `{"data":{}}`, `{"Type":"ok","data":{}}`,
		`{"type":"ok","data":null}`, `{"type":"ok","data":[]}`, `{"type":"ok","data":42}`,
		`{"type":"ok","data":{},"tenant_id":"private"}`, `{"type":"ok","type":"other","data":{}}`,
		`{"type":"ok","data":{"x":1,"x":2}}`, strings.Replace(body, "ok", "\xff", 1),
		strings.Replace(body, "ok", strings.Repeat("x", 129), 1),
		strings.Replace(body, "ok", "order.*", 1), strings.Replace(body, "ok", "order..created", 1),
	} {
		s.request(h, "POST", path, invalid, 400, key)
	}
	if s.body != "" {
		t.Fatal("invalid event reached store")
	}
}

func TestMetadataContract(t *testing.T) {
	s, h := eventSetup(t)
	event := "/v1/events/" + s.event.ID.String()
	delivery := "/v1/deliveries/" + s.deliveries[0].ID.String()
	w := s.request(h, "GET", event, "", 200)
	expectFields(t, w.Body.Bytes(), "id type occurred_at created_at delivery_count")
	w = s.request(h, "GET", delivery, "", 200)
	expectFields(t, w.Body.Bytes(), "id event_id endpoint_id generation state attempt_count max_attempts next_attempt_at last_error_code created_at updated_at")
	w = s.request(h, "GET", delivery+"/attempts", "", 200)
	if s.limit != 51 || !strings.Contains(w.Body.String(), `"items":[]`) || !strings.Contains(w.Body.String(), `"next_cursor":null`) {
		t.Fatal("unexpected empty attempts")
	}
	for _, prefix := range []string{"/v1/events/", "/v1/deliveries/"} {
		s.request(h, "GET", prefix+newUUID().String(), "", 404)
		s.request(h, "GET", prefix+"bad", "", 400)
	}
	s.request(h, "GET", "/v1/deliveries/"+newUUID().String()+"/attempts", "", 404)
	for _, path := range []string{event, delivery, delivery + "/attempts", "/v1/deliveries"} {
		s.request(h, "GET", path+"?tenant_id=bad", "", 400)
		s.request(h, "GET", path, "{}", 400)
		s.request(h, "GET", path, "", 401, func(r *http.Request) { r.Header.Del("Authorization") })
	}
}

func firstPage(t *testing.T, body []byte) (jsontext.Value, string) {
	t.Helper()
	var page struct {
		Items []jsontext.Value `json:"items"`
		Next  string           `json:"next_cursor"`
	}
	if json.Unmarshal(body, &page, json.RejectUnknownMembers(true)) != nil || len(page.Items) != 1 || page.Next == "" {
		t.Fatal("invalid page")
	}
	return page.Items[0], page.Next
}

func TestDeliveryCursors(t *testing.T) {
	s, h := eventSetup(t)
	first := s.deliveries[0]
	s.deliveries = append(s.deliveries, store.Delivery{ID: newUUID()})
	const base = "/v1/deliveries?"
	path := base + "state=pending&event_id=" + s.event.ID.String()
	w := s.request(h, "GET", path+"&limit=1", "", 200)
	_, cursor := firstPage(t, w.Body.Bytes())
	if s.state != "pending" || s.filter != s.event.ID || s.limit != 2 || s.before != nil {
		t.Fatal("wrong delivery query")
	}
	s.request(h, "GET", path+"&cursor="+cursor, "", 200)
	if s.limit != 51 || s.before == nil || s.before.ID != first.ID || !s.before.CreatedAt.Equal(first.CreatedAt) {
		t.Fatal("wrong delivery position")
	}
	for _, invalid := range []string{base + "state=bogus", base + "state=pending&state=dead", base + "event_id=x", base + "limit=101",
		base + "cursor=" + cursor, strings.Replace(path, "pending", "dead", 1) + "&cursor=" + cursor,
		base + "state=pending&event_id=" + newUUID().String() + "&cursor=" + cursor, "/v1/endpoints?cursor=" + cursor} {
		s.request(h, "GET", invalid, "", 400)
	}
	s.tenant = newUUID()
	s.request(h, "GET", path+"&cursor="+cursor, "", 400)
}

func TestAttemptCursors(t *testing.T) {
	s, h := eventSetup(t)
	path := "/v1/deliveries/" + s.deliveries[0].ID.String() + "/attempts"
	s.attempts = []store.Attempt{{ID: newUUID(), AttemptNo: 2, Outcome: "started"}, {ID: newUUID(), AttemptNo: 1}}
	w := s.request(h, "GET", path+"?limit=1", "", 200)
	item, cursor := firstPage(t, w.Body.Bytes())
	expectFields(t, item, "id attempt_no started_at finished_at outcome http_status error_code duration_ms")
	if s.beforeNo != 0 || s.limit != 2 {
		t.Fatal("wrong initial attempts query")
	}
	s.request(h, "GET", path+"?cursor="+cursor, "", 200)
	if s.beforeNo != 2 || s.limit != 51 {
		t.Fatal("wrong attempt position")
	}
	s.request(h, "GET", path+"?state=pending", "", 400)
	s.request(h, "GET", path+"?cursor=bad", "", 400)
	s.request(h, "GET", "/v1/deliveries/"+newUUID().String()+"/attempts?cursor="+cursor, "", 400)
	s.tenant = newUUID()
	s.request(h, "GET", path+"?cursor="+cursor, "", 400)
}
