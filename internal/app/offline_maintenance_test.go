package app

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/base64"
	"fmt"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/yzgolden86/PivotFlow/internal/accounting"
	"github.com/yzgolden86/PivotFlow/internal/model"
	"github.com/yzgolden86/PivotFlow/internal/site/credential"
	"github.com/yzgolden86/PivotFlow/internal/site/outcome"
	"github.com/yzgolden86/PivotFlow/internal/storage"
)

func offlineMaintenanceFixture(t *testing.T) OfflineMaintenanceOptions {
	t.Helper()
	for _, env := range []string{"PIVOTFLOW_MYSQL", "PIVOTFLOW_POSTGRES", "PIVOTFLOW_ENABLE_SQLITE_REPLICA", "FUSION_MASTER_KEY", "FUSION_MASTER_KEY_FILE"} {
		t.Setenv(env, "")
	}
	dir := t.TempDir()
	path := filepath.Join(dir, "primary.db")
	store, err := storage.CreateSQLiteStore(path)
	if err != nil {
		t.Fatal(err)
	}
	if err := store.Close(); err != nil {
		t.Fatal(err)
	}
	return OfflineMaintenanceOptions{PrimaryPath: path, BillingPath: filepath.Join(dir, "billing.db"), OutcomePath: filepath.Join(dir, "outcomes.db"), Migrate: true, BatchSize: 1}
}

func TestOfflineMaintenanceReplaysExactlyOneBillingBatchAndContinues(t *testing.T) {
	options := offlineMaintenanceFixture(t)
	store, err := storage.CreateSQLiteStore(options.PrimaryPath)
	if err != nil {
		t.Fatal(err)
	}
	if err := store.CreateAuthToken(context.Background(), &model.AuthToken{Token: "offline-token", Description: "offline", CreatedAt: time.Now(), IsActive: true}); err != nil {
		t.Fatal(err)
	}
	if err := store.Close(); err != nil {
		t.Fatal(err)
	}
	journal, err := accounting.Open(options.BillingPath)
	if err != nil {
		t.Fatal(err)
	}
	for index := 1; index <= 2; index++ {
		err := journal.Append(context.Background(), model.TokenSettlement{ID: fmt.Sprintf("offline-%d", index), TokenHash: "offline-token", OccurredAt: int64(index), EffectiveCostUSD: 0.1})
		if err != nil {
			t.Fatal(err)
		}
	}
	if err := journal.Close(); err != nil {
		t.Fatal(err)
	}
	for iteration := 0; iteration < 2; iteration++ {
		report, err := RunOfflineMaintenance(context.Background(), options)
		if err != nil {
			t.Fatalf("run %d: %v report=%+v", iteration, err, report)
		}
		if report.BillingProcessed != 1 || report.BillingPending != int64(1-iteration) {
			t.Fatalf("unbounded or skipped replay: %+v", report)
		}
		if _, err := os.Stat(report.SnapshotPath); err != nil {
			t.Fatalf("pre-migration snapshot missing: %v", err)
		}
		snapshot, err := storage.OpenOfflineSQLite(context.Background(), report.SnapshotPath, true)
		if err != nil {
			t.Fatal(err)
		}
		var count int
		if err := snapshot.QueryRow("SELECT count(*) FROM token_settlements").Scan(&count); err != nil || count != iteration {
			t.Fatalf("snapshot was taken after replay: count=%d err=%v", count, err)
		}
		if err := snapshot.Close(); err != nil {
			t.Fatal(err)
		}
	}
}

func TestOfflineMaintenanceMissingJournalIsReportedWithoutCreation(t *testing.T) {
	options := offlineMaintenanceFixture(t)
	report, err := RunOfflineMaintenance(context.Background(), options)
	if err != nil {
		t.Fatal(err)
	}
	if report.BillingJournalPresent || report.BillingPending != 0 {
		t.Fatalf("invented journal: %+v", report)
	}
	if _, err := os.Stat(options.BillingPath); !os.IsNotExist(err) {
		t.Fatalf("created missing journal: %v", err)
	}
}

func TestOfflineMaintenanceMigrationFailureRetainsSnapshotAndReport(t *testing.T) {
	options := offlineMaintenanceFixture(t)
	db, err := sql.Open("sqlite", options.PrimaryPath)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec("DROP TABLE channel_models; CREATE TABLE channel_models(broken INTEGER)"); err != nil {
		t.Fatal(err)
	}
	if err := db.Close(); err != nil {
		t.Fatal(err)
	}
	report, err := RunOfflineMaintenance(context.Background(), options)
	if err == nil {
		t.Fatal("broken migration passed")
	}
	if report.SnapshotPath == "" || report.ReportPath == "" {
		t.Fatalf("failure lost recovery artifacts: %+v", report)
	}
	for _, path := range []string{report.SnapshotPath, report.ReportPath} {
		if _, err := os.Stat(path); err != nil {
			t.Fatalf("artifact missing: %v", err)
		}
	}
}

