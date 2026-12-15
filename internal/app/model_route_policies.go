package app

import (
	"encoding/json"
	"fmt"
	"log"
	"math"
	"strings"
	"sync"
	"sync/atomic"

	"github.com/yzgolden86/PivotFlow/internal/model"
	"github.com/yzgolden86/PivotFlow/internal/util"
)

type modelRoutePolicyIndex struct {
	generation uint64
	policies   []model.ModelRoutePolicy
	byModel    map[string]model.ModelRoutePolicy
}

func newModelRoutePolicyIndex(generation uint64, policies []model.ModelRoutePolicy) *modelRoutePolicyIndex {
	normalized := model.NormalizeModelRoutePolicies(policies)
	index := &modelRoutePolicyIndex{
		generation: generation,
		policies:   normalized,
		byModel:    make(map[string]model.ModelRoutePolicy, len(normalized)),
	}
	for _, policy := range normalized {
		index.byModel[strings.ToLower(policy.Model)] = policy
	}
	return index
}

type modelRoutePolicyRegistry struct {
	index      atomic.Pointer[modelRoutePolicyIndex]
	generation atomic.Uint64
	writeMu    sync.Mutex
}

func newModelRoutePolicyRegistry(policies []model.ModelRoutePolicy) *modelRoutePolicyRegistry {
	registry := &modelRoutePolicyRegistry{}
	registry.storeLocked(policies)
	return registry
}

func loadModelRoutePolicyRegistry(cs *ConfigService) *modelRoutePolicyRegistry {
	return newModelRoutePolicyRegistry(modelRoutePoliciesFromSetting(cs))
}

func modelRoutePoliciesFromSetting(cs *ConfigService) []model.ModelRoutePolicy {
	if cs == nil {
		return nil
	}
	raw := cs.GetString(model.ModelRoutePoliciesSettingKey, "[]")
	var policies []model.ModelRoutePolicy
	if err := json.Unmarshal([]byte(raw), &policies); err != nil {
		log.Printf("[WARN] 无效的 %s，已禁用按组路由实验: %v", model.ModelRoutePoliciesSettingKey, err)
		return nil
	}
	if len(policies) > model.MaxModelRoutePolicies {
		log.Printf("[WARN] %s 包含 %d 项，超过上限 %d，已禁用全部策略", model.ModelRoutePoliciesSettingKey, len(policies), model.MaxModelRoutePolicies)
		return nil
	}
	normalized := model.NormalizeModelRoutePolicies(policies)
	if len(normalized) != len(policies) {
		log.Printf("[WARN] %s 包含无效或重复策略，已忽略 %d 项", model.ModelRoutePoliciesSettingKey, len(policies)-len(normalized))
	}
	return normalized
}

func (r *modelRoutePolicyRegistry) reload(cs *ConfigService) {
	if r == nil {
		return
	}
	r.writeMu.Lock()
	defer r.writeMu.Unlock()
	r.storeLocked(modelRoutePoliciesFromSetting(cs))
}

func (r *modelRoutePolicyRegistry) replace(policies []model.ModelRoutePolicy) {
	if r == nil {
		return
	}
	r.writeMu.Lock()
	defer r.writeMu.Unlock()
	r.storeLocked(policies)
}

// beginWrite serializes policy read/CAS/replace cycles so a slower successful
// writer cannot publish an older in-memory snapshot after a newer one.
func (r *modelRoutePolicyRegistry) beginWrite() func() {
	if r == nil {
		return func() {}
	}
	r.writeMu.Lock()
	return r.writeMu.Unlock
}

func (r *modelRoutePolicyRegistry) replaceLocked(policies []model.ModelRoutePolicy) {
	if r == nil {
		return
	}
	r.storeLocked(policies)
}

func (r *modelRoutePolicyRegistry) storeLocked(policies []model.ModelRoutePolicy) {
	generation := r.generation.Add(1)
	r.index.Store(newModelRoutePolicyIndex(generation, policies))
}

func (r *modelRoutePolicyRegistry) snapshot() *modelRoutePolicyIndex {
	if r == nil {
		return nil
	}
	return r.index.Load()
}

