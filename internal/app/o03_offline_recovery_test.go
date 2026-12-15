package app

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/base64"
	"encoding/json"
	"os"
	"path/filepath"
	"testing"

	"github.com/yzgolden86/PivotFlow/internal/accounting"
	"github.com/yzgolden86/PivotFlow/internal/model"
	"github.com/yzgolden86/PivotFlow/internal/site/outcome"
	"github.com/yzgolden86/PivotFlow/internal/storage"
)

func offlineRecoveryFixture(t *testing.T) (string, string, string, string) {
	t.Helper()
	for _, name := range []string{"PIVOTFLOW_MYSQL", "PIVOTFLOW_POSTGRES", "PIVOTFLOW_ENABLE_SQLITE_REPLICA", "FUSION_MASTER_KEY_FILE"} {
		t.Setenv(name, "")
	}
	t.Setenv("FUSION_MASTER_KEY", base64.RawURLEncoding.EncodeToString(bytes.Repeat([]byte{3}, 32)))
	t.Setenv("FUSION_MASTER_KEY_VERSION", "offline-v1")
	directory := t.TempDir()
	primary := filepath.Join(directory, "primary.db")
	store, err := storage.CreateSQLiteStore(primary)
	if err != nil {
		t.Fatal(err)
	}
	token := &model.AuthToken{Token: model.HashToken("recovery-test-token"), Description: "recovery fixture"}
	if err := store.CreateAuthToken(context.Background(), token); err != nil {
		t.Fatal(err)
	}
	event := o03Settlement("offline-receipt")
	event.TokenHash = token.Token
	if err := store.ApplyTokenSettlement(context.Background(), event); err != nil {
		t.Fatal(err)
	}
	if err := store.Close(); err != nil {
		t.Fatal(err)
	}
	billingPath := filepath.Join(directory, "billing.db")
	billing, err := accounting.Open(billingPath)
	if err != nil {
		t.Fatal(err)
	}
	if err := billing.Close(); err != nil {
		t.Fatal(err)
	}
	outcomePath := filepath.Join(directory, "outcomes.db")
	journal, err := outcome.Open(outcomePath)
	if err != nil {
		t.Fatal(err)
	}
	if err := journal.Close(); err != nil {
		t.Fatal(err)
	}
	return primary, billingPath, outcomePath, filepath.Join(directory, "recovery-set")
}

func TestO03OfflineCaptureAndVerifyRealSQLiteWithoutChangingSources(t *testing.T) {
	primary, billingPath, outcomePath, destination := offlineRecoveryFixture(t)
	before, err := os.ReadFile(primary)
	if err != nil {
		t.Fatal(err)
	}
	report, err := CaptureOfflineRecoverySet(context.Background(), primary, billingPath, outcomePath, destination)
	if err != nil || !report.Verified || report.ManifestPath == "" || report.ReplayedReceipts != 1 || report.TargetProven {
		t.Fatalf("capture=%+v err=%v", report, err)
	}
	for range 2 {
		verified, err := VerifyRecoverySetFile(context.Background(), report.ManifestPath)
		if err != nil || !verified.Verified || verified.BillingPending != 0 || verified.OutcomePending != 0 || verified.ReplayedReceipts != 1 {
			t.Fatalf("verification=%+v err=%v", verified, err)
		}
	}
	after, err := os.ReadFile(primary)
	if err != nil || !bytes.Equal(before, after) {
		t.Fatalf("offline verification changed the source database: %v", err)
	}
	if _, err := CaptureOfflineRecoverySet(context.Background(), primary, billingPath, outcomePath, destination); err == nil {
		t.Fatal("capture overwrote an existing recovery directory")
	}
}

func TestO03OfflineCaptureRefusesActiveInstanceAndPendingResults(t *testing.T) {
	primary, billingPath, outcomePath, destination := offlineRecoveryFixture(t)
	for _, path := range []string{primary, billingPath, outcomePath} {
		t.Run(filepath.Base(path), func(t *testing.T) {
			release, err := storage.AcquireInstanceLock(context.Background(), path)
			if err != nil {
				t.Fatal(err)
			}
			defer func() { _ = release() }()
			if _, err := CaptureOfflineRecoverySet(context.Background(), primary, billingPath, outcomePath, destination); err == nil {
				t.Fatal("capture accepted a database owned by a running instance")
			}
			if _, err := os.Stat(destination); !os.IsNotExist(err) {
				t.Fatalf("capture created artifacts before acquiring every lease: %v", err)
			}
		})
	}
	journal, err := accounting.Open(billingPath)
	if err != nil {
		t.Fatal(err)
	}
	if err := journal.Append(context.Background(), o03Settlement("pending")); err != nil {
		t.Fatal(err)
	}
	if err := journal.Close(); err != nil {
		t.Fatal(err)
	}
	if _, err := CaptureOfflineRecoverySet(context.Background(), primary, billingPath, outcomePath, destination); err == nil {
		t.Fatal("nonzero pending was certified as a zero-pending barrier")
	}
}

