package app

import (
	"context"
	"encoding/json"
	"errors"
	"math"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/yzgolden86/PivotFlow/internal/model"
	"github.com/yzgolden86/PivotFlow/internal/storage"
	"github.com/yzgolden86/PivotFlow/internal/util"
)

func l05NormalizedPolicy(t *testing.T, policy model.ModelRoutePolicy) model.ModelRoutePolicy {
	t.Helper()
	normalized, err := policy.Normalize()
	if err != nil {
		t.Fatalf("normalize policy: %v", err)
	}
	return normalized
}

func l05Channel(id int64, name string, priority, keyCount int, models ...string) *model.Config {
	entries := make([]model.ModelEntry, 0, len(models))
	for _, name := range models {
		entries = append(entries, model.ModelEntry{Model: name})
	}
	return &model.Config{
		ID:             id,
		Name:           name,
		Priority:       priority,
		KeyCount:       keyCount,
		Enabled:        true,
		CostMultiplier: 1,
		ModelEntries:   entries,
	}
}

func l05SelectionView(t *testing.T, channels []*model.Config, policy *model.ModelRoutePolicy, aliases []model.ModelAliasGroup) *routeSelectionSnapshot {
	t.Helper()
	now := time.Date(2026, 12, 13, 12, 0, 0, 0, time.UTC)
	var policies []model.ModelRoutePolicy
	if policy != nil {
		policies = []model.ModelRoutePolicy{*policy}
	}
	return &routeSelectionSnapshot{
		now:            now,
		aliases:        newModelAliasRegistry(aliases),
		cooldowns:      channelCooldownSnapshot{channels: map[int64]time.Time{}, keys: map[int64]map[int]time.Time{}, models: map[int64]map[string]time.Time{}},
		healthConfig:   model.DefaultHealthScoreConfig(),
		healthStats:    map[int64]model.ChannelHealthStats{},
		routePolicies:  newModelRoutePolicyIndex(0, policies),
		channels:       channels,
		sourceChannels: channels,
		universe:       rrUniverseKey(channels),
		poolMode:       "exact",
		requestModel:   "gpt-l05",
	}
}

func l05FirstIDs(route func() []*model.Config, turns int) []int64 {
	ids := make([]int64, 0, turns)
	for range turns {
		selected := route()
		if len(selected) == 0 {
			return ids
		}
		ids = append(ids, selected[0].ID)
	}
	return ids
}

func TestL05NoPolicyAndShadowPreserveRoundRobinAndDoNotAdvanceIt(t *testing.T) {
	srv := newInMemoryServer(t)
	channels := []*model.Config{
		l05Channel(11, "a", 10, 1, "gpt-l05"),
		l05Channel(22, "b", 10, 1, "gpt-l05"),
	}
	baseView := l05SelectionView(t, channels, nil, nil)
	base := l05FirstIDs(func() []*model.Config {
		return srv.orderRouteSelection(baseView, "gpt-l05", "")
	}, 6)

	shadow := l05NormalizedPolicy(t, model.ModelRoutePolicy{
		Model:   "gpt-l05",
		Mode:    model.ModelRoutePolicyModeShadow,
		Preset:  model.ModelRoutePolicyPresetManual,
		Weights: []model.ModelRoutePolicyWeight{{ChannelID: 11, Multiplier: 20}},
	})
	shadowView := l05SelectionView(t, channels, &shadow, nil)
	srv.channelBalancer.ResetAll()
	evaluation := srv.evaluateModelRoutePolicy(shadowView, "gpt-l05")
	if evaluation.AppliedToRequests || evaluation.Status != "shadow_ready" {
		t.Fatalf("shadow evaluation=%+v", evaluation)
	}
	if got := evaluation.Channels[11]; got.WeightMultiplier != 20 || got.EffectiveWeight != 20 {
		t.Fatalf("manual multiplier was not evaluated: %+v", got)
	}
	if len(srv.channelBalancer.states) != 0 {
		t.Fatal("shadow evaluation advanced real smooth weighted round-robin state")
	}
	shadowed := l05FirstIDs(func() []*model.Config {
		return srv.orderRouteSelection(shadowView, "gpt-l05", "")
	}, 6)
	if len(base) != 6 || len(shadowed) != 6 || !equalInt64s(base, shadowed) {
		t.Fatalf("shadow changed sequence: base=%v shadow=%v", base, shadowed)
	}
}

