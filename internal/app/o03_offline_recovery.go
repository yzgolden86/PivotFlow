package app

import (
	"bytes"
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/yzgolden86/PivotFlow/internal/accounting"
	"github.com/yzgolden86/PivotFlow/internal/model"
	"github.com/yzgolden86/PivotFlow/internal/site/outcome"
	"github.com/yzgolden86/PivotFlow/internal/storage"
	sqlstore "github.com/yzgolden86/PivotFlow/internal/storage/sql"
	"github.com/yzgolden86/PivotFlow/internal/version"
)

type RecoveryVerificationReport struct {
	ManifestPath     string `json:"manifest_path"`
	Verified         bool   `json:"verified"`
	ReplayedReceipts int    `json:"replayed_receipts"`
	ReplayedOutcomes int    `json:"replayed_outcomes"`
	BillingPending   int64  `json:"billing_pending"`
	OutcomePending   int64  `json:"outcome_pending"`
	TargetProven     bool   `json:"target_proven"`
}

type recoveryDatabaseLease struct {
	database   *sql.DB
	connection *sql.Conn
}

func holdRecoveryDatabase(ctx context.Context, path string) (*recoveryDatabaseLease, error) {
	database, err := storage.OpenOfflineSQLite(ctx, path, false)
	if err != nil {
		return nil, err
	}
	connection, err := database.Conn(ctx)
	if err != nil {
		_ = database.Close()
		return nil, err
	}
	if _, err := connection.ExecContext(ctx, "BEGIN IMMEDIATE"); err != nil {
		_ = connection.Close()
		_ = database.Close()
		return nil, fmt.Errorf("stop writers before recovery capture: %w", err)
	}
	return &recoveryDatabaseLease{database: database, connection: connection}, nil
}

func (lease *recoveryDatabaseLease) close() {
	_, _ = lease.connection.ExecContext(context.Background(), "ROLLBACK")
	_ = lease.connection.Close()
	_ = lease.database.Close()
}

func recoveryFileProof(path string) (recoveryArtifact, error) {
	file, err := os.Open(path)
	if err != nil {
		return recoveryArtifact{}, err
	}
	defer func() { _ = file.Close() }()
	info, err := file.Stat()
	if err != nil || !info.Mode().IsRegular() || info.Size() == 0 {
		return recoveryArtifact{}, errors.New("recovery artifact must be a non-empty regular file")
	}
	hash := sha256.New()
	size, err := io.Copy(hash, file)
	if err != nil {
		return recoveryArtifact{}, err
	}
	return recoveryArtifact{Bytes: size, SHA256: hex.EncodeToString(hash.Sum(nil))}, nil
}

func recoveryPaths(set recoverySet) map[string]string {
	return map[string]string{"primary": set.PrimaryPath, "local": set.LocalPath, "billing": set.BillingPath, "outcomes": set.OutcomePath, "receipts": set.ReceiptPath, "barrier": set.BarrierPath}
}

func recoveryKeyProof(primary string, sealed string) (string, error) {
	cipher, err := storage.LoadOfflineCredentialCipher(primary)
	if err != nil {
		return "", err
	}
	if sealed != "" {
		var marker string
		if err := cipher.Open(sealed, &marker); err != nil || marker != "pivotflow-recovery-key-v2" {
			return "", errors.New("recovery key material or key version does not match")
		}
		return cipher.Version(), nil
	}
	return cipher.Seal("pivotflow-recovery-key-v2")
}

