package httpapi

import (
	"errors"
	"fmt"
	"net/http"
	"strings"
	"testing"
	"time"

	"relay.local/relay/internal/store"
)

func TestReplayContract(t *testing.T) {
	s, h := eventSetup(t)
	path := "/v1/deliveries/" + s.deliveries[0].ID.String() + "/replay"
	key := setKey("replay-key")
	removeMedia := func(r *http.Request) { r.Header.Del("Content-Type") }
	w := s.request(h, "POST", path, "", 202, key, removeMedia)
	expectFields(t, w.Body.Bytes(), "delivery_id event_id generation")
	if s.replayID != s.deliveries[0].ID || s.key != "replay-key" ||
		!strings.Contains(w.Body.String(), s.replayResult.DeliveryID.String()) ||
		!strings.Contains(w.Body.String(), s.event.ID.String()) ||
		!strings.Contains(w.Body.String(), `"generation":1`) {
		t.Fatal("incorrect replay scope or result")
	}
	first := w.Body.String()
	if w := s.request(h, "POST", path, " {\n\t} ", 202, key); w.Body.String() != first {
		t.Fatal("empty JSON object changed replay result")
	}
	s.request(h, "POST", "/v1/deliveries/"+newUUID().String()+"/replay", "", 404, key)
	s.errorOnWrite = store.ErrReplayConflict
	if w := s.request(h, "POST", path, "{}", 409, key); !strings.Contains(w.Body.String(), `"code":"replay_conflict"`) {
		t.Fatal("incorrect replay conflict response")
	}
	s.errorOnWrite = errors.New("private database detail")
	s.request(h, "POST", path, "{}", 503, key)
}

func TestReplayValidation(t *testing.T) {
	s, h := eventSetup(t)
	path := "/v1/deliveries/" + s.deliveries[0].ID.String() + "/replay"
	key := setKey("replay-key")
	s.request(h, "POST", path, "", 400)
	s.request(h, "POST", path, "", 400, key, key)
	s.request(h, "POST", path, "", 400, setKey("has space"))
	s.request(h, "POST", path, "", 401, key, func(r *http.Request) { r.Header.Del("Authorization") })
	s.request(h, "POST", "/v1/deliveries/bad/replay", "", 400, key)
	s.request(h, "POST", path+"?tenant_id=private", "", 400, key)
	s.request(h, "POST", path, "{}", 415, key, func(r *http.Request) { r.Header.Del("Content-Type") })
	s.request(h, "POST", path, "{}", 415, key, func(r *http.Request) { r.Header.Set("Content-Type", "text/plain") })
	s.request(h, "POST", path, "", 415, key, func(r *http.Request) { r.Header.Set("Content-Encoding", "gzip") })
	s.request(h, "POST", path, "{}"+strings.Repeat(" ", (256<<10)-1), 413, key)
	for _, body := range []string{" ", "null", "[]", `""`, "1", "{", "{}{}", "{}\xff", `{"tenant_id":"private"}`, `{"reason":null}`} {
		s.request(h, "POST", path, body, 400, key)
	}
	if s.replayCalls != 0 {
		t.Fatal("invalid replay reached store")
	}
}

func TestQuotaProblem(t *testing.T) {
	s, h := eventSetup(t)
	paths := []struct{ path, body string }{
		{"/v1/events", `{"type":"order.created","data":{}}`},
		{"/v1/deliveries/" + s.deliveries[0].ID.String() + "/replay", "{}"},
	}
	for _, p := range paths {
		for _, tc := range []struct {
			code, wantCode, header string
			delay                  time.Duration
		}{
			{"event_rate_limit", "event_rate_limit", "2", time.Second + time.Millisecond},
			{"event_rate_limit", "event_rate_limit", "1", time.Nanosecond},
			{"active_delivery_limit", "active_delivery_limit", "", 15 * time.Second},
			{"private", "admission_limit", "", 0},
		} {
			s.errorOnWrite = fmt.Errorf("private wrapper: %w", &store.QuotaError{Code: tc.code, RetryAfter: tc.delay})
			w := s.request(h, "POST", p.path, p.body, 429, setKey("quota"))
			if w.Header().Get("Retry-After") != tc.header ||
				!strings.Contains(w.Body.String(), `"code":"`+tc.wantCode+`"`) {
				t.Fatal("incorrect quota response")
			}
		}
	}
}

func TestListDeadDeliveries(t *testing.T) {
	s, h := eventSetup(t)
	s.deliveries[0].State = "dead"
	w := s.request(h, "GET", "/v1/deliveries?state=dead", "", 200)
	if s.state != "dead" || !strings.Contains(w.Body.String(), `"state":"dead"`) {
		t.Fatal("dead delivery filter not applied")
	}
}