func TestL05ReliabilityColdStartInsufficientSamplesAndHysteresis(t *testing.T) {
	srv := newInMemoryServer(t)
	channels := []*model.Config{
		l05Channel(1, "half", 10, 1, "gpt-l05"),
		l05Channel(2, "best", 10, 1, "gpt-l05"),
		l05Channel(3, "near", 10, 1, "gpt-l05"),
		l05Channel(4, "few", 10, 1, "gpt-l05"),
		l05Channel(5, "cold", 10, 1, "gpt-l05"),
	}
	policy := l05NormalizedPolicy(t, model.ModelRoutePolicy{
		Model:             "gpt-l05",
		Mode:              model.ModelRoutePolicyModeEnabled,
		Preset:            model.ModelRoutePolicyPresetReliability,
		MinSamples:        20,
		HysteresisPercent: 10,
	})
	view := l05SelectionView(t, channels, &policy, nil)
	view.healthStats = map[int64]model.ChannelHealthStats{
		1: {SuccessRate: 0.5, SampleCount: 20},
		2: {SuccessRate: 0.9, SampleCount: 20},
		3: {SuccessRate: 0.88, SampleCount: 20},
		4: {SuccessRate: 0.1, SampleCount: 19},
		5: {SuccessRate: 0, SampleCount: 0},
	}
	evaluation := srv.evaluateModelRoutePolicy(view, "gpt-l05")
	if !evaluation.AppliedToRequests || evaluation.Status != "enabled_applied" {
		t.Fatalf("evaluation status=%+v", evaluation)
	}
	for id, want := range map[int64]struct {
		multiplier int
		status     string
		hysteresis bool
	}{
		1: {multiplier: 6, status: "reliability"},
		2: {multiplier: 10, status: "within_hysteresis", hysteresis: true},
		3: {multiplier: 10, status: "within_hysteresis", hysteresis: true},
		4: {multiplier: 1, status: "insufficient_samples"},
		5: {multiplier: 1, status: "cold_start"},
	} {
		got := evaluation.Channels[id]
		if got.WeightMultiplier != want.multiplier || got.Status != want.status || got.HysteresisApplied != want.hysteresis {
			t.Errorf("channel %d=%+v, want multiplier=%d status=%q hysteresis=%t", id, got, want.multiplier, want.status, want.hysteresis)
		}
	}
	if evaluation.Multipliers[1] != 6 || evaluation.Multipliers[2] != 10 || evaluation.Multipliers[5] != 1 {
		t.Fatalf("enabled multipliers=%v", evaluation.Multipliers)
	}
}

func TestL05PresetScoresAreScopedToEachPriorityTier(t *testing.T) {
	t.Run("reliability", func(t *testing.T) {
		srv := newInMemoryServer(t)
		channels := []*model.Config{
			l05Channel(1, "high-low", 20, 1, "gpt-l05"),
			l05Channel(2, "high-best", 20, 1, "gpt-l05"),
			l05Channel(3, "low-best", 10, 1, "gpt-l05"),
		}
		policy := l05NormalizedPolicy(t, model.ModelRoutePolicy{
			Model:  "gpt-l05",
			Mode:   model.ModelRoutePolicyModeEnabled,
			Preset: model.ModelRoutePolicyPresetReliability,
		})
		view := l05SelectionView(t, channels, &policy, nil)
		view.healthStats = map[int64]model.ChannelHealthStats{
			1: {SuccessRate: 0.5, SampleCount: 20},
			2: {SuccessRate: 0.9, SampleCount: 20},
			3: {SuccessRate: 1, SampleCount: 20},
		}
		evaluation := srv.evaluateModelRoutePolicy(view, "gpt-l05")
		if evaluation.Channels[1].WeightMultiplier != 6 ||
			evaluation.Channels[2].WeightMultiplier != 10 ||
			evaluation.Channels[3].WeightMultiplier != 10 {
			t.Fatalf("reliability tiers did not use tier-local best: %+v", evaluation.Channels)
		}
	})

	t.Run("latency", func(t *testing.T) {
		srv := newInMemoryServer(t)
		channels := []*model.Config{
			l05Channel(1, "high-slow", 20, 1, "gpt-l05"),
			l05Channel(2, "high-fast", 20, 1, "gpt-l05"),
			l05Channel(3, "low-fastest", 10, 1, "gpt-l05"),
		}
		policy := l05NormalizedPolicy(t, model.ModelRoutePolicy{
			Model:  "gpt-l05",
			Mode:   model.ModelRoutePolicyModeEnabled,
			Preset: model.ModelRoutePolicyPresetLatency,
		})
		view := l05SelectionView(t, channels, &policy, nil)
		view.healthStats = map[int64]model.ChannelHealthStats{
			1: {FirstByteSampleCount: 20, AvgFirstByteSeconds: 2},
			2: {FirstByteSampleCount: 20, AvgFirstByteSeconds: 1},
			3: {FirstByteSampleCount: 20, AvgFirstByteSeconds: 0.25},
		}
		evaluation := srv.evaluateModelRoutePolicy(view, "gpt-l05")
		if evaluation.Channels[1].WeightMultiplier != 5 ||
			evaluation.Channels[2].WeightMultiplier != 10 ||
			evaluation.Channels[3].WeightMultiplier != 10 {
			t.Fatalf("latency tiers did not use tier-local best: %+v", evaluation.Channels)
		}
	})

	t.Run("cost", func(t *testing.T) {
		srv := newInMemoryServer(t)
		util.RestoreEmbeddedModelCatalog()
		t.Cleanup(util.RestoreEmbeddedModelCatalog)
		if err := util.InstallModelCatalog(&util.ModelCatalogSnapshot{
			Version:   util.ModelCatalogSchemaVersion,
			FetchedAt: time.Now().UTC(),
			Models: []util.ModelCatalogEntry{
				{ID: "l05-high-expensive", Provider: "openai", Pricing: util.ModelPricing{InputPrice: 20, OutputPrice: 20}},
				{ID: "l05-high-cheap", Provider: "openai", Pricing: util.ModelPricing{InputPrice: 10, OutputPrice: 10}},
				{ID: "l05-low-cheapest", Provider: "openai", Pricing: util.ModelPricing{InputPrice: 1, OutputPrice: 1}},
			},
		}, "l05-test"); err != nil {
			t.Fatal(err)
		}
		channels := []*model.Config{
			l05Channel(1, "high-expensive", 20, 1, "l05-high-expensive"),
			l05Channel(2, "high-cheap", 20, 1, "l05-high-cheap"),
			l05Channel(3, "low-cheapest", 10, 1, "l05-low-cheapest"),
		}
		aliases := []model.ModelAliasGroup{{
			Canonical: "gpt-l05-cost",
			Aliases:   []string{"l05-high-expensive", "l05-high-cheap", "l05-low-cheapest"},
			Enabled:   true,
		}}
		policy := l05NormalizedPolicy(t, model.ModelRoutePolicy{
			Model:  "gpt-l05-cost",
			Mode:   model.ModelRoutePolicyModeEnabled,
			Preset: model.ModelRoutePolicyPresetCost,
		})
		view := l05SelectionView(t, channels, &policy, aliases)
		view.requestModel = "gpt-l05-cost"
		evaluation := srv.evaluateModelRoutePolicy(view, "gpt-l05-cost")
		if evaluation.Channels[1].WeightMultiplier != 5 ||
			evaluation.Channels[2].WeightMultiplier != 10 ||
			evaluation.Channels[3].WeightMultiplier != 10 {
			t.Fatalf("cost tiers did not use tier-local cheapest: %+v", evaluation.Channels)
		}
		if highCheapest, lowCheapest := evaluation.Channels[1].CheapestKnownCost, evaluation.Channels[3].CheapestKnownCost; highCheapest == nil || lowCheapest == nil || *highCheapest == *lowCheapest {
			t.Fatalf("cheapest-known reference was not tier-scoped: high=%v low=%v", highCheapest, lowCheapest)
		}
	})
}