func CaptureOfflineRecoverySet(ctx context.Context, primaryPath, billingPath, outcomePath, destination string) (RecoveryVerificationReport, error) {
	var report RecoveryVerificationReport
	if err := storage.ValidateOfflineSQLiteEnvironment(); err != nil {
		return report, err
	}
	paths := []string{primaryPath, billingPath, outcomePath}
	for index, path := range paths {
		if err := storage.ValidateOfflineSQLitePath(path); err != nil {
			return report, err
		}
		current, err := os.Stat(path)
		if err != nil {
			return report, err
		}
		for _, previous := range paths[:index] {
			other, err := os.Stat(previous)
			if err != nil || os.SameFile(current, other) {
				return report, errors.New("primary and independent journals must be separate files")
			}
		}
	}
	if strings.TrimSpace(destination) == "" {
		return report, errors.New("recovery destination is required")
	}
	absolute, err := filepath.Abs(destination)
	if err != nil {
		return report, err
	}
	if _, err := os.Lstat(absolute); !errors.Is(err, os.ErrNotExist) {
		return report, errors.New("recovery destination must not already exist")
	}
	keyProof, err := recoveryKeyProof(primaryPath, "")
	if err != nil {
		return report, err
	}
	cipher, err := storage.LoadOfflineCredentialCipher(primaryPath)
	if err != nil {
		return report, err
	}
	release, err := storage.AcquireInstanceLocks(ctx, primaryPath, billingPath, outcomePath)
	if err != nil {
		return report, err
	}
	defer func() { _ = release() }()
	leases := make([]*recoveryDatabaseLease, 0, len(paths))
	defer func() {
		for index := len(leases) - 1; index >= 0; index-- {
			leases[index].close()
		}
	}()
	for _, path := range paths {
		lease, err := holdRecoveryDatabase(ctx, path)
		if err != nil {
			return report, err
		}
		leases = append(leases, lease)
	}
	primary, err := storage.OpenOfflineSQLite(ctx, primaryPath, true)
	if err != nil {
		return report, err
	}
	defer func() { _ = primary.Close() }()
	if err := storage.VerifyOfflineSQLite(ctx, primary); err != nil {
		return report, err
	}
	if err := storage.VerifyOfflineCredentials(ctx, primary, primaryPath); err != nil {
		return report, err
	}
	var billingPending, outcomePending int64
	if err := leases[1].connection.QueryRowContext(ctx, "SELECT count(*) FROM pending_events").Scan(&billingPending); err != nil {
		return report, err
	}
	if err := leases[2].connection.QueryRowContext(ctx, "SELECT count(*) FROM site_outcome_events WHERE acknowledged=0").Scan(&outcomePending); err != nil {
		return report, err
	}
	if billingPending != 0 || outcomePending != 0 {
		return report, errors.New("recovery capture requires zero pending; complete offline journal replay before capture")
	}
	started := time.Now().UTC()
	if err := os.Mkdir(absolute, 0700); err != nil {
		return report, err
	}
	set := recoverySet{Version: 2, StartedAt: started, PrimaryPath: filepath.Join(absolute, "primary.db"), LocalPath: filepath.Join(absolute, "local.db"), BillingPath: filepath.Join(absolute, "billing.db"), OutcomePath: filepath.Join(absolute, "outcomes.db"), ReceiptPath: filepath.Join(absolute, "receipts.json"), BarrierPath: filepath.Join(absolute, "barrier.json"), Barrier: recoveryBarrier{Admission: "blocked"}, ProgramVersion: version.Version, ProgramCommit: version.Commit, KeyVersion: cipher.Version(), KeyProof: keyProof, Artifacts: make(map[string]recoveryArtifact)}
	for _, snapshot := range []struct{ source, target string }{{primaryPath, set.PrimaryPath}, {primaryPath, set.LocalPath}, {billingPath, set.BillingPath}, {outcomePath, set.OutcomePath}} {
		source, err := storage.OpenOfflineSQLite(ctx, snapshot.source, true)
		if err != nil {
			return report, err
		}
		if _, err := source.ExecContext(ctx, "PRAGMA query_only=OFF"); err != nil {
			_ = source.Close()
			return report, err
		}
		_, snapshotErr := source.ExecContext(ctx, "VACUUM INTO ?", snapshot.target)
		closeErr := source.Close()
		if err := errors.Join(snapshotErr, closeErr); err != nil {
			return report, err
		}
		if err := os.Chmod(snapshot.target, 0600); err != nil {
			return report, err
		}
	}
	receipts, err := readRecoveryReceipts(ctx, primary)
	if err != nil {
		return report, err
	}
	for path, value := range map[string]any{set.ReceiptPath: receipts, set.BarrierPath: set.Barrier} {
		payload, err := json.Marshal(value)
		if err != nil {
			return report, err
		}
		if err := os.WriteFile(path, payload, 0600); err != nil {
			return report, err
		}
	}
	set.CapturedAt = time.Now().UTC()
	for name, path := range recoveryPaths(set) {
		proof, err := recoveryFileProof(path)
		if err != nil {
			return report, err
		}
		set.Artifacts[name] = proof
	}
	manifest := filepath.Join(absolute, "recovery-set.json")
	portable := set
	portable.PrimaryPath = filepath.Base(set.PrimaryPath)
	portable.LocalPath = filepath.Base(set.LocalPath)
	portable.BillingPath = filepath.Base(set.BillingPath)
	portable.OutcomePath = filepath.Base(set.OutcomePath)
	portable.ReceiptPath = filepath.Base(set.ReceiptPath)
	portable.BarrierPath = filepath.Base(set.BarrierPath)
	payload, err := json.MarshalIndent(portable, "", "  ")
	if err != nil {
		return report, err
	}
	if err := os.WriteFile(manifest, append(payload, '\n'), 0600); err != nil {
		return report, err
	}
	return verifyRecoverySetFile(ctx, manifest, primaryPath)
}

