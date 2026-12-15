package app

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/yzgolden86/PivotFlow/internal/model"
	outcomejournal "github.com/yzgolden86/PivotFlow/internal/site/outcome"
	"github.com/yzgolden86/PivotFlow/internal/version"
)

func o03Settlement(id string) model.TokenSettlement {
	return model.TokenSettlement{ID: id, TokenHash: model.HashToken("o03-synthetic-client"), OccurredAt: 1_700_000_000_000,
		PromptTokens: 3, CompletionTokens: 2, CostUSD: 0.001, EffectiveCostUSD: 0.001}
}

func o03Outcome(id string) model.SiteOutcome {
	before, after, delta := 7.5, 8.0, 0.5
	return model.SiteOutcome{ID: id, Kind: "checkin", SiteID: 8, SiteAccountID: 21,
		OccurredAt: 1_700_000_001_000, LocalDay: "2023-11-14",
		Checkin: &model.SiteOutcomeCheckin{AttemptID: 31, RunID: 41, AttemptNo: 1, Status: "success",
			BalanceBefore: &before, BalanceAfter: &after, BalanceDelta: &delta}}
}

func o03FilledSet(t *testing.T, root, primary string) recoverySet {
	t.Helper()
	write := func(name, data string) string {
		path := filepath.Join(root, name)
		if err := os.WriteFile(path, []byte(data), 0o600); err != nil {
			t.Fatal(err)
		}
		return path
	}
	write("primary.db", "primary-snapshot")
	write("local.db", "local-snapshot")
	barrierPath := write("barrier.json", `{"admission":"blocked","unpersisted":0,"billing_pending":0,"site_outcome_pending":0}`)
	return recoverySet{
		Version:        1,
		CapturedAt:     time.UnixMilli(1_700_000_010_000).UTC(),
		PrimaryPath:    filepath.Join(root, "primary.db"),
		LocalPath:      filepath.Join(root, "local.db"),
		BillingPath:    write("billing.db", "billing-snapshot"),
		OutcomePath:    write("outcomes.db", "outcome-snapshot"),
		ReceiptPath:    write("receipts.json", "[]"),
		KeyVersion:     "o03-key-v1",
		ProgramVersion: version.Version,
		ProgramCommit:  version.Commit,
		BarrierPath:    barrierPath,
		Barrier:        recoveryBarrier{Admission: "blocked", Unpersisted: 0, BillingPending: 0, SiteOutcomePending: 0},
	}
}

func TestO03RecoverySetRequiresEveryArtifactAndZeroPendingBarrier(t *testing.T) {
	set := o03FilledSet(t, t.TempDir(), "")
	if err := validateRecoverySet(set); err != nil {
		t.Fatalf("complete set rejected: %v", err)
	}
	for _, tc := range []struct {
		name   string
		mutate func(*recoverySet)
	}{
		{"missing primary", func(s *recoverySet) { s.PrimaryPath = "" }},
		{"missing local replica", func(s *recoverySet) { s.LocalPath = "" }},
		{"missing billing journal", func(s *recoverySet) { s.BillingPath = "" }},
		{"missing outcome journal", func(s *recoverySet) { s.OutcomePath = "" }},
		{"missing receipts", func(s *recoverySet) { s.ReceiptPath = "" }},
		{"missing key version", func(s *recoverySet) { s.KeyVersion = "" }},
		{"missing program version", func(s *recoverySet) { s.ProgramVersion = "" }},
		{"open admission", func(s *recoverySet) { s.Barrier.Admission = "ready" }},
		{"volatile results", func(s *recoverySet) { s.Barrier.Unpersisted = 1 }},
		{"billing backlog", func(s *recoverySet) { s.Barrier.BillingPending = 1 }},
		{"site outcome backlog", func(s *recoverySet) { s.Barrier.SiteOutcomePending = 1 }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			copy := set
			tc.mutate(&copy)
			if err := validateRecoverySet(copy); err == nil {
				t.Fatal("invalid recovery set was accepted")
			}
		})
	}
}