func TestL05CostPresetIgnoresUnknownPricesAndDoesNotTreatThemAsFree(t *testing.T) {
	util.RestoreEmbeddedModelCatalog()
	t.Cleanup(util.RestoreEmbeddedModelCatalog)
	if err := util.InstallModelCatalog(&util.ModelCatalogSnapshot{
		Version:   util.ModelCatalogSchemaVersion,
		FetchedAt: time.Now().UTC(),
		Models: []util.ModelCatalogEntry{
			{ID: "gpt-4o", Provider: "openai", Pricing: util.ModelPricing{InputPrice: 1, OutputPrice: 1}},
			{ID: "gpt-4o-mini", Provider: "openai", Pricing: util.ModelPricing{InputPrice: 0.1, OutputPrice: 0.1}},
		},
	}, "l05-test"); err != nil {
		t.Fatal(err)
	}
	srv := newInMemoryServer(t)
	channels := []*model.Config{
		l05Channel(1, "base", 10, 1, "gpt-4o"),
		l05Channel(2, "mini", 10, 1, "gpt-4o-mini"),
		l05Channel(3, "unknown", 10, 1, "vendor/l05-unpriced"),
	}
	aliases := []model.ModelAliasGroup{{
		Canonical: "gpt-4o",
		Aliases:   []string{"gpt-4o-mini", "vendor/l05-unpriced"},
		Enabled:   true,
	}}
	costPolicy := l05NormalizedPolicy(t, model.ModelRoutePolicy{
		Model:             "gpt-4o",
		Mode:              model.ModelRoutePolicyModeEnabled,
		Preset:            model.ModelRoutePolicyPresetCost,
		HysteresisPercent: 10,
	})
	view := l05SelectionView(t, channels, &costPolicy, aliases)
	view.requestModel = "gpt-4o"
	evaluation := srv.evaluateModelRoutePolicy(view, "gpt-4o")
	unknown := evaluation.Channels[3]
	if unknown.Status != "unknown_cost" || unknown.ReferenceCostUSD != nil || unknown.WeightMultiplier != 1 {
		t.Fatalf("unknown reference price=%+v", unknown)
	}
	mini := evaluation.Channels[2]
	if mini.ReferenceCostUSD == nil || mini.CheapestKnownCost == nil {
		t.Fatalf("known cheapest price=%+v", mini)
	}
	base := evaluation.Channels[1]
	if base.ReferenceCostUSD == nil || base.CheapestKnownCost == nil {
		t.Fatalf("known base price=%+v", base)
	}
	knownCheapest := math.Min(*base.ReferenceCostUSD, *mini.ReferenceCostUSD)
	if math.Abs(*mini.CheapestKnownCost-knownCheapest) > 1e-12 || *mini.CheapestKnownCost <= 0 {
		t.Fatalf("unknown price polluted cheapest comparison: base_cost=%v mini_cost=%v cheapest=%v", *base.ReferenceCostUSD, *mini.ReferenceCostUSD, *mini.CheapestKnownCost)
	}
	cheapestMultiplier := base.WeightMultiplier
	if *mini.ReferenceCostUSD == knownCheapest {
		cheapestMultiplier = mini.WeightMultiplier
	}
	if cheapestMultiplier != 10 {
		t.Fatalf("cheapest known channel did not receive full weight: base=%+v mini=%+v", base, mini)
	}

	allUnknownPolicy := l05NormalizedPolicy(t, model.ModelRoutePolicy{
		Model:  "l05-unpriced",
		Mode:   model.ModelRoutePolicyModeEnabled,
		Preset: model.ModelRoutePolicyPresetCost,
	})
	allUnknownView := l05SelectionView(t, []*model.Config{
		l05Channel(4, "unknown-only", 10, 1, "vendor/l05-unpriced"),
	}, &allUnknownPolicy, []model.ModelAliasGroup{{
		Canonical: "l05-unpriced",
		Aliases:   []string{"vendor/l05-unpriced"},
		Enabled:   true,
	}})
	allUnknownView.requestModel = "l05-unpriced"
	allUnknown := srv.evaluateModelRoutePolicy(allUnknownView, "l05-unpriced")
	if allUnknown.Status != "unknown_cost" || allUnknown.Multipliers[4] != 1 ||
		allUnknown.Channels[4].EffectiveWeight != allUnknown.Channels[4].BaselineWeight {
		t.Fatalf("all-unknown cost policy=%+v channel=%+v", allUnknown, allUnknown.Channels[4])
	}
}

