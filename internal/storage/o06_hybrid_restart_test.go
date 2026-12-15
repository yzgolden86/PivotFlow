package storage

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/yzgolden86/PivotFlow/internal/model"
	sqlstore "github.com/yzgolden86/PivotFlow/internal/storage/sql"
	"github.com/yzgolden86/PivotFlow/internal/util"
)

func TestO06PendingHistorySurvivesStoreRestart(t *testing.T) {
	ctx := context.Background()
	directory := t.TempDir()
	localPath := filepath.Join(directory, "local.db")
	primaryPath := filepath.Join(directory, "primary.db")
	local := openO06Store(t, localPath)
	primary := openO06Store(t, primaryPath)
	hybrid := newUnstartedHybridStore(local, primary, 1)
	base := time.Now().Add(-time.Hour).Truncate(time.Millisecond)
	for index := range 3 {
		trace := testRequestTrace(fmt.Sprintf("pf_req_o06_restart_%d", index), "restart", "success", base.Add(time.Duration(index)*time.Millisecond), 0)
		if err := hybrid.BatchAddRequestTraces(ctx, []*model.RequestTrace{trace}); err != nil {
			t.Fatal(err)
		}
	}
	if err := hybrid.Close(); err != nil {
		t.Fatal(err)
	}

	reopened := newUnstartedHybridStore(openO06Store(t, localPath), openO06Store(t, primaryPath), 1)
	t.Cleanup(func() { _ = reopened.Close() })
	gap := reopened.HybridReplicationGap()
	if gap.GapCount != 3 || gap.OutboxPending != 3 || !gap.OldestMissingAt.Equal(base) {
		t.Fatalf("restart lost unsent/overflowed history: %+v", gap)
	}
	if err := reopened.CleanupLogsBefore(ctx, time.Now()); err == nil {
		t.Fatal("restart allowed retention to erase pending history")
	}
	if err := reopened.ReplayHybridReplication(ctx, 2); err != nil {
		t.Fatal(err)
	}
	if pending := reopened.HybridReplicationGap().OutboxPending; pending != 1 {
		t.Fatalf("bounded replay pending=%d, want 1", pending)
	}
	if err := reopened.ReplayHybridReplication(ctx, 2); err != nil {
		t.Fatal(err)
	}
	if err := reopened.ReplayHybridReplication(ctx, 2); err != nil {
		t.Fatal(err)
	}
	_, count, err := reopened.mysql.ListRequestTraces(ctx, base.Add(-time.Minute), time.Now(), 10, 0, nil)
	if err != nil || count != 3 {
		t.Fatalf("replayed request histories count=%d err=%v", count, err)
	}
	acknowledged := reopened.HybridReplicationGap()
	if acknowledged.GapCount != 0 || acknowledged.DurableCursor.Position == "" {
		t.Fatalf("confirmed replay missing durable cursor: %+v", acknowledged)
	}
	if err := reopened.Close(); err != nil {
		t.Fatal(err)
	}
	again := newUnstartedHybridStore(openO06Store(t, localPath), openO06Store(t, primaryPath), 1)
	t.Cleanup(func() { _ = again.Close() })
	if got := again.HybridReplicationGap(); got.GapCount != 0 || got.DurableCursor.Position != acknowledged.DurableCursor.Position {
		t.Fatalf("restart lost confirmed cursor: %+v", got)
	}
}

func TestO06OrdinaryLogFailureRemainsReplayable(t *testing.T) {
	local := createTestSQLiteStore(t)
	primary := createTestSQLiteStore(t)
	hybrid := newUnstartedHybridStore(local, primary, 2)
	t.Cleanup(func() { _ = hybrid.Close() })
	ctx := context.Background()
	entry := &model.LogEntry{Time: model.JSONTime{Time: time.Now()}, RequestID: "pf_req_o06_failed_log", AttemptNumber: 1, StatusCode: 200, Model: "synthetic"}
	if err := hybrid.AddLog(ctx, entry); err != nil {
		t.Fatal(err)
	}
	if err := primary.Close(); err != nil {
		t.Fatal(err)
	}
	hybrid.executeSyncTask(<-hybrid.syncCh)
	if gap := hybrid.HybridReplicationGap(); gap.GapCount != 1 {
		t.Fatalf("ordinary log failure disappeared from recovery state: %+v", gap)
	}
}

