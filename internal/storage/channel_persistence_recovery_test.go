package storage

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"path/filepath"
	"testing"
	"time"

	"github.com/yzgolden86/PivotFlow/internal/model"
	sqlstore "github.com/yzgolden86/PivotFlow/internal/storage/sql"
)

func TestChannelPersistenceCSVRecreationReplicatesOnlyNewGenerationAfterRestart(t *testing.T) {
	ctx := context.Background()
	directory := t.TempDir()
	localPath, primaryPath := filepath.Join(directory, "local.db"), filepath.Join(directory, "primary.db")
	local, primary := o06ReviewOpen(t, localPath), o06ReviewOpen(t, primaryPath)
	hybrid := newUnstartedHybridStore(local, primary, 4)
	config, err := hybrid.CreateConfig(ctx, &model.Config{ID: 901, Name: "csv-recreation", Enabled: true, URLs: model.ChannelURLs{{URL: "https://review.example"}}})
	if err != nil {
		t.Fatal(err)
	}
	if err := hybrid.AddLog(ctx, o06ReviewLog(config.ID, 200, time.Now(), "")); err != nil {
		t.Fatal(err)
	}
	if err := hybrid.DeleteConfig(ctx, config.ID); err != nil {
		t.Fatal(err)
	}
	if _, _, err := hybrid.ImportChannelBatch(ctx, []*model.ChannelWithKeys{{Config: config}}); err != nil {
		t.Fatal(err)
	}
	entry := o06ReviewLog(config.ID, 200, time.Now(), "")
	entry.Model = "new-generation"
	if err := hybrid.AddLog(ctx, entry); err != nil {
		t.Fatal(err)
	}
	var localCount int
	if err := local.QueryRowContext(ctx, "SELECT COUNT(*) FROM logs WHERE channel_id=?", config.ID).Scan(&localCount); err != nil {
		t.Fatal(err)
	}
	if localCount != 1 {
		t.Fatalf("new generation history lost before restart: count=%d", localCount)
	}
	if err := hybrid.Close(); err != nil {
		t.Fatal(err)
	}
	reopened := newUnstartedHybridStore(o06ReviewOpen(t, localPath), o06ReviewOpen(t, primaryPath), 4)
	t.Cleanup(func() { _ = reopened.Close() })
	for range 2 {
		if err := reopened.ReplayHybridReplication(ctx, 4); err != nil {
			t.Fatal(err)
		}
	}
	logs, err := reopened.mysql.ListLogs(ctx, time.Now().Add(-time.Hour), 10, 0, nil)
	if err != nil || len(logs) != 1 || logs[0].Model != "new-generation" {
		t.Fatalf("old generation replayed or new one lost: logs=%+v err=%v", logs, err)
	}
	if pending := reopened.HybridReplicationGap().OutboxPending; pending != 0 {
		t.Fatalf("replication pending=%d", pending)
	}
}