func TestL05CooldownFallbackOverridesEnabledPolicy(t *testing.T) {
	srv := newInMemoryServer(t)
	policy := l05NormalizedPolicy(t, model.ModelRoutePolicy{
		Model:   "gpt-l05",
		Mode:    model.ModelRoutePolicyModeEnabled,
		Preset:  model.ModelRoutePolicyPresetManual,
		Weights: []model.ModelRoutePolicyWeight{{ChannelID: 1, Multiplier: 20}},
	})
	view := l05SelectionView(t, []*model.Config{l05Channel(1, "only", 10, 1, "gpt-l05")}, &policy, nil)
	view.poolMode = "cooldown_fallback"
	evaluation := srv.evaluateModelRoutePolicy(view, "gpt-l05")
	if evaluation.Status != "cooldown_fallback" || evaluation.AppliedToRequests || len(evaluation.Multipliers) != 0 {
		t.Fatalf("cooldown fallback evaluation=%+v", evaluation)
	}
}

func TestL05PolicyReevaluatesAfterKeyCooldownRecovery(t *testing.T) {
	srv := newInMemoryServer(t)
	now := time.Date(2026, 12, 13, 12, 0, 0, 0, time.UTC)
	channels := []*model.Config{
		l05Channel(1, "recovering", 10, 4, "gpt-l05"),
		l05Channel(2, "steady", 10, 2, "gpt-l05"),
	}
	policy := l05NormalizedPolicy(t, model.ModelRoutePolicy{
		Model:      "gpt-l05",
		Mode:       model.ModelRoutePolicyModeEnabled,
		Preset:     model.ModelRoutePolicyPresetReliability,
		MinSamples: 20,
	})
	view := l05SelectionView(t, channels, &policy, nil)
	view.now = now
	view.cooldowns.keys = map[int64]map[int]time.Time{1: {0: now.Add(time.Minute)}}
	view.healthStats = map[int64]model.ChannelHealthStats{
		1: {SuccessRate: 0.9, SampleCount: 20},
		2: {SuccessRate: 0.5, SampleCount: 20},
	}
	cooling := srv.evaluateModelRoutePolicy(view, "gpt-l05")
	if cooling.Channels[1].BaselineWeight != 3 || cooling.Channels[1].EffectiveWeight != 30 {
		t.Fatalf("cooling weights=%+v", cooling.Channels[1])
	}

	view.now = now.Add(2 * time.Minute)
	recovered := srv.evaluateModelRoutePolicy(view, "gpt-l05")
	if recovered.Channels[1].BaselineWeight != 4 || recovered.Channels[1].EffectiveWeight != 40 ||
		recovered.Channels[1].WeightMultiplier != 10 || recovered.Channels[2].EffectiveWeight != 12 {
		t.Fatalf("recovered weights=%+v steady=%+v", recovered.Channels[1], recovered.Channels[2])
	}
}

