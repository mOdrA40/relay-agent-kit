package httpapi

import (
	"bytes"
	"errors"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"relay.local/relay/internal/store"
	"relay.local/relay/internal/telemetry"
)

func TestAPITelemetryUsesTemplatesAndCountsNewEvents(t *testing.T) {
	const private = "sensitive-test-value"
	s, a, _ := setup(t)
	e := &eventSpy{spy: s, event: store.Event{ID: newUUID(), Type: "order.created"}}
	m := telemetry.New()
	var logs bytes.Buffer
	a.events, a.metrics, a.logger = e, m, slog.New(slog.NewJSONHandler(&logs, nil))
	h := a.routes()
	body := `{"type":"order.created","data":{"token":"sensitive-test-value"}}`
	s.request(h, http.MethodPost, "/v1/events", body, 202, setKey(private))
	e.duplicate = true
	s.request(h, http.MethodPost, "/v1/events", body, 202, setKey(private))
	e.errorOnWrite = errors.New(private)
	s.request(h, http.MethodPost, "/v1/events", body, 503, setKey(private))
	s.request(h, http.MethodGet, "/v1/events/"+e.event.ID.String(), "", 200)
	h.ServeHTTP(httptest.NewRecorder(), httptest.NewRequest("SENSITIVE-TEST-VALUE", "/"+private+"?raw="+private, nil))

	rec := httptest.NewRecorder()
	m.Handler().ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/metrics", nil))
	if rec.Code != http.StatusOK {
		t.Fatal("scrape failed")
	}
	metrics := rec.Body.String()
	for _, text := range []string{metrics, logs.String()} {
		if strings.Contains(strings.ToLower(text), private) || strings.Contains(text, s.token) ||
			strings.Contains(text, e.event.ID.String()) || strings.Contains(text, s.tenant.String()) {
			t.Fatal("telemetry exposed tenant data")
		}
	}
	for _, want := range []string{
		"relay_events_accepted_total 1",
		`relay_http_request_duration_seconds_count{method="POST",route="/v1/events",status_class="2xx"} 2`,
		`relay_http_request_duration_seconds_count{method="GET",route="/v1/events/{id}",status_class="2xx"} 1`,
		`relay_db_errors_total{operation="api_store"} 1`,
	} {
		if !strings.Contains(metrics, want) {
			t.Errorf("scrape missing %s", want)
		}
	}
	if !strings.Contains(logs.String(), `"route":"/v1/events/{id}"`) {
		t.Fatal("access log omitted route template")
	}
}
