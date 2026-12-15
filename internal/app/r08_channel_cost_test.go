package app

import (
	"context"
	"errors"
	"sync/atomic"
	"testing"
	"time"

	"github.com/yzgolden86/PivotFlow/internal/model"
	"github.com/yzgolden86/PivotFlow/internal/storage"
)

type r08CostWriteFailingStore struct {
	storage.Store
	failApply atomic.Bool
}

func (s *r08CostWriteFailingStore) ApplyChannelCostEvent(ctx context.Context, event model.ChannelCostEvent) error {
	if s.failApply.Load() {
		return errors.New("channel cost ledger unavailable")
	}
	return s.Store.ApplyChannelCostEvent(ctx, event)
}

func TestR08DurableCostLedgerWriteFailurePreventsCacheAndLog(t *testing.T) {
	srv := newInMemoryServer(t)
	failing := &r08CostWriteFailingStore{Store: srv.store}
	failing.failApply.Store(true)
	srv.store = failing

	entry := &model.LogEntry{
		Time:           model.JSONTime{Time: time.Now()},
		ChannelID:      7,
		LogSource:      model.LogSourceProxy,
		StatusCode:     200,
		Cost:           2,
		CostMultiplier: 1,
		CostSource:     "local_estimate",
		CostStatus:     "estimated",
		CostBasis:      "token",
		RequestID:      "req-durable",
		AttemptNumber:  1,
	}
	srv.AddLogAsync(entry)
	if got := srv.costCache.Get(7); got != 0 {
		t.Fatalf("cost cache after durable write failure = %v, want 0", got)
	}

	failing.failApply.Store(false)
	srv.AddLogAsync(entry)
	if got := srv.costCache.Get(7); got < 1.99 {
		t.Fatalf("cost cache after durable write = %v, want >= 2", got)
	}
	costs, err := srv.store.GetChannelCostsForDay(context.Background(), time.Now().Format("2006-01-02"))
	if err != nil {
		t.Fatalf("get channel costs: %v", err)
	}
	if costs[7] < 1.99 {
		t.Fatalf("durable channel cost = %v, want >= 2", costs[7])
	}
}