func TestL05EnabledManualWeightChangesRealSelection(t *testing.T) {
	srv := newInMemoryServer(t)
	channels := []*model.Config{
		l05Channel(1, "preferred", 10, 1, "gpt-l05"),
		l05Channel(2, "fallback", 10, 1, "gpt-l05"),
	}
	policy := l05NormalizedPolicy(t, model.ModelRoutePolicy{
		Model:   "gpt-l05",
		Mode:    model.ModelRoutePolicyModeEnabled,
		Preset:  model.ModelRoutePolicyPresetManual,
		Weights: []model.ModelRoutePolicyWeight{{ChannelID: 1, Multiplier: 20}},
	})
	view := l05SelectionView(t, channels, &policy, nil)
	counts := map[int64]int{}
	for range 21 {
		selected := srv.orderRouteSelection(view, "gpt-l05", "")
		if len(selected) == 0 {
			t.Fatal("empty selection")
		}
		counts[selected[0].ID]++
	}
	if counts[1] != 20 || counts[2] != 1 {
		t.Fatalf("manual weight distribution=%v, want 20:1", counts)
	}
}

func TestL05PolicyChangeDoesNotCarrySmoothWeightedCredit(t *testing.T) {
	srv := newInMemoryServer(t)
	channels := []*model.Config{
		l05Channel(1, "first", 10, 1, "gpt-l05"),
		l05Channel(2, "second", 10, 1, "gpt-l05"),
	}
	first := l05NormalizedPolicy(t, model.ModelRoutePolicy{
		Model:   "gpt-l05",
		Mode:    model.ModelRoutePolicyModeEnabled,
		Preset:  model.ModelRoutePolicyPresetManual,
		Weights: []model.ModelRoutePolicyWeight{{ChannelID: 2, Multiplier: 20}},
	})
	srv.modelRoutePolicies.replace([]model.ModelRoutePolicy{first})
	firstView := l05SelectionView(t, channels, nil, nil)
	firstView.routePolicies = srv.modelRoutePolicies.snapshot()
	for range 7 {
		if selected := srv.orderRouteSelection(firstView, "gpt-l05", ""); len(selected) == 0 || selected[0].ID != 2 {
			t.Fatalf("warm-up selection=%v, want channel 2", selected)
		}
	}

	second := l05NormalizedPolicy(t, model.ModelRoutePolicy{
		Model:   "gpt-l05",
		Mode:    model.ModelRoutePolicyModeEnabled,
		Preset:  model.ModelRoutePolicyPresetManual,
		Weights: []model.ModelRoutePolicyWeight{{ChannelID: 1, Multiplier: 20}},
	})
	srv.modelRoutePolicies.replace([]model.ModelRoutePolicy{second})
	secondView := l05SelectionView(t, channels, nil, nil)
	secondView.routePolicies = srv.modelRoutePolicies.snapshot()
	counts := map[int64]int{}
	for range 11 {
		selected := srv.orderRouteSelection(secondView, "gpt-l05", "")
		if len(selected) == 0 {
			t.Fatal("empty selection after policy replacement")
		}
		counts[selected[0].ID]++
	}
	if counts[1] != 10 || counts[2] != 1 {
		t.Fatalf("new policy inherited old smooth-weighted credit: %v, want 10:1 for channel 1", counts)
	}
}

func TestL05CorruptPersistedPoliciesFailClosedAndValidReloadRecovers(t *testing.T) {
	srv := newInMemoryServer(t)
	ctx := context.Background()
	if err := srv.configService.UpdateSetting(ctx, model.ModelRoutePoliciesSettingKey, `{"not":"an array"}`); err != nil {
		t.Fatal(err)
	}
	if err := srv.configService.RefreshSetting(ctx, model.ModelRoutePoliciesSettingKey); err != nil {
		t.Fatal(err)
	}
	srv.modelRoutePolicies.reload(srv.configService)
	if _, ok := srv.modelRoutePolicies.snapshot().lookup("gpt-l05"); ok {
		t.Fatal("corrupt persisted policy did not fail closed")
	}

	valid := l05NormalizedPolicy(t, model.ModelRoutePolicy{
		Model:  "gpt-l05",
		Mode:   model.ModelRoutePolicyModeShadow,
		Preset: model.ModelRoutePolicyPresetBalanced,
	})
	encoded, err := json.Marshal([]model.ModelRoutePolicy{valid})
	if err != nil {
		t.Fatal(err)
	}
	if err := srv.configService.UpdateSetting(ctx, model.ModelRoutePoliciesSettingKey, string(encoded)); err != nil {
		t.Fatal(err)
	}
	if err := srv.configService.RefreshSetting(ctx, model.ModelRoutePoliciesSettingKey); err != nil {
		t.Fatal(err)
	}
	srv.modelRoutePolicies.reload(srv.configService)
	if got, ok := srv.modelRoutePolicies.snapshot().lookup("gpt-l05"); !ok || got.Mode != model.ModelRoutePolicyModeShadow {
		t.Fatalf("valid reload policy=%+v ok=%t", got, ok)
	}
}

