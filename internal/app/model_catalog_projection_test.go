package app

import (
	"encoding/json"
	"testing"
	"time"

	"github.com/yzgolden86/PivotFlow/internal/model"
	"github.com/yzgolden86/PivotFlow/internal/util"
)

func TestProjectModelCatalogKeepsUnmappedVariantsSeparate(t *testing.T) {
	facts := ProjectModelCatalog(ModelCatalogProjectionInput{
		Now: time.Date(2026, 12, 12, 0, 0, 0, 0, time.UTC),
		Official: []util.ModelCatalogEntry{
			{ID: "gpt-5", Provider: "openai", Pricing: util.ModelPricing{InputPrice: 1, OutputPrice: 2}},
			{ID: "gpt-5-mini", Provider: "openai", Pricing: util.ModelPricing{InputPrice: 0.2, OutputPrice: 0.8}},
		},
	})

	if len(facts) != 2 {
		t.Fatalf("facts=%d, want 2: %#v", len(facts), facts)
	}
	if facts[0].CanonicalModel == facts[1].CanonicalModel {
		t.Fatalf("unmapped variants were merged: %#v", facts)
	}
}

func TestProjectModelCatalogUnknownPriceDoesNotSerializeAsZero(t *testing.T) {
	facts := ProjectModelCatalog(ModelCatalogProjectionInput{Observed: []ModelCatalogObservedSource{{Model: "unpriced"}}})
	encoded, err := json.Marshal(facts[0].Pricing)
	if err != nil {
		t.Fatal(err)
	}
	var fields map[string]any
	_ = json.Unmarshal(encoded, &fields)
	for _, name := range []string{"input_price", "output_price", "cache_read_price", "cache_write_price", "per_call_price"} {
		if fields[name] != nil {
			t.Errorf("unknown %s serialized as %v", name, fields[name])
		}
	}
}

func TestProjectModelCatalogMapsAliasMemberWithoutSharingOfficialFacts(t *testing.T) {
	facts := ProjectModelCatalog(ModelCatalogProjectionInput{
		Official: []util.ModelCatalogEntry{{ID: "base", Provider: "openai", Pricing: util.ModelPricing{InputPrice: 1}}},
		Observed: []ModelCatalogObservedSource{{Model: "vendor/base"}},
		Aliases:  []model.ModelAliasGroup{{Canonical: "base", Aliases: []string{"vendor/base"}, Enabled: true}},
	})
	if len(facts) != 2 || facts[1].CanonicalModel != "base" || facts[1].Pricing.Status != model.CatalogFieldUnknown {
		t.Fatalf("alias relation must not copy prices: %+v", facts)
	}
}

func TestProjectModelCatalogMarksMissingPriceUnknown(t *testing.T) {
	facts := ProjectModelCatalog(ModelCatalogProjectionInput{
		Now:      time.Date(2026, 12, 12, 0, 0, 0, 0, time.UTC),
		Observed: []ModelCatalogObservedSource{{Model: "local-only", Provider: "custom", ObservedAt: time.Unix(10, 0).UTC()}},
		Official: nil,
		Aliases:  []model.ModelAliasGroup{{Canonical: "local-only", Enabled: true}},
	})

	if len(facts) != 1 {
		t.Fatalf("facts=%d, want 1: %#v", len(facts), facts)
	}
	if facts[0].Pricing.Status != model.CatalogFieldUnknown {
		t.Fatalf("pricing status=%q, want unknown: %#v", facts[0].Pricing.Status, facts[0])
	}
	if facts[0].Pricing.InputPrice != nil || facts[0].Pricing.OutputPrice != nil {
		t.Fatalf("unknown price became an estimate: %#v", facts[0].Pricing)
	}
}

func TestProjectModelCatalogMarksProviderConflictAndStalePrice(t *testing.T) {
	facts := ProjectModelCatalog(ModelCatalogProjectionInput{
		Now: time.Date(2026, 12, 12, 0, 0, 0, 0, time.UTC),
		Official: []util.ModelCatalogEntry{{
			ID: "gpt-5", Provider: "openai", LastUpdated: "2026-10-01",
			Pricing: util.ModelPricing{InputPrice: 1, OutputPrice: 2},
		}},
		Observed: []ModelCatalogObservedSource{{Model: "gpt-5", Provider: "anthropic", ObservedAt: time.Unix(20, 0).UTC()}},
	})

	if len(facts) != 1 {
		t.Fatalf("facts=%d, want 1: %#v", len(facts), facts)
	}
	if facts[0].Provider.Status != model.CatalogFieldConflict {
		t.Fatalf("provider status=%q, want conflict: %#v", facts[0].Provider.Status, facts[0])
	}
	if facts[0].Pricing.Status != model.CatalogFieldStale {
		t.Fatalf("pricing status=%q, want stale: %#v", facts[0].Pricing.Status, facts[0].Pricing)
	}
}

