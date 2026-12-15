package cooldown

import (
	"context"
	"testing"
	"time"

	"github.com/yzgolden86/PivotFlow/internal/model"
)

func TestL02ResetDeadlinesReachPersistentCooldowns(t *testing.T) {
	cases := []struct {
		name            string
		body            string
		headerName      string
		headerValue     string
		keyIndex        int
		wantModel       bool
		wantPrevent     bool
		useKeyFallback  bool
		wantKeyFallback bool
		wantDuration    time.Duration
	}{
		{name: "model_int64_overflow", body: `{"error":{"code":"model_cooldown","reset_seconds":9223372036854775807}}`, wantModel: true, wantDuration: time.Hour},
		{name: "oauth_quota_int64_overflow", body: `{"error":{"code":"usage_limit_reached","resets_in_seconds":9223372036854775807}}`, keyIndex: NoKeyIndex, wantModel: true, wantDuration: time.Hour},
		{name: "gemini_retry_capped", body: `{"error":{"status":"RESOURCE_EXHAUSTED","message":"Please retry in 48h."}}`, wantDuration: time.Hour},
		{name: "codex_retry_capped", body: `{"error":{"code":"rate_limit_exceeded","message":"Please retry after 9223372036854775807 seconds."}}`, wantDuration: time.Hour},
		{name: "anthropic_rfc3339_blocks_key_fallback", headerName: "Anthropic-Ratelimit-Requests-Reset", wantModel: true, wantPrevent: true, useKeyFallback: true, wantDuration: 2 * time.Minute},
		{name: "openai_tokens_duration_blocks_key_fallback", headerName: "X-Ratelimit-Reset-Tokens", headerValue: "17s", wantModel: true, wantPrevent: true, useKeyFallback: true, wantDuration: 17 * time.Second},
		{name: "unix_max_int64_blocks_key_fallback", headerName: "X-Ratelimit-Reset", headerValue: "9223372036854775807", wantModel: true, wantPrevent: true, useKeyFallback: true, wantDuration: time.Hour},
		{name: "model_reset_keeps_configured_key_fallback", body: `{"error":{"code":"model_cooldown","reset_seconds":9223372036854775807}}`, useKeyFallback: true, wantKeyFallback: true, wantDuration: time.Hour},
	}
	for _, test := range cases {
		t.Run(test.name, func(t *testing.T) {
			store, cleanup := setupTestStore(t)
			t.Cleanup(cleanup)
			ctx := context.Background()
			cfg, err := store.CreateConfig(ctx, &model.Config{
				Name:         "l02-reset",
				URLs:         model.ChannelURLs{{URL: "https://example.invalid"}},
				ModelEntries: []model.ModelEntry{{Model: "limited-model"}, {Model: "other-model"}},
				Enabled:      true,
			})
			if err != nil {
				t.Fatal(err)
			}
			if test.keyIndex != NoKeyIndex {
				if err := store.CreateAPIKeysBatch(ctx, []*model.APIKey{
					{ChannelID: cfg.ID, KeyIndex: 0, APIKey: "l02-fixture-first", KeyStrategy: model.KeyStrategySequential},
					{ChannelID: cfg.ID, KeyIndex: 1, APIKey: "l02-fixture-second", KeyStrategy: model.KeyStrategySequential},
				}); err != nil {
					t.Fatal(err)
				}
			}
			before := time.Now()
			input := ErrorInput{
				ChannelID:     cfg.ID,
				Model:         "limited-model",
				ChannelModels: []string{"limited-model", "other-model"},
				KeyIndex:      test.keyIndex,
				StatusCode:    429,
				ErrorBody:     []byte(test.body),
			}
			if test.headerName != "" {
				headerValue := test.headerValue
				if headerValue == "" {
					headerValue = before.Add(test.wantDuration).UTC().Format(time.RFC3339Nano)
				}
				input.Headers = map[string][]string{test.headerName: {headerValue}}
			}
			manager := NewManager(store, nil)
			var decision Decision
			var fallbackApplied bool
			if test.useKeyFallback {
				decision, fallbackApplied, err = manager.DecideWithKeyFallback(ctx, input)
			} else {
				decision, err = manager.Decide(ctx, input)
			}
			if err != nil {
				t.Fatal(err)
			}
			if decision.PreventKeyFallback != test.wantPrevent || fallbackApplied != test.wantKeyFallback {
				t.Fatalf("unexpected key fallback: decision=%+v applied=%v", decision, fallbackApplied)
			}
			if test.wantModel {
				if decision.Effect != EffectCoolModel || decision.Retry != RetryNextChannel || !decision.HasModelCooldownUntil || decision.Model != "limited-model" {
					t.Fatalf("want precise model cooldown: %+v", decision)
				}
			} else if decision.Effect != EffectCoolKey || decision.Retry != RetryNextKey || !decision.HasKeyCooldownUntil {
				t.Fatalf("want precise selected-key cooldown: %+v", decision)
			}
			if exhausted := manager.ApplyEffect(ctx, decision, cfg.ID, test.keyIndex, 429); exhausted {
				t.Fatal("one limited resource must not exhaust the other model/key")
			}
			after := time.Now()
			modelCooldowns, err := store.GetAllModelCooldowns(ctx)
			if err != nil {
				t.Fatal(err)
			}
			keyCooldowns, err := store.GetAllKeyCooldowns(ctx)
			if err != nil {
				t.Fatal(err)
			}
			var persisted time.Time
			if test.wantModel {
				persisted = modelCooldowns[cfg.ID]["limited-model"]
				if len(keyCooldowns[cfg.ID]) != 0 {
					t.Fatalf("model reset penalized keys: %v", keyCooldowns[cfg.ID])
				}
			} else {
				persisted = keyCooldowns[cfg.ID][0]
				if len(modelCooldowns[cfg.ID]) != 0 {
					t.Fatalf("key reset penalized models: %v", modelCooldowns[cfg.ID])
				}
			}
			if !cooldownWithinDuration(persisted, before, after, test.wantDuration) {
				t.Fatalf("persisted deadline=%s, want duration %s between %s and %s", persisted.Format(time.RFC3339Nano), test.wantDuration, before.Format(time.RFC3339Nano), after.Format(time.RFC3339Nano))
			}
			if !modelCooldowns[cfg.ID]["other-model"].IsZero() || !keyCooldowns[cfg.ID][1].IsZero() {
				t.Fatal("reset penalized an unrelated model or sibling key")
			}
			stored, err := store.GetConfig(ctx, cfg.ID)
			if err != nil {
				t.Fatal(err)
			}
			if stored.CooldownUntil != 0 {
				t.Fatalf("reset imposed channel cooldown: %d", stored.CooldownUntil)
			}
		})
	}
}