func TestO06LostAcknowledgementReplaysLogExactlyOnce(t *testing.T) {
	ctx := context.Background()
	local := createTestSQLiteStore(t)
	primary := createTestSQLiteStore(t)
	hybrid := newUnstartedHybridStore(local, primary, 1)
	t.Cleanup(func() { _ = hybrid.Close() })
	when := time.UnixMilli(time.Now().Add(-time.Minute).UnixMilli()/1000*1000 + 123)
	entry := &model.LogEntry{
		Time: model.JSONTime{Time: when}, RequestID: "pf_req_o06_commit_unknown", AttemptNumber: 1,
		StatusCode: 200, Model: "synthetic", APIKeyUsed: "synthetic-key-o06-secret",
		InputTokens: 7, Cost: 0.25, CostDetailJSON: `{"input":0.25}`,
		DebugData: &model.DebugLogEntry{ReqBody: []byte("synthetic-private-body")},
	}
	if err := hybrid.AddLog(ctx, entry); err != nil {
		t.Fatal(err)
	}
	events, err := local.PendingHybridHistory(ctx, 1)
	if err != nil || len(events) != 1 {
		t.Fatalf("pending events=%d err=%v", len(events), err)
	}
	if strings.Contains(events[0].Payload, entry.APIKeyUsed) || strings.Contains(events[0].Payload, "synthetic-private-body") {
		t.Fatal("durable replay payload retained a raw key or request body")
	}
	if err := primary.ApplyHybridHistory(ctx, events[0]); err != nil {
		t.Fatal(err)
	}
	if err := hybrid.ReplayHybridReplication(ctx, 1); err != nil {
		t.Fatal(err)
	}
	if err := hybrid.ReplayHybridReplication(ctx, 1); err != nil {
		t.Fatal(err)
	}
	logs, err := primary.ListLogs(ctx, when.Add(-time.Minute), 10, 0, nil)
	if err != nil || len(logs) != 1 {
		t.Fatalf("ambiguous commit duplicated logs: count=%d err=%v", len(logs), err)
	}
	if got := logs[0]; !got.Time.Equal(when) || got.InputTokens != 7 || got.Cost != 0.25 || got.APIKeyHash != util.HashAPIKey(entry.APIKeyUsed) || got.APIKeyUsed != util.MaskAPIKey(entry.APIKeyUsed) || got.CostDetailJSON != entry.CostDetailJSON {
		t.Fatalf("replay changed stored log evidence: %+v", got)
	}
	var settlements int
	if err := primary.QueryRowContext(ctx, "SELECT COUNT(*) FROM token_settlements").Scan(&settlements); err != nil || settlements != 0 {
		t.Fatalf("history replay affected token settlements: count=%d err=%v", settlements, err)
	}
}

func TestO06LaterAcknowledgementCannotSkipEarlierGap(t *testing.T) {
	ctx := context.Background()
	hybrid := newUnstartedHybridStore(createTestSQLiteStore(t), createTestSQLiteStore(t), 3)
	t.Cleanup(func() { _ = hybrid.Close() })
	for index := range 2 {
		trace := testRequestTrace(fmt.Sprintf("pf_req_o06_order_%d", index), "ordering", "success", time.Now().Add(time.Duration(index)*time.Millisecond), 0)
		if err := hybrid.BatchAddRequestTraces(ctx, []*model.RequestTrace{trace}); err != nil {
			t.Fatal(err)
		}
	}
	events, err := hybrid.sqlite.PendingHybridHistory(ctx, 2)
	if err != nil || len(events) != 2 {
		t.Fatalf("pending=%d err=%v", len(events), err)
	}
	if err := hybrid.applyHistoryReplication(ctx, events[1]); err != nil {
		t.Fatal(err)
	}
	if gap := hybrid.HybridReplicationGap(); gap.DurableCursor.Position != "" || gap.GapCount != 1 {
		t.Fatalf("later success skipped earlier gap: %+v", gap)
	}
	if err := hybrid.applyHistoryReplication(ctx, events[0]); err != nil {
		t.Fatal(err)
	}
	if gap := hybrid.HybridReplicationGap(); gap.GapCount != 0 || gap.DurableCursor.Position != fmt.Sprint(events[1].Sequence) {
		t.Fatalf("cursor did not advance across confirmed entries: %+v", gap)
	}
}

