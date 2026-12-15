package storage

import (
	"context"
	"errors"
	"testing"

	"github.com/yzgolden86/PivotFlow/internal/model"
	sqlstore "github.com/yzgolden86/PivotFlow/internal/storage/sql"
)

func TestL07InlineChannelPriorityUsesRevisionAndOnlyChangesPriority(t *testing.T) {
	store := createTestSQLiteStore(t)
	defer func() { _ = store.Close() }()
	ctx := context.Background()

	created, err := store.CreateConfig(ctx, &model.Config{
		Name:           "l07-inline-priority",
		URLs:           model.ChannelURLs{{URL: "https://priority.example.com"}},
		ModelEntries:   []model.ModelEntry{{Model: "model-a"}},
		Priority:       10,
		Enabled:        true,
		AuthType:       model.AuthTypeAPIKey,
		CostMultiplier: 1,
	})
	if err != nil {
		t.Fatalf("CreateConfig: %v", err)
	}
	updated, err := store.UpdateConfigPriority(ctx, created.ID, 25, created.Revision)
	if err != nil {
		t.Fatalf("UpdateConfigPriority: %v", err)
	}
	if updated.Priority != 25 || updated.Revision <= created.Revision {
		t.Fatalf("updated priority/revision=%d/%d, want 25/>%d", updated.Priority, updated.Revision, created.Revision)
	}
	if updated.Name != created.Name || len(updated.URLs) != 1 || updated.URLs[0].URL != created.URLs[0].URL || len(updated.ModelEntries) != 1 || updated.ModelEntries[0].Model != "model-a" {
		t.Fatalf("inline priority changed unrelated fields: %+v", updated)
	}

	if _, err := store.UpdateConfigPriority(ctx, created.ID, 99, created.Revision); !errors.Is(err, ErrConfigRevisionConflict) {
		t.Fatalf("stale priority error=%v, want ErrConfigRevisionConflict", err)
	}
	after, err := store.GetConfig(ctx, created.ID)
	if err != nil {
		t.Fatalf("GetConfig after conflict: %v", err)
	}
	if after.Priority != 25 || after.Revision != updated.Revision {
		t.Fatalf("stale priority overwrote channel: priority=%d revision=%d", after.Priority, after.Revision)
	}
}

func TestL07InlineChannelPriorityRequiresPositiveRevision(t *testing.T) {
	store := createTestSQLiteStore(t)
	defer func() { _ = store.Close() }()
	ctx := context.Background()
	created, err := store.CreateConfig(ctx, &model.Config{
		Name:           "l07-inline-required",
		URLs:           model.ChannelURLs{{URL: "https://priority.example.com"}},
		ModelEntries:   []model.ModelEntry{{Model: "model-a"}},
		Enabled:        true,
		CostMultiplier: 1,
	})
	if err != nil {
		t.Fatalf("CreateConfig: %v", err)
	}
	if _, err := store.UpdateConfigPriority(ctx, created.ID, 1, 0); err == nil {
		t.Fatal("UpdateConfigPriority with revision 0 unexpectedly succeeded")
	}
}

