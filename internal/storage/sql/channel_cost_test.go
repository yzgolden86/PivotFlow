package sql_test

import (
	"context"
	"errors"
	"path/filepath"
	"testing"
	"time"

	"github.com/yzgolden86/PivotFlow/internal/model"
	"github.com/yzgolden86/PivotFlow/internal/storage"
)

func TestR08ChannelCostEventReplayDoesNotDoubleCount(t *testing.T) {
	ctx := context.Background()
	dbPath := filepath.Join(t.TempDir(), "channel-cost.db")
	store, err := storage.CreateSQLiteStore(dbPath)
	if err != nil {
		t.Fatalf("create sqlite store: %v", err)
	}

	day := "2026-12-10"
	otherDay := "2026-12-11"
	occurredAt := time.UnixMilli(1_767_000_000_123).UTC()
	event := model.NewChannelCostEvent(42, day, 1.25, "req-1", 2, occurredAt)

	if err := store.ApplyChannelCostEvent(ctx, event); err != nil {
		t.Fatalf("apply event: %v", err)
	}
	assertChannelCostTotal(t, ctx, store, day, 42, 1.25)

	if err := store.ApplyChannelCostEvent(ctx, event); err != nil {
		t.Fatalf("replay identical event: %v", err)
	}
	assertChannelCostTotal(t, ctx, store, day, 42, 1.25)

	conflict := event
	conflict.AmountUSD = 9.99
	conflict.PayloadHash = model.NewChannelCostEvent(42, day, 9.99, "req-1", 2, occurredAt).PayloadHash
	if err := store.ApplyChannelCostEvent(ctx, conflict); !errors.Is(err, storage.ErrChannelCostConflict) {
		t.Fatalf("conflict error = %v, want ErrChannelCostConflict", err)
	}
	assertChannelCostTotal(t, ctx, store, day, 42, 1.25)

	otherDayEvent := model.NewChannelCostEvent(42, otherDay, 3.5, "req-1", 2, occurredAt)
	if err := store.ApplyChannelCostEvent(ctx, otherDayEvent); err != nil {
		t.Fatalf("apply other day event: %v", err)
	}
	assertChannelCostTotal(t, ctx, store, day, 42, 1.25)
	assertChannelCostTotal(t, ctx, store, otherDay, 42, 3.5)

	if err := store.Close(); err != nil {
		t.Fatalf("close store: %v", err)
	}

	reopened, err := storage.CreateSQLiteStore(dbPath)
	if err != nil {
		t.Fatalf("reopen sqlite store: %v", err)
	}
	t.Cleanup(func() { _ = reopened.Close() })
	assertChannelCostTotal(t, ctx, reopened, day, 42, 1.25)
	assertChannelCostTotal(t, ctx, reopened, otherDay, 42, 3.5)
}

func assertChannelCostTotal(t *testing.T, ctx context.Context, store storage.Store, day string, channelID int64, want float64) {
	t.Helper()
	costs, err := store.GetChannelCostsForDay(ctx, day)
	if err != nil {
		t.Fatalf("get channel costs for %s: %v", day, err)
	}
	if got := costs[channelID]; mathAbsDiff(got, want) > 1e-9 {
		t.Fatalf("channel %d cost for %s = %.9f, want %.9f", channelID, day, got, want)
	}
}

func mathAbsDiff(left, right float64) float64 {
	if left < right {
		return right - left
	}
	return left - right
}
