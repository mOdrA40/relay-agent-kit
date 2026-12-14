package worker

import (
	"bytes"
	"context"
	"errors"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"relay.local/relay/internal/store"
	"relay.local/relay/internal/telemetry"
	"relay.local/relay/internal/webhook"
)

func TestWorkerMetricsObserveFinalizationOnlyOnce(t *testing.T) {
	const sensitive = "private-job-data"
	var logs bytes.Buffer
	m := telemetry.New()
	scrape := func() string {
		t.Helper()
		w := httptest.NewRecorder()
		m.Handler().ServeHTTP(w, httptest.NewRequest(http.MethodGet, "/metrics", nil))
		if w.Code != http.StatusOK {
			t.Fatalf("metrics returned %d", w.Code)
		}
		return w.Body.String()
	}
	finalizations := 0
	q := testQueue{
		dispatchable: func(context.Context, store.Claim, time.Duration) (bool, bool, error) {
			return true, true, nil
		},
		finalize: func(context.Context, store.Claim, store.Result) (bool, error) {
			finalizations++
			if finalizations == 2 {
				return false, errors.New(sensitive)
			}
			return true, nil
		},
	}
	fake := TransportFunc(func(context.Context, store.Claim) (webhook.Response, error) {
		if !strings.Contains(scrape(), "relay_worker_in_flight 1") {
			t.Fatal("in-flight claim not visible")
		}
		return webhook.Response{Status: http.StatusNoContent}, nil
	})
	logger := slog.New(slog.NewJSONHandler(&logs, &slog.HandlerOptions{Level: slog.LevelDebug}))
	w, err := NewWithMetrics(q, fake, DefaultConfig(), logger, m)
	if err != nil {
		t.Fatal(err)
	}
	claim := store.Claim{Body: []byte(sensitive)}
	if !w.process(t.Context(), claim) || w.process(t.Context(), claim) {
		t.Fatal("unexpected finalization results")
	}
	body := scrape()
	for _, want := range []string{
		"relay_worker_in_flight 0",
		`relay_db_errors_total{operation="finalize"} 1`,
		`relay_delivery_attempts_total{outcome="success"} 1`,
		"relay_delivery_duration_seconds_count 1",
	} {
		if !strings.Contains(body, want) {
			t.Errorf("missing metric %s", want)
		}
	}
	if strings.Contains(body, sensitive) || strings.Contains(logs.String(), sensitive) {
		t.Fatal("worker instrumentation leaked private data")
	}
}