func (i *modelRoutePolicyIndex) lookup(name string) (model.ModelRoutePolicy, bool) {
	if i == nil {
		return model.ModelRoutePolicy{}, false
	}
	policy, ok := i.byModel[strings.ToLower(strings.TrimSpace(name))]
	if !ok {
		return model.ModelRoutePolicy{}, false
	}
	policy.Weights = append([]model.ModelRoutePolicyWeight(nil), policy.Weights...)
	return policy, true
}

type routePolicyChannelEvaluation struct {
	Configured          bool
	Mode                string
	Preset              string
	Status              string
	Reason              string
	BaselineWeight      int
	WeightMultiplier    int
	EffectiveWeight     int
	BaselineShare       float64
	EffectiveShare      float64
	ReferenceCostUSD    *float64
	CheapestKnownCost   *float64
	HealthSampleCount   int64
	TTFBSampleCount     int64
	AverageTTFBSeconds  float64
	ReferenceModel      string
	HysteresisApplied   bool
	PolicyKnownForModel bool
}

type routePolicyEvaluation struct {
	Configured          bool
	Model               string
	Mode                string
	Preset              string
	MinSamples          int
	HysteresisPercent   float64
	Status              string
	AppliedToRequests   bool
	PolicyKnownForModel bool
	PolicyFingerprint   uint64
	Summary             []string
	Channels            map[int64]routePolicyChannelEvaluation
	Multipliers         map[int64]int
}

type routePolicyCandidateState struct {
	cfg        *model.Config
	stats      model.ChannelHealthStats
	baseline   int
	multiplier int
	maxFactor  int
	tier       int64
	status     string
	reason     string
	cost       float64
	costKnown  bool
	actual     string
	hysteresis bool
}

func (e *routePolicyEvaluation) channel(channelID int64) (routePolicyChannelEvaluation, bool) {
	if e == nil || e.Channels == nil {
		return routePolicyChannelEvaluation{}, false
	}
	value, ok := e.Channels[channelID]
	return value, ok
}

func routePolicyTierKey(s *Server, view *routeSelectionSnapshot, cfg *model.Config, medianTTFB float64) int64 {
	if cfg == nil {
		return 0
	}
	if !view.healthConfig.Enabled {
		return int64(cfg.Priority)
	}
	return effPriorityBucket(s.calculateEffectivePriority(
		cfg,
		routeHealthStats(view.healthStats, cfg.ID),
		view.healthConfig,
		medianTTFB,
	))
}

func routePolicyReferenceCost(view *routeSelectionSnapshot, cfg *model.Config) (string, float64, bool) {
	if view == nil || cfg == nil {
		return "", 0, false
	}
	models := possibleActualModelsWithAliases(cfg, view.requestModel, view.requestProtocol, view.aliases)
	if len(models) != 1 {
		return "", 0, false
	}
	actual := models[0]
	estimate := util.CalculateStandardCostEstimate(actual, "", 1000, 1000, 0, 0, 0)
	if !estimate.Priced {
		return actual, 0, false
	}
	multiplier := cfg.CostMultiplier
	if multiplier < 0 || math.IsNaN(multiplier) || math.IsInf(multiplier, 0) {
		multiplier = 1
	}
	cost := estimate.Breakdown.Total * multiplier
	if cost < 0 || math.IsNaN(cost) || math.IsInf(cost, 0) {
		return actual, 0, false
	}
	return actual, cost, true
}

func routePolicyMultiplierFromRatio(best, value float64, hysteresisPercent float64) (int, bool) {
	if best < 0 || value < 0 || math.IsNaN(best) || math.IsNaN(value) || math.IsInf(best, 0) || math.IsInf(value, 0) {
		return 1, false
	}
	if best == 0 {
		if value == 0 {
			return 10, true
		}
		return 1, false
	}
	relativeDelta := (value - best) / best
	if relativeDelta <= hysteresisPercent/100 {
		return 10, true
	}
	multiplier := int(math.Round(10 * best / value))
	if multiplier < 1 {
		multiplier = 1
	}
	if multiplier > 10 {
		multiplier = 10
	}
	return multiplier, false
}

