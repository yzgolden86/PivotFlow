package storage

import (
	"context"
	"database/sql"
	"errors"
	"path/filepath"
	"testing"

	"github.com/yzgolden86/PivotFlow/internal/model"
)

func TestL06ChannelConfigRevisionMigrationDefaultsExistingRows(t *testing.T) {
	ctx := context.Background()
	db, err := sql.Open("sqlite", filepath.Join(t.TempDir(), "l06-legacy.db"))
	if err != nil {
		t.Fatalf("open legacy sqlite: %v", err)
	}
	defer func() { _ = db.Close() }()

	if _, err := db.ExecContext(ctx, `CREATE TABLE channels (id INTEGER PRIMARY KEY AUTOINCREMENT, name TEXT NOT NULL)`); err != nil {
		t.Fatalf("create legacy channels: %v", err)
	}
	if _, err := db.ExecContext(ctx, `INSERT INTO channels(name) VALUES ('legacy')`); err != nil {
		t.Fatalf("insert legacy channel: %v", err)
	}
	if err := ensureChannelsConfigRevision(ctx, db, DialectSQLite); err != nil {
		t.Fatalf("ensureChannelsConfigRevision: %v", err)
	}

	var revision uint64
	if err := db.QueryRowContext(ctx, `SELECT config_revision FROM channels WHERE name='legacy'`).Scan(&revision); err != nil {
		t.Fatalf("read migrated revision: %v", err)
	}
	if revision != 1 {
		t.Fatalf("migrated revision=%d, want 1", revision)
	}
}

func TestL06ChannelConfigRevisionRejectsStaleEditorWithoutOverwrite(t *testing.T) {
	store := createTestSQLiteStore(t)
	defer func() { _ = store.Close() }()
	ctx := context.Background()

	created, err := store.CreateConfig(ctx, &model.Config{
		Name:           "l06-revision",
		URLs:           model.ChannelURLs{{URL: "https://example.com"}},
		ModelEntries:   []model.ModelEntry{{Model: "model-a"}},
		Enabled:        true,
		CostMultiplier: 1,
	})
	if err != nil {
		t.Fatalf("CreateConfig: %v", err)
	}
	if created.Revision != 1 {
		t.Fatalf("created revision=%d, want 1", created.Revision)
	}

	first := created.Clone()
	first.Name = "first editor"
	first.ExpectedRevision = created.Revision
	updated, err := store.UpdateConfig(ctx, created.ID, first)
	if err != nil {
		t.Fatalf("first versioned update: %v", err)
	}
	if updated.Revision != 2 || updated.Name != first.Name {
		t.Fatalf("first update=%+v, want revision 2 and %q", updated, first.Name)
	}

	stale := created.Clone()
	stale.Name = "stale editor"
	stale.ExpectedRevision = created.Revision
	if _, err := store.UpdateConfig(ctx, created.ID, stale); !errors.Is(err, ErrConfigRevisionConflict) {
		t.Fatalf("stale update error=%v, want ErrConfigRevisionConflict", err)
	}

	after, err := store.GetConfig(ctx, created.ID)
	if err != nil {
		t.Fatalf("GetConfig after stale update: %v", err)
	}
	if after.Name != first.Name || after.Revision != updated.Revision {
		t.Fatalf("stale update changed channel: got name=%q revision=%d, want %q/%d", after.Name, after.Revision, first.Name, updated.Revision)
	}
}

