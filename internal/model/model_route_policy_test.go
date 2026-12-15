package model

import (
	"reflect"
	"slices"
	"strings"
	"testing"
)

func TestModelRoutePolicyNormalizeDefaultsAndSortsWeights(t *testing.T) {
	policy, err := (ModelRoutePolicy{
		Model: "  gpt-5.4  ",
		Weights: []ModelRoutePolicyWeight{
			{ChannelID: 9, Multiplier: 20},
			{ChannelID: 3, Multiplier: 1},
		},
	}).Normalize()
	if err != nil {
		t.Fatal(err)
	}
	if policy.Model != "gpt-5.4" || policy.Mode != ModelRoutePolicyModeShadow ||
		policy.Preset != ModelRoutePolicyPresetBalanced ||
		policy.MinSamples != DefaultModelRoutePolicyMinSamples ||
		policy.HysteresisPercent != 0 {
		t.Fatalf("normalized defaults=%+v", policy)
	}
	if !reflect.DeepEqual(policy.Weights, []ModelRoutePolicyWeight{
		{ChannelID: 3, Multiplier: 1},
		{ChannelID: 9, Multiplier: 20},
	}) {
		t.Fatalf("weights not sorted: %+v", policy.Weights)
	}
}

func TestModelRoutePolicyNormalizeRejectsInvalidContracts(t *testing.T) {
	base := ModelRoutePolicy{Model: "gpt-5.4", Mode: ModelRoutePolicyModeShadow, Preset: ModelRoutePolicyPresetManual}
	for _, tc := range []struct {
		name   string
		policy ModelRoutePolicy
		want   string
	}{
		{name: "empty model", policy: ModelRoutePolicy{}, want: "model cannot be empty"},
		{name: "invalid utf8", policy: ModelRoutePolicy{Model: string([]byte{0xff})}, want: "512 characters"},
		{name: "control model", policy: ModelRoutePolicy{Model: "gpt\n5"}, want: "control characters"},
		{name: "mode", policy: func() ModelRoutePolicy { p := base; p.Mode = "active"; return p }(), want: "invalid mode"},
		{name: "preset", policy: func() ModelRoutePolicy { p := base; p.Preset = "fastest"; return p }(), want: "invalid preset"},
		{name: "min samples", policy: func() ModelRoutePolicy { p := base; p.MinSamples = 10001; return p }(), want: "min_samples"},
		{name: "hysteresis", policy: func() ModelRoutePolicy { p := base; p.HysteresisPercent = 91; return p }(), want: "hysteresis_percent"},
		{name: "channel id", policy: func() ModelRoutePolicy {
			p := base
			p.Weights = []ModelRoutePolicyWeight{{ChannelID: 0, Multiplier: 1}}
			return p
		}(), want: "channel_id"},
		{name: "small multiplier", policy: func() ModelRoutePolicy {
			p := base
			p.Weights = []ModelRoutePolicyWeight{{ChannelID: 1, Multiplier: 0}}
			return p
		}(), want: "multiplier"},
		{name: "large multiplier", policy: func() ModelRoutePolicy {
			p := base
			p.Weights = []ModelRoutePolicyWeight{{ChannelID: 1, Multiplier: MaxModelRoutePolicyWeightMultiplier + 1}}
			return p
		}(), want: "multiplier"},
		{name: "duplicate channel", policy: func() ModelRoutePolicy {
			p := base
			p.Weights = []ModelRoutePolicyWeight{{ChannelID: 1, Multiplier: 1}, {ChannelID: 1, Multiplier: 2}}
			return p
		}(), want: "duplicate"},
		{name: "too many weights", policy: func() ModelRoutePolicy {
			p := base
			p.Weights = make([]ModelRoutePolicyWeight, MaxModelRoutePolicyWeights+1)
			for index := range p.Weights {
				p.Weights[index] = ModelRoutePolicyWeight{ChannelID: int64(index + 1), Multiplier: 1}
			}
			return p
		}(), want: "too many weights"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			_, err := tc.policy.Normalize()
			if err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("error=%v, want substring %q", err, tc.want)
			}
		})
	}
}

func TestNormalizeModelRoutePoliciesDropsInvalidAndDuplicateModels(t *testing.T) {
	policies := NormalizeModelRoutePolicies([]ModelRoutePolicy{
		{Model: "Zeta", Preset: ModelRoutePolicyPresetLatency},
		{Model: "alpha", Preset: ModelRoutePolicyPresetCost},
		{Model: "alpha", Preset: ModelRoutePolicyPresetManual},
		{Model: "bad\nmodel"},
	})
	if len(policies) != 2 || policies[0].Model != "alpha" || policies[1].Model != "Zeta" {
		t.Fatalf("normalized policies=%+v", policies)
	}
	if policies[0].Mode != ModelRoutePolicyModeShadow ||
		policies[0].MinSamples != DefaultModelRoutePolicyMinSamples {
		t.Fatalf("defaults missing: %+v", policies[0])
	}
}

func TestModelRoutePolicyForIsCaseInsensitiveAndDetached(t *testing.T) {
	policies := NormalizeModelRoutePolicies([]ModelRoutePolicy{{
		Model:   "GPT-5.4",
		Preset:  ModelRoutePolicyPresetManual,
		Weights: []ModelRoutePolicyWeight{{ChannelID: 7, Multiplier: 20}},
	}})
	policy, ok := ModelRoutePolicyFor(policies, "  gpt-5.4 ")
	if !ok || policy.Model != "GPT-5.4" || len(policy.Weights) != 1 {
		t.Fatalf("lookup=%+v ok=%t", policy, ok)
	}
	policy.Weights[0].Multiplier = 1
	if policies[0].Weights[0].Multiplier != 20 {
		t.Fatal("lookup returned the stored weight slice")
	}
	if _, ok := ModelRoutePolicyFor(policies, "missing"); ok {
		t.Fatal("unexpected policy match")
	}
	if !slices.Equal([]string{policies[0].Model}, []string{"GPT-5.4"}) {
		t.Fatalf("case was changed unexpectedly: %+v", policies)
	}
}