func TestChannelPersistenceRuntimeMirrorRepairsGeneration(t *testing.T) {
	for _, mode := range []string{"transaction_recreation", "failed_delete_mirror"} {
		t.Run(mode, func(t *testing.T) {
			ctx := context.Background()
			local := o06ReviewOpen(t, filepath.Join(t.TempDir(), "local.db"))
			primary := o06ReviewOpen(t, filepath.Join(t.TempDir(), "primary.db"))
			hybrid := newUnstartedHybridStore(local, primary, 4)
			t.Cleanup(func() { _ = hybrid.Close() })
			config, err := hybrid.CreateConfig(ctx, &model.Config{ID: 902, Name: "runtime-recreation", Enabled: true, URLs: model.ChannelURLs{{URL: "https://review.example"}}})
			if err != nil {
				t.Fatal(err)
			}
			if err := hybrid.AddLog(ctx, o06ReviewLog(config.ID, 200, time.Now(), "")); err != nil {
				t.Fatal(err)
			}
			if mode == "transaction_recreation" {
				err = WithConfigurationTransaction(ctx, hybrid, func(ctx context.Context, store Store) error {
					if err := store.DeleteConfig(ctx, config.ID); err != nil {
						return err
					}
					_, err := store.CreateConfig(ctx, config)
					return err
				})
			} else {
				if _, err := local.ExecContext(ctx, `CREATE TRIGGER review_delete_fault BEFORE DELETE ON channels BEGIN SELECT RAISE(ABORT,'local mirror unavailable'); END`); err != nil {
					t.Fatal(err)
				}
				if err := hybrid.DeleteConfig(ctx, config.ID); err != nil {
					t.Fatal(err)
				}
				if _, err := local.ExecContext(ctx, "DROP TRIGGER review_delete_fault"); err != nil {
					t.Fatal(err)
				}
				_, err = hybrid.CreateConfig(ctx, config)
			}
			if err != nil {
				t.Fatal(err)
			}
			entry := o06ReviewLog(config.ID, 200, time.Now(), "")
			entry.Model = "current-generation"
			if err := hybrid.AddLog(ctx, entry); err != nil {
				t.Fatal(err)
			}
			if err := hybrid.ReplayHybridReplication(ctx, 4); err != nil {
				t.Fatal(err)
			}
			logs, err := primary.ListLogs(ctx, time.Now().Add(-time.Hour), 10, 0, nil)
			if err != nil || len(logs) != 1 || logs[0].Model != "current-generation" {
				t.Fatalf("acknowledged a missing new generation: logs=%+v err=%v pending=%d", logs, err, hybrid.HybridReplicationGap().OutboxPending)
			}
			var localCount int
			if err := local.QueryRowContext(ctx, "SELECT COUNT(*) FROM logs WHERE channel_id=?", config.ID).Scan(&localCount); err != nil || localCount != 1 {
				t.Fatalf("mirror retained prior generation history: count=%d err=%v", localCount, err)
			}
		})
	}
}

func TestChannelPersistenceFutureGenerationStaysPending(t *testing.T) {
	ctx := context.Background()
	local := o06ReviewOpen(t, filepath.Join(t.TempDir(), "local.db"))
	primary := o06ReviewOpen(t, filepath.Join(t.TempDir(), "primary.db"))
	for _, store := range []*sqlstore.SQLStore{local, primary} {
		o06ReviewConfig(t, store, 903)
	}
	if err := local.DeleteConfig(ctx, 903); err != nil {
		t.Fatal(err)
	}
	o06ReviewConfig(t, local, 903)
	event, err := local.AppendHybridLogs(ctx, []*model.LogEntry{o06ReviewLog(903, 200, time.Now(), "")})
	if err != nil {
		t.Fatal(err)
	}
	if err := primary.ApplyHybridHistory(ctx, event); err == nil {
		t.Fatal("future channel generation was confirmed before primary configuration recovery")
	}
	var receipts int
	if err := primary.QueryRowContext(ctx, "SELECT COUNT(*) FROM hybrid_replication_receipts").Scan(&receipts); err != nil || receipts != 0 {
		t.Fatalf("future event left a receipt: count=%d err=%v", receipts, err)
	}
	if err := primary.DeleteConfig(ctx, 903); err != nil {
		t.Fatal(err)
	}
	o06ReviewConfig(t, primary, 903)
	if err := primary.ApplyHybridHistory(ctx, event); err != nil {
		t.Fatal(err)
	}
}

func TestChannelPersistenceExplicitOverwriteInvalidatesRevision(t *testing.T) {
	ctx := context.Background()
	store := createTestSQLiteStore(t)
	t.Cleanup(func() { _ = store.Close() })
	before := o06ReviewConfig(t, store, 904)
	replacement := before.Clone()
	replacement.Name = "replacement"
	after, err := store.CreateConfig(ctx, replacement)
	if err != nil {
		t.Fatal(err)
	}
	if after.Revision <= before.Revision {
		t.Fatalf("explicit overwrite reused revision: before=%d after=%d", before.Revision, after.Revision)
	}
	stale := before.Clone()
	stale.ExpectedRevision = before.Revision
	if _, err := store.UpdateConfig(ctx, before.ID, stale); !errors.Is(err, sqlstore.ErrConfigRevisionConflict) {
		t.Fatalf("stale explicit replacement update: %v", err)
	}
}

