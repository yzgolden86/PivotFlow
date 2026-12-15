package app

import (
	"context"
	"errors"
	"sync/atomic"
	"testing"

	"github.com/yzgolden86/PivotFlow/internal/model"
	"github.com/yzgolden86/PivotFlow/internal/storage"
)

type r08CostLoadStore struct {
	storage.Store
	costLoadFails atomic.Bool
}

func (s *r08CostLoadStore) GetChannelCostsForDay(ctx context.Context, dayBucket string) (map[int64]float64, error) {
	if s.costLoadFails.Load() {
		return nil, errors.New("cost storage unavailable")
	}
	return s.Store.GetChannelCostsForDay(ctx, dayBucket)
}

func TestR08CostLoadFailureKeepsLimitedChannelOutOfPool(t *testing.T) {
	srv := newInMemoryServer(t)
	failingStore := &r08CostLoadStore{Store: srv.store}
	failingStore.costLoadFails.Store(true)
	srv.store = failingStore

	ctx := context.Background()
	limited, err := srv.store.CreateConfig(ctx, &model.Config{
		Name: "limited", URLs: model.ChannelURLs{{URL: "https://limited.invalid"}},
		Priority: 100, Enabled: true, DailyCostLimit: 10,
		ModelEntries: []model.ModelEntry{{Model: "r08-model"}},
	})
	if err != nil {
		t.Fatalf("CreateConfig limited failed: %v", err)
	}
	unlimited, err := srv.store.CreateConfig(ctx, &model.Config{
		Name: "unlimited", URLs: model.ChannelURLs{{URL: "https://unlimited.invalid"}},
		Priority: 90, Enabled: true, DailyCostLimit: 0,
		ModelEntries: []model.ModelEntry{{Model: "r08-model"}},
	})
	if err != nil {
		t.Fatalf("CreateConfig unlimited failed: %v", err)
	}

	if err := bootstrapCostAndURLStats(failingStore, srv.costCache, srv.urlSelector); err == nil {
		t.Fatal("failed cost bootstrap returned no error")
	}
	if got := srv.costCache.Status(); got != "unknown" {
		t.Fatalf("CostCache status after failed bootstrap = %q, want unknown", got)
	}

	view := srv.loadRouteSelectionSnapshot(ctx, "r08-model")
	channels := []*model.Config{limited, unlimited}
	if names := channelNames(srv.filterRouteCostLimitsForSnapshot(channels, view.costs)); len(names) != 1 || names[0] != "unlimited" {
		t.Fatalf("filterRouteCostLimitsForSnapshot = %v, want only unlimited channel", names)
	}
	filtered := srv.filterCostLimitChannels(channels)
	if len(filtered) != 1 || filtered[0].ID != unlimited.ID {
		t.Fatalf("filterCostLimitChannels = %v, want only unlimited channel", channelNames(filtered))
	}
	failingStore.costLoadFails.Store(false)
	if err := srv.retryCostLoadOnce(); err != nil {
		t.Fatalf("retryCostLoadOnce failed: %v", err)
	}
	if got := srv.costCache.Status(); got != "ready" {
		t.Fatalf("CostCache status after successful retry = %q, want ready", got)
	}

	view = srv.loadRouteSelectionSnapshot(ctx, "r08-model")
	if names := channelNames(srv.filterRouteCostLimitsForSnapshot(channels, view.costs)); len(names) != 2 {
		t.Fatalf("filterRouteCostLimitsForSnapshot after recovery = %v, want both channels", names)
	}
	if filtered := srv.filterCostLimitChannels(channels); len(filtered) != 2 {
		t.Fatalf("filterCostLimitChannels after recovery = %v, want both channels", channelNames(filtered))
	}
}

func channelNames(channels []*model.Config) []string {
	names := make([]string, 0, len(channels))
	for _, ch := range channels {
		names = append(names, ch.Name)
	}
	return names
}