func routePolicyMultiplierForMaximize(best, value float64, hysteresisPercent float64) (int, bool) {
	if math.IsNaN(best) || math.IsInf(best, 0) || math.IsNaN(value) || math.IsInf(value, 0) {
		return 1, false
	}
	if best <= 0 {
		return 10, true
	}
	if value < 0 {
		value = 0
	}
	if value > best {
		value = best
	}
	relativeDelta := (best - value) / best
	if relativeDelta <= hysteresisPercent/100 {
		return 10, true
	}
	multiplier := int(math.Round(10 * value / best))
	if multiplier < 1 {
		multiplier = 1
	}
	if multiplier > 10 {
		multiplier = 10
	}
	return multiplier, false
}

func (s *Server) evaluateModelRoutePolicy(view *routeSelectionSnapshot, modelName string) *routePolicyEvaluation {
	evaluation := &routePolicyEvaluation{
		Channels: make(map[int64]routePolicyChannelEvaluation),
		Status:   "not_configured",
		Summary:  []string{"当前模型组跟随全局路由策略；没有保存按组实验。", "影子或启用策略都不会绕过优先级、冷却、令牌准入或失败转移。"},
	}
	if view == nil {
		return evaluation
	}
	canonical := view.requestModel
	if view.aliases != nil {
		canonical = view.aliases.canonicalModelFor(modelName)
	}
	evaluation.Model = canonical

	policy, configured := view.routePolicies.lookup(canonical)
	if !configured {
		for _, cfg := range view.channels {
			if cfg == nil {
				continue
			}
			weight := calcEffectiveKeyCount(cfg, view.cooldowns.keys, view.now)
			evaluation.Channels[cfg.ID] = routePolicyChannelEvaluation{
				BaselineWeight:   weight,
				WeightMultiplier: 1,
				EffectiveWeight:  weight,
			}
		}
		return evaluation
	}

	evaluation.Configured = true
	evaluation.PolicyKnownForModel = true
	evaluation.Mode = policy.Mode
	evaluation.Preset = policy.Preset
	evaluation.MinSamples = policy.MinSamples
	evaluation.HysteresisPercent = policy.HysteresisPercent
	evaluation.AppliedToRequests = policy.Mode == model.ModelRoutePolicyModeEnabled && view.poolMode != "cooldown_fallback"
	if evaluation.AppliedToRequests && view.routePolicies != nil {
		evaluation.PolicyFingerprint = view.routePolicies.generation
	}
	evaluation.Multipliers = make(map[int64]int, len(view.channels))

	manualWeights := make(map[int64]int, len(policy.Weights))
	for _, weight := range policy.Weights {
		manualWeights[weight.ChannelID] = weight.Multiplier
	}
	medianTTFB := s.routeSelectionMedian(view)

	candidates := make([]*routePolicyCandidateState, 0, len(view.channels))
	for _, cfg := range view.channels {
		if cfg == nil {
			continue
		}
		baseline := calcEffectiveKeyCount(cfg, view.cooldowns.keys, view.now)
		state := &routePolicyCandidateState{
			cfg:        cfg,
			stats:      routeHealthStats(view.healthStats, cfg.ID),
			baseline:   baseline,
			multiplier: 1,
			maxFactor:  10,
			tier:       routePolicyTierKey(s, view, cfg, medianTTFB),
			status:     "baseline",
			reason:     "使用启用 Key 数减当前冷却数作为基础权重，策略倍率为 1。",
		}
		candidates = append(candidates, state)
	}

	applyStatus := func(state *routePolicyCandidateState, multiplier int, status, reason string, hysteresis bool) {
		if multiplier < 1 {
			multiplier = 1
		}
		if multiplier > state.maxFactor {
			multiplier = state.maxFactor
		}
		state.multiplier = multiplier
		state.status = status
		state.reason = reason
		state.hysteresis = hysteresis
	}

	switch policy.Preset {
	case model.ModelRoutePolicyPresetManual:
		for _, state := range candidates {
			state.maxFactor = model.MaxModelRoutePolicyWeightMultiplier
			if multiplier, ok := manualWeights[state.cfg.ID]; ok {
				applyStatus(state, multiplier, "manual", "使用该渠道的人工权重倍率；基础 Key 容量仍保留。", false)
			}
		}
	case model.ModelRoutePolicyPresetReliability:
		bestByTier := make(map[int64]float64, len(candidates))
		knownByTier := make(map[int64]int, len(candidates))
		for _, state := range candidates {
			if state.stats.SampleCount < int64(policy.MinSamples) {
				if state.stats.SampleCount == 0 {
					state.status = "cold_start"
					state.reason = "尚无健康样本，冷启动期间保持基础权重。"
				} else {
					state.status = "insufficient_samples"
					state.reason = "健康样本未达到门槛，暂不调整权重。"
				}
				continue
			}
			knownByTier[state.tier]++
			if knownByTier[state.tier] == 1 || state.stats.SuccessRate > bestByTier[state.tier] {
				bestByTier[state.tier] = state.stats.SuccessRate
			}
		}
		if len(knownByTier) == 0 {
			evaluation.Status = routePolicyInsufficientStatus(candidates)
			break
		}
		for _, state := range candidates {
			if state.stats.SampleCount < int64(policy.MinSamples) {
				continue
			}
			best, ok := bestByTier[state.tier]
			if !ok {
				continue
			}
			multiplier, withinHysteresis := routePolicyMultiplierForMaximize(best, state.stats.SuccessRate, policy.HysteresisPercent)
			status, reason := "reliability", "近期成功率较低，降低同层权重。"
			if withinHysteresis {
				status, reason = "within_hysteresis", "成功率与最佳候选的差异在迟滞范围内，保持高权重。"
			}
			if multiplier == 10 && !withinHysteresis {
				status, reason = "reliability", "近期成功率达到当前最佳。"
			}
			applyStatus(state, multiplier, status, reason, withinHysteresis)
		}
	case model.ModelRoutePolicyPresetLatency:
		bestByTier := make(map[int64]float64, len(candidates))
		knownByTier := make(map[int64]int, len(candidates))
		for _, state := range candidates {
			if state.stats.FirstByteSampleCount < int64(policy.MinSamples) || state.stats.AvgFirstByteSeconds <= 0 {
				if state.stats.FirstByteSampleCount == 0 {
					state.status = "cold_start"
					state.reason = "尚无首字延迟样本，冷启动期间保持基础权重。"
				} else {
					state.status = "insufficient_samples"
					state.reason = "首字延迟样本未达到门槛，暂不调整权重。"
				}
				continue
			}
			knownByTier[state.tier]++
			if knownByTier[state.tier] == 1 || state.stats.AvgFirstByteSeconds < bestByTier[state.tier] {
				bestByTier[state.tier] = state.stats.AvgFirstByteSeconds
			}
		}
		if len(knownByTier) == 0 {
			evaluation.Status = routePolicyInsufficientStatus(candidates)
			break
		}
		for _, state := range candidates {
			if state.stats.FirstByteSampleCount < int64(policy.MinSamples) || state.stats.AvgFirstByteSeconds <= 0 {
				continue
			}
			best, ok := bestByTier[state.tier]
			if !ok {
				continue
			}
			multiplier, withinHysteresis := routePolicyMultiplierFromRatio(best, state.stats.AvgFirstByteSeconds, policy.HysteresisPercent)
			status, reason := "latency", "平均首字延迟较慢，降低同层权重。"
			if withinHysteresis {
				status, reason = "within_hysteresis", "首字延迟与最快候选的差异在迟滞范围内，保持高权重。"
			}
			if multiplier == 10 && !withinHysteresis {
				status, reason = "latency", "平均首字延迟达到当前最快。"
			}
			applyStatus(state, multiplier, status, reason, withinHysteresis)
		}
	case model.ModelRoutePolicyPresetCost:
		bestByTier := make(map[int64]float64, len(candidates))
		knownByTier := make(map[int64]int, len(candidates))
		for _, state := range candidates {
			actual, cost, ok := routePolicyReferenceCost(view, state.cfg)
			state.actual = actual
			state.cost = cost
			state.costKnown = ok
			if !ok {
				state.status = "unknown_cost"
				state.reason = "本地参考价未知，不参与“最便宜”比较，倍率保持 1。"
				continue
			}
			knownByTier[state.tier]++
			if knownByTier[state.tier] == 1 || cost < bestByTier[state.tier] {
				bestByTier[state.tier] = cost
			}
		}
		if len(knownByTier) == 0 {
			evaluation.Status = "unknown_cost"
			break
		}
		for _, state := range candidates {
			if !state.costKnown {
				continue
			}
			best, ok := bestByTier[state.tier]
			if !ok {
				continue
			}
			multiplier, withinHysteresis := routePolicyMultiplierFromRatio(best, state.cost, policy.HysteresisPercent)
			status, reason := "cost", "已知参考成本较高，降低同层权重。"
			if withinHysteresis {
				status, reason = "within_hysteresis", "已知参考成本与最低候选的差异在迟滞范围内，保持高权重。"
			}
			if multiplier == 10 && !withinHysteresis {
				status, reason = "cost", "本地参考成本在当前组内最低。"
			}
			applyStatus(state, multiplier, status, reason, withinHysteresis)
		}
	case model.ModelRoutePolicyPresetBalanced:
		for _, state := range candidates {
			state.status = "baseline"
			state.reason = "均衡预设不添加额外偏好，完全沿用自动 Key 容量权重。"
		}
	}

	if view.poolMode == "cooldown_fallback" {
		evaluation.Status = "cooldown_fallback"
		evaluation.AppliedToRequests = false
	} else if evaluation.Status == "" || evaluation.Status == "not_configured" {
		changed := false
		for _, state := range candidates {
			if state.multiplier != 1 {
				changed = true
				break
			}
		}
		switch {
		case view.poolMode == "cooldown_fallback":
			evaluation.Status = "cooldown_fallback"
		case policy.Mode == model.ModelRoutePolicyModeShadow && changed:
			evaluation.Status = "shadow_ready"
		case policy.Mode == model.ModelRoutePolicyModeShadow:
			evaluation.Status = "shadow_no_change"
		case changed:
			evaluation.Status = "enabled_applied"
		default:
			evaluation.Status = "enabled_no_change"
		}
	}

	tierBaseline := make(map[int64]int, len(candidates))
	tierEffective := make(map[int64]int, len(candidates))
	for _, state := range candidates {
		state.multiplier = max(1, min(state.maxFactor, state.multiplier))
		tierBaseline[state.tier] += state.baseline
		tierEffective[state.tier] += state.baseline * state.multiplier
	}
	for _, state := range candidates {
		if state.baseline <= 0 {
			continue
		}
		baselineShare := 0.0
		if tierBaseline[state.tier] > 0 {
			baselineShare = float64(state.baseline) / float64(tierBaseline[state.tier])
		}
		effectiveShare := 0.0
		if tierEffective[state.tier] > 0 {
			effectiveShare = float64(state.baseline*state.multiplier) / float64(tierEffective[state.tier])
		}
		decision := routePolicyChannelEvaluation{
			Configured:          true,
			Mode:                policy.Mode,
			Preset:              policy.Preset,
			Status:              state.status,
			Reason:              state.reason,
			BaselineWeight:      state.baseline,
			WeightMultiplier:    state.multiplier,
			EffectiveWeight:     state.baseline * state.multiplier,
			BaselineShare:       baselineShare,
			EffectiveShare:      effectiveShare,
			HealthSampleCount:   state.stats.SampleCount,
			TTFBSampleCount:     state.stats.FirstByteSampleCount,
			AverageTTFBSeconds:  state.stats.AvgFirstByteSeconds,
			ReferenceModel:      state.actual,
			HysteresisApplied:   state.hysteresis,
			PolicyKnownForModel: true,
		}
		if state.costKnown {
			cost := state.cost
			decision.ReferenceCostUSD = &cost
		}
		if knownCost := evaluationCheapestKnownCost(candidates, state.tier); knownCost >= 0 {
			cost := knownCost
			decision.CheapestKnownCost = &cost
		}
		evaluation.Channels[state.cfg.ID] = decision
		if evaluation.AppliedToRequests {
			evaluation.Multipliers[state.cfg.ID] = state.multiplier
		}
	}

	evaluation.Summary = routePolicyEvaluationSummary(evaluation)
	return evaluation
}