func TestL05DiagnosticsShadowIsReadOnlyAndDoesNotReserveCapacity(t *testing.T) {
	srv := newInMemoryServer(t)
	a := createDiagnosticChannel(t, srv, "l05-shadow-a", 10, 1)
	b := createDiagnosticChannel(t, srv, "l05-shadow-b", 10, 1)
	stats := map[int64]model.ChannelHealthStats{
		a.ID: {SuccessRate: 1, SampleCount: 30},
		b.ID: {SuccessRate: 0.5, SampleCount: 30},
	}
	srv.healthCache.healthStats.Store(&stats)
	policy := l05NormalizedPolicy(t, model.ModelRoutePolicy{
		Model:             "gpt-route",
		Mode:              model.ModelRoutePolicyModeShadow,
		Preset:            model.ModelRoutePolicyPresetReliability,
		MinSamples:        20,
		HysteresisPercent: 10,
	})
	srv.modelRoutePolicies.replace([]model.ModelRoutePolicy{policy})
	var upstreamCalls atomic.Int32
	srv.client = &http.Client{Transport: roundTripperFunc(func(*http.Request) (*http.Response, error) {
		upstreamCalls.Add(1)
		return nil, errors.New("diagnostics must not call upstream")
	})}

	result, err := srv.buildChannelRouteDiagnostics(context.Background(), a.ID, "gpt-route", "openai", 0)
	if err != nil {
		t.Fatal(err)
	}
	if !result.Policy.ModelGroupPolicy.Configured ||
		result.Policy.ModelGroupPolicy.Mode != model.ModelRoutePolicyModeShadow ||
		result.Policy.ModelGroupPolicy.Status != "shadow_ready" ||
		result.Policy.ModelGroupPolicy.AppliedToRequests {
		t.Fatalf("shadow policy view=%+v", result.Policy.ModelGroupPolicy)
	}
	if result.Target.RoutingWeight != 1 {
		t.Fatalf("shadow changed real routing weight=%d", result.Target.RoutingWeight)
	}
	if result.Target.PolicyExperiment == nil ||
		result.Target.PolicyExperiment.EffectiveWeight != 10 ||
		!result.Target.PolicyExperiment.HysteresisApplied {
		t.Fatalf("target experiment=%+v", result.Target.PolicyExperiment)
	}
	var peer *ChannelRouteDiagnostic
	for index := range result.Candidates {
		if result.Candidates[index].ChannelID == b.ID {
			peer = &result.Candidates[index]
			break
		}
	}
	if peer == nil || peer.PolicyExperiment == nil || peer.PolicyExperiment.EffectiveWeight != 5 ||
		math.Abs(result.Target.PolicyExperiment.EffectiveShare-2.0/3.0) > 1e-12 {
		t.Fatalf("shadow peer/share=%+v target=%+v", peer, result.Target.PolicyExperiment)
	}
	if upstreamCalls.Load() != 0 {
		t.Fatalf("diagnostics sent %d upstream calls", upstreamCalls.Load())
	}
	if len(srv.channelBalancer.states) != 0 {
		t.Fatal("diagnostics advanced real smooth weighted round-robin state")
	}
	if srv.channelRPMLimiter.snapshot(a.ID) != 0 || srv.channelConcurrencyLimiter.snapshot(a.ID) != 0 {
		t.Fatal("diagnostics reserved RPM or concurrency capacity")
	}
	selected, err := srv.selectCandidatesByModelAndClientProtocolAnonymous(context.Background(), "gpt-route", "openai")
	if err != nil || len(selected) != 2 {
		t.Fatalf("real selection after diagnostics=%v err=%v", selected, err)
	}
	if selected[0].ID != a.ID {
		t.Fatalf("shadow diagnostics consumed the first real selection: %+v", selected)
	}
}

