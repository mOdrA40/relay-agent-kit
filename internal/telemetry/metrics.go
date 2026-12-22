// Package telemetry exposes process-owned Prometheus series using fixed labels.
package telemetry

import (
	"context"
	"fmt"
	"net/http"
	"time"

	"github.com/prometheus/client_golang/prometheus"
	"github.com/prometheus/client_golang/prometheus/promhttp"
)

type Metrics struct {
	handler  http.Handler
	accepted prometheus.Counter
	attempts *prometheus.CounterVec
	delivery prometheus.Histogram
	http     *prometheus.HistogramVec
	dbErrors *prometheus.CounterVec
	inFlight prometheus.Gauge
	reaped   prometheus.Counter
}

func New() *Metrics {
	return NewWithQueue(nil)
}

// NewWithQueue optionally collects aggregate delivery state and age in
// seconds. The callback must honor cancellation and must not return secrets.
func NewWithQueue(source func(context.Context) (map[string]int64, float64, error)) *Metrics {
	reg := prometheus.NewRegistry()
	m := &Metrics{
		accepted: prometheus.NewCounter(prometheus.CounterOpts{Name: "relay_events_accepted_total", Help: "New event transactions committed by this API process."}),
		attempts: prometheus.NewCounterVec(prometheus.CounterOpts{Name: "relay_delivery_attempts_total", Help: "Attempts finalized by this worker, by outcome."}, []string{"outcome"}),
		delivery: prometheus.NewHistogram(prometheus.HistogramOpts{Name: "relay_delivery_duration_seconds", Help: "Wall time spent processing a finalized claim in this worker.", Buckets: []float64{.01, .05, .1, .25, .5, 1, 2, 5, 10, 20}}),
		http:     prometheus.NewHistogramVec(prometheus.HistogramOpts{Name: "relay_http_request_duration_seconds", Help: "API request wall time by route template, method and status class.", Buckets: prometheus.DefBuckets}, []string{"route", "method", "status_class"}),
		dbErrors: prometheus.NewCounterVec(prometheus.CounterOpts{Name: "relay_db_errors_total", Help: "Database operation failures observed by this process."}, []string{"operation"}),
		inFlight: prometheus.NewGauge(prometheus.GaugeOpts{Name: "relay_worker_in_flight", Help: "Claims currently being processed in this worker."}),
		reaped:   prometheus.NewCounter(prometheus.CounterOpts{Name: "relay_worker_reaped_total", Help: "Expired leases recovered and overdue queued deliveries swept by this worker."}),
	}
	// Give increase() a baseline on the first healthy scrape, before failures.
	m.attempts.WithLabelValues("permanent")
	for _, op := range []string{"authenticate", "api_store", "claim", "dispatch_check", "finalize", "reap", "other"} {
		m.dbErrors.WithLabelValues(op)
	}
	reg.MustRegister(m.accepted, m.attempts, m.delivery, m.http, m.dbErrors, m.inFlight, m.reaped)
	if source != nil {
		reg.MustRegister(&queueCollector{
			source: source,
			active: make(chan struct{}, 1),
			depth:  prometheus.NewDesc("relay_delivery_queue_depth", "Database-wide delivery count by state.", []string{"state"}, nil),
			age:    prometheus.NewDesc("relay_delivery_oldest_due_seconds", "Database age of the oldest eligible due delivery.", nil, nil),
			up:     prometheus.NewDesc("relay_delivery_queue_stats_up", "Whether aggregate queue statistics were collected on this scrape.", nil, nil),
		})
	}
	m.handler = promhttp.HandlerFor(reg, promhttp.HandlerOpts{
		MaxRequestsInFlight: 1,
		Timeout:             2 * time.Second,
	})
	return m
}

func (m *Metrics) Handler() http.Handler { return m.handler }

func (m *Metrics) Accepted() {
	if m != nil {
		m.accepted.Inc()
	}
}

// WorkerStarted increments the in-flight count and returns its paired release.
func (m *Metrics) WorkerStarted() func() {
	if m == nil {
		return func() {}
	}
	m.inFlight.Inc()
	return m.inFlight.Dec
}

func (m *Metrics) Finalized(outcome string, duration time.Duration) {
	if m == nil {
		return
	}
	switch outcome {
	case "success", "retryable", "permanent", "cancelled":
	default:
		outcome = "other"
	}
	m.attempts.WithLabelValues(outcome).Inc()
	m.delivery.Observe(duration.Seconds())
}

func (m *Metrics) Reaped(n int) {
	if m != nil && n > 0 {
		m.reaped.Add(float64(n))
	}
}

func (m *Metrics) DBError(operation string) {
	if m == nil {
		return
	}
	switch operation {
	case "authenticate", "api_store", "claim", "dispatch_check", "finalize", "reap":
	default:
		operation = "other"
	}
	m.dbErrors.WithLabelValues(operation).Inc()
}

func SafeRoute(route string) string {
	switch route {
	case "/v1/endpoints", "/v1/endpoints/{id}", "/v1/events", "/v1/events/{id}",
		"/v1/deliveries", "/v1/deliveries/{id}", "/v1/deliveries/{id}/attempts", "/v1/deliveries/{id}/replay":
		return route
	default:
		return "unmatched"
	}
}

func SafeMethod(method string) string {
	switch method {
	case http.MethodGet, http.MethodPost, http.MethodDelete, http.MethodHead, http.MethodOptions:
		return method
	default:
		return "OTHER"
	}
}

func (m *Metrics) HTTP(route, method string, status int, duration time.Duration) {
	if m == nil {
		return
	}
	class := "other"
	if status >= 100 && status < 600 {
		class = fmt.Sprintf("%dxx", status/100)
	}
	m.http.WithLabelValues(SafeRoute(route), SafeMethod(method), class).Observe(duration.Seconds())
}

type queueCollector struct {
	source func(context.Context) (map[string]int64, float64, error)
	active chan struct{}
	depth  *prometheus.Desc
	age    *prometheus.Desc
	up     *prometheus.Desc
}

func (q *queueCollector) Describe(out chan<- *prometheus.Desc) {
	out <- q.depth
	out <- q.age
	out <- q.up
}

func (q *queueCollector) Collect(out chan<- prometheus.Metric) {
	select {
	case q.active <- struct{}{}:
		defer func() { <-q.active }()
	default:
		out <- prometheus.MustNewConstMetric(q.up, prometheus.GaugeValue, 0)
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), time.Second)
	defer cancel()
	depth, age, err := q.source(ctx)
	if err != nil {
		out <- prometheus.MustNewConstMetric(q.up, prometheus.GaugeValue, 0)
		return
	}
	out <- prometheus.MustNewConstMetric(q.up, prometheus.GaugeValue, 1)
	for _, state := range []string{"pending", "retry_wait", "in_flight", "succeeded", "dead", "cancelled"} {
		out <- prometheus.MustNewConstMetric(q.depth, prometheus.GaugeValue, float64(depth[state]), state)
	}
	out <- prometheus.MustNewConstMetric(q.age, prometheus.GaugeValue, age)
}
