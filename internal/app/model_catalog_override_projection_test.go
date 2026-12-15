package app

import (
	"encoding/json"
	"strings"
	"testing"
	"time"

	"github.com/yzgolden86/PivotFlow/internal/model"
)

func TestApplyModelCatalogOverridesUsesExactIdentityAndPreservesSourceEvidence(t *testing.T) {
	now := time.Date(2026, 12, 12, 0, 0, 0, 0, time.UTC)
	originalEvidence := model.CatalogEvidence{Source: "models.dev", ObservedAt: now.Add(-time.Hour), Detail: "gpt-5.4-mini"}
	facts := []model.ModelCatalogFact{
		{Model: "gpt-5.4-mini", CanonicalModel: "gpt-5.4", Provider: model.CatalogField[string]{Value: "openai", Status: model.CatalogFieldKnown, Evidence: []model.CatalogEvidence{originalEvidence}}, Pricing: model.ModelPricingFacts{Status: model.CatalogFieldKnown, Kind: "token", Currency: "USD", InputPrice: catalogOverridePrice(1), OutputPrice: catalogOverridePrice(2), Tiers: []model.CatalogPriceTier{}}},
		{Model: "gpt-5.4", CanonicalModel: "gpt-5.4", Provider: model.CatalogField[string]{Value: "openai", Status: model.CatalogFieldKnown}, Pricing: model.ModelPricingFacts{Status: model.CatalogFieldUnknown, Kind: "unknown", Tiers: []model.CatalogPriceTier{}}},
	}
	tools := model.CatalogOverrideField[bool]{Status: model.CatalogFieldKnown, Value: true}
	unknownReasoning := model.CatalogOverrideField[bool]{Status: model.CatalogFieldUnknown}
	unknownPricing := model.CatalogOverridePricing{Status: model.CatalogFieldUnknown, Kind: "unknown"}
	updatedAt := now.Add(-time.Minute)
	overrides := map[string]model.CatalogOverrideRecord{"gpt-5.4-mini": {
		Model: "gpt-5.4-mini", Revision: 2, UpdatedAt: updatedAt,
		Fields: model.CatalogOverrideFields{Tools: &tools, Reasoning: &unknownReasoning, Pricing: &unknownPricing},
	}}
	got := ApplyModelCatalogOverrides(facts, overrides, now)
	mini, base := got[0], got[1]
	if mini.Capabilities.Tools.Status != model.CatalogFieldKnown || !mini.Capabilities.Tools.Value || mini.Capabilities.Reasoning.Status != model.CatalogFieldUnknown {
		t.Fatalf("explicit capability semantics lost: %+v", mini.Capabilities)
	}
	if mini.Pricing.Status != model.CatalogFieldUnknown || mini.Pricing.InputPrice != nil {
		t.Fatalf("explicit unknown price inherited a source value: %+v", mini.Pricing)
	}
	if mini.Provider.Status != model.CatalogFieldKnown || mini.Provider.Value != "openai" || len(mini.Provider.Evidence) != 1 || mini.Provider.Evidence[0].Source != "models.dev" {
		t.Fatalf("unoverridden field or evidence changed: %+v", mini.Provider)
	}
	if mini.Capabilities.Tools.Evidence[len(mini.Capabilities.Tools.Evidence)-1].Source != "manual_override" || mini.Override == nil || mini.Override.Revision != 2 {
		t.Fatalf("manual provenance missing: %+v", mini)
	}
	if base.Override != nil || base.Capabilities.Tools.Status == model.CatalogFieldKnown {
		t.Fatalf("canonical model inherited exact variant override: %+v", base)
	}
	if facts[0].Capabilities.Tools.Status == model.CatalogFieldKnown || facts[0].Provider.Evidence[0] != originalEvidence {
		t.Fatal("applying overrides mutated the caller's source snapshot")
	}
}

