//go:build integration

package main

import (
	"testing"
	"time"
)

type benchQueueSample struct {
	OldestMS  int64 `json:"oldest_active_ms"`
	ElapsedMS int64 `json:"elapsed_ms"`
	Active    int64 `json:"active_deliveries"`
}

type benchQueueWindow struct {
	StartMS    int64    `json:"first_request_ms"`
	DurationMS int64    `json:"duration_ms"`
	Count      int      `json:"samples"`
	First      *int64   `json:"first_active_deliveries,omitempty"`
	Last       *int64   `json:"last_active_deliveries,omitempty"`
	Peak       *int64   `json:"peak_active_deliveries,omitempty"`
	SpanMS     int64    `json:"sample_span_ms"`
	Slope      *float64 `json:"slope_deliveries_per_second,omitempty"`
}

type benchQueueSummary struct {
	Samples     []benchQueueSample `json:"samples"`
	Errors      int                `json:"sample_errors"`
	Measurement *benchQueueWindow  `json:"measurement,omitempty"`
}

func summarizeBenchQueue(samples []benchQueueSample, start, duration time.Duration, errors int) benchQueueSummary {
	result := benchQueueSummary{Samples: samples, Errors: errors}
	if start <= 0 {
		return result
	}
	window := &benchQueueWindow{StartMS: start.Milliseconds(), DurationMS: duration.Milliseconds()}
	result.Measurement = window
	endMS := (start + duration).Milliseconds()
	var firstMS int64
	var sumX, sumY, sumXX, sumXY float64
	for _, sample := range samples {
		if sample.ElapsedMS < window.StartMS || sample.ElapsedMS >= endMS {
			continue
		}
		if window.Count == 0 {
			firstMS = sample.ElapsedMS
			window.First, window.Peak = &sample.Active, &sample.Active
		}
		if sample.Active > *window.Peak {
			window.Peak = &sample.Active
		}
		window.Count++
		window.Last = &sample.Active
		window.SpanMS = sample.ElapsedMS - firstMS
		x, y := float64(window.SpanMS)/1000, float64(sample.Active)
		sumX += x
		sumY += y
		sumXX += x * x
		sumXY += x * y
	}
	n := float64(window.Count)
	if denominator := n*sumXX - sumX*sumX; denominator > 0 {
		slope := (n*sumXY - sumX*sumY) / denominator
		window.Slope = &slope
	}
	return result
}

func TestBenchQueueMeasurementWindow(t *testing.T) {
	samples := []benchQueueSample{
		{ElapsedMS: 5000, Active: 40},
		{ElapsedMS: 10000, Active: 100},
		{ElapsedMS: 15000, Active: 150},
		{ElapsedMS: 25000, Active: 250},
		{ElapsedMS: 30000, Active: 1},
	}
	summary := summarizeBenchQueue(samples, 10*time.Second, 20*time.Second, 1)
	window := summary.Measurement
	if summary.Errors != 1 || len(summary.Samples) != len(samples) || window == nil ||
		window.Count != 3 || window.SpanMS != 15000 || window.First == nil || *window.First != 100 ||
		window.Last == nil || *window.Last != 250 || window.Peak == nil || *window.Peak != 250 ||
		window.Slope == nil || *window.Slope != 10 {
		t.Fatalf("unexpected measurement window: %+v", window)
	}
}

func TestBenchQueueInsufficientSamples(t *testing.T) {
	samples := []benchQueueSample{{ElapsedMS: 5000, Active: 0}}
	if result := summarizeBenchQueue(samples, 0, time.Minute, 0); result.Measurement != nil {
		t.Fatalf("expected no measurement without an observed start: %+v", result.Measurement)
	}
	if result := summarizeBenchQueue(samples, 5*time.Second, time.Minute, 0); result.Measurement.Slope != nil {
		t.Fatalf("expected no slope from one point: %+v", result.Measurement)
	}
}
