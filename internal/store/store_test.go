package store

import (
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgtype"

	"relay.local/relay/internal/store/db"
)

func TestPoolConfig(t *testing.T) {
	cfg, err := poolConfig("postgres://user@127.0.0.1/relay?pool_max_conns=10&statement_timeout=0", 1500*time.Millisecond, 4)
	if err != nil {
		t.Fatal(err)
	}
	if cfg.MaxConns != 4 || cfg.ConnConfig.ConnectTimeout != 1500*time.Millisecond ||
		cfg.ConnConfig.RuntimeParams["statement_timeout"] != "1500" || cfg.ConnConfig.RuntimeParams["timezone"] != "UTC" {
		t.Fatal("connection bounds missing")
	}
}

func TestInvalidPoolSettings(t *testing.T) {
	const valid = "postgresql://user:sensitive@127.0.0.1/relay"
	for _, tc := range []struct {
		dsn     string
		timeout time.Duration
		size    int32
	}{
		{"", time.Second, 1},
		{"postgresql:///db", time.Second, 1},
		{"postgresql://user:sensitive@127.0.0.1", time.Second, 1},
		{valid + "?sslmode=sensitive", time.Second, 1},
		{valid + "?pool_min_conns=3", time.Second, 2},
		{valid + "?pool_min_idle_conns=4", time.Second, 3},
		{valid + "?pool_health_check_period=0s", time.Second, 1},
		{valid, time.Microsecond, 1},
		{valid, 30 * 24 * time.Hour, 1},
		{valid, time.Second, 0},
	} {
		_, err := poolConfig(tc.dsn, tc.timeout, tc.size)
		if err == nil || strings.Contains(err.Error(), "sensitive") {
			t.Fatal("invalid settings accepted or private input disclosed")
		}
	}
}

func TestEndpointProjection(t *testing.T) {
	created := time.Date(2026, 12, 14, 11, 0, 0, 0, time.FixedZone("local", 7*3600))
	row := db.GetEndpointRow{
		ID:  pgtype.UUID{Valid: true, Bytes: [16]byte{1}},
		Url: "https://example.com/hook", Enabled: false, EventTypes: []string{"order.created"},
		CreatedAt: pgtype.Timestamptz{Time: created, Valid: true},
	}
	ep := endpoint(row)
	if ep.ID != row.ID || ep.URL != row.Url || ep.Enabled || len(ep.EventTypes) != 1 || ep.EventTypes[0] != "order.created" ||
		ep.CreatedAt.Location() != time.UTC || !ep.CreatedAt.Equal(created) {
		t.Fatal("invalid endpoint projection")
	}
}
