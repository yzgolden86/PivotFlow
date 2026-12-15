package storage

import (
	"context"
	"path/filepath"
	"testing"
	"time"

	"github.com/yzgolden86/PivotFlow/internal/model"
	sqlstore "github.com/yzgolden86/PivotFlow/internal/storage/sql"
)

func reopenPrimaryForO06(t *testing.T, path string) *sqlstore.SQLStore {
	t.Helper()
	reopened, err := CreateSQLiteStore(path)
	if err != nil {
		t.Fatalf("open primary after restart: %v", err)
	}
	t.Cleanup(func() { _ = reopened.Close() })
	if _, err := reopened.(*sqlstore.SQLStore).ExecContext(context.Background(), "PRAGMA wal_checkpoint(TRUNCATE)"); err != nil {
		t.Fatalf("checkpoint replacement primary: %v", err)
	}
	return reopened.(*sqlstore.SQLStore)
}

func countRequestTraces(ctx context.Context, store *sqlstore.SQLStore, since, until time.Time) (int, error) {
	_, total, err := store.ListRequestTraces(ctx, since, until, 10, 0, nil)
	return total, err
}

func TestO06HybridReplicationGapCursorAndDurableOutbox(t *testing.T) {
	local := createTestSQLiteStore(t)
	primary := createTestSQLiteStore(t)
	h := newUnstartedHybridStore(local, primary, 4)
	t.Cleanup(func() { _ = h.Close() })
	ctx := context.Background()
	base := time.Now().Add(-time.Hour).Truncate(time.Millisecond)

	first := testRequestTrace("pf_req_o06_first", "first", "success", base, 0)
	second := testRequestTrace("pf_req_o06_second", "second", "success", base.Add(10*time.Millisecond), 0)
	third := testRequestTrace("pf_req_o06_third", "third", "success", base.Add(20*time.Millisecond), 0)
	if h.replicationOutbox == nil {
		h.replicationOutbox = newHybridReplicationOutbox(local)
	}
	if err := primary.Close(); err != nil {
		t.Fatalf("simulate primary outage: %v", err)
	}
	for _, trace := range []*model.RequestTrace{first, second, third} {
		if err := h.BatchAddRequestTraces(ctx, []*model.RequestTrace{trace}); err != nil {
			t.Fatalf("write trace %s: %v", trace.RequestID, err)
		}
	}
	for range 3 {
		task := <-h.syncCh
		h.recordHistoryReplicationFailure(task)
	}

	gap := h.HybridReplicationGap()
	if !gap.Enabled || gap.DurableCursor.Lane != "request_traces" || gap.DurableCursor.Position != "" {
		t.Fatalf("durable cursor must start at a stable empty position: %+v", gap)
	}
	if gap.GapCount != 3 || gap.OutboxPending != 3 {
		t.Fatalf("failed batches must remain in outbox: %+v", gap)
	}
	oldest := time.UnixMilli(first.StartedAt)
	if gap.OldestMissingAt.IsZero() || !gap.OldestMissingAt.Equal(oldest) {
		t.Fatalf("oldest missing position must identify the first local record: %+v", gap)
	}
	if gap.SettlementSeparate != true {
		t.Fatalf("token settlement must remain separate from history replication: %+v", gap)
	}
}