func TestO06OutboxWriteFailureRollsBackLocalHistory(t *testing.T) {
	ctx := context.Background()
	hybrid := newUnstartedHybridStore(createTestSQLiteStore(t), createTestSQLiteStore(t), 1)
	t.Cleanup(func() { _ = hybrid.Close() })
	if _, err := hybrid.sqlite.ExecContext(ctx, `CREATE TRIGGER o06_fail_outbox BEFORE INSERT ON hybrid_replication_outbox BEGIN SELECT RAISE(ABORT,'synthetic-outbox-write-failure'); END`); err != nil {
		t.Fatal(err)
	}
	trace := testRequestTrace("pf_req_o06_atomic", "atomic", "success", time.Now(), 0)
	if err := hybrid.BatchAddRequestTraces(ctx, []*model.RequestTrace{trace}); err == nil {
		t.Fatal("outbox write failure was reported as success")
	}
	if got, err := hybrid.sqlite.GetRequestTrace(ctx, trace.RequestID, nil); err != nil || got != nil {
		t.Fatalf("local history committed without recovery event: got=%+v err=%v", got, err)
	}
	if len(hybrid.syncCh) != 0 {
		t.Fatal("failed local transaction queued remote writes")
	}
}

func TestO06StartupRecoveryPreservesPendingLocalLogs(t *testing.T) {
	ctx := context.Background()
	hybrid := newUnstartedHybridStore(createTestSQLiteStore(t), createTestSQLiteStore(t), 1)
	t.Cleanup(func() { _ = hybrid.Close() })
	entry := &model.LogEntry{Time: model.JSONTime{Time: time.Now()}, RequestID: "pf_req_o06_startup", StatusCode: 200, Model: "local-only"}
	if err := hybrid.AddLog(ctx, entry); err != nil {
		t.Fatal(err)
	}
	if err := NewSyncManager(hybrid.mysql, hybrid.sqlite).restoreLogsSnapshot(ctx, 7); !errors.Is(err, errHybridReplicationUnreplicated) {
		t.Fatalf("pending local logs did not block snapshot replacement: %v", err)
	}
	count, err := hybrid.sqlite.CountLogs(ctx, time.Now().Add(-time.Hour), nil)
	if err != nil || count != 1 {
		t.Fatalf("startup deleted authoritative unsent logs: count=%d err=%v", count, err)
	}
}

func TestO06RejectsInvalidRecoveryEnvelopesWithoutReceipts(t *testing.T) {
	ctx := context.Background()
	local, primary := createTestSQLiteStore(t), createTestSQLiteStore(t)
	t.Cleanup(func() { _ = local.Close(); _ = primary.Close() })
	trace := testRequestTrace("pf_req_o06_envelope", "validation", "success", time.Now(), 0)
	valid, err := local.AppendHybridRequestTraces(ctx, []*model.RequestTrace{trace})
	if err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"nil", "empty_id", "wrong_lane", "wrong_count", "empty_payload", "checksum"} {
		t.Run(name, func(t *testing.T) {
			defer func() {
				if recovered := recover(); recovered != nil {
					t.Errorf("invalid event panicked: %v", recovered)
				}
			}()
			event := *valid
			event.ID += "_" + name
			switch name {
			case "nil":
				if err := primary.ApplyHybridHistory(ctx, nil); err == nil {
					t.Fatal("nil recovery event accepted")
				}
				return
			case "empty_id":
				event.ID = ""
			case "wrong_lane":
				event.Lane = "logs"
			case "wrong_count":
				event.RecordCount++
			case "empty_payload":
				event.Payload = `{}`
				digest := sha256.Sum256([]byte(event.Payload))
				event.PayloadSHA256 = hex.EncodeToString(digest[:])
			case "checksum":
				event.Payload += " "
			}
			if err := primary.ApplyHybridHistory(ctx, &event); err == nil {
				t.Fatal("invalid recovery event accepted")
			}
			var receipts int
			if err := primary.QueryRowContext(ctx, "SELECT COUNT(*) FROM hybrid_replication_receipts").Scan(&receipts); err != nil || receipts != 0 {
				t.Fatalf("invalid event persisted a receipt: count=%d err=%v", receipts, err)
			}
		})
	}
}

