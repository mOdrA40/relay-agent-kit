package store

import (
	"testing"
	"time"
)

func TestQueueInputBounds(t *testing.T) {
	// Invalid arguments must return before opening a database transaction.
	s := &Store{}
	for _, cap := range []int32{-1, 0, 129} {
		if claims, err := s.ClaimSingleWorker(t.Context(), time.Second, cap); err == nil || claims != nil {
			t.Fatal("invalid endpoint capacity accepted")
		}
	}
	for _, limit := range []int32{0, maxQueueBatch + 1} {
		if claims, err := s.Claim(t.Context(), limit, time.Second); err == nil || claims != nil {
			t.Fatal("invalid claim batch accepted")
		}
		if _, err := s.Reap(t.Context(), limit, func(int32) time.Duration { return time.Second }); err == nil {
			t.Fatal("invalid reap batch accepted")
		}
	}
	for _, lease := range []time.Duration{0, time.Microsecond, 24*time.Hour + time.Millisecond} {
		if claims, err := s.Claim(t.Context(), 1, lease); err == nil || claims != nil {
			t.Fatal("invalid lease accepted")
		}
	}
	if _, err := s.Reap(t.Context(), 1, nil); err == nil {
		t.Fatal("nil retry policy accepted")
	}
	if _, _, err := s.Dispatchable(t.Context(), Claim{}, -time.Second); err == nil {
		t.Fatal("negative dispatch margin accepted")
	}
	for _, margin := range []time.Duration{-time.Nanosecond, 24*time.Hour + time.Nanosecond} {
		if _, err := s.SigningSnapshot(t.Context(), Claim{}, margin); err == nil {
			t.Fatal("invalid signing snapshot margin accepted")
		}
	}
	if applied, err := s.Finalize(t.Context(), Claim{}, Result{Outcome: "ambiguous"}); err == nil || applied {
		t.Fatal("only the lease reaper can record ambiguous attempts")
	}
}

func TestResultBounds(t *testing.T) {
	for _, result := range []Result{
		{Outcome: "success", HTTPStatus: 204},
		{Outcome: "retryable", HTTPStatus: 503, Code: "http_retryable", Delay: time.Hour},
		{Outcome: "cancelled", Code: "endpoint_disabled"},
	} {
		if !validResult(result) {
			t.Errorf("valid result %q rejected", result.Outcome)
		}
	}
	for _, result := range []Result{
		{HTTPStatus: 99},
		{HTTPStatus: 600},
		{Delay: -time.Nanosecond},
		{Delay: 24*time.Hour + time.Nanosecond},
		{Code: "http://private"},
		{Code: "space separated"},
	} {
		if validResult(result) {
			t.Fatal("invalid result accepted")
		}
	}
}