func TestApplyModelCatalogOverridesMarksStaleEvidenceAndDoesNotMutateInput(t *testing.T) {
	now := time.Date(2026, 12, 12, 0, 0, 0, 0, time.UTC)
	tools := model.CatalogOverrideField[bool]{Status: model.CatalogFieldKnown, Value: true}
	facts := []model.ModelCatalogFact{{Model: "old-model", CanonicalModel: "old-model"}}
	overrides := map[string]model.CatalogOverrideRecord{"old-model": {
		Model: "old-model", Revision: 1, UpdatedAt: now.Add(-31 * 24 * time.Hour),
		Fields: model.CatalogOverrideFields{Tools: &tools},
	}}
	result := ApplyModelCatalogOverrides(facts, overrides, now)
	if result[0].Capabilities.Tools.Status != model.CatalogFieldStale || !result[0].Capabilities.Tools.Value || !result[0].Capabilities.Tools.Evidence[0].Stale {
		t.Fatalf("old manual value must remain visible as stale: %+v", result[0].Capabilities.Tools)
	}
	if facts[0].Override != nil || facts[0].Capabilities.Tools.Status != "" {
		t.Fatalf("input facts mutated: %+v", facts[0])
	}
}

func TestApplyModelCatalogOverridesAddsManualOnlyFactsWithoutMakingThemConfigured(t *testing.T) {
	now := time.Date(2026, 12, 12, 0, 0, 0, 0, time.UTC)
	tools := model.CatalogOverrideField[bool]{Status: model.CatalogFieldKnown, Value: true}
	facts := ApplyModelCatalogOverrides(nil, map[string]model.CatalogOverrideRecord{
		"manual-only-model": {Model: "manual-only-model", Revision: 1, UpdatedAt: now, Fields: model.CatalogOverrideFields{Tools: &tools}},
	}, now)
	if len(facts) != 1 {
		t.Fatalf("manual-only model missing from facts: %+v", facts)
	}
	fact := facts[0]
	if fact.Model != "manual-only-model" || fact.CanonicalModel != fact.Model || fact.Override == nil || fact.Capabilities.Tools.Status != model.CatalogFieldKnown {
		t.Fatalf("manual-only exact identity or override missing: %+v", fact)
	}
	if fact.ConfiguredChannels != 0 || fact.EnabledChannels != 0 || fact.Pricing.Status != model.CatalogFieldUnknown || fact.Capabilities.TranslationThinking.Status != model.CatalogFieldUnknown {
		t.Fatalf("manual-only metadata implied configuration, price, or static support: %+v", fact)
	}
}

func TestCatalogZeroReferenceFilterRejectsNonzeroCacheWritePrice(t *testing.T) {
	if catalogHasZeroTokenPrice(model.ModelPricingFacts{
		Status: model.CatalogFieldKnown, Kind: "token", InputPrice: catalogOverridePrice(0),
		OutputPrice: catalogOverridePrice(0), CacheWritePrice: catalogOverridePrice(0.2),
	}) {
		t.Fatal("nonzero cache-write reference price was labeled zero-priced")
	}
}

func TestApplyModelCatalogOverridesPreservesEmptyModalityArrays(t *testing.T) {
	now := time.Date(2026, 12, 12, 0, 0, 0, 0, time.UTC)
	unknownInput := model.CatalogOverrideField[[]string]{Status: model.CatalogFieldUnknown, Value: []string{}}
	unsupportedOutput := model.CatalogOverrideField[[]string]{Status: model.CatalogFieldUnsupported, Value: []string{}}
	overrides := map[string]model.CatalogOverrideRecord{
		"existing-model": {
			Model: "existing-model", Revision: 1, UpdatedAt: now,
			Fields: model.CatalogOverrideFields{InputModalities: &unknownInput, OutputModalities: &unsupportedOutput},
		},
		"manual-only-model": {
			Model: "manual-only-model", Revision: 1, UpdatedAt: now,
			Fields: model.CatalogOverrideFields{InputModalities: &unknownInput, OutputModalities: &unsupportedOutput},
		},
	}
	facts := ApplyModelCatalogOverrides(
		[]model.ModelCatalogFact{{Model: "existing-model", CanonicalModel: "existing-model"}},
		overrides,
		now,
	)

	for _, fact := range facts {
		for name, field := range map[string]model.CatalogField[[]string]{
			"input":  fact.Capabilities.InputModalities,
			"output": fact.Capabilities.OutputModalities,
		} {
			if field.Value == nil {
				t.Fatalf("%s %s empty override modality became nil", fact.Model, name)
			}
			encoded, err := json.Marshal(field)
			if err != nil {
				t.Fatal(err)
			}
			if strings.Contains(string(encoded), `"value":null`) {
				t.Fatalf("%s %s null escaped override projection: %s", fact.Model, name, encoded)
			}
		}
	}
}

func catalogOverridePrice(value float64) *float64 { return &value }
