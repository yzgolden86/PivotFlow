package model

import (
	"fmt"
	"slices"
	"sort"
	"strings"
	"unicode"
	"unicode/utf8"
)

const (
	// ModelRoutePoliciesSettingKey stores per-unified-model routing experiments.
	ModelRoutePoliciesSettingKey = "model_route_policies"

	// ModelRoutePolicyModeShadow evaluates a policy without changing live routing.
	ModelRoutePolicyModeShadow = "shadow"
	// ModelRoutePolicyModeEnabled applies the policy to live routing.
	ModelRoutePolicyModeEnabled = "enabled"

	// ModelRoutePolicyPresetBalanced keeps the existing automatic key-count weights.
	ModelRoutePolicyPresetBalanced = "balanced"
	// ModelRoutePolicyPresetManual applies administrator-provided channel multipliers.
	ModelRoutePolicyPresetManual = "manual"
	// ModelRoutePolicyPresetReliability prefers observed successful channels.
	ModelRoutePolicyPresetReliability = "reliability"
	// ModelRoutePolicyPresetLatency prefers observed lower first-byte latency.
	ModelRoutePolicyPresetLatency = "latency"
	// ModelRoutePolicyPresetCost prefers the lowest known local reference cost.
	ModelRoutePolicyPresetCost = "cost"

	// DefaultModelRoutePolicyMinSamples prevents tiny health samples from moving traffic.
	DefaultModelRoutePolicyMinSamples = 20
	// DefaultModelRoutePolicyHysteresisPercent suppresses small score differences.
	DefaultModelRoutePolicyHysteresisPercent = 10.0
	// MaxModelRoutePolicies bounds the persisted experiment list.
	MaxModelRoutePolicies = 256
	// MaxModelRoutePolicyWeights bounds one policy's explicit channel overrides.
	MaxModelRoutePolicyWeights = 512
	// MaxModelRoutePolicyWeightMultiplier bounds a manual channel preference.
	MaxModelRoutePolicyWeightMultiplier = 20
)

// ModelRoutePolicyWeight is one explicit channel multiplier for the manual preset.
type ModelRoutePolicyWeight struct {
	ChannelID  int64 `json:"channel_id"`
	Multiplier int   `json:"multiplier"`
}

// ModelRoutePolicy is a routing experiment keyed by the unified model name.
// It only adjusts weights inside an existing priority tier; candidate formation,
// admissions and failure fallback remain owned by the existing router.
type ModelRoutePolicy struct {
	Model             string                   `json:"model"`
	Mode              string                   `json:"mode"`
	Preset            string                   `json:"preset"`
	MinSamples        int                      `json:"min_samples"`
	HysteresisPercent float64                  `json:"hysteresis_percent"`
	Weights           []ModelRoutePolicyWeight `json:"weights,omitempty"`
}

// Normalize validates a policy and returns a detached, canonical copy.
func (p ModelRoutePolicy) Normalize() (ModelRoutePolicy, error) {
	p.Model = strings.TrimSpace(p.Model)
	if p.Model == "" {
		return ModelRoutePolicy{}, fmt.Errorf("model cannot be empty")
	}
	if !utf8.ValidString(p.Model) || utf8.RuneCountInString(p.Model) > 512 {
		return ModelRoutePolicy{}, fmt.Errorf("model must be 512 characters or fewer")
	}
	for _, char := range p.Model {
		if unicode.IsControl(char) {
			return ModelRoutePolicy{}, fmt.Errorf("model contains control characters")
		}
	}

	p.Mode = strings.ToLower(strings.TrimSpace(p.Mode))
	if p.Mode == "" {
		p.Mode = ModelRoutePolicyModeShadow
	}
	if p.Mode != ModelRoutePolicyModeShadow && p.Mode != ModelRoutePolicyModeEnabled {
		return ModelRoutePolicy{}, fmt.Errorf("invalid mode %q", p.Mode)
	}

	p.Preset = strings.ToLower(strings.TrimSpace(p.Preset))
	if p.Preset == "" {
		p.Preset = ModelRoutePolicyPresetBalanced
	}
	switch p.Preset {
	case ModelRoutePolicyPresetBalanced,
		ModelRoutePolicyPresetManual,
		ModelRoutePolicyPresetReliability,
		ModelRoutePolicyPresetLatency,
		ModelRoutePolicyPresetCost:
	default:
		return ModelRoutePolicy{}, fmt.Errorf("invalid preset %q", p.Preset)
	}

	if p.MinSamples == 0 {
		p.MinSamples = DefaultModelRoutePolicyMinSamples
	}
	if p.MinSamples < 1 || p.MinSamples > 10000 {
		return ModelRoutePolicy{}, fmt.Errorf("min_samples must be 1-10000")
	}
	if p.HysteresisPercent < 0 || p.HysteresisPercent > 90 {
		return ModelRoutePolicy{}, fmt.Errorf("hysteresis_percent must be 0-90")
	}

	if len(p.Weights) > MaxModelRoutePolicyWeights {
		return ModelRoutePolicy{}, fmt.Errorf("too many weights")
	}
	seen := make(map[int64]struct{}, len(p.Weights))
	weights := make([]ModelRoutePolicyWeight, 0, len(p.Weights))
	for _, weight := range p.Weights {
		if weight.ChannelID <= 0 {
			return ModelRoutePolicy{}, fmt.Errorf("weights channel_id must be positive")
		}
		if weight.Multiplier < 1 || weight.Multiplier > MaxModelRoutePolicyWeightMultiplier {
			return ModelRoutePolicy{}, fmt.Errorf("weights multiplier must be 1-%d", MaxModelRoutePolicyWeightMultiplier)
		}
		if _, duplicate := seen[weight.ChannelID]; duplicate {
			return ModelRoutePolicy{}, fmt.Errorf("duplicate weights channel_id %d", weight.ChannelID)
		}
		seen[weight.ChannelID] = struct{}{}
		weights = append(weights, weight)
	}
	sort.Slice(weights, func(i, j int) bool { return weights[i].ChannelID < weights[j].ChannelID })
	p.Weights = weights
	return p, nil
}

// NormalizeModelRoutePolicies validates entries, drops invalid/duplicate entries
// and returns a sorted detached slice. Callers that need to surface a validation
// error should use ModelRoutePolicy.Normalize directly.
func NormalizeModelRoutePolicies(policies []ModelRoutePolicy) []ModelRoutePolicy {
	out := make([]ModelRoutePolicy, 0, len(policies))
	seen := make(map[string]struct{}, len(policies))
	for _, policy := range policies {
		normalized, err := policy.Normalize()
		if err != nil {
			continue
		}
		key := strings.ToLower(normalized.Model)
		if _, duplicate := seen[key]; duplicate {
			continue
		}
		seen[key] = struct{}{}
		out = append(out, normalized)
	}
	sort.Slice(out, func(i, j int) bool {
		return strings.ToLower(out[i].Model) < strings.ToLower(out[j].Model)
	})
	return out
}

// ModelRoutePolicyFor returns a detached policy matching name case-insensitively.
func ModelRoutePolicyFor(policies []ModelRoutePolicy, name string) (ModelRoutePolicy, bool) {
	key := strings.ToLower(strings.TrimSpace(name))
	for _, policy := range policies {
		if strings.ToLower(strings.TrimSpace(policy.Model)) == key {
			policy.Weights = slices.Clone(policy.Weights)
			return policy, true
		}
	}
	return ModelRoutePolicy{}, false
}
