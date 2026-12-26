//go:build internaldelivery

package main

import (
	"testing"

	"relay.local/relay/internal/worker"
)

func TestLaptopQueueCapacity(t *testing.T) {
	for slots, want := range map[int]int32{1: 1, 2: 1, 16: 14, 32: 28, 128: 112} {
		cfg := worker.DefaultConfig()
		cfg.Concurrency = slots
		if got := dispatchQueue(nil, cfg).cap; got != want {
			t.Fatalf("slots %d limit %d, want %d", slots, got, want)
		}
	}
}