func TestChannelPersistenceRecreationRevisionSurvivesRestart(t *testing.T) {
	for _, mode := range []string{"create", "csv"} {
		t.Run(mode, func(t *testing.T) {
			ctx := context.Background()
			path := filepath.Join(t.TempDir(), "revision.db")
			store := o06ReviewOpen(t, path)
			before := o06ReviewConfig(t, store, 905)
			before, err := store.UpdateConfigPriority(ctx, before.ID, 3, before.Revision)
			if err != nil {
				t.Fatal(err)
			}
			if err := store.DeleteConfig(ctx, before.ID); err != nil {
				t.Fatal(err)
			}
			if err := store.Close(); err != nil {
				t.Fatal(err)
			}
			store = o06ReviewOpen(t, path)
			if mode == "create" {
				_, err = store.CreateConfig(ctx, before)
			} else {
				_, _, err = store.ImportChannelBatch(ctx, []*model.ChannelWithKeys{{Config: before}})
			}
			if err != nil {
				t.Fatal(err)
			}
			recreated, err := store.GetConfig(ctx, before.ID)
			if err != nil {
				t.Fatal(err)
			}
			if recreated.Revision <= before.Revision {
				t.Errorf("recreated revision=%d must exceed deleted revision=%d", recreated.Revision, before.Revision)
			}
			if _, err := store.UpdateConfigPriority(ctx, recreated.ID, 7, recreated.Revision); err != nil {
				t.Fatal(err)
			}
			stale := before.Clone()
			stale.ExpectedRevision = before.Revision
			if _, err := store.UpdateConfig(ctx, before.ID, stale); !errors.Is(err, sqlstore.ErrConfigRevisionConflict) {
				t.Fatalf("deleted identity's stale update succeeded: %v", err)
			}
		})
	}
}

func TestChannelPersistenceMirrorKeepsPrimaryRevision(t *testing.T) {
	ctx := context.Background()
	local := o06ReviewOpen(t, filepath.Join(t.TempDir(), "local.db"))
	primary := o06ReviewOpen(t, filepath.Join(t.TempDir(), "primary.db"))
	hybrid := newUnstartedHybridStore(local, primary, 4)
	t.Cleanup(func() { _ = hybrid.Close() })
	created, err := hybrid.CreateConfig(ctx, &model.Config{Name: "revision-mirror", Enabled: true, URLs: model.ChannelURLs{{URL: "https://review.example"}}})
	if err != nil {
		t.Fatal(err)
	}
	for index := range 2 {
		err := WithConfigurationTransaction(ctx, hybrid, func(ctx context.Context, store Store) error {
			current, err := store.GetConfig(ctx, created.ID)
			if err != nil {
				return err
			}
			current.ExpectedRevision = current.Revision
			current.Priority++
			_, err = store.UpdateConfig(ctx, current.ID, current)
			return err
		})
		if err != nil {
			t.Fatal(err)
		}
		primaryConfig, err := primary.GetConfig(ctx, created.ID)
		if err != nil {
			t.Fatal(err)
		}
		localConfig, err := local.GetConfig(ctx, created.ID)
		if err != nil {
			t.Fatal(err)
		}
		if primaryConfig.Revision != localConfig.Revision || primaryConfig.Priority != localConfig.Priority {
			t.Errorf("save=%d primary revision/priority=%d/%d local=%d/%d", index+1, primaryConfig.Revision, primaryConfig.Priority, localConfig.Revision, localConfig.Priority)
		}
	}
	for _, mode := range []string{"direct", "csv"} {
		t.Run(mode, func(t *testing.T) {
			current, err := primary.GetConfig(ctx, created.ID)
			if err != nil {
				t.Fatal(err)
			}
			current.ExpectedRevision = current.Revision
			current.Name = fmt.Sprintf("mirror-%s", mode)
			if mode == "direct" {
				_, err = hybrid.UpdateConfig(ctx, created.ID, current)
			} else {
				_, _, err = hybrid.ImportChannelBatch(ctx, []*model.ChannelWithKeys{{Config: current}})
			}
			if err != nil {
				t.Fatal(err)
			}
			primaryConfig, err := primary.GetConfig(ctx, created.ID)
			if err != nil {
				t.Fatal(err)
			}
			localConfig, err := local.GetConfig(ctx, created.ID)
			if err != nil || localConfig.Revision != primaryConfig.Revision {
				t.Fatalf("primary revision=%d local=%+v err=%v", primaryConfig.Revision, localConfig, err)
			}
		})
	}
}