func evaluationCheapestKnownCost(candidates []*routePolicyCandidateState, tier int64) float64 {
	cheapest := -1.0
	for _, candidate := range candidates {
		if candidate.tier != tier || !candidate.costKnown {
			continue
		}
		if cheapest < 0 || candidate.cost < cheapest {
			cheapest = candidate.cost
		}
	}
	return cheapest
}

func routePolicyInsufficientStatus(candidates []*routePolicyCandidateState) string {
	for _, candidate := range candidates {
		if candidate.status == "insufficient_samples" {
			return "insufficient_samples"
		}
	}
	return "cold_start"
}

func routePolicyEvaluationSummary(evaluation *routePolicyEvaluation) []string {
	if evaluation == nil {
		return nil
	}
	mode := map[string]string{
		model.ModelRoutePolicyModeShadow:  "影子对照",
		model.ModelRoutePolicyModeEnabled: "已启用",
	}[evaluation.Mode]
	if mode == "" {
		mode = evaluation.Mode
	}
	summary := []string{
		fmt.Sprintf("组策略：%s · %s；样本门槛 %d，迟滞 %.1f%%。", mode, evaluation.Preset, evaluation.MinSamples, evaluation.HysteresisPercent),
	}
	switch evaluation.Status {
	case "shadow_ready":
		summary = append(summary, "影子已算出与当前不同的同层权重参考，但真实选路、轮询游标和容量配额保持不变。")
	case "shadow_no_change":
		summary = append(summary, "影子对照没有产生不同权重；真实选路保持原策略。")
	case "enabled_applied":
		summary = append(summary, "策略已启用，仅改变同层平滑轮询权重；优先级、冷却、令牌和失败转移不变。")
	case "enabled_no_change":
		summary = append(summary, "策略已启用，但当前证据没有产生额外权重差异。")
	case "cold_start":
		summary = append(summary, "所有可评估渠道都缺少样本，冷启动期间维持基础权重。")
	case "insufficient_samples":
		summary = append(summary, "样本未达到门槛，当前不调整权重。")
	case "unknown_cost":
		summary = append(summary, "没有可比较的已知本地参考价；不会把未知价格当作免费或最便宜。")
	case "cooldown_fallback":
		summary = append(summary, "当前是全冷却兜底，本次不应用组权重实验，仍按最早恢复渠道提前试探。")
	}
	return summary
}