func TestOfflineMaintenanceMigratesLegacySchemaAfterWALSnapshot(t *testing.T) {
	options := offlineMaintenanceFixture(t)
	db, err := sql.Open("sqlite", options.PrimaryPath)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = db.Close() }()
	if _, err := db.Exec("PRAGMA journal_mode=WAL; PRAGMA wal_autocheckpoint=0; CREATE TABLE offline_wal_marker(value TEXT); INSERT INTO offline_wal_marker VALUES('committed-in-wal'); ALTER TABLE auth_tokens DROP COLUMN token_ciphertext"); err != nil {
		t.Fatal(err)
	}
	if info, err := os.Stat(options.PrimaryPath + "-wal"); err != nil || info.Size() == 0 {
		t.Fatalf("fixture did not leave committed WAL: %v", err)
	}
	report, err := RunOfflineMaintenance(context.Background(), options)
	if err != nil || !report.Migrated || !report.Verified {
		t.Fatalf("legacy migration failed: %+v %v", report, err)
	}
	snapshot, err := storage.OpenOfflineSQLite(context.Background(), report.SnapshotPath, true)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = snapshot.Close() }()
	var marker string
	if err := snapshot.QueryRow("SELECT value FROM offline_wal_marker").Scan(&marker); err != nil || marker != "committed-in-wal" {
		t.Fatalf("snapshot lost WAL commit: %q %v", marker, err)
	}
	var count int
	if err := snapshot.QueryRow("SELECT count(*) FROM pragma_table_info('auth_tokens') WHERE name='token_ciphertext'").Scan(&count); err != nil || count != 0 {
		t.Fatalf("snapshot did not retain pre-migration schema: %d %v", count, err)
	}
	if err := db.QueryRow("SELECT count(*) FROM pragma_table_info('auth_tokens') WHERE name='token_ciphertext'").Scan(&count); err != nil || count != 1 {
		t.Fatalf("real schema migration did not happen: %d %v", count, err)
	}
}

func TestOfflineMaintenanceRejectsRemoteBeforeOpeningDatabase(t *testing.T) {
	options := offlineMaintenanceFixture(t)
	options.PrimaryPath = filepath.Join(t.TempDir(), "must-not-exist.db")
	t.Setenv("PIVOTFLOW_MYSQL", "offline-do-not-connect")
	if _, err := RunOfflineMaintenance(context.Background(), options); err == nil {
		t.Fatal("remote configuration accepted")
	}
	if _, err := os.Stat(options.PrimaryPath); !os.IsNotExist(err) {
		t.Fatalf("opened local target before rejecting remote mode: %v", err)
	}
}

func TestOfflineMaintenanceReplaysOneOutcomeBatchAndContinues(t *testing.T) {
	options := offlineMaintenanceFixture(t)
	key := bytes.Repeat([]byte{6}, 32)
	t.Setenv("FUSION_MASTER_KEY", base64.RawURLEncoding.EncodeToString(key))
	t.Setenv("FUSION_MASTER_KEY_VERSION", "v1")
	cipher, _ := credential.New(key, "v1")
	sealed, _ := cipher.Seal(map[string]string{"token": "isolated"})
	store, err := storage.CreateSQLiteStore(options.PrimaryPath)
	if err != nil {
		t.Fatal(err)
	}
	site, err := store.CreateSite(context.Background(), &model.Site{Name: "offline", Platform: "new-api-family", BaseURL: "https://invalid.example", Timezone: "UTC", TagsJSON: "[]"})
	if err != nil {
		t.Fatal(err)
	}
	account, err := store.CreateSiteAccount(context.Background(), &model.SiteAccount{SiteID: site.ID, Label: "offline", CredentialType: "access_token", CredentialCiphertext: sealed, CredentialKeyVersion: "v1", Status: "healthy", BalanceCurrency: "USD"})
	if err != nil {
		t.Fatal(err)
	}
	if err := store.Close(); err != nil {
		t.Fatal(err)
	}
	journal, err := outcome.Open(options.OutcomePath)
	if err != nil {
		t.Fatal(err)
	}
	for index := 1; index <= 2; index++ {
		balance := float64(index)
		if err := journal.Append(context.Background(), model.SiteOutcome{ID: fmt.Sprintf("offline-outcome-%d", index), Kind: "balance", SiteID: site.ID, SiteAccountID: account.ID, OccurredAt: int64(index), LocalDay: "2026-12-14", Balance: &balance, Currency: "USD"}); err != nil {
			t.Fatal(err)
		}
	}
	if err := journal.Close(); err != nil {
		t.Fatal(err)
	}
	for iteration := 0; iteration < 2; iteration++ {
		report, err := RunOfflineMaintenance(context.Background(), options)
		if err != nil || report.OutcomePending != int64(1-iteration) {
			t.Fatalf("outcome replay not bounded/resumable: %+v err=%v", report, err)
		}
		if report.OutcomeProcessed != 1 || report.OutcomeDeletedTargets != 0 {
			t.Fatalf("outcome report lost applied batch counts: %+v", report)
		}
		db, err := storage.OpenOfflineSQLite(context.Background(), options.PrimaryPath, true)
		if err != nil {
			t.Fatal(err)
		}
		var receipts int
		var balance float64
		if err := db.QueryRow("SELECT count(*) FROM site_outcome_receipts").Scan(&receipts); err != nil || receipts != iteration+1 {
			t.Fatalf("real outcome receipt missing: %d err=%v", receipts, err)
		}
		if err := db.QueryRow("SELECT balance FROM site_accounts WHERE id=?", account.ID).Scan(&balance); err != nil || balance != float64(iteration+1) {
			t.Fatalf("real balance not applied: %v err=%v", balance, err)
		}
		if err := db.Close(); err != nil {
			t.Fatal(err)
		}
	}
}

