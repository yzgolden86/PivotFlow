package storage

import (
	"context"
	"errors"
	"strconv"
	"sync"
	"time"

	"github.com/yzgolden86/PivotFlow/internal/model"
	sqlstore "github.com/yzgolden86/PivotFlow/internal/storage/sql"
)

var (
	errHybridReplicationUnavailable  = errors.New("hybrid replication primary unavailable")
	errHybridReplicationUnreplicated = errors.New("unreplicated local history")
)

type HybridReplicationCursor struct {
	Lane     string    `json:"lane"`
	Position string    `json:"position"`
	At       time.Time `json:"at"`
}

type HybridReplicationStats struct {
	Enabled               bool                          `json:"enabled"`
	GapCount              int                           `json:"gap_count"`
	OldestMissingAt       time.Time                     `json:"oldest_missing_at"`
	DurableCursor         HybridReplicationCursor       `json:"durable_cursor"`
	OutboxPending         int                           `json:"outbox_pending"`
	StateUnavailable      bool                          `json:"state_unavailable"`
	Replication           model.ReplicationRuntimeStats `json:"replication"`
	SettlementSeparate    bool                          `json:"settlement_separate"`
	LocalHistoryAuthority bool                          `json:"local_history_authority"`
}

func HybridReplicationGap() HybridReplicationStats {
	return HybridReplicationStats{}
}

type hybridReplicationOutbox struct {
	mu          sync.RWMutex
	state       model.HybridHistoryState
	unavailable bool
}

func newHybridReplicationOutbox(local *sqlstore.SQLStore) *hybridReplicationOutbox {
	outbox := &hybridReplicationOutbox{}
	outbox.refresh(local)
	return outbox
}

func (o *hybridReplicationOutbox) refresh(local *sqlstore.SQLStore) {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	var state model.HybridHistoryState
	err := errHybridReplicationUnavailable
	if local != nil {
		state, err = local.LoadHybridHistoryState(ctx)
	}
	o.mu.Lock()
	defer o.mu.Unlock()
	if err == nil {
		o.state = state
	}
	o.unavailable = err != nil
}

func (h *HybridStore) recordHistoryReplicationFailure(task *syncTask) {
	if h.replicationOutbox == nil || task == nil {
		return
	}
	h.historyReplicationMu.Lock()
	defer h.historyReplicationMu.Unlock()
	h.replicationOutbox.refresh(h.sqlite)
}

func (h *HybridStore) applyHistoryReplication(ctx context.Context, event *model.HybridHistoryEvent) error {
	if event == nil || h.mysql == nil {
		return errHybridReplicationUnavailable
	}
	if err := h.mysql.ApplyHybridHistory(ctx, event); err != nil {
		return err
	}
	h.historyReplicationMu.Lock()
	defer h.historyReplicationMu.Unlock()
	err := h.sqlite.AcknowledgeHybridHistory(ctx, event)
	h.replicationOutbox.refresh(h.sqlite)
	return err
}

func (h *HybridStore) ReplayHybridReplication(ctx context.Context, limit int) error {
	if h == nil || h.replicationOutbox == nil {
		return nil
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	h.historyReplayMu.Lock()
	defer h.historyReplayMu.Unlock()
	defer func() {
		h.historyReplicationMu.Lock()
		defer h.historyReplicationMu.Unlock()
		h.replicationOutbox.refresh(h.sqlite)
	}()
	limit = min(max(limit, 1), 100)
	var lanes [2][]*model.HybridHistoryEvent
	for index, lane := range []string{"logs", "request_traces"} {
		events, err := h.sqlite.PendingHybridHistoryByLane(ctx, lane, limit)
		if err != nil {
			return err
		}
		lanes[index] = events
	}
	var replayErr error
	for attempted := 0; attempted < limit; attempted++ {
		if err := ctx.Err(); err != nil {
			return errors.Join(replayErr, err)
		}
		lane := h.historyReplayNextLane
		if len(lanes[lane]) == 0 {
			lane = 1 - lane
		}
		if len(lanes[lane]) == 0 {
			break
		}
		event := lanes[lane][0]
		lanes[lane] = lanes[lane][1:]
		h.historyReplayNextLane = 1 - lane
		monitor := &h.logReplicationOperation
		if event.Lane == "request_traces" {
			monitor = &h.traceReplicationOperation
		}
		finish := monitor.Begin()
		err := h.applyHistoryReplication(ctx, event)
		finish(err)
		if err != nil {
			replayErr = errors.Join(replayErr, err)
		}
	}
	return replayErr
}

func (h *HybridStore) HybridReplicationGap() HybridReplicationStats {
	stats := HybridReplicationStats{
		Enabled: true, SettlementSeparate: true, LocalHistoryAuthority: true,
	}
	if h == nil || h.replicationOutbox == nil {
		stats.StateUnavailable = true
		return stats
	}
	h.replicationOutbox.mu.RLock()
	state := h.replicationOutbox.state
	stats.StateUnavailable = h.replicationOutbox.unavailable
	h.replicationOutbox.mu.RUnlock()
	stats.GapCount = state.Records
	stats.OutboxPending = state.Pending
	stats.DurableCursor.Lane = state.Cursor.Lane
	if stats.DurableCursor.Lane == "" {
		stats.DurableCursor.Lane = "request_traces"
	}
	if state.Cursor.Position > 0 {
		stats.DurableCursor.Position = strconv.FormatInt(state.Cursor.Position, 10)
		stats.DurableCursor.At = time.UnixMilli(state.Cursor.OccurredAt)
	}
	if state.OldestAt > 0 {
		stats.OldestMissingAt = time.UnixMilli(state.OldestAt)
	}
	stats.Replication = h.RequestTraceReplicationStats()
	return stats
}

func historyHasUnreplicatedRecords(stats HybridReplicationStats) bool {
	return stats.Enabled && (stats.OutboxPending > 0 || stats.StateUnavailable)
}