func TestChannelPersistenceMutationRepairsExistingReplicaRevisionDrift(t *testing.T) {
	for _, mode := range []string{"keys", "notes", "metadata", "strategy", "disabled_key", "delete_key", "delete_all_keys", "compact_keys", "batch_patch", "batch_priority"} {
		t.Run(mode, func(t *testing.T) {
			ctx := context.Background()
			local := o06ReviewOpen(t, filepath.Join(t.TempDir(), "local.db"))
			primary := o06ReviewOpen(t, filepath.Join(t.TempDir(), "primary.db"))
			hybrid := newUnstartedHybridStore(local, primary, 4)
			t.Cleanup(func() { _ = hybrid.Close() })
			config, err := hybrid.CreateConfig(ctx, &model.Config{Name: "repair-revision", Enabled: true, URLs: model.ChannelURLs{{URL: "https://review.example"}}})
			if err != nil {
				t.Fatal(err)
			}
			if err := hybrid.CreateAPIKeysBatch(ctx, []*model.APIKey{{ChannelID: config.ID, KeyIndex: 0, APIKey: "revision-test-key"}}); err != nil {
				t.Fatal(err)
			}
			localConfig, err := local.GetConfig(ctx, config.ID)
			if err != nil {
				t.Fatal(err)
			}
			if _, err := local.UpdateConfigPriority(ctx, config.ID, 0, localConfig.Revision); err != nil {
				t.Fatal(err)
			}
			switch mode {
			case "keys":
				err = hybrid.CreateAPIKeysBatch(ctx, []*model.APIKey{{ChannelID: config.ID, KeyIndex: 1, APIKey: "revision-new-key"}})
			case "notes":
				err = hybrid.UpdateAPIKeyNotes(ctx, config.ID, map[int]string{0: "changed"})
			case "metadata":
				err = hybrid.UpdateAPIKeyMetadata(ctx, config.ID, map[int]model.APIKey{0: {Note: "changed", CostMultiplier: 1, CostMultiplierSet: true}})
			case "strategy":
				err = hybrid.UpdateAPIKeysStrategy(ctx, config.ID, model.KeyStrategySequential)
			case "disabled_key":
				err = hybrid.SetAPIKeyDisabled(ctx, config.ID, 0, true)
			case "delete_key":
				err = hybrid.DeleteAPIKey(ctx, config.ID, 0)
			case "delete_all_keys":
				err = hybrid.DeleteAllAPIKeys(ctx, config.ID)
			case "compact_keys":
				err = hybrid.CompactKeyIndices(ctx, config.ID, 0)
			case "batch_patch":
				multiplier := 2.0
				_, err = hybrid.BatchPatchConfigs(ctx, []int64{config.ID}, model.BatchConfigPatch{CostMultiplier: &multiplier})
			case "batch_priority":
				_, err = hybrid.BatchUpdatePriority(ctx, []struct {
					ID       int64
					Priority int
				}{{ID: config.ID, Priority: 3}})
			}
			if err != nil {
				t.Fatal(err)
			}
			primaryConfig, err := primary.GetConfig(ctx, config.ID)
			if err != nil {
				t.Fatal(err)
			}
			localConfig, err = local.GetConfig(ctx, config.ID)
			if err != nil || localConfig.Revision != primaryConfig.Revision {
				t.Fatalf("replica revision drift persists: primary=%d local=%+v err=%v", primaryConfig.Revision, localConfig, err)
			}
		})
	}
}