func TestO03OfflineVerificationRejectsTamperingAndWrongKey(t *testing.T) {
	primary, billingPath, outcomePath, destination := offlineRecoveryFixture(t)
	report, err := CaptureOfflineRecoverySet(context.Background(), primary, billingPath, outcomePath, destination)
	if err != nil {
		t.Fatal(err)
	}
	t.Setenv("FUSION_MASTER_KEY_VERSION", "wrong-version")
	if _, err := VerifyRecoverySetFile(context.Background(), report.ManifestPath); err == nil {
		t.Fatal("mismatched key version was accepted")
	}
	t.Setenv("FUSION_MASTER_KEY_VERSION", "offline-v1")
	t.Setenv("FUSION_MASTER_KEY", base64.RawURLEncoding.EncodeToString(bytes.Repeat([]byte{4}, 32)))
	if _, err := VerifyRecoverySetFile(context.Background(), report.ManifestPath); err == nil {
		t.Fatal("wrong key material was accepted with matching version")
	}
	t.Setenv("FUSION_MASTER_KEY", base64.RawURLEncoding.EncodeToString(bytes.Repeat([]byte{3}, 32)))
	payload, err := os.ReadFile(report.ManifestPath)
	if err != nil {
		t.Fatal(err)
	}
	var manifest recoverySet
	if err := json.Unmarshal(payload, &manifest); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(destination, filepath.Base(manifest.ReceiptPath)), []byte("[]"), 0600); err != nil {
		t.Fatal(err)
	}
	if _, err := VerifyRecoverySetFile(context.Background(), report.ManifestPath); err == nil {
		t.Fatal("changed receipt file passed the recovery manifest")
	}
}

func rewriteRecoveryArtifactProof(t *testing.T, manifestPath, name string) {
	t.Helper()
	payload, err := os.ReadFile(manifestPath)
	if err != nil {
		t.Fatal(err)
	}
	var set recoverySet
	if err := json.Unmarshal(payload, &set); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(filepath.Dir(manifestPath), filepath.Base(recoveryPaths(set)[name]))
	proof, err := recoveryFileProof(path)
	if err != nil {
		t.Fatal(err)
	}
	set.Artifacts[name] = proof
	payload, err = json.Marshal(set)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(manifestPath, payload, 0600); err != nil {
		t.Fatal(err)
	}
}

func TestO03OfflineVerificationRequiresCompleteReceiptAgreement(t *testing.T) {
	for _, damage := range []string{"missing-primary-receipt", "missing-exported-receipt"} {
		t.Run(damage, func(t *testing.T) {
			primary, billingPath, outcomePath, destination := offlineRecoveryFixture(t)
			report, err := CaptureOfflineRecoverySet(context.Background(), primary, billingPath, outcomePath, destination)
			if err != nil {
				t.Fatal(err)
			}
			if damage == "missing-primary-receipt" {
				database, err := sql.Open("sqlite", filepath.Join(destination, "primary.db"))
				if err != nil {
					t.Fatal(err)
				}
				if _, err := database.Exec("DELETE FROM token_settlements"); err != nil {
					t.Fatal(err)
				}
				if err := database.Close(); err != nil {
					t.Fatal(err)
				}
				rewriteRecoveryArtifactProof(t, report.ManifestPath, "primary")
			} else {
				if err := os.WriteFile(filepath.Join(destination, "receipts.json"), []byte("[]"), 0600); err != nil {
					t.Fatal(err)
				}
				rewriteRecoveryArtifactProof(t, report.ManifestPath, "receipts")
			}
			if verified, err := VerifyRecoverySetFile(context.Background(), report.ManifestPath); err == nil || verified.Verified {
				t.Fatalf("incomplete receipt agreement certified: report=%+v err=%v", verified, err)
			}
		})
	}
}

func TestO03OfflineRecoveryBundleCanBeRelocated(t *testing.T) {
	primary, billingPath, outcomePath, destination := offlineRecoveryFixture(t)
	report, err := CaptureOfflineRecoverySet(context.Background(), primary, billingPath, outcomePath, destination)
	if err != nil {
		t.Fatal(err)
	}
	relocated := filepath.Join(t.TempDir(), "relocated")
	if err := os.Rename(destination, relocated); err != nil {
		t.Fatal(err)
	}
	verified, err := VerifyRecoverySetFile(context.Background(), filepath.Join(relocated, filepath.Base(report.ManifestPath)))
	if err != nil || !verified.Verified {
		t.Fatalf("relocated recovery bundle cannot restore: report=%+v err=%v", verified, err)
	}
}

func TestO03OfflineCaptureWithExistingDefaultKeyFile(t *testing.T) {
	primary, billingPath, outcomePath, destination := offlineRecoveryFixture(t)
	keyPath := filepath.Join(filepath.Dir(primary), "fusion-master.key")
	if err := os.WriteFile(keyPath, []byte(os.Getenv("FUSION_MASTER_KEY")), 0600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("FUSION_MASTER_KEY", "")
	report, err := CaptureOfflineRecoverySet(context.Background(), primary, billingPath, outcomePath, destination)
	if err != nil || !report.Verified {
		t.Fatalf("capture using existing default key file: report=%+v err=%v", report, err)
	}
	if _, err := os.Stat(filepath.Join(destination, "fusion-master.key")); !os.IsNotExist(err) {
		t.Fatal("capture copied private key material into the recovery bundle")
	}
	t.Setenv("FUSION_MASTER_KEY_FILE", keyPath)
	if verified, err := VerifyRecoverySetFile(context.Background(), report.ManifestPath); err != nil || !verified.Verified {
		t.Fatalf("explicit separately stored recovery key: report=%+v err=%v", verified, err)
	}
}
