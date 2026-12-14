package store

import (
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgtype"
)

func TestCleanupRejectsInvalidBoundsBeforeDatabaseAccess(t *testing.T) {
	s := &Store{}
	tenant := pgtype.UUID{Valid: true}
	for _, tc := range []struct {
		tenant    pgtype.UUID
		retention time.Duration
		batch     int32
	}{
		{pgtype.UUID{}, MinCleanupRetention, 1},
		{tenant, MinCleanupRetention - time.Nanosecond, 1},
		{tenant, MinCleanupRetention, 0},
		{tenant, MinCleanupRetention, MaxCleanupBatch + 1},
	} {
		if got, err := s.Cleanup(t.Context(), tc.tenant, tc.retention, tc.batch, true); err == nil || got != (CleanupResult{}) {
			t.Fatal("invalid configuration reached cleanup")
		}
	}
}
