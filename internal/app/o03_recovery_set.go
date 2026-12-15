package app

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"strings"
	"time"

	"github.com/yzgolden86/PivotFlow/internal/model"
)

const recoverySetSchemaVersion = 1

type recoveryBarrier struct {
	Admission          string `json:"admission"`
	Unpersisted        int    `json:"unpersisted"`
	BillingPending     int64  `json:"billing_pending"`
	SiteOutcomePending int64  `json:"site_outcome_pending"`
}

type recoverySet struct {
	Version        int                         `json:"version"`
	CapturedAt     time.Time                   `json:"captured_at"`
	StartedAt      time.Time                   `json:"started_at,omitempty"`
	PrimaryPath    string                      `json:"primary_path"`
	LocalPath      string                      `json:"local_path"`
	BillingPath    string                      `json:"billing_journal_path"`
	OutcomePath    string                      `json:"site_outcome_journal_path"`
	ReceiptPath    string                      `json:"receipt_path"`
	KeyVersion     string                      `json:"key_version"`
	ProgramVersion string                      `json:"program_version"`
	ProgramCommit  string                      `json:"program_commit,omitempty"`
	BarrierPath    string                      `json:"barrier_path"`
	Barrier        recoveryBarrier             `json:"barrier"`
	Artifacts      map[string]recoveryArtifact `json:"artifacts,omitempty"`
	KeyProof       string                      `json:"key_proof,omitempty"`
}

type recoveryArtifact struct {
	Bytes  int64  `json:"bytes"`
	SHA256 string `json:"sha256"`
}

type recoveryVerificationResult struct {
	ReplayedReceipts  int `json:"replayed_receipts"`
	ReplayedOutcomes  int `json:"replayed_outcomes"`
	DuplicateReceipts int `json:"duplicate_receipts"`
}

type recoverySetReport struct {
	RPOMinutes       int64 `json:"rpo_minutes_measured"`
	RTOMinutes       int64 `json:"rto_minutes_measured"`
	TargetRPOHours   int   `json:"target_rpo_hours"`
	TargetRTOMinutes int   `json:"target_rto_minutes"`
	TargetMet        bool  `json:"target_proven"`
}

func createRecoveryBarrier(ctx context.Context, server *Server) (recoveryBarrier, error) {
	if server == nil {
		return recoveryBarrier{}, errors.New("recovery barrier requires a server")
	}
	if err := ctx.Err(); err != nil {
		return recoveryBarrier{}, err
	}
	if !server.isShuttingDown.Load() || server.shutdownDone == nil {
		return recoveryBarrier{}, errors.New("recovery requires completed shutdown; capture the offline databases after all writers drain")
	}
	select {
	case <-server.shutdownDone:
	default:
		return recoveryBarrier{}, errors.New("recovery requires all admitted work and background writers to finish")
	}
	if err := server.shutdownResult(); err != nil {
		return recoveryBarrier{}, fmt.Errorf("shutdown did not establish a clean recovery point: %w", err)
	}
	barrier := recoveryBarrier{Admission: "blocked"}
	if server.billing != nil {
		stats := server.billing.stats()
		barrier.BillingPending = stats.Pending
		barrier.Unpersisted = stats.Unpersisted
	}
	if server.siteControl != nil && server.siteControl.outcomes != nil && server.siteControl.outcomes.hasVolatile() {
		return barrier, errors.New("site outcomes still own unpersisted results")
	}
	if err := validateRecoveryBarrier(barrier); err != nil {
		return barrier, err
	}
	return barrier, nil
}

func validateRecoveryBarrier(barrier recoveryBarrier) error {
	if barrier.Admission != "blocked" {
		return errors.New("recovery barrier requires new admission to be blocked")
	}
	if barrier.Unpersisted != 0 || barrier.BillingPending != 0 || barrier.SiteOutcomePending != 0 {
		return errors.New("recovery barrier requires all pending events to be zero")
	}
	return nil
}