func TestL05PolicyAPIRevisionCasDeleteAndGenericSettingsIsolation(t *testing.T) {
	srv := newInMemoryServer(t)
	ctx := context.Background()
	groups, err := json.Marshal([]model.ModelAliasGroup{{
		Canonical: "gpt-l05-api",
		Aliases:   []string{"vendor/gpt-l05-api"},
		Enabled:   true,
	}})
	if err != nil {
		t.Fatal(err)
	}
	if err := srv.configService.UpdateSetting(ctx, modelAliasGroupsSettingKey, string(groups)); err != nil {
		t.Fatal(err)
	}
	srv.applyLiveSettings(ctx, []string{modelAliasGroupsSettingKey})
	engine := modelRoutesTestEngine(t, srv)

	var initial ModelRoutePolicyView
	l05PolicyRequest(t, engine, http.MethodGet, "/admin/routing/policy?model=vendor/gpt-l05-api", "", http.StatusOK, &initial)
	if initial.Policy != nil || initial.CanonicalModel != "gpt-l05-api" || initial.Revision == "" ||
		initial.Defaults.Mode != model.ModelRoutePolicyModeShadow ||
		initial.Defaults.Preset != model.ModelRoutePolicyPresetBalanced ||
		initial.Defaults.MinSamples != model.DefaultModelRoutePolicyMinSamples ||
		initial.Defaults.HysteresisPercent != model.DefaultModelRoutePolicyHysteresisPercent {
		t.Fatalf("initial policy view=%+v", initial)
	}

	saveBody := `{"model":"vendor/gpt-l05-api","mode":"enabled","preset":"manual","min_samples":20,"hysteresis_percent":10,"weights":[{"channel_id":42,"multiplier":20}],"expected_revision":"` + initial.Revision + `"}`
	for name, body := range map[string]string{
		"unknown field":    `{"model":"vendor/gpt-l05-api","mode":"enabled","preset":"manual","min_samples":20,"expected_revision":"` + initial.Revision + `","unexpected":true}`,
		"duplicate field":  `{"model":"vendor/gpt-l05-api","mode":"shadow","mode":"enabled","preset":"manual","min_samples":20,"expected_revision":"` + initial.Revision + `"}`,
		"duplicate weight": `{"model":"vendor/gpt-l05-api","mode":"enabled","preset":"manual","min_samples":20,"weights":[{"channel_id":42,"channel_id":43,"multiplier":20}],"expected_revision":"` + initial.Revision + `"}`,
		"trailing value":   saveBody + ` {}`,
		"oversized body":   saveBody + strings.Repeat(" ", modelRoutePolicyRequestBodyMaxBytes),
	} {
		t.Run(name, func(t *testing.T) {
			l05PolicyRequest(t, engine, http.MethodPut, "/admin/routing/policy", body, http.StatusBadRequest, nil)
		})
	}
	var unchanged ModelRoutePolicyView
	l05PolicyRequest(t, engine, http.MethodGet, "/admin/routing/policy?model=vendor/gpt-l05-api", "", http.StatusOK, &unchanged)
	if unchanged.Policy != nil || unchanged.Revision != initial.Revision {
		t.Fatalf("malformed save changed policy: %+v", unchanged)
	}
	var saved ModelRoutePolicyView
	l05PolicyRequest(t, engine, http.MethodPut, "/admin/routing/policy", saveBody, http.StatusOK, &saved)
	if saved.Policy == nil || saved.Policy.Model != "gpt-l05-api" ||
		saved.Policy.Mode != model.ModelRoutePolicyModeEnabled ||
		saved.Policy.Weights[0].Multiplier != 20 || saved.Revision == initial.Revision {
		t.Fatalf("saved policy view=%+v", saved)
	}
	runtimePolicy, ok := srv.modelRoutePolicies.snapshot().lookup("gpt-l05-api")
	if !ok || runtimePolicy.Mode != model.ModelRoutePolicyModeEnabled || runtimePolicy.Weights[0].Multiplier != 20 {
		t.Fatalf("runtime policy was not hot-loaded: %+v ok=%t", runtimePolicy, ok)
	}

	var conflict APIResponse[map[string]string]
	w := l05PolicyRequest(t, engine, http.MethodPut, "/admin/routing/policy", saveBody, http.StatusConflict, nil)
	mustUnmarshalJSON(t, w.Body.Bytes(), &conflict)
	if conflict.Data["current_revision"] != saved.Revision {
		t.Fatalf("conflict current_revision=%q, want %q; body=%s", conflict.Data["current_revision"], saved.Revision, w.Body.String())
	}

	deletePath := "/admin/routing/policy?" + url.Values{
		"model":             {"vendor/gpt-l05-api"},
		"expected_revision": {saved.Revision},
	}.Encode()
	var deleted ModelRoutePolicyView
	l05PolicyRequest(t, engine, http.MethodDelete, deletePath, "", http.StatusOK, &deleted)
	if deleted.Policy != nil {
		t.Fatalf("delete did not restore global policy: %+v", deleted)
	}
	if _, ok := srv.modelRoutePolicies.snapshot().lookup("gpt-l05-api"); ok {
		t.Fatal("deleted policy remained in runtime snapshot")
	}

	l05PolicyRequest(t, engine, http.MethodGet, "/admin/settings/model_route_policies", "", http.StatusNotFound, nil)
	l05PolicyRequest(t, engine, http.MethodPut, "/admin/settings/model_route_policies", `{"value":"[]"}`, http.StatusNotFound, nil)
	l05PolicyRequest(t, engine, http.MethodPost, "/admin/settings/batch", `{"model_route_policies":"[]"}`, http.StatusBadRequest, nil)

	unauthenticated := l05RawPolicyRequest(engine, http.MethodGet, "/admin/routing/policy?model=vendor/gpt-l05-api", "", false)
	if unauthenticated.Code != http.StatusUnauthorized {
		t.Fatalf("unauthenticated policy read status=%d body=%s", unauthenticated.Code, unauthenticated.Body.String())
	}
}