func readRecoveryReceipts(ctx context.Context, database *sql.DB) ([]model.TokenSettlement, error) {
	rows, err := database.QueryContext(ctx, `SELECT id,token_hash,occurred_at,duration,is_streaming,first_byte_time,prompt_tokens,completion_tokens,cache_read_tokens,cache_creation_tokens,cost_usd,effective_cost_usd,cost_invalid FROM token_settlements ORDER BY id`)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	receipts := make([]model.TokenSettlement, 0)
	for rows.Next() {
		var event model.TokenSettlement
		if err := rows.Scan(&event.ID, &event.TokenHash, &event.OccurredAt, &event.Duration, &event.IsStreaming, &event.FirstByteTime, &event.PromptTokens, &event.CompletionTokens, &event.CacheReadTokens, &event.CacheCreationTokens, &event.CostUSD, &event.EffectiveCostUSD, &event.CostInvalid); err != nil {
			return nil, err
		}
		receipts = append(receipts, event)
	}
	return receipts, rows.Err()
}

func VerifyRecoverySetFile(ctx context.Context, manifestPath string) (RecoveryVerificationReport, error) {
	return verifyRecoverySetFile(ctx, manifestPath, "")
}

func verifyRecoverySetFile(ctx context.Context, manifestPath, keySource string) (report RecoveryVerificationReport, returnedErr error) {
	absoluteManifest, err := filepath.Abs(manifestPath)
	if err != nil {
		return report, err
	}
	report.ManifestPath = absoluteManifest
	payload, err := os.ReadFile(absoluteManifest)
	if err != nil {
		return report, err
	}
	var set recoverySet
	decoder := json.NewDecoder(bytes.NewReader(payload))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(&set); err != nil {
		return report, err
	}
	if set.Version != 2 || set.KeyProof == "" || len(set.Artifacts) != 6 {
		return report, errors.New("offline restore requires a version 2 recovery set with complete artifact hashes and key evidence")
	}
	resolve := func(path string) string {
		if filepath.IsAbs(path) {
			return filepath.Clean(path)
		}
		return filepath.Join(filepath.Dir(absoluteManifest), path)
	}
	set.PrimaryPath = resolve(set.PrimaryPath)
	set.LocalPath = resolve(set.LocalPath)
	set.BillingPath = resolve(set.BillingPath)
	set.OutcomePath = resolve(set.OutcomePath)
	set.ReceiptPath = resolve(set.ReceiptPath)
	set.BarrierPath = resolve(set.BarrierPath)
	if err := validateRecoverySet(set); err != nil {
		return report, err
	}
	if set.ProgramVersion != version.Version || set.ProgramCommit != version.Commit {
		return report, errors.New("recovery set program version or commit does not match this binary")
	}
	root, err := filepath.EvalSymlinks(filepath.Dir(absoluteManifest))
	if err != nil {
		return report, err
	}
	seen := make(map[string]bool)
	for name, path := range recoveryPaths(set) {
		resolved, err := filepath.EvalSymlinks(path)
		if err != nil {
			return report, err
		}
		relative, err := filepath.Rel(root, resolved)
		if err != nil || relative == "." || relative == ".." || strings.HasPrefix(relative, ".."+string(filepath.Separator)) || seen[resolved] {
			return report, errors.New("recovery artifact paths must be distinct files inside the recovery directory")
		}
		seen[resolved] = true
		proof, err := recoveryFileProof(resolved)
		if err != nil || proof != set.Artifacts[name] {
			return report, fmt.Errorf("recovery artifact %s size or SHA-256 changed", name)
		}
	}
	if keySource == "" {
		keySource = set.PrimaryPath
	}
	keyVersion, err := recoveryKeyProof(keySource, set.KeyProof)
	if err != nil || keyVersion != set.KeyVersion {
		return report, errors.New("recovery master key material or version does not match")
	}
	temporary, err := os.MkdirTemp("", "pivotflow-isolated-recovery-")
	if err != nil {
		return report, err
	}
	defer func() { returnedErr = errors.Join(returnedErr, os.RemoveAll(temporary)) }()
	clones := make(map[string]string)
	for _, name := range []string{"primary", "local", "billing", "outcomes"} {
		source := recoveryPaths(set)[name]
		destination := filepath.Join(temporary, name+".db")
		input, err := os.Open(source)
		if err != nil {
			return report, err
		}
		output, err := os.OpenFile(destination, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
		if err != nil {
			_ = input.Close()
			return report, err
		}
		_, copyErr := io.Copy(output, input)
		err = errors.Join(copyErr, output.Close(), input.Close())
		if err != nil {
			return report, err
		}
		proof, err := recoveryFileProof(destination)
		if err != nil || proof != set.Artifacts[name] {
			return report, fmt.Errorf("recovery artifact %s changed while cloning", name)
		}
		clones[name] = destination
	}
	database, err := storage.OpenOfflineSQLite(ctx, clones["primary"], false)
	if err != nil {
		return report, err
	}
	defer func() { returnedErr = errors.Join(returnedErr, database.Close()) }()
	if err := storage.VerifyOfflineSQLite(ctx, database); err != nil {
		return report, err
	}
	if err := storage.VerifyOfflineCredentials(ctx, database, keySource); err != nil {
		return report, err
	}
	if err := storage.VerifySQLiteSnapshot(ctx, clones["local"]); err != nil {
		return report, err
	}
	store := sqlstore.NewSQLStore(database, "sqlite")
	receiptPayload, err := os.ReadFile(set.ReceiptPath)
	if err != nil {
		return report, err
	}
	proofHash := sha256.Sum256(receiptPayload)
	if hex.EncodeToString(proofHash[:]) != set.Artifacts["receipts"].SHA256 {
		return report, errors.New("settlement receipts changed during verification")
	}
	var receipts []model.TokenSettlement
	if err := json.Unmarshal(receiptPayload, &receipts); err != nil {
		return report, err
	}
	storedReceipts, err := readRecoveryReceipts(ctx, database)
	if err != nil {
		return report, err
	}
	storedByID := make(map[string]model.TokenSettlement, len(storedReceipts))
	for _, receipt := range storedReceipts {
		storedByID[receipt.ID] = receipt
	}
	seenReceipts := make(map[string]model.TokenSettlement)
	for _, receipt := range receipts {
		if previous, exists := seenReceipts[receipt.ID]; exists {
			if previous != receipt {
				return report, errors.New("settlement identity has conflicting payloads")
			}
			continue
		}
		if existing, exists := storedByID[receipt.ID]; !exists || existing != receipt {
			return report, errors.New("exported settlement receipt does not match the primary recovery snapshot")
		}
		seenReceipts[receipt.ID] = receipt
	}
	if len(seenReceipts) != len(storedByID) {
		return report, errors.New("exported settlement receipts do not cover the complete primary recovery snapshot")
	}
	for _, receipt := range receipts {
		if err := store.ApplyTokenSettlement(ctx, receipt); err != nil && !errors.Is(err, model.ErrAuthTokenNotFound) {
			return report, err
		}
	}
	report.ReplayedReceipts = len(seenReceipts)
	billing, err := accounting.Open(clones["billing"])
	if err != nil {
		return report, err
	}
	defer func() { returnedErr = errors.Join(returnedErr, billing.Close()) }()
	if err := billing.Check(ctx); err != nil {
		return report, err
	}
	for {
		events, err := billing.Pending(ctx, 100)
		if err != nil {
			return report, err
		}
		if len(events) == 0 {
			break
		}
		for _, event := range events {
			if err := store.ApplyTokenSettlement(ctx, event); err != nil && !errors.Is(err, model.ErrAuthTokenNotFound) {
				return report, err
			}
			if err := billing.Ack(ctx, event.ID); err != nil {
				return report, err
			}
			report.ReplayedReceipts++
		}
	}
	journal, err := outcome.Open(clones["outcomes"])
	if err != nil {
		return report, err
	}
	defer func() { returnedErr = errors.Join(returnedErr, journal.Close()) }()
	if err := journal.Check(ctx); err != nil {
		return report, err
	}
	for {
		events, err := journal.Pending(ctx, 100)
		if err != nil {
			return report, err
		}
		if len(events) == 0 {
			break
		}
		for _, event := range events {
			if err := store.ApplySiteOutcome(ctx, event); err != nil {
				return report, err
			}
			if err := journal.Ack(ctx, event); err != nil {
				return report, err
			}
			report.ReplayedOutcomes++
		}
	}
	report.BillingPending, err = billing.Count(ctx)
	if err != nil {
		return report, err
	}
	report.OutcomePending, err = journal.Count(ctx)
	if err != nil {
		return report, err
	}
	if err := storage.VerifyOfflineIntegrity(ctx, database); err != nil {
		return report, err
	}
	report.Verified = report.BillingPending == 0 && report.OutcomePending == 0
	return report, nil
}