func validateRecoverySet(set recoverySet) error {
	if set.Version != recoverySetSchemaVersion && set.Version != 2 {
		return errors.New("unsupported recovery set version")
	}
	for name, path := range map[string]string{
		"primary": set.PrimaryPath, "local replica": set.LocalPath, "billing journal": set.BillingPath,
		"site outcome journal": set.OutcomePath, "settlement receipts": set.ReceiptPath, "barrier": set.BarrierPath,
	} {
		if strings.TrimSpace(path) == "" {
			return fmt.Errorf("recovery set is missing %s", name)
		}
		info, err := os.Stat(path)
		if err != nil {
			return fmt.Errorf("inspect %s: %w", name, err)
		}
		if !info.Mode().IsRegular() || info.Size() == 0 {
			return fmt.Errorf("%s is not a non-empty regular file", name)
		}
		if err := verifyRecoverySnapshotPaths(set, path); err != nil {
			return err
		}
	}
	if strings.TrimSpace(set.KeyVersion) == "" || strings.TrimSpace(set.ProgramVersion) == "" {
		return errors.New("recovery set is missing key or program version")
	}
	if err := validateRecoveryBarrier(set.Barrier); err != nil {
		return err
	}
	payload, err := os.ReadFile(set.BarrierPath)
	if err != nil {
		return fmt.Errorf("read recovery barrier: %w", err)
	}
	var recorded recoveryBarrier
	if err := json.Unmarshal(payload, &recorded); err != nil || recorded != set.Barrier {
		return errors.New("recovery barrier evidence does not match the manifest")
	}
	return nil
}

func verifyRecoverySnapshotPaths(set recoverySet, paths ...string) error {
	for _, path := range paths {
		if strings.HasSuffix(path, "-wal") || strings.HasSuffix(path, "-shm") {
			return errors.New("active WAL auxiliary files must not be copied as recovery snapshots")
		}
	}
	return nil
}

func loadRecoveryBarrier(path string) (recoveryBarrier, error) {
	payload, err := os.ReadFile(path)
	if err != nil {
		return recoveryBarrier{}, err
	}
	var barrier recoveryBarrier
	if err := json.Unmarshal(payload, &barrier); err != nil {
		return barrier, err
	}
	return barrier, validateRecoveryBarrier(barrier)
}

func verifyRecoverySet(ctx context.Context, set recoverySet, restore func([]model.TokenSettlement, []model.SiteOutcome) error) (recoveryVerificationResult, error) {
	var result recoveryVerificationResult
	if err := validateRecoverySet(set); err != nil {
		return result, err
	}
	barrier, err := loadRecoveryBarrier(set.BarrierPath)
	if err != nil || barrier != set.Barrier {
		return result, errors.New("recovery barrier changed after the set was captured")
	}
	receiptPayload, err := os.ReadFile(set.ReceiptPath)
	if err != nil {
		return result, err
	}
	var receipts []model.TokenSettlement
	if err := json.Unmarshal(receiptPayload, &receipts); err != nil {
		return result, fmt.Errorf("decode settlement receipts: %w", err)
	}
	seen := make(map[string]model.TokenSettlement, len(receipts))
	unique := receipts[:0]
	for _, receipt := range receipts {
		if receipt.ID == "" || receipt.TokenHash == "" || receipt.OccurredAt <= 0 {
			return result, errors.New("invalid settlement receipt identity")
		}
		if err := model.ValidateTokenSettlementCosts(receipt.CostUSD, receipt.EffectiveCostUSD); err != nil {
			return result, err
		}
		if previous, exists := seen[receipt.ID]; exists {
			if previous != receipt {
				return result, errors.New("settlement receipt identity has conflicting payloads")
			}
			result.DuplicateReceipts++
			continue
		}
		seen[receipt.ID] = receipt
		unique = append(unique, receipt)
	}
	outcomes, err := readRecoveryOutcomes(ctx, set.OutcomePath)
	if err != nil {
		return result, err
	}
	if restore != nil {
		if err := restore(unique, outcomes); err != nil {
			return result, fmt.Errorf("isolated restore: %w", err)
		}
	}
	result.ReplayedReceipts = len(unique)
	result.ReplayedOutcomes = len(outcomes)
	return result, nil
}

func readRecoveryOutcomes(ctx context.Context, path string) ([]model.SiteOutcome, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	payload, err := os.ReadFile(path)
	if err != nil {
		return nil, fmt.Errorf("read site outcome journal snapshot: %w", err)
	}
	var outcomes []model.SiteOutcome
	if err := json.Unmarshal(payload, &outcomes); err != nil {
		return nil, fmt.Errorf("decode site outcome journal snapshot: %w", err)
	}
	return outcomes, nil
}

func describeRecoverySet(set recoverySet, restoredAt time.Time) (recoverySetReport, error) {
	if err := validateRecoverySet(set); err != nil {
		return recoverySetReport{}, err
	}
	rpo := set.CapturedAt.Sub(set.StartedAt)
	rto := restoredAt.Sub(set.CapturedAt)
	if rpo < 0 || rto < 0 {
		return recoverySetReport{}, errors.New("recovery timestamps are out of order")
	}
	report := recoverySetReport{RPOMinutes: int64(rpo / time.Minute), RTOMinutes: int64(rto / time.Minute),
		TargetRPOHours: 24, TargetRTOMinutes: 30}
	report.TargetMet = false
	return report, nil
}