func TestChannelPersistenceFailedRecreationMirrorRetainsNewHistory(t *testing.T) {
	ctx := context.Background()
	local := o06ReviewOpen(t, filepath.Join(t.TempDir(), "local.db"))
	primary := o06ReviewOpen(t, filepath.Join(t.TempDir(), "primary.db"))
	hybrid := newUnstartedHybridStore(local, primary, 4)
	t.Cleanup(func() { _ = hybrid.Close() })
	config, err := hybrid.CreateConfig(ctx, &model.Config{ID: 907, Name: "failed-recreate", Enabled: true, URLs: model.ChannelURLs{{URL: "https://review.example"}}})
	if err != nil {
		t.Fatal(err)
	}
	if err := hybrid.DeleteConfig(ctx, config.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := local.ExecContext(ctx, `CREATE TRIGGER review_create_fault BEFORE INSERT ON channels BEGIN SELECT RAISE(ABORT,'mirror unavailable'); END`); err != nil {
		t.Fatal(err)
	}
	if _, err := hybrid.CreateConfig(ctx, config); err != nil {
		t.Fatal(err)
	}
	entry := o06ReviewLog(config.ID, 200, time.Now(), "")
	if err := hybrid.AddLog(ctx, entry); err == nil {
		var localCount int
		if err := local.QueryRowContext(ctx, "SELECT COUNT(*) FROM logs WHERE channel_id=?", config.ID).Scan(&localCount); err != nil || localCount == 0 {
			t.Errorf("failed recreation mirror silently discarded a new log: count=%d err=%v", localCount, err)
		}
	}
	if _, err := local.ExecContext(ctx, "DROP TRIGGER review_create_fault"); err != nil {
		t.Fatal(err)
	}
	if err := hybrid.BatchAddLogs(ctx, []*model.LogEntry{entry}); err != nil {
		t.Fatal(err)
	}
	if err := hybrid.ReplayHybridReplication(ctx, 4); err != nil {
		t.Fatal(err)
	}
	logs, err := primary.ListLogs(ctx, time.Now().Add(-time.Hour), 10, 0, nil)
	if err != nil || len(logs) != 1 {
		t.Fatalf("new history was not recovered after mirror became writable: count=%d err=%v", len(logs), err)
	}
}

func TestChannelPersistenceMirrorRepairsFailedVersionedUpdate(t *testing.T) {
	ctx := context.Background()
	local := o06ReviewOpen(t, filepath.Join(t.TempDir(), "local.db"))
	primary := o06ReviewOpen(t, filepath.Join(t.TempDir(), "primary.db"))
	hybrid := newUnstartedHybridStore(local, primary, 4)
	t.Cleanup(func() { _ = hybrid.Close() })
	config, err := hybrid.CreateConfig(ctx, &model.Config{Name: "missed-update", Enabled: true, URLs: model.ChannelURLs{{URL: "https://review.example"}}})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := local.ExecContext(ctx, `CREATE TRIGGER review_update_fault BEFORE UPDATE ON channels BEGIN SELECT RAISE(ABORT,'mirror unavailable'); END`); err != nil {
		t.Fatal(err)
	}
	config.ExpectedRevision = config.Revision
	config.Priority = 7
	updated, err := hybrid.UpdateConfig(ctx, config.ID, config)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := local.ExecContext(ctx, "DROP TRIGGER review_update_fault"); err != nil {
		t.Fatal(err)
	}
	updated.ExpectedRevision = updated.Revision
	updated.Priority = 8
	current, err := hybrid.UpdateConfig(ctx, config.ID, updated)
	if err != nil {
		t.Fatal(err)
	}
	cached, err := local.GetConfig(ctx, config.ID)
	if err != nil || cached.Revision != current.Revision || cached.Priority != 8 {
		t.Fatalf("versioned mirror failed to catch up: primary=%+v local=%+v err=%v", current, cached, err)
	}
}

func TestChannelPersistenceMigratesExistingTombstoneWithoutLosingGeneration(t *testing.T) {
	ctx := context.Background()
	path := filepath.Join(t.TempDir(), "legacy.db")
	database, err := sql.Open("sqlite", path)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := database.ExecContext(ctx, `CREATE TABLE hybrid_channel_tombstones(channel_id INTEGER PRIMARY KEY,generation INTEGER NOT NULL DEFAULT 1,deleted INTEGER NOT NULL DEFAULT 1); INSERT INTO hybrid_channel_tombstones(channel_id,generation,deleted) VALUES(906,4,1)`); err != nil {
		t.Fatal(err)
	}
	if err := database.Close(); err != nil {
		t.Fatal(err)
	}
	store := o06ReviewOpen(t, path)
	state, err := store.LoadHybridChannelState(ctx, 906)
	if err != nil || state.Generation != 4 || !state.Deleted || state.LastConfigRevision != 0 {
		t.Fatalf("legacy deletion identity changed: %+v err=%v", state, err)
	}
}