func TestL06ChannelRevisionAdvancesForEnableAndKeyMetadataChanges(t *testing.T) {
	store := createTestSQLiteStore(t)
	defer func() { _ = store.Close() }()
	ctx := context.Background()

	created, err := store.CreateConfig(ctx, &model.Config{
		Name:           "l06-key-revision",
		URLs:           model.ChannelURLs{{URL: "https://example.com"}},
		ModelEntries:   []model.ModelEntry{{Model: "model-a"}},
		Enabled:        true,
		CostMultiplier: 1,
		AuthType:       model.AuthTypeAPIKey,
	})
	if err != nil {
		t.Fatalf("CreateConfig: %v", err)
	}
	if err := store.CreateAPIKeysBatch(ctx, []*model.APIKey{{
		ChannelID: created.ID,
		KeyIndex:  0,
		APIKey:    "sk-l06-secret",
		Note:      "initial",
	}}); err != nil {
		t.Fatalf("CreateAPIKeysBatch: %v", err)
	}
	afterKeys, err := store.GetConfig(ctx, created.ID)
	if err != nil {
		t.Fatalf("GetConfig after keys: %v", err)
	}
	if afterKeys.Revision <= created.Revision {
		t.Fatalf("key creation revision=%d, want > %d", afterKeys.Revision, created.Revision)
	}

	afterToggle, err := store.UpdateChannelEnabled(ctx, created.ID, false)
	if err != nil {
		t.Fatalf("UpdateChannelEnabled: %v", err)
	}
	if afterToggle.Revision <= afterKeys.Revision {
		t.Fatalf("enabled revision=%d, want > %d", afterToggle.Revision, afterKeys.Revision)
	}

	if err := store.UpdateAPIKeyNotes(ctx, created.ID, map[int]string{0: "changed"}); err != nil {
		t.Fatalf("UpdateAPIKeyNotes: %v", err)
	}
	afterNotes, err := store.GetConfig(ctx, created.ID)
	if err != nil {
		t.Fatalf("GetConfig after notes: %v", err)
	}
	if afterNotes.Revision <= afterToggle.Revision {
		t.Fatalf("notes revision=%d, want > %d", afterNotes.Revision, afterToggle.Revision)
	}
}

func TestL06ChannelRevisionAdvancesForBatchAndSiteProjectionChanges(t *testing.T) {
	store := createTestSQLiteStore(t)
	defer func() { _ = store.Close() }()
	ctx := context.Background()

	created, err := store.CreateConfig(ctx, &model.Config{
		Name:           "l06-batch",
		URLs:           model.ChannelURLs{{URL: "https://batch.example.com"}},
		ModelEntries:   []model.ModelEntry{{Model: "model-a"}},
		Enabled:        true,
		CostMultiplier: 1,
		AuthType:       model.AuthTypeAPIKey,
	})
	if err != nil {
		t.Fatalf("CreateConfig: %v", err)
	}
	costMultiplier := 1.5
	if _, err := store.BatchPatchConfigs(ctx, []int64{created.ID}, model.BatchConfigPatch{CostMultiplier: &costMultiplier}); err != nil {
		t.Fatalf("BatchPatchConfigs: %v", err)
	}
	afterPatch, err := store.GetConfig(ctx, created.ID)
	if err != nil {
		t.Fatalf("GetConfig after batch patch: %v", err)
	}
	if afterPatch.Revision <= created.Revision {
		t.Fatalf("batch patch revision=%d, want > %d", afterPatch.Revision, created.Revision)
	}

	site, err := store.CreateSite(ctx, &model.Site{
		Name:     "l06-site",
		Platform: model.SitePlatformNewAPIFamily,
		BaseURL:  "https://site.example.com",
		Enabled:  true,
		Timezone: "Asia/Shanghai",
		TagsJSON: "[]",
	})
	if err != nil {
		t.Fatalf("CreateSite: %v", err)
	}
	account, err := store.CreateSiteAccount(ctx, &model.SiteAccount{
		SiteID:               site.ID,
		Label:                "l06-account",
		CredentialType:       model.CredentialTypeAPIKey,
		CredentialCiphertext: "synthetic",
		CredentialKeyVersion: "test",
		Enabled:              true,
		Status:               model.SiteAccountStatusHealthy,
		BalanceCurrency:      "USD",
	})
	if err != nil {
		t.Fatalf("CreateSiteAccount: %v", err)
	}
	input := model.SiteProjectionInput{
		SiteAccountID: account.ID,
		ProjectionKey: "l06:projection",
		Name:          "l06 projected channel",
		BaseURL:       "https://upstream.example.com",
		APIKey:        "synthetic-projection-key",
		Models:        []string{"projected-a"},
		Enabled:       true,
	}
	projected, err := store.UpsertSiteProjection(ctx, input)
	if err != nil {
		t.Fatalf("UpsertSiteProjection create: %v", err)
	}
	input.Models = []string{"projected-b"}
	input.Force = true
	updatedProjection, err := store.UpsertSiteProjection(ctx, input)
	if err != nil {
		t.Fatalf("UpsertSiteProjection update: %v", err)
	}
	if updatedProjection.Channel.Revision <= projected.Channel.Revision {
		t.Fatalf("site projection revision=%d, want > %d", updatedProjection.Channel.Revision, projected.Channel.Revision)
	}
}
