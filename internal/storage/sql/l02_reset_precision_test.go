package sql_test

import (
	"context"
	"path/filepath"
	"testing"
	"time"

	"github.com/yzgolden86/PivotFlow/internal/storage"
)

func TestL02ExactCooldownDeadlinesNeverRoundDown(t *testing.T) {
	store, err := storage.CreateSQLiteStore(filepath.Join(t.TempDir(), "reset-precision.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = store.Close() })
	ctx := context.Background()
	channelID := createTestChannel(t, ctx, store, "l02-precision")
	createTestAPIKey(t, ctx, store, channelID, 0)
	whole := time.Now().Add(time.Minute).Truncate(time.Second)
	for _, scope := range []string{"channel", "key", "model"} {
		t.Run(scope, func(t *testing.T) {
			for _, precision := range []struct {
				name   string
				offset time.Duration
				extra  int64
			}{
				{name: "whole_second"},
				{name: "one_nanosecond", offset: time.Nanosecond, extra: 1},
				{name: "seven_hundred_milliseconds", offset: 700 * time.Millisecond, extra: 1},
			} {
				t.Run(precision.name, func(t *testing.T) {
					until := whole.Add(precision.offset)
					var stored time.Time
					switch scope {
					case "channel":
						err = store.SetChannelCooldown(ctx, channelID, until)
						if err == nil {
							var deadlines map[int64]time.Time
							deadlines, err = store.GetAllChannelCooldowns(ctx)
							stored = deadlines[channelID]
							cfg, configErr := store.GetConfig(ctx, channelID)
							if configErr != nil || cfg.CooldownUntil != whole.Unix()+precision.extra {
								t.Fatalf("channel config deadline was rounded down: cfg=%+v err=%v", cfg, configErr)
							}
						}
					case "key":
						err = store.SetKeyCooldown(ctx, channelID, 0, until)
						if err == nil {
							var deadlines map[int64]map[int]time.Time
							deadlines, err = store.GetAllKeyCooldowns(ctx)
							stored = deadlines[channelID][0]
						}
					case "model":
						err = store.SetModelCooldown(ctx, channelID, "gpt-4", until)
						if err == nil {
							var deadlines map[int64]map[string]time.Time
							deadlines, err = store.GetAllModelCooldowns(ctx)
							stored = deadlines[channelID]["gpt-4"]
						}
					}
					if err != nil {
						t.Fatal(err)
					}
					if stored.Unix() != whole.Unix()+precision.extra || stored.Before(until) || stored.Sub(until) >= time.Second {
						t.Fatalf("persisted deadline=%s, want no earlier than %s with less than 1s rounding", stored.Format(time.RFC3339Nano), until.Format(time.RFC3339Nano))
					}
				})
			}
		})
	}
}
