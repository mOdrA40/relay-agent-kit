package main

import (
	"testing"
	"time"
)

func TestDeniedPrefixes(t *testing.T) {
	for _, input := range []string{"", "192.0.2.0/24, 2001:db8::/32"} {
		if _, err := deniedPrefixes(input); err != nil {
			t.Fatal("rejected configured CIDRs")
		}
	}
	for _, input := range []string{"invalid", "192.0.2.1/24", "::ffff:192.0.2.0/120", "192.0.2.0/24,"} {
		if prefixes, err := deniedPrefixes(input); err == nil || len(prefixes) != 0 {
			t.Fatal("invalid configuration did not fail closed")
		}
	}
}

func TestWorkerSettings(t *testing.T) {
	for _, fields := range []map[string]string{
		{"RELAY_ENV": "production"},
		{"RELAY_WORKER_CONCURRENCY": "0"},
		{"RELAY_LEASE_TTL": "15s"},
		{"RELAY_HTTP_TIMEOUT": "11s"},
		{"RELAY_POLL_INTERVAL": "1us"},
		{"RELAY_DB_MAX_CONNS": "999"},
	} {
		if _, _, err := workerSettings(func(key string) string { return fields[key] }); err == nil {
			t.Fatal("invalid worker config accepted")
		}
	}
	values := map[string]string{"RELAY_DB_TIMEOUT": "2s", "RELAY_DB_MAX_CONNS": "8", "RELAY_WORKER_CONCURRENCY": "4", "RELAY_LEASE_TTL": "20s"}
	cfg, db, err := workerSettings(func(key string) string { return values[key] })
	if err != nil || cfg.Concurrency != 4 || cfg.Lease != 20*time.Second || cfg.DBTimeout != 2*time.Second || db.MaxConns != 8 {
		t.Fatal("valid overrides not applied")
	}
}