func TestO06RemoteWriteFailureRollsBackReceipt(t *testing.T) {
	ctx := context.Background()
	hybrid := newUnstartedHybridStore(createTestSQLiteStore(t), createTestSQLiteStore(t), 1)
	t.Cleanup(func() { _ = hybrid.Close() })
	if _, err := hybrid.mysql.ExecContext(ctx, `CREATE TRIGGER o06_fail_log BEFORE INSERT ON logs BEGIN SELECT RAISE(ABORT,'synthetic-log-write-failure'); END`); err != nil {
		t.Fatal(err)
	}
	if err := hybrid.AddLog(ctx, &model.LogEntry{Time: model.JSONTime{Time: time.Now()}, Model: "synthetic"}); err != nil {
		t.Fatal(err)
	}
	if err := hybrid.ReplayHybridReplication(ctx, 1); err == nil {
		t.Fatal("remote write failure reported success")
	}
	var receipts int
	if err := hybrid.mysql.QueryRowContext(ctx, "SELECT COUNT(*) FROM hybrid_replication_receipts").Scan(&receipts); err != nil || receipts != 0 {
		t.Fatalf("failed history insert committed a receipt: count=%d err=%v", receipts, err)
	}
	if _, err := hybrid.mysql.ExecContext(ctx, "DROP TRIGGER o06_fail_log"); err != nil {
		t.Fatal(err)
	}
	if err := hybrid.ReplayHybridReplication(ctx, 1); err != nil {
		t.Fatal(err)
	}
	if gap := hybrid.HybridReplicationGap(); gap.GapCount != 0 {
		t.Fatalf("repaired remote failed to recover: %+v", gap)
	}
}

func TestO06WorkerRecoversAfterStateReadFailure(t *testing.T) {
	ctx := context.Background()
	local, primary := createTestSQLiteStore(t), createTestSQLiteStore(t)
	trace := testRequestTrace("pf_req_o06_state_retry", "state-retry", "success", time.Now(), 0)
	if _, err := local.AppendHybridRequestTraces(ctx, []*model.RequestTrace{trace}); err != nil {
		t.Fatal(err)
	}
	if _, err := local.ExecContext(ctx, "ALTER TABLE hybrid_replication_outbox RENAME TO o06_unavailable_outbox"); err != nil {
		t.Fatal(err)
	}
	hybrid := NewHybridStore(local, primary)
	t.Cleanup(func() { _ = hybrid.Close() })
	if gap := hybrid.HybridReplicationGap(); !gap.StateUnavailable {
		t.Fatalf("initial read failure was hidden: %+v", gap)
	}
	if _, err := local.ExecContext(ctx, "ALTER TABLE o06_unavailable_outbox RENAME TO hybrid_replication_outbox"); err != nil {
		t.Fatal(err)
	}
	deadline := time.NewTimer(5 * time.Second)
	defer deadline.Stop()
	poll := time.NewTicker(20 * time.Millisecond)
	defer poll.Stop()
	for {
		gap := hybrid.HybridReplicationGap()
		if !gap.StateUnavailable && gap.GapCount == 0 && gap.DurableCursor.Position != "" {
			if stored, err := primary.GetRequestTrace(ctx, trace.RequestID, nil); err != nil || stored == nil {
				t.Fatalf("worker acknowledged an absent trace: got=%+v err=%v", stored, err)
			}
			return
		}
		select {
		case <-poll.C:
		case <-deadline.C:
			t.Fatalf("repaired local state never retried: %+v", gap)
		}
	}
}

