package sql

import (
	"context"

	"github.com/yzgolden86/PivotFlow/internal/model"
)

func (s *SQLStore) PendingHybridHistoryByLane(ctx context.Context, lane string, limit int) ([]*model.HybridHistoryEvent, error) {
	limit = min(max(limit, 1), 100)
	rows, err := s.QueryContext(ctx, `SELECT id,event_id,lane,occurred_at,record_count,payload_json,payload_sha256 FROM hybrid_replication_outbox WHERE acknowledged=0 AND lane=? ORDER BY id LIMIT ?`, lane, limit)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	events := make([]*model.HybridHistoryEvent, 0)
	for rows.Next() {
		event := &model.HybridHistoryEvent{}
		if err := rows.Scan(&event.Sequence, &event.ID, &event.Lane, &event.OccurredAt, &event.RecordCount, &event.Payload, &event.PayloadSHA256); err != nil {
			return nil, err
		}
		events = append(events, event)
	}
	return events, rows.Err()
}
