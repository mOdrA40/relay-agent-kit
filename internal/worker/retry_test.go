package worker

import (
	"errors"
	"math"
	"testing"
	"time"

	"relay.local/relay/internal/webhook"
)

func TestAttemptResultHonorsRetryAfter(t *testing.T) {
	for _, tc := range []struct {
		name              string
		status            int
		headerDelay, want time.Duration
		err               error
	}{
		{name: "429 uses minimum", status: 429, headerDelay: 9 * time.Second, want: 9 * time.Second},
		{name: "503 uses larger jitter", status: 503, headerDelay: time.Second, want: 2500 * time.Millisecond},
		{name: "503 uses minimum", status: 503, headerDelay: time.Minute, want: time.Minute},
		{name: "honors cap", status: 503, headerDelay: 25 * time.Hour, want: 24 * time.Hour},
		{name: "redirect blocks retry", status: 307, headerDelay: time.Minute},
		{name: "success ignores header", status: 204, headerDelay: time.Minute},
		{name: "other retry ignores header", status: 500, headerDelay: time.Minute, want: 2500 * time.Millisecond},
		{name: "untrusted metadata on error ignored", status: 503, headerDelay: time.Minute, want: 2500 * time.Millisecond, err: errors.New("failed request")},
	} {
		t.Run(tc.name, func(t *testing.T) {
			result := attemptResult(1, webhook.Response{Status: tc.status, RetryAfter: tc.headerDelay}, tc.err, func(limit time.Duration) time.Duration { return limit / 2 })
			if result.Delay != tc.want {
				t.Fatalf("delay = %v, want %v", result.Delay, tc.want)
			}
		})
	}
}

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