func TestL07HybridInlineChannelPriorityMirrorsRevision(t *testing.T) {
	primaryResult, err := CreateSQLiteStore(t.TempDir() + "/primary.db")
	if err != nil {
		t.Fatalf("create primary store: %v", err)
	}
	replicaResult, err := CreateSQLiteStore(t.TempDir() + "/replica.db")
	if err != nil {
		t.Fatalf("create replica store: %v", err)
	}
	primary, replica := primaryResult.(*sqlstore.SQLStore), replicaResult.(*sqlstore.SQLStore)
	hybrid := NewHybridStore(replica, primary)
	defer func() { _ = hybrid.Close() }()
	ctx := context.Background()

	created, err := hybrid.CreateConfig(ctx, &model.Config{
		Name:           "l07-hybrid-priority",
		URLs:           model.ChannelURLs{{URL: "https://priority.example.com"}},
		ModelEntries:   []model.ModelEntry{{Model: "model-a"}},
		Priority:       10,
		Enabled:        true,
		AuthType:       model.AuthTypeAPIKey,
		CostMultiplier: 1,
	})
	if err != nil {
		t.Fatalf("CreateConfig: %v", err)
	}
	updated, err := hybrid.UpdateConfigPriority(ctx, created.ID, 25, created.Revision)
	if err != nil {
		t.Fatalf("UpdateConfigPriority: %v", err)
	}
	primaryConfig, err := primary.GetConfig(ctx, created.ID)
	if err != nil {
		t.Fatalf("read primary priority: %v", err)
	}
	replicaConfig, err := replica.GetConfig(ctx, created.ID)
	if err != nil {
		t.Fatalf("read replica priority: %v", err)
	}
	if updated.Priority != 25 || primaryConfig.Priority != 25 || replicaConfig.Priority != 25 {
		t.Fatalf("inline priority did not reach both stores: updated=%d primary=%d replica=%d", updated.Priority, primaryConfig.Priority, replicaConfig.Priority)
	}
	if updated.Revision != primaryConfig.Revision || updated.Revision != replicaConfig.Revision {
		t.Fatalf("inline priority revision diverged: updated=%d primary=%d replica=%d", updated.Revision, primaryConfig.Revision, replicaConfig.Revision)
	}

	if _, err := hybrid.UpdateConfigPriority(ctx, created.ID, 99, created.Revision); !errors.Is(err, ErrConfigRevisionConflict) {
		t.Fatalf("stale hybrid priority error=%v, want ErrConfigRevisionConflict", err)
	}
	primaryAfter, err := primary.GetConfig(ctx, created.ID)
	if err != nil {
		t.Fatalf("read primary priority after conflict: %v", err)
	}
	replicaAfter, err := replica.GetConfig(ctx, created.ID)
	if err != nil {
		t.Fatalf("read replica priority after conflict: %v", err)
	}
	if primaryAfter.Priority != 25 || replicaAfter.Priority != 25 || primaryAfter.Revision != updated.Revision || replicaAfter.Revision != updated.Revision {
		t.Fatalf("stale hybrid priority changed a store: primary=%d/%d replica=%d/%d", primaryAfter.Priority, primaryAfter.Revision, replicaAfter.Priority, replicaAfter.Revision)
	}
}

func TestL07HybridInlineChannelPriorityRepairsStaleReplica(t *testing.T) {
	primaryResult, err := CreateSQLiteStore(t.TempDir() + "/primary.db")
	if err != nil {
		t.Fatalf("create primary store: %v", err)
	}
	replicaResult, err := CreateSQLiteStore(t.TempDir() + "/replica.db")
	if err != nil {
		t.Fatalf("create replica store: %v", err)
	}
	primary, replica := primaryResult.(*sqlstore.SQLStore), replicaResult.(*sqlstore.SQLStore)
	hybrid := NewHybridStore(replica, primary)
	defer func() { _ = hybrid.Close() }()
	ctx := context.Background()

	created, err := hybrid.CreateConfig(ctx, &model.Config{
		Name:           "l07-hybrid-stale-priority",
		URLs:           model.ChannelURLs{{URL: "https://priority.example.com"}},
		ModelEntries:   []model.ModelEntry{{Model: "model-a"}},
		Priority:       10,
		Enabled:        true,
		AuthType:       model.AuthTypeAPIKey,
		CostMultiplier: 1,
	})
	if err != nil {
		t.Fatalf("CreateConfig: %v", err)
	}
	primaryAhead, err := primary.UpdateConfigPriority(ctx, created.ID, 15, created.Revision)
	if err != nil {
		t.Fatalf("advance primary without replica: %v", err)
	}

	updated, err := hybrid.UpdateConfigPriority(ctx, created.ID, 30, primaryAhead.Revision)
	if err != nil {
		t.Fatalf("UpdateConfigPriority with stale replica: %v", err)
	}
	primaryConfig, err := primary.GetConfig(ctx, created.ID)
	if err != nil {
		t.Fatalf("read primary priority: %v", err)
	}
	replicaConfig, err := replica.GetConfig(ctx, created.ID)
	if err != nil {
		t.Fatalf("read replica priority: %v", err)
	}
	if primaryConfig.Priority != 30 || replicaConfig.Priority != 30 {
		t.Fatalf("priority did not reach both stores: updated=%d primary=%d replica=%d", updated.Priority, primaryConfig.Priority, replicaConfig.Priority)
	}
	if updated.Revision != primaryConfig.Revision || updated.Revision != replicaConfig.Revision {
		t.Fatalf("stale replica was not repaired: updated=%d primary=%d replica=%d", updated.Revision, primaryConfig.Revision, replicaConfig.Revision)
	}
}