func routePolicyExperimentView(evaluation *routePolicyEvaluation) RoutePolicyExperiment {
	if evaluation == nil {
		return RoutePolicyExperiment{Status: "not_configured"}
	}
	return RoutePolicyExperiment{
		Configured:        evaluation.Configured,
		Model:             evaluation.Model,
		Mode:              evaluation.Mode,
		Preset:            evaluation.Preset,
		MinSamples:        evaluation.MinSamples,
		HysteresisPercent: evaluation.HysteresisPercent,
		Status:            evaluation.Status,
		AppliedToRequests: evaluation.AppliedToRequests,
		Summary:           append([]string(nil), evaluation.Summary...),
	}
}

func routePolicyChannelExperimentView(value routePolicyChannelEvaluation) *RoutePolicyChannelExperiment {
	if !value.Configured {
		return nil
	}
	result := &RoutePolicyChannelExperiment{
		Configured:           value.Configured,
		Mode:                 value.Mode,
		Preset:               value.Preset,
		Status:               value.Status,
		Reason:               value.Reason,
		BaselineWeight:       value.BaselineWeight,
		WeightMultiplier:     value.WeightMultiplier,
		EffectiveWeight:      value.EffectiveWeight,
		BaselineShare:        value.BaselineShare,
		EffectiveShare:       value.EffectiveShare,
		ReferenceCostUSD:     value.ReferenceCostUSD,
		CheapestKnownCostUSD: value.CheapestKnownCost,
		HealthSampleCount:    value.HealthSampleCount,
		TTFBSampleCount:      value.TTFBSampleCount,
		AverageTTFBSeconds:   value.AverageTTFBSeconds,
		ReferenceModel:       value.ReferenceModel,
		HysteresisApplied:    value.HysteresisApplied,
	}
	if value.ReferenceCostUSD != nil {
		cost := *value.ReferenceCostUSD
		result.ReferenceCostUSD = &cost
	}
	if value.CheapestKnownCost != nil {
		cost := *value.CheapestKnownCost
		result.CheapestKnownCostUSD = &cost
	}
	return result
}