func TestProjectModelCatalogUsesExplicitAliasOnly(t *testing.T) {
	facts := ProjectModelCatalog(ModelCatalogProjectionInput{
		Now: time.Date(2026, 12, 12, 0, 0, 0, 0, time.UTC),
		Official: []util.ModelCatalogEntry{
			{ID: "gpt-5", Provider: "openai", Pricing: util.ModelPricing{InputPrice: 1, OutputPrice: 2}},
			{ID: "gpt-5-mini", Provider: "openai", Pricing: util.ModelPricing{InputPrice: 0.2, OutputPrice: 0.8}},
		},
		Aliases: []model.ModelAliasGroup{{Canonical: "gpt-5", Aliases: []string{"vendor/gpt-5"}, Enabled: true}},
	})

	if len(facts) != 2 {
		t.Fatalf("facts=%d, want 2: %#v", len(facts), facts)
	}
	for _, fact := range facts {
		if fact.Model == "gpt-5" && fact.CanonicalModel != "gpt-5" {
			t.Fatalf("explicit alias changed canonical unexpectedly: %#v", fact)
		}
		if fact.Model == "gpt-5-mini" && fact.CanonicalModel == "gpt-5" {
			t.Fatalf("unmapped variant merged into explicit group: %#v", fact)
		}
	}
}

func TestProjectModelCatalogExposesStaticSourceAndStaleMetadata(t *testing.T) {
	now := time.Date(2026, 12, 12, 0, 0, 0, 0, time.UTC)
	supported, unsupported, contextTokens := true, false, 128000
	facts := ProjectModelCatalog(ModelCatalogProjectionInput{
		Now: now, FetchedAt: now.Add(-31 * 24 * time.Hour),
		Official: []util.ModelCatalogEntry{{ID: "gpt-5.4", Provider: "openai", Tools: &supported, Reasoning: &unsupported, ContextTokens: &contextTokens}},
	})
	fact := facts[0]
	if !catalogHasSource(fact, "cliproxy_static") || fact.Capabilities.TranslationThinking.Status != model.CatalogFieldKnown {
		t.Fatalf("static capability cannot be found through its source: %+v", fact)
	}
	if fact.Provider.Status != model.CatalogFieldStale || fact.Capabilities.Tools.Status != model.CatalogFieldStale || fact.Capabilities.Reasoning.Status != model.CatalogFieldStale || fact.Capabilities.ContextTokens.Status != model.CatalogFieldStale {
		t.Fatalf("expired metadata advertised as current: %+v", fact)
	}
	if !fact.Capabilities.Tools.Value || fact.Capabilities.Reasoning.Value || fact.Capabilities.ContextTokens.Value != 128000 || !fact.Capabilities.Tools.Evidence[0].Stale {
		t.Fatalf("stale facts or evidence lost: %+v", fact)
	}
	if catalogHasCapability(fact, "tools") {
		t.Fatal("stale capability matched the current-support filter")
	}
}

func TestProjectModelCatalogConfiguredProviderKeepsEvidence(t *testing.T) {
	observedAt := time.Unix(200, 0).UTC()
	facts := ProjectModelCatalog(ModelCatalogProjectionInput{Observed: []ModelCatalogObservedSource{{Model: "private-model", Provider: "custom", ObservedAt: observedAt}}})
	if len(facts[0].Provider.Evidence) != 1 || facts[0].Provider.Evidence[0].Source != "channel_configuration" || !facts[0].Provider.Evidence[0].ObservedAt.Equal(observedAt) {
		t.Fatalf("configured provider lost provenance: %+v", facts[0].Provider)
	}
}

func TestProjectModelCatalogStaticEvidenceDoesNotRequireOfficialMetadata(t *testing.T) {
	facts := ProjectModelCatalog(ModelCatalogProjectionInput{Observed: []ModelCatalogObservedSource{{Model: "gpt-5.4"}, {Model: "gpt-5.4-unmapped"}}})
	if len(facts) != 2 || facts[0].Capabilities.TranslationThinking.Status != model.CatalogFieldKnown || !catalogHasSource(facts[0], "cliproxy_static") {
		t.Fatalf("local static evidence disappeared with remote metadata: %+v", facts)
	}
	if facts[0].Pricing.Status != model.CatalogFieldUnknown || facts[0].Provider.Status != model.CatalogFieldUnknown || facts[0].Capabilities.Reasoning.Status != model.CatalogFieldUnknown || facts[1].Capabilities.TranslationThinking.Status != model.CatalogFieldUnknown {
		t.Fatalf("static source inferred unrelated facts or variant capabilities: %+v", facts)
	}
}