func TestO06AbandonedQueueSurvivesProcessExit(t *testing.T) {
	const directoryKey = "PIVOTFLOW_O06_PROCESS_FIXTURE"
	if directory := os.Getenv(directoryKey); directory != "" {
		hybrid := newUnstartedHybridStore(openO06Store(t, filepath.Join(directory, "local.db")), openO06Store(t, filepath.Join(directory, "primary.db")), 0)
		ctx := context.Background()
		if err := hybrid.AddLog(ctx, &model.LogEntry{Time: model.JSONTime{Time: time.Now()}, RequestID: "pf_req_o06_process", Model: "synthetic", StatusCode: 200}); err != nil {
			t.Fatal(err)
		}
		trace := testRequestTrace("pf_req_o06_process", "process-exit", "success", time.Now(), 0)
		if err := hybrid.BatchAddRequestTraces(ctx, []*model.RequestTrace{trace}); err != nil {
			t.Fatal(err)
		}
		os.Exit(0)
	}
	directory := t.TempDir()
	executable, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	command := exec.CommandContext(ctx, executable, "-test.run=^TestO06AbandonedQueueSurvivesProcessExit$", "-test.count=1")
	command.Env = append(os.Environ(), directoryKey+"="+directory)
	if output, err := command.CombinedOutput(); err != nil {
		t.Fatalf("fixture process failed: %v\n%s", err, output)
	}
	hybrid := newUnstartedHybridStore(openO06Store(t, filepath.Join(directory, "local.db")), openO06Store(t, filepath.Join(directory, "primary.db")), 1)
	t.Cleanup(func() { _ = hybrid.Close() })
	if gap := hybrid.HybridReplicationGap(); gap.GapCount != 2 || gap.OutboxPending != 2 {
		t.Fatalf("process exit lost pending local history: %+v", gap)
	}
	if err := hybrid.ReplayHybridReplication(ctx, 10); err != nil {
		t.Fatal(err)
	}
	if err := hybrid.ReplayHybridReplication(ctx, 10); err != nil {
		t.Fatal(err)
	}
	if count, err := hybrid.mysql.CountLogs(ctx, time.Now().Add(-time.Hour), nil); err != nil || count != 1 {
		t.Fatalf("process recovery logs=%d err=%v", count, err)
	}
	if trace, err := hybrid.mysql.GetRequestTrace(ctx, "pf_req_o06_process", nil); err != nil || trace == nil {
		t.Fatalf("process recovery trace=%+v err=%v", trace, err)
	}
	if gap := hybrid.HybridReplicationGap(); gap.GapCount != 0 || gap.DurableCursor.Position == "" {
		t.Fatalf("process recovery did not acknowledge history: %+v", gap)
	}
}

func TestO06CancelledReplayLeavesPendingHistory(t *testing.T) {
	hybrid := newUnstartedHybridStore(createTestSQLiteStore(t), createTestSQLiteStore(t), 1)
	t.Cleanup(func() { _ = hybrid.Close() })
	trace := testRequestTrace("pf_req_o06_cancel", "cancel", "success", time.Now(), 0)
	if err := hybrid.BatchAddRequestTraces(context.Background(), []*model.RequestTrace{trace}); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if err := hybrid.ReplayHybridReplication(ctx, 1); err == nil {
		t.Fatal("cancelled replay reported success")
	}
	if gap := hybrid.HybridReplicationGap(); gap.GapCount != 1 {
		t.Fatalf("cancelled replay lost pending history: %+v", gap)
	}
}

func openO06Store(t *testing.T, path string) *sqlstore.SQLStore {
	t.Helper()
	store, err := CreateSQLiteStore(path)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = store.Close() })
	return store.(*sqlstore.SQLStore)
}
