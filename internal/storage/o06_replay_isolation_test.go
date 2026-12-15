package storage

import (
	"context"
	"database/sql"
	"path/filepath"
	"testing"
	"time"

	"github.com/yzgolden86/PivotFlow/internal/model"
	sqlstore "github.com/yzgolden86/PivotFlow/internal/storage/sql"
)

func TestO06FailedLogLaneDoesNotStarveRestartedTraces(t *testing.T) {
	ctx := context.Background()
	directory := t.TempDir()
	localPath, primaryPath := filepath.Join(directory, "local.db"), filepath.Join(directory, "primary.db")
	hybrid := newUnstartedHybridStore(openO06Store(t, localPath), openO06Store(t, primaryPath), 1)
	for range 4 {
		if err := hybrid.AddLog(ctx, &model.LogEntry{Time: model.JSONTime{Time: time.Now()}, Model: "rejected", StatusCode: 200}); err != nil {
			t.Fatal(err)
		}
	}
	trace := testRequestTrace("pf_req_o06_lane_isolation", "lane-isolation", "success", time.Now(), 0)
	if err := hybrid.BatchAddRequestTraces(ctx, []*model.RequestTrace{trace}); err != nil {
		t.Fatal(err)
	}
	if _, err := hybrid.mysql.ExecContext(ctx, `CREATE TRIGGER o06_reject_logs BEFORE INSERT ON logs BEGIN SELECT RAISE(ABORT,'synthetic-log-lane-failure'); END`); err != nil {
		t.Fatal(err)
	}
	if err := hybrid.Close(); err != nil {
		t.Fatal(err)
	}
	reopened := newUnstartedHybridStore(openO06Store(t, localPath), openO06Store(t, primaryPath), 1)
	t.Cleanup(func() { _ = reopened.Close() })
	if err := reopened.ReplayHybridReplication(ctx, 2); err == nil {
		t.Fatal("failed log lane was not reported")
	}
	stored, err := reopened.mysql.GetRequestTrace(ctx, trace.RequestID, nil)
	if err != nil || stored == nil {
		t.Fatalf("failing log backlog starved trace recovery: stored=%+v err=%v", stored, err)
	}
	gap := reopened.HybridReplicationGap()
	if gap.GapCount != 4 || gap.OutboxPending != 4 {
		t.Fatalf("failed logs were discarded: %+v", gap)
	}
	var cursor int64
	if err := reopened.sqlite.QueryRowContext(ctx, "SELECT COUNT(*) FROM hybrid_replication_cursors WHERE lane='logs'").Scan(&cursor); err != nil || cursor != 0 {
		t.Fatalf("failed logs advanced their cursor: count=%d err=%v", cursor, err)
	}
}

func TestO06SlowPrimaryRetentionDoesNotBlockLocalHistory(t *testing.T) {
	ctx := context.Background()
	hybrid := newUnstartedHybridStore(createTestSQLiteStore(t), createTestSQLiteStore(t), 2)
	t.Cleanup(func() { _ = hybrid.Close() })
	now := time.Now().Truncate(time.Millisecond)
	if err := hybrid.sqlite.AddLog(ctx, &model.LogEntry{Time: model.JSONTime{Time: now.Add(-time.Hour)}, Model: "old"}); err != nil {
		t.Fatal(err)
	}
	locked, release, released := make(chan struct{}), make(chan struct{}), make(chan error, 1)
	go func() {
		released <- hybrid.mysql.WithTransaction(ctx, func(_ *sql.Tx) error {
			close(locked)
			<-release
			return nil
		})
	}()
	<-locked
	defer func() { close(release); <-released }()
	cleanupDone := make(chan error, 1)
	cleanupCtx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	go func() { cleanupDone <- hybrid.CleanupLogsBefore(cleanupCtx, now) }()
	deadline := time.Now().Add(2 * time.Second)
	for {
		count, err := hybrid.sqlite.CountLogs(ctx, now.Add(-2*time.Hour), nil)
		if err != nil {
			t.Fatal(err)
		}
		if count == 0 {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("retention did not finish local deletion")
		}
		time.Sleep(10 * time.Millisecond)
	}
	written := make(chan error, 1)
	writeCtx, cancelWrite := context.WithTimeout(ctx, time.Second)
	defer cancelWrite()
	go func() {
		if err := hybrid.AddLog(writeCtx, &model.LogEntry{Time: model.JSONTime{Time: now.Add(time.Millisecond)}, Model: "new"}); err != nil {
			written <- err
			return
		}
		trace := testRequestTrace("pf_req_o06_slow_cleanup", "slow-cleanup", "success", now.Add(time.Millisecond), 0)
		written <- hybrid.BatchAddRequestTraces(writeCtx, []*model.RequestTrace{trace})
	}()
	select {
	case err := <-written:
		if err != nil {
			t.Fatalf("local history failed during primary retention: %v", err)
		}
		if gap := hybrid.HybridReplicationGap(); gap.GapCount != 2 {
			t.Fatalf("local history not durable during primary cleanup: %+v", gap)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("slow primary retention blocked local history/outbox commit")
	}
}

func TestO06StartupSynchronizesChannelDeletionGeneration(t *testing.T) {
	ctx := context.Background()
	local, primary := createTestSQLiteStore(t), createTestSQLiteStore(t)
	hybrid := newUnstartedHybridStore(local, primary, 2)
	t.Cleanup(func() { _ = hybrid.Close() })
	for _, store := range []*sqlstore.SQLStore{local, primary} {
		if _, err := store.CreateConfig(ctx, &model.Config{ID: 301, Name: "generation", URLs: model.ChannelURLs{{URL: "https://synthetic.example"}}}); err != nil {
			t.Fatal(err)
		}
	}
	if err := primary.DeleteConfig(ctx, 301); err != nil {
		t.Fatal(err)
	}
	if _, err := primary.CreateConfig(ctx, &model.Config{ID: 301, Name: "recreated", URLs: model.ChannelURLs{{URL: "https://synthetic.example"}}}); err != nil {
		t.Fatal(err)
	}
	if err := NewSyncManager(primary, local).RestoreOnStartup(ctx, 0); err != nil {
		t.Fatal(err)
	}
	if err := hybrid.AddLog(ctx, &model.LogEntry{Time: model.JSONTime{Time: time.Now()}, ChannelID: 301, StatusCode: 200, Model: "new-generation"}); err != nil {
		t.Fatal(err)
	}
	if err := hybrid.ReplayHybridReplication(ctx, 2); err != nil {
		t.Fatal(err)
	}
	logs, err := primary.ListLogs(ctx, time.Now().Add(-time.Hour), 10, 0, nil)
	if err != nil || len(logs) != 1 || logs[0].Model != "new-generation" {
		t.Fatalf("configuration recovery lost fresh generation logs: logs=%+v err=%v", logs, err)
	}
}
