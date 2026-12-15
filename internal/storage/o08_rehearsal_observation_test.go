//go:build o08rehearsal

package storage

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/yzgolden86/PivotFlow/internal/accounting"
	"github.com/yzgolden86/PivotFlow/internal/model"
)

func TestO08ObserveRealSQLiteDiskAndSettlementReplay(t *testing.T) {
	ctx := context.Background()
	root := t.TempDir()
	primaryPath, journalPath := filepath.Join(root, "primary.db"), filepath.Join(root, "billing.db")
	store, err := CreateSQLiteStore(primaryPath)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = store.Close() })
	journal, err := accounting.Open(journalPath)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = journal.Close() })
	tokenHash := model.HashToken("o08-synthetic-settlement-only")
	if err := store.CreateAuthToken(ctx, &model.AuthToken{Token: tokenHash, Description: "O08 isolated", CreatedAt: time.Now(), IsActive: true}); err != nil {
		t.Fatal(err)
	}
	event := model.TokenSettlement{ID: "o08-request-1", TokenHash: tokenHash, OccurredAt: time.Now().UnixMilli(), PromptTokens: 11, CompletionTokens: 7, CostUSD: 0.4, EffectiveCostUSD: 0.2}
	if err := journal.Append(ctx, event); err != nil {
		t.Fatal(err)
	}
	if err := store.ApplyTokenSettlement(ctx, event); err != nil {
		t.Fatal(err)
	}
	if err := store.Close(); err != nil {
		t.Fatal(err)
	}
	reopened, err := CreateSQLiteStore(primaryPath)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = reopened.Close() }()
	pending, err := journal.Pending(ctx, 10)
	if err != nil || len(pending) != 1 {
		t.Fatalf("lost ACK fixture pending=%v err=%v", pending, err)
	}
	if err := reopened.ApplyTokenSettlement(ctx, pending[0]); err != nil {
		t.Fatal(err)
	}
	if err := journal.Ack(ctx, pending[0].ID); err != nil {
		t.Fatal(err)
	}
	remaining, err := journal.Count(ctx)
	if err != nil {
		t.Fatal(err)
	}
	token, err := reopened.GetAuthTokenByValue(ctx, tokenHash)
	if err != nil {
		t.Fatal(err)
	}
	if token.SuccessCount != 1 || token.CostUsedMicroUSD != 200000 || token.PromptTokensTotal != 11 || remaining != 0 {
		t.Fatalf("real SQL replay double counted or lost event: token=%+v pending=%d", token, remaining)
	}
	conflict := event
	conflict.EffectiveCostUSD = 0.3
	if err := reopened.ApplyTokenSettlement(ctx, conflict); err == nil {
		t.Fatal("conflicting stable identity accepted")
	}
	o08LogMeasurement(t, "event_idempotency", "SQLStore.ApplyTokenSettlement + accounting.Journal", "events_and_microusd", map[string]any{
		"success_count": token.SuccessCount, "cost_used_microusd": token.CostUsedMicroUSD,
		"prompt_tokens_total": token.PromptTokensTotal, "journal_pending": remaining, "conflict_rejected": true,
	})
	files := make(map[string]any)
	for _, item := range []struct{ role, path string }{{"primary", primaryPath}, {"journal", journalPath}} {
		for _, suffix := range []string{"", "-wal", "-shm"} {
			key := item.role + suffix
			info, err := os.Stat(item.path + suffix)
			if os.IsNotExist(err) {
				files[key] = map[string]any{"status": "unavailable", "bytes": nil, "reason": "file_absent_at_snapshot"}
				continue
			}
			if err != nil {
				t.Fatal(err)
			}
			if !info.Mode().IsRegular() || info.Size() <= 0 {
				t.Fatalf("invalid SQLite artifact %s", key)
			}
			files[key] = map[string]any{"status": "measured", "bytes": info.Size(), "basename": filepath.Base(item.path + suffix)}
		}
	}
	o08LogMeasurement(t, "database_disk_bytes", "os.Stat explicit primary.db/billing.db/WAL/SHM", "bytes_by_file", files)
}

func o08LogMeasurement(t *testing.T, name, source, unit string, value any) {
	t.Helper()
	payload, err := json.Marshal(map[string]any{"name": name, "status": "measured", "scope": "isolated_storage_component_snapshot", "source": source, "unit": unit, "value": value, "observed_at": time.Now().UTC()})
	if err != nil {
		t.Fatal(err)
	}
	t.Logf("O08_METRIC=%s", payload)
}
