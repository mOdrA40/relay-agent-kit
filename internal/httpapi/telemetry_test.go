package httpapi

import (
	"bytes"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"

	"relay.local/relay/internal/store"
	"relay.local/relay/internal/telemetry"
)

// Monitoring can scrape the same registry while the API serves requests.
// Use read-only requests so concurrent writes to the test spy cannot
// interfere with the race detector's observations of the handler.
func TestConcurrentRequestsAndScrapes(t *testing.T) {
	s, a, _ := setup(t)
	e := &eventSpy{spy: s, event: store.Event{ID: newUUID(), Type: "order.created"}}
	a.events, a.metrics = e, telemetry.New()
	h, metrics := a.routes(), a.metrics.Handler()
	path := "/v1/events/" + e.event.ID.String()
	start := make(chan struct{})
	var wg sync.WaitGroup
	const rounds = 12
	for _, status := range []int{http.StatusOK, http.StatusUnauthorized} {
		wg.Go(func() {
			<-start
			for range rounds {
				req := httptest.NewRequest(http.MethodGet, path, nil)
				if status == http.StatusOK {
					req.Header.Set("Authorization", "Bearer "+s.token)
				}
				rec := httptest.NewRecorder()
				h.ServeHTTP(rec, req)
				if rec.Code != status {
					t.Errorf("GET status = %d, want %d", rec.Code, status)
				}
			}
		})
	}
	scrape := func() string {
		rec := httptest.NewRecorder()
		metrics.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/metrics", nil))
		body := rec.Body.String()
		if rec.Code != http.StatusOK || strings.Contains(body, s.token) || strings.Contains(body, e.event.ID.String()) {
			t.Error("scrape failed or exposed request data")
		}
		return body
	}
	close(start)
	for range rounds {
		scrape()
	}
	wg.Wait()
	body := scrape()
	// Authentication rejects the second request before route matching.
	for class, route := range map[string]string{"2xx": "/v1/events/{id}", "4xx": "unmatched"} {
		want := fmt.Sprintf(`relay_http_request_duration_seconds_count{method="GET",route="%s",status_class="%s"} %d`, route, class, rounds)
		if !strings.Contains(body, want+"\n") {
			t.Errorf("unexpected final count for %s", class)
		}
	}
}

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