func TestOfflineMaintenanceDeletedTargetsDrainWithoutResurrection(t *testing.T) {
	options := offlineMaintenanceFixture(t)
	store, err := storage.CreateSQLiteStore(options.PrimaryPath)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = store.Close() })
	site, err := store.CreateSite(context.Background(), &model.Site{Name: "deleted-offline", Platform: "new-api-family", BaseURL: "https://invalid.example", Timezone: "UTC", TagsJSON: "[]"})
	if err != nil {
		t.Fatal(err)
	}
	account, err := store.CreateSiteAccount(context.Background(), &model.SiteAccount{SiteID: site.ID, Label: "deleted", CredentialType: "access_token", CredentialCiphertext: "", CredentialKeyVersion: "", Status: "healthy", BalanceCurrency: "USD"})
	if err != nil {
		t.Fatal(err)
	}
	if err := store.DeleteSiteAccount(context.Background(), account.ID); err != nil {
		t.Fatal(err)
	}
	if err := store.Close(); err != nil {
		t.Fatal(err)
	}
	journal, err := outcome.Open(options.OutcomePath)
	if err != nil {
		t.Fatal(err)
	}
	balance := 2.0
	if err := journal.Append(context.Background(), model.SiteOutcome{ID: "offline-deleted-outcome", Kind: "balance", SiteID: site.ID, SiteAccountID: account.ID, OccurredAt: 1, LocalDay: "2026-12-14", Balance: &balance, Currency: "USD"}); err != nil {
		t.Fatal(err)
	}
	if err := journal.Close(); err != nil {
		t.Fatal(err)
	}
	billing, err := accounting.Open(options.BillingPath)
	if err != nil {
		t.Fatal(err)
	}
	if err := billing.Append(context.Background(), model.TokenSettlement{ID: "offline-deleted-token", TokenHash: "already-deleted", OccurredAt: 1}); err != nil {
		t.Fatal(err)
	}
	if err := billing.Close(); err != nil {
		t.Fatal(err)
	}
	report, err := RunOfflineMaintenance(context.Background(), options)
	if err != nil || report.OutcomePending != 0 || report.OutcomeProcessed != 1 || report.OutcomeDeletedTargets != 1 || report.BillingDeletedTokens != 1 || report.BillingPending != 0 {
		t.Fatalf("deleted target stranded offline recovery: %+v err=%v", report, err)
	}
	db, err := storage.OpenOfflineSQLite(context.Background(), options.PrimaryPath, true)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = db.Close() }()
	var resurrected int
	if err := db.QueryRow("SELECT count(*) FROM site_accounts WHERE id=? AND deleted_at=0", account.ID).Scan(&resurrected); err != nil || resurrected != 0 {
		t.Fatalf("deleted target resurrected: %d err=%v", resurrected, err)
	}
}

func TestOfflineMaintenanceRejectsSharedOnlineJournalBeforeAnyMutation(t *testing.T) {
	options := offlineMaintenanceFixture(t)
	options.BillingPath = filepath.Join(t.TempDir(), "online-billing.db")
	journal, err := accounting.Open(options.BillingPath)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = journal.Close() }()
	if err := journal.Append(context.Background(), model.TokenSettlement{ID: "shared-online-pending", TokenHash: "deleted-online-token", OccurredAt: 1}); err != nil {
		t.Fatal(err)
	}
	before, err := os.ReadFile(options.PrimaryPath)
	if err != nil {
		t.Fatal(err)
	}
	release, err := storage.AcquireInstanceLock(context.Background(), options.BillingPath)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = release() }()
	report, runErr := RunOfflineMaintenance(context.Background(), options)
	pending, err := journal.Count(context.Background())
	if err != nil || pending != 1 {
		t.Errorf("shared online journal changed: pending=%d err=%v", pending, err)
	}
	if runErr == nil {
		t.Error("offline maintenance accepted a journal held by another instance")
	}
	if report.SnapshotPath != "" || report.Migrated || report.BillingProcessed != 0 {
		t.Errorf("maintenance mutated before journal lock acquisition: %+v", report)
	}
	after, err := os.ReadFile(options.PrimaryPath)
	if err != nil || !bytes.Equal(before, after) {
		t.Errorf("primary changed before all locks acquired: %v", err)
	}
}