func TestO03RecoverySetRejectsMissingOrMismatchedFiles(t *testing.T) {
	root := t.TempDir()
	primary := filepath.Join(t.TempDir(), "primary.db")
	if err := os.WriteFile(primary, []byte("primary"), 0o600); err != nil {
		t.Fatal(err)
	}
	set := o03FilledSet(t, root, primary)
	if err := os.Remove(set.OutcomePath); err != nil {
		t.Fatal(err)
	}
	if err := validateRecoverySet(set); err == nil {
		t.Fatal("a missing journal file was accepted")
	}
	set = o03FilledSet(t, root, primary)
	if err := os.WriteFile(set.BarrierPath, []byte(`{"admission":"blocked","unpersisted":9,"billing_pending":0,"site_outcome_pending":0}`), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := validateRecoverySet(set); err == nil {
		t.Fatal("barrier file disagreed with the manifest and was accepted")
	}
}

func TestO03RecoveryVerificationReplaysPendingWithoutDoubleSettlement(t *testing.T) {
	ctx := context.Background()
	directory := t.TempDir()
	set := o03FilledSet(t, directory, "")

	payload, err := json.Marshal([]model.TokenSettlement{o03Settlement("o03-settlement-1"), o03Settlement("o03-settlement-1")})
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(set.ReceiptPath, payload, 0o600); err != nil {
		t.Fatal(err)
	}
	outcomes, err := json.Marshal([]model.SiteOutcome{o03Outcome("o03-outcome-1")})
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(set.OutcomePath, outcomes, 0o600); err != nil {
		t.Fatal(err)
	}
	for attempt := 1; attempt <= 2; attempt++ {
		result, err := verifyRecoverySet(ctx, set, func(receipts []model.TokenSettlement, outcomes []model.SiteOutcome) error {
			if attempt == 1 && (len(receipts) != 1 || len(outcomes) != 1) {
				return errors.New("synthetic restore did not receive both pending streams")
			}
			return nil
		})
		if err != nil || result.ReplayedReceipts != 1 || result.ReplayedOutcomes != 1 || result.DuplicateReceipts != 1 {
			t.Fatalf("attempt %d result=%+v err=%v", attempt, result, err)
		}
	}
}

func TestO03RecoveryVerificationRefusesUnhealthyRuntime(t *testing.T) {
	ctx := context.Background()
	server := &Server{store: &runtimeCleanupStore{}, siteControl: &siteControlService{store: &runtimeCleanupStore{}}}
	if _, err := createRecoveryBarrier(ctx, server); err == nil {
		t.Fatal("runtime without completed shutdown claimed a stopped-write barrier")
	}
}

func TestO03BarrierRequiresCompletedDrain(t *testing.T) {
	server := &Server{billing: newBillingService(nil, nil), shutdownDone: make(chan struct{})}
	if _, err := createRecoveryBarrier(context.Background(), server); err == nil {
		t.Fatal("live billing admission was certified as stopped")
	}
	server.isShuttingDown.Store(true)
	if _, err := createRecoveryBarrier(context.Background(), server); err == nil {
		t.Fatal("shutdown initiation was mistaken for completed draining")
	}
	close(server.shutdownDone)
	barrier, err := createRecoveryBarrier(context.Background(), server)
	if err != nil || barrier.Admission != "blocked" {
		t.Fatalf("completed clean shutdown barrier=%+v err=%v", barrier, err)
	}
	server.shutdownErr = errors.New("unpersisted result remains")
	if _, err := createRecoveryBarrier(context.Background(), server); err == nil {
		t.Fatal("failed shutdown claimed a consistent recovery point")
	}
}

func TestO03RecoveryRejectsConflictingReceiptIdentity(t *testing.T) {
	set := o03FilledSet(t, t.TempDir(), "")
	first := o03Settlement("same-id")
	second := first
	second.EffectiveCostUSD = 100
	payload, err := json.Marshal([]model.TokenSettlement{first, second})
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(set.ReceiptPath, payload, 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(set.OutcomePath, []byte("[]"), 0600); err != nil {
		t.Fatal(err)
	}
	called := false
	_, err = verifyRecoverySet(context.Background(), set, func([]model.TokenSettlement, []model.SiteOutcome) error {
		called = true
		return nil
	})
	if err == nil || called {
		t.Fatalf("conflicting settlement accepted: err=%v restoreCalled=%v", err, called)
	}
}

func TestO03RecoverySetRecordsMeasuredRPOAndRTO(t *testing.T) {
	root := t.TempDir()
	set := o03FilledSet(t, root, filepath.Join(root, "primary.db"))
	if err := os.WriteFile(set.PrimaryPath, []byte("primary"), 0o600); err != nil {
		t.Fatal(err)
	}
	set.StartedAt = time.UnixMilli(1_700_000_000_000).UTC()
	set.CapturedAt = time.UnixMilli(1_700_000_060_000).UTC()
	report, err := describeRecoverySet(set, time.UnixMilli(1_700_000_120_000).UTC())
	if err != nil {
		t.Fatal(err)
	}
	if report.RPOMinutes != 1 || report.RTOMinutes != 1 {
		t.Fatalf("measured RPO/RTO = %d/%d minutes, want 1/1", report.RPOMinutes, report.RTOMinutes)
	}
	if report.TargetRPOHours != 24 || report.TargetRTOMinutes != 30 || report.TargetMet {
		t.Fatalf("target promise was inferred from a synthetic drill: %+v", report)
	}
}

func TestO03RecoverySetIsSQLiteSnapshotSafe(t *testing.T) {
	set := recoverySet{}
	data, err := json.Marshal(set)
	if err != nil {
		t.Fatal(err)
	}
	for _, forbidden := range []string{"active-wal", "wal-shm", "FUSION_MASTER_KEY\"", "password"} {
		if containsAny(string(data), forbidden) {
			t.Fatalf("recovery manifest leaked or requested %q: %s", forbidden, data)
		}
	}
	if err := verifyRecoverySnapshotPaths(set, fmt.Sprintf("%s-wal", "active-wal"), fmt.Sprintf("%s-shm", "active-wal")); err == nil {
		t.Fatal("active WAL auxiliary files were not rejected")
	}
}

func TestO03OutcomeJournalSnapshotReplaysPendingIdempotently(t *testing.T) {
	ctx := context.Background()
	directory := t.TempDir()
	sourcePath := filepath.Join(directory, "source-outcomes.db")
	targetPath := filepath.Join(directory, "target-outcomes.db")
	source, err := outcomejournal.Open(sourcePath)
	if err != nil {
		t.Fatal(err)
	}
	target, err := outcomejournal.Open(targetPath)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = source.Close(); _ = target.Close() }()

	event := o03Outcome("o03-journal-replay")
	if err := source.Append(ctx, event); err != nil {
		t.Fatal(err)
	}
	payload, _, err := event.Payload()
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(directory, "outcomes.json"), payload, 0o600); err != nil {
		t.Fatal(err)
	}
	var decoded model.SiteOutcome
	if err := json.Unmarshal(payload, &decoded); err != nil {
		t.Fatal(err)
	}
	if err := target.Append(ctx, decoded); err != nil {
		t.Fatal(err)
	}
	if err := target.Append(ctx, decoded); err != nil {
		t.Fatalf("repeated append with identical payload was not idempotent: %v", err)
	}
	pending, err := target.Pending(ctx, 100)
	if err != nil || len(pending) != 1 || pending[0].ID != event.ID {
		t.Fatalf("pending=%+v err=%v", pending, err)
	}
	if err := target.Ack(ctx, decoded); err != nil {
		t.Fatal(err)
	}
	remaining, err := target.Pending(ctx, 100)
	if err != nil || len(remaining) != 0 {
		t.Fatalf("remaining=%+v err=%v", remaining, err)
	}
}