func TestO06HybridReplicationReplayAfterRestartIsIdempotent(t *testing.T) {
	local := createTestSQLiteStore(t)
	primaryPath := filepath.Join(t.TempDir(), "primary.db")
	primaryStore, err := CreateSQLiteStore(primaryPath)
	if err != nil {
		t.Fatal(err)
	}
	primary := primaryStore.(*sqlstore.SQLStore)
	h := newUnstartedHybridStore(local, primary, 4)
	t.Cleanup(func() { _ = h.Close() })
	ctx := context.Background()

	trace := testRequestTrace("pf_req_o06_replay", "replay", "success", time.Now(), 0)
	sentinel := testRequestTrace("pf_req_o06_restart_sentinel", "preexisting", "success", time.Now(), 0)
	if err := primary.BatchAddRequestTraces(ctx, []*model.RequestTrace{sentinel}); err != nil {
		t.Fatalf("seed primary before restart: %v", err)
	}
	if h.replicationOutbox == nil {
		h.replicationOutbox = newHybridReplicationOutbox(local)
	}
	if err := primary.Close(); err != nil {
		t.Fatalf("simulate primary outage: %v", err)
	}
	if err := h.BatchAddRequestTraces(ctx, []*model.RequestTrace{trace}); err != nil {
		t.Fatalf("write trace: %v", err)
	}
	task := <-h.syncCh
	h.recordHistoryReplicationFailure(task)
	gap := h.HybridReplicationGap()
	if gap.OutboxPending != 1 || gap.DurableCursor.Lane != "request_traces" || gap.OldestMissingAt.IsZero() {
		t.Fatalf("failure must leave a durable cursor and outbox entry: %+v", gap)
	}

	replay := reopenPrimaryForO06(t, primaryPath)
	h.mysql = replay
	if err := h.ReplayHybridReplication(ctx, 10); err != nil {
		t.Fatalf("replay outbox: %v", err)
	}
	if err := h.ReplayHybridReplication(ctx, 10); err != nil {
		t.Fatalf("second replay must be idempotent: %v", err)
	}
	after := h.HybridReplicationGap()
	if after.OutboxPending != 0 || after.GapCount != 0 || !after.OldestMissingAt.IsZero() {
		t.Fatalf("successful replay must clear the visible gap: %+v", after)
	}
	count, err := replay.CountLogs(ctx, time.Now().Add(-time.Hour), nil)
	if err != nil {
		t.Fatalf("count primary records: %v", err)
	}
	if count != 0 {
		t.Fatalf("request trace replay must not create ordinary log records: %d", count)
	}
	countTraces, err := countRequestTraces(ctx, replay, time.Now().Add(-time.Hour), time.Now().Add(time.Hour))
	if err != nil {
		t.Fatalf("count primary traces: %v", err)
	}
	if countTraces != 2 {
		t.Fatalf("replay duplicated or dropped the trace: %d", countTraces)
	}
	if got, err := replay.GetRequestTrace(ctx, sentinel.RequestID, nil); err != nil || got == nil {
		t.Fatalf("reopen did not preserve preexisting primary data: got=%+v err=%v", got, err)
	}
}

func TestO06HybridRetentionRejectsNilStore(t *testing.T) {
	var store *HybridStore
	if err := store.CleanupLogsBefore(context.Background(), time.Now()); err != errHybridReplicationUnavailable {
		t.Fatalf("expected unavailable replication, got %v", err)
	}
}

func TestO06HybridRetentionCannotPruneUnreplicatedRecords(t *testing.T) {
	local := createTestSQLiteStore(t)
	primary := createTestSQLiteStore(t)
	h := newUnstartedHybridStore(local, primary, 4)
	t.Cleanup(func() { _ = h.Close() })
	ctx := context.Background()
	cutoff := time.Now().Add(-time.Hour)
	trace := testRequestTrace("pf_req_o06_retention", "retention", "success", cutoff.Add(-time.Minute), 0)
	if h.replicationOutbox == nil {
		h.replicationOutbox = newHybridReplicationOutbox(local)
	}
	if err := primary.Close(); err != nil {
		t.Fatalf("simulate primary outage: %v", err)
	}
	if err := h.BatchAddRequestTraces(ctx, []*model.RequestTrace{trace}); err != nil {
		t.Fatalf("write trace: %v", err)
	}
	task := <-h.syncCh
	h.recordHistoryReplicationFailure(task)

	if err := h.CleanupLogsBefore(ctx, cutoff); err == nil {
		t.Fatal("cleanup silently pruned a record with an unreplicated primary gap")
	}
	got, err := local.GetRequestTrace(ctx, trace.RequestID, nil)
	if err != nil || got == nil {
		t.Fatalf("retention silently pruned an unreplicated record: got=%+v err=%v", got, err)
	}
}

func TestO06PureSQLiteHasNoHybridReplicationContract(t *testing.T) {
	local := createTestSQLiteStore(t)
	t.Cleanup(func() { _ = local.Close() })
	stats := local.StorageRuntimeStats()
	if stats.Mode != "sqlite" || stats.LogReplication.Enabled {
		t.Fatalf("pure SQLite must not report hybrid replication: %+v", stats)
	}
	gap := HybridReplicationStats{}
	if gap.Enabled || gap.LocalHistoryAuthority || gap.OutboxPending != 0 {
		t.Fatalf("pure SQLite must not require a hybrid outbox: %+v", gap)
	}
}
