package store

import (
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgtype"

	"relay.local/relay/internal/store/db"
)

func TestEnvelope(t *testing.T) {
	accepted := time.Date(2026, 12, 14, 8, 0, 0, 123456000, time.FixedZone("local", 7*3600))
	body, err := envelope("order.created", accepted, []byte(`{"amount":9007199254740993,"entries":[1.00,2e99]}`))
	const expected = `{"type":"order.created","timestamp":"2026-12-14T01:00:00.123456Z","data":{"amount":9007199254740993,"entries":[1.00,2e99]}}`
	if err != nil || string(body) != expected {
		t.Fatal("envelope changed UTC precision or numeric data")
	}
	if _, err := envelope("order.created", accepted, []byte("{")); err == nil {
		t.Fatal("invalid data encoded")
	}
}

func TestDeliveryAndAttemptProjection(t *testing.T) {
	at := pgtype.Timestamptz{Time: time.Date(2026, 12, 14, 8, 0, 0, 0, time.FixedZone("local", 7*3600)), Valid: true}
	d := delivery(db.GetDeliveryRow{CreatedAt: at, UpdatedAt: at, NextAttemptAt: at})
	if d.NextAttemptAt == nil || d.NextAttemptAt.Location() != time.UTC || !d.NextAttemptAt.Equal(at.Time) || d.LastErrorCode != nil {
		t.Fatal("invalid delivery projection")
	}
	a := attempt(db.ListAttemptsRow{StartedAt: at, FinishedAt: at, DurationMs: pgtype.Int4{Valid: true}})
	if a.FinishedAt == nil || a.FinishedAt.Location() != time.UTC || !a.FinishedAt.Equal(at.Time) || a.DurationMS == nil || *a.DurationMS != 0 || a.HTTPStatus != nil || a.ErrorCode != nil {
		t.Fatal("missing vs zero attempt fields lost")
	}
}
