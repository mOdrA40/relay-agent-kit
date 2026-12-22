package telemetry

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

func TestAlertCountersStartAtZero(t *testing.T) {
	m := New()
	before := scrape(t, m)
	m.Finalized("permanent", time.Second)
	labels := []string{`relay_delivery_attempts_total{outcome="permanent"}`}
	for _, op := range []string{"authenticate", "api_store", "claim", "dispatch_check", "finalize", "reap", "other"} {
		labels = append(labels, `relay_db_errors_total{operation="`+op+`"}`)
		m.DBError(op)
	}
	after := scrape(t, m)
	for _, label := range labels {
		if !strings.Contains(before, label+" 0\n") || !strings.Contains(after, label+" 1\n") {
			t.Errorf("expected initial zero and first increment for %s", label)
		}
	}
}

func scrape(t *testing.T, m *Metrics) string {
	t.Helper()
	w := httptest.NewRecorder()
	m.Handler().ServeHTTP(w, httptest.NewRequest(http.MethodGet, "/metrics", nil))
	if w.Code != http.StatusOK {
		t.Fatalf("unexpected scrape status %d", w.Code)
	}
	return w.Body.String()
}

func TestScrapeFixedLabelsAndValues(t *testing.T) {
	const sensitive = "private-host-or-payload"
	m := NewWithQueue(func(ctx context.Context) (map[string]int64, float64, error) {
		if _, ok := ctx.Deadline(); !ok {
			return nil, 0, errors.New("missing deadline")
		}
		return map[string]int64{"pending": 2, sensitive: 1}, 9, nil
	})
	finish := m.WorkerStarted()
	m.Accepted()
	m.Finalized("success", time.Second)
	m.Finalized(sensitive, time.Second)
	m.HTTP("/v1/events", http.MethodPost, 202, time.Second)
	m.HTTP(sensitive, sensitive, 400, time.Second)
	m.DBError(sensitive)
	m.Reaped(4)
	body := scrape(t, m)
	if strings.Contains(body, sensitive) {
		t.Fatal("untrusted metric labels reached scrape")
	}
	for _, want := range []string{
		"relay_events_accepted_total 1",
		"relay_worker_in_flight 1",
		"relay_worker_reaped_total 4",
		`relay_delivery_attempts_total{outcome="success"} 1`,
		"relay_delivery_duration_seconds_count 2",
		`relay_delivery_queue_depth{state="pending"} 2`,
		`relay_delivery_queue_depth{state="dead"} 0`,
		"relay_delivery_oldest_due_seconds 9",
		"relay_delivery_queue_stats_up 1",
		`relay_http_request_duration_seconds_count{method="POST",route="/v1/events",status_class="2xx"} 1`,
		`relay_http_request_duration_seconds_count{method="OTHER",route="unmatched",status_class="4xx"} 1`,
		`relay_db_errors_total{operation="other"} 1`,
	} {
		if !strings.Contains(body, want) {
			t.Errorf("missing scrape metric %s", want)
		}
	}
	finish()
	if !strings.Contains(scrape(t, m), "relay_worker_in_flight 0") {
		t.Fatal("in-flight release was not reflected in scrape")
	}
}

func TestQueueScrapeFailureIsRedacted(t *testing.T) {
	const sensitive = "postgres://sensitive"
	m := NewWithQueue(func(context.Context) (map[string]int64, float64, error) {
		return nil, 0, errors.New(sensitive)
	})
	body := scrape(t, m)
	if strings.Contains(body, sensitive) || !strings.Contains(body, "relay_delivery_queue_stats_up 0") ||
		strings.Contains(body, "relay_delivery_queue_depth") {
		t.Fatal("queue failure leaked details or published invalid data")
	}
}

func TestConcurrentScrapeIsBounded(t *testing.T) {
	started, release := make(chan struct{}), make(chan struct{})
	defer close(release)
	m := NewWithQueue(func(ctx context.Context) (map[string]int64, float64, error) {
		close(started)
		select {
		case <-release:
			return nil, 0, nil
		case <-ctx.Done():
			return nil, 0, ctx.Err()
		}
	})
	done := make(chan struct{})
	go func() {
		defer close(done)
		m.Handler().ServeHTTP(httptest.NewRecorder(), httptest.NewRequest(http.MethodGet, "/metrics", nil))
	}()
	select {
	case <-started:
	case <-time.After(time.Second):
		t.Fatal("scrape never reached queue callback")
	}
	w := httptest.NewRecorder()
	m.Handler().ServeHTTP(w, httptest.NewRequest(http.MethodGet, "/metrics", nil))
	if w.Code != http.StatusServiceUnavailable {
		t.Fatalf("expected concurrent scrape to be rejected, got %d", w.Code)
	}
	select {
	case <-done:
	case <-time.After(3 * time.Second):
		t.Fatal("first scrape exceeded deadline")
	}
}
