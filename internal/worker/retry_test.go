package worker

import (
	"errors"
	"math"
	"testing"
	"time"
)

func TestRetryDelay(t *testing.T) {
	for _, tc := range []struct {
		attempt int32
		limit   time.Duration
	}{
		{1, 5 * time.Second},
		{2, 10 * time.Second},
		{8, 640 * time.Second},
		{11, time.Hour},
		{math.MaxInt32, time.Hour},
	} {
		draw := func(limit time.Duration) time.Duration {
			if limit != tc.limit {
				t.Fatalf("attempt %d: limit = %s, want %s", tc.attempt, limit, tc.limit)
			}
			return limit / 2
		}
		if got := RetryDelay(tc.attempt, draw); got != tc.limit/2 {
			t.Fatalf("attempt %d: delay = %s", tc.attempt, got)
		}
	}
	if got := RetryDelay(1, func(time.Duration) time.Duration { return 0 }); got != time.Second {
		t.Fatalf("minimum = %s", got)
	}
}

func TestClassify(t *testing.T) {
	for _, tc := range []struct {
		status  int
		outcome string
	}{
		{0, "retryable"}, {103, "retryable"}, {200, "success"}, {299, "success"},
		{300, "permanent"}, {400, "permanent"}, {408, "retryable"}, {425, "retryable"},
		{429, "retryable"}, {500, "retryable"}, {501, "permanent"}, {503, "retryable"},
		{505, "permanent"}, {599, "retryable"}, {600, "retryable"},
	} {
		got := classify(tc.status, nil)
		if got.Outcome != tc.outcome {
			t.Errorf("status %d: outcome = %s", tc.status, got.Outcome)
		}
		if tc.status < 200 || tc.status > 599 {
			if got.HTTPStatus != 0 {
				t.Errorf("unexpected audit status %d", got.HTTPStatus)
			}
		} else if got.HTTPStatus != int32(tc.status) {
			t.Errorf("status %d was lost", tc.status)
		}
	}
	got := classify(204, errors.New("private detail"))
	if got.Outcome != "retryable" || got.Code != "transport_error" || got.HTTPStatus != 0 {
		t.Fatalf("transport error lost or unsafe: %+v", got)
	}
}
