package store

import (
	"context"
	"fmt"
)

// QueueStats is a trusted process-wide view with state labels only.
func (s *Store) QueueStats(ctx context.Context) (map[string]int64, float64, error) {
	ctx, cancel := context.WithTimeout(ctx, s.timeout)
	defer cancel()
	rows, err := s.queries.QueueCounts(ctx)
	if err != nil {
		return nil, 0, fmt.Errorf("query queue depth: %w", err)
	}
	oldest, err := s.queries.OldestDueSeconds(ctx)
	if err != nil {
		return nil, 0, fmt.Errorf("query due age: %w", err)
	}
	counts := make(map[string]int64, len(rows))
	for _, row := range rows {
		counts[row.State] = row.Depth
	}
	return counts, oldest, nil
}
