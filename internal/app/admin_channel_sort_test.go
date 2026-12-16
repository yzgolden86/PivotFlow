package app

import (
	"testing"
	"time"

	"github.com/yzgolden86/PivotFlow/internal/model"
)

func TestSortChannelConfigsByPriorityUsesNewestAsTieBreaker(t *testing.T) {
	createdAt := func(hour int) model.JSONTime {
		return model.JSONTime{Time: time.Date(2026, time.December, 16, hour, 0, 0, 0, time.UTC)}
	}
	channels := []*model.Config{
		{ID: 8, Name: "older-high", Priority: 10, CreatedAt: createdAt(9)},
		{ID: 9, Name: "newer-high", Priority: 10, CreatedAt: createdAt(10)},
		{ID: 10, Name: "lower-newest", Priority: 9, CreatedAt: createdAt(11)},
		{ID: 11, Name: "same-time-larger-id", Priority: 10, CreatedAt: createdAt(10)},
	}
	sortChannelConfigsByPriority(channels, nil, false)
	want := []int64{11, 9, 8, 10}
	for index, channel := range channels {
		if channel.ID != want[index] {
			t.Fatalf("channel order = %v, want IDs %v", channelSortTestIDs(channels), want)
		}
	}
}

func TestSortChannelConfigsByEffectivePriorityKeepsBasePriorityAndRecencyTies(t *testing.T) {
	createdAt := func(hour int) model.JSONTime {
		return model.JSONTime{Time: time.Date(2026, time.December, 16, hour, 0, 0, 0, time.UTC)}
	}
	channels := []*model.Config{
		{ID: 1, Priority: 9, CreatedAt: createdAt(12)},
		{ID: 2, Priority: 10, CreatedAt: createdAt(9)},
		{ID: 3, Priority: 10, CreatedAt: createdAt(11)},
	}
	effective := map[int64]float64{1: 8, 2: 8, 3: 8}
	sortChannelConfigsByPriority(channels, effective, true)
	want := []int64{3, 2, 1}
	for index, channel := range channels {
		if channel.ID != want[index] {
			t.Fatalf("channel order = %v, want IDs %v", channelSortTestIDs(channels), want)
		}
	}
}

func channelSortTestIDs(channels []*model.Config) []int64 {
	ids := make([]int64, len(channels))
	for index, channel := range channels {
		ids[index] = channel.ID
	}
	return ids
}
