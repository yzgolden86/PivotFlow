package app

import (
	"context"
	"testing"
	"time"

	"github.com/yzgolden86/PivotFlow/internal/cooldown"
	"github.com/yzgolden86/PivotFlow/internal/model"
)

func TestL02FractionalResetStaysExcludedUntilItsDeadline(t *testing.T) {
	for _, headerName := range []string{"Anthropic-Ratelimit-Requests-Reset", "X-Ratelimit-Reset-Tokens"} {
		t.Run(headerName, func(t *testing.T) {
			store, cleanup := setupTestStore(t)
			t.Cleanup(cleanup)
			ctx := context.Background()
			cfg, err := store.CreateConfig(ctx, &model.Config{
				Name:         "l02-selector-precision",
				URLs:         model.ChannelURLs{{URL: "https://example.invalid", Protocols: []string{"openai"}}},
				ModelEntries: []model.ModelEntry{{Model: "limited-model"}, {Model: "other-model"}},
				Enabled:      true,
			})
			if err != nil {
				t.Fatal(err)
			}
			reset := time.Now().Add(time.Minute).Truncate(time.Second).Add(700 * time.Millisecond)
			headerValue := reset.UTC().Format(time.RFC3339Nano)
			if headerName == "X-Ratelimit-Reset-Tokens" {
				headerValue = "17.5s"
			}
			manager := cooldown.NewManager(store, nil)
			decision, err := manager.Decide(ctx, cooldown.ErrorInput{
				ChannelID:     cfg.ID,
				KeyIndex:      cooldown.NoKeyIndex,
				Model:         "limited-model",
				ChannelModels: []string{"limited-model", "other-model"},
				StatusCode:    429,
				Headers:       map[string][]string{headerName: {headerValue}},
			})
			if err != nil || !decision.HasModelCooldownUntil || decision.Effect != cooldown.EffectCoolModel {
				t.Fatalf("decision=%+v err=%v", decision, err)
			}
			if manager.ApplyEffect(ctx, decision, cfg.ID, cooldown.NoKeyIndex, 429) {
				t.Fatal("one limited model must leave the other model available")
			}
			deadlines, err := store.GetAllModelCooldowns(ctx)
			if err != nil {
				t.Fatal(err)
			}
			server := &Server{}
			justBeforeReset := decision.ModelCooldownUntil.Add(-time.Nanosecond)
			candidates := server.filterCooledChannelsAt([]*model.Config{cfg}, "limited-model", "openai", nil, nil, deadlines, justBeforeReset, nil)
			if len(candidates) != 0 {
				t.Fatalf("model returned to routing before upstream deadline %s; persisted=%s", decision.ModelCooldownUntil.Format(time.RFC3339Nano), deadlines[cfg.ID]["limited-model"].Format(time.RFC3339Nano))
			}
			unrelated := server.filterCooledChannelsAt([]*model.Config{cfg}, "other-model", "openai", nil, nil, deadlines, justBeforeReset, nil)
			if len(unrelated) != 1 {
				t.Fatal("fractional reset excluded the unrelated model")
			}
			storedDeadline := deadlines[cfg.ID]["limited-model"]
			if storedDeadline.Before(decision.ModelCooldownUntil) || storedDeadline.Sub(decision.ModelCooldownUntil) >= time.Second {
				t.Fatal("persisted deadline must round upward by less than one second")
			}
			recovered := server.filterCooledChannelsAt([]*model.Config{cfg}, "limited-model", "openai", nil, nil, deadlines, storedDeadline, nil)
			if len(recovered) != 1 {
				t.Fatal("model did not return to routing at the stored deadline")
			}
		})
	}
}