func TestL05ConcurrentPolicyWritesCannotPublishOlderSnapshot(t *testing.T) {
	srv := newInMemoryServer(t)
	gate := &l05CASGateStore{
		Store:        srv.configService.store,
		firstCASDone: make(chan struct{}),
		releaseFirst: make(chan struct{}),
		secondCAS:    make(chan struct{}),
	}
	srv.configService.store = gate
	engine := modelRoutesTestEngine(t, srv)

	var initial ModelRoutePolicyView
	l05PolicyRequest(t, engine, http.MethodGet, "/admin/routing/policy?model=gpt-l05-race", "", http.StatusOK, &initial)
	firstBody := l05PolicySaveBody(t, "gpt-l05-race", 2, initial.Revision)
	firstDone := make(chan *httptest.ResponseRecorder, 1)
	go func() {
		firstDone <- l05RawPolicyRequest(engine, http.MethodPut, "/admin/routing/policy", firstBody, true)
	}()
	select {
	case <-gate.firstCASDone:
	case <-time.After(5 * time.Second):
		t.Fatal("first policy CAS did not complete")
	}

	rawAfterFirst, policiesAfterFirst, err := srv.readModelRoutePolicySetting(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if len(policiesAfterFirst) != 1 || policiesAfterFirst[0].Weights[0].Multiplier != 2 {
		t.Fatalf("persisted first policy=%+v", policiesAfterFirst)
	}
	secondBody := l05PolicySaveBody(t, "gpt-l05-race", 5, settingRevision(model.ModelRoutePoliciesSettingKey, rawAfterFirst))
	secondDone := make(chan *httptest.ResponseRecorder, 1)
	go func() {
		secondDone <- l05RawPolicyRequest(engine, http.MethodPut, "/admin/routing/policy", secondBody, true)
	}()

	serialized := true
	select {
	case <-gate.secondCAS:
		serialized = false
	case <-time.After(300 * time.Millisecond):
	}
	close(gate.releaseFirst)
	firstResponse := <-firstDone
	secondResponse := <-secondDone
	if firstResponse.Code != http.StatusOK || secondResponse.Code != http.StatusOK {
		t.Fatalf("concurrent saves: first=%d %s second=%d %s", firstResponse.Code, firstResponse.Body.String(), secondResponse.Code, secondResponse.Body.String())
	}
	if !serialized {
		t.Fatal("second policy CAS started before the first read/CAS/replace cycle finished")
	}
	final, ok := srv.modelRoutePolicies.snapshot().lookup("gpt-l05-race")
	if !ok || len(final.Weights) != 1 || final.Weights[0].Multiplier != 5 {
		t.Fatalf("runtime policy regressed to an older snapshot: %+v ok=%t", final, ok)
	}
}

type l05CASGateStore struct {
	storage.Store
	mu           sync.Mutex
	casCalls     int
	firstCASDone chan struct{}
	releaseFirst chan struct{}
	secondCAS    chan struct{}
}

func (s *l05CASGateStore) CompareAndSwapSetting(ctx context.Context, key, expectedValue, newValue string) (bool, error) {
	s.mu.Lock()
	s.casCalls++
	call := s.casCalls
	s.mu.Unlock()
	updated, err := s.Store.CompareAndSwapSetting(ctx, key, expectedValue, newValue)
	switch call {
	case 1:
		close(s.firstCASDone)
		<-s.releaseFirst
	case 2:
		close(s.secondCAS)
	}
	return updated, err
}

func l05PolicySaveBody(t *testing.T, modelName string, multiplier int, revision string) string {
	t.Helper()
	body, err := json.Marshal(map[string]any{
		"model":             modelName,
		"mode":              model.ModelRoutePolicyModeEnabled,
		"preset":            model.ModelRoutePolicyPresetManual,
		"min_samples":       model.DefaultModelRoutePolicyMinSamples,
		"weights":           []model.ModelRoutePolicyWeight{{ChannelID: 1, Multiplier: multiplier}},
		"expected_revision": revision,
	})
	if err != nil {
		t.Fatal(err)
	}
	return string(body)
}

func l05PolicyRequest(t *testing.T, engine *gin.Engine, method, path, body string, status int, target any) *httptest.ResponseRecorder {
	t.Helper()
	recorder := l05RawPolicyRequest(engine, method, path, body, true)
	if recorder.Code != status {
		t.Fatalf("%s %s: status=%d want=%d body=%s", method, path, recorder.Code, status, recorder.Body.String())
	}
	if target != nil {
		mustUnmarshalAPIResponseData(t, recorder.Body.Bytes(), target)
	}
	return recorder
}

func l05RawPolicyRequest(engine *gin.Engine, method, path, body string, authenticated bool) *httptest.ResponseRecorder {
	request := httptest.NewRequest(method, path, strings.NewReader(body))
	if body != "" {
		request.Header.Set("Content-Type", "application/json")
	}
	if authenticated {
		request.Header.Set("Authorization", "Bearer model-routes-admin")
	}
	recorder := httptest.NewRecorder()
	engine.ServeHTTP(recorder, request)
	return recorder
}

func equalInt64s(left, right []int64) bool {
	if len(left) != len(right) {
		return false
	}
	for index := range left {
		if left[index] != right[index] {
			return false
		}
	}
	return true
}
