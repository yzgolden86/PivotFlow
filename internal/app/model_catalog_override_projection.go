package app

import (
	"time"

	"github.com/yzgolden86/PivotFlow/internal/model"
)

func ApplyModelCatalogOverrides(facts []model.ModelCatalogFact, overrides map[string]model.CatalogOverrideRecord, now time.Time) []model.ModelCatalogFact {
	projected := model.CloneModelCatalogFacts(facts)
	if now.IsZero() {
		now = time.Now().UTC()
	}
	known := make(map[string]bool, len(projected))
	for index := range projected {
		fact := &projected[index]
		known[fact.Model] = true
		record, exists := overrides[fact.Model]
		if !exists || !catalogOverrideHasFields(record.Fields) {
			continue
		}
		applyCatalogOverride(fact, record, now)
	}
	for name, record := range overrides {
		if known[name] || !catalogOverrideHasFields(record.Fields) {
			continue
		}
		projected = append(projected, model.ModelCatalogFact{
			Model: name, CanonicalModel: name,
			Sources:  []model.CatalogEvidence{},
			Provider: model.CatalogField[string]{Status: model.CatalogFieldUnknown, Value: ""},
			Capabilities: model.ModelCapabilities{
				InputModalities:     model.CatalogField[[]string]{Status: model.CatalogFieldUnknown, Value: []string{}},
				OutputModalities:    model.CatalogField[[]string]{Status: model.CatalogFieldUnknown, Value: []string{}},
				ContextTokens:       model.CatalogField[int]{Status: model.CatalogFieldUnknown},
				MaxOutputTokens:     model.CatalogField[int]{Status: model.CatalogFieldUnknown},
				Tools:               model.CatalogField[bool]{Status: model.CatalogFieldUnknown},
				StructuredOutput:    model.CatalogField[bool]{Status: model.CatalogFieldUnknown},
				Reasoning:           model.CatalogField[bool]{Status: model.CatalogFieldUnknown},
				TranslationThinking: model.CatalogField[bool]{Status: model.CatalogFieldUnknown},
			},
			Pricing: model.ModelPricingFacts{Status: model.CatalogFieldUnknown, Kind: "unknown", Tiers: []model.CatalogPriceTier{}},
		})
		index := len(projected) - 1
		fact := &projected[index]
		applyCatalogOverride(fact, record, now)
	}
	return projected
}

func applyCatalogOverride(fact *model.ModelCatalogFact, record model.CatalogOverrideRecord, now time.Time) {
	fields := record.Fields
	stale := record.UpdatedAt.IsZero() || now.Sub(record.UpdatedAt) > 30*24*time.Hour || record.UpdatedAt.After(now.Add(5*time.Minute))
	if fields.Provider != nil {
		fact.Provider = model.CatalogField[string]{Value: fields.Provider.Value, Status: catalogOverrideStatus(fields.Provider.Status, stale), Evidence: appendCatalogEvidence(fact.Provider.Evidence, record, fields.Provider.Status == model.CatalogFieldUnknown, stale)}
	}
	if fields.InputModalities != nil {
		value := append([]string{}, fields.InputModalities.Value...)
		fact.Capabilities.InputModalities = model.CatalogField[[]string]{Value: value, Status: catalogOverrideStatus(fields.InputModalities.Status, stale), Evidence: appendCatalogEvidence(fact.Capabilities.InputModalities.Evidence, record, fields.InputModalities.Status == model.CatalogFieldUnknown, stale)}
	}
	if fields.OutputModalities != nil {
		value := append([]string{}, fields.OutputModalities.Value...)
		fact.Capabilities.OutputModalities = model.CatalogField[[]string]{Value: value, Status: catalogOverrideStatus(fields.OutputModalities.Status, stale), Evidence: appendCatalogEvidence(fact.Capabilities.OutputModalities.Evidence, record, fields.OutputModalities.Status == model.CatalogFieldUnknown, stale)}
	}
	if fields.ContextTokens != nil {
		fact.Capabilities.ContextTokens = model.CatalogField[int]{Value: fields.ContextTokens.Value, Status: catalogOverrideStatus(fields.ContextTokens.Status, stale), Evidence: appendCatalogEvidence(fact.Capabilities.ContextTokens.Evidence, record, fields.ContextTokens.Status == model.CatalogFieldUnknown, stale)}
	}
	if fields.MaxOutputTokens != nil {
		fact.Capabilities.MaxOutputTokens = model.CatalogField[int]{Value: fields.MaxOutputTokens.Value, Status: catalogOverrideStatus(fields.MaxOutputTokens.Status, stale), Evidence: appendCatalogEvidence(fact.Capabilities.MaxOutputTokens.Evidence, record, fields.MaxOutputTokens.Status == model.CatalogFieldUnknown, stale)}
	}
	if fields.Tools != nil {
		fact.Capabilities.Tools = model.CatalogField[bool]{Value: fields.Tools.Value, Status: catalogOverrideStatus(fields.Tools.Status, stale), Evidence: appendCatalogEvidence(fact.Capabilities.Tools.Evidence, record, fields.Tools.Status == model.CatalogFieldUnknown, stale)}
	}
	if fields.StructuredOutput != nil {
		fact.Capabilities.StructuredOutput = model.CatalogField[bool]{Value: fields.StructuredOutput.Value, Status: catalogOverrideStatus(fields.StructuredOutput.Status, stale), Evidence: appendCatalogEvidence(fact.Capabilities.StructuredOutput.Evidence, record, fields.StructuredOutput.Status == model.CatalogFieldUnknown, stale)}
	}
	if fields.Reasoning != nil {
		fact.Capabilities.Reasoning = model.CatalogField[bool]{Value: fields.Reasoning.Value, Status: catalogOverrideStatus(fields.Reasoning.Status, stale), Evidence: appendCatalogEvidence(fact.Capabilities.Reasoning.Evidence, record, fields.Reasoning.Status == model.CatalogFieldUnknown, stale)}
	}
	if fields.Pricing != nil {
		fact.Pricing = projectCatalogOverridePricing(*fields.Pricing, fact.Pricing, record, stale)
	}
	fact.Sources = appendCatalogEvidence(fact.Sources, record, false, stale)
	fact.Override = &model.CatalogOverrideSummary{Revision: record.Revision, Fields: catalogOverrideFieldNames(fields), UpdatedAt: record.UpdatedAt}
}

func catalogOverrideHasFields(fields model.CatalogOverrideFields) bool {
	return fields.Provider != nil || fields.InputModalities != nil || fields.OutputModalities != nil || fields.ContextTokens != nil || fields.MaxOutputTokens != nil || fields.Tools != nil || fields.StructuredOutput != nil || fields.Reasoning != nil || fields.Pricing != nil
}

func catalogOverrideFieldNames(fields model.CatalogOverrideFields) []string {
	names := make([]string, 0, 9)
	for _, item := range []struct {
		name string
		set  bool
	}{
		{"provider", fields.Provider != nil}, {"input_modalities", fields.InputModalities != nil}, {"output_modalities", fields.OutputModalities != nil},
		{"context_tokens", fields.ContextTokens != nil}, {"max_output_tokens", fields.MaxOutputTokens != nil}, {"tools", fields.Tools != nil},
		{"structured_output", fields.StructuredOutput != nil}, {"reasoning", fields.Reasoning != nil}, {"pricing", fields.Pricing != nil},
	} {
		if item.set {
			names = append(names, item.name)
		}
	}
	return names
}

func catalogOverrideStatus(status model.CatalogFieldStatus, stale bool) model.CatalogFieldStatus {
	if stale && status != model.CatalogFieldUnknown {
		return model.CatalogFieldStale
	}
	return status
}

func appendCatalogEvidence(existing []model.CatalogEvidence, record model.CatalogOverrideRecord, unknown, stale bool) []model.CatalogEvidence {
	evidence := append([]model.CatalogEvidence(nil), existing...)
	detail := "manual_override"
	if unknown {
		detail = "explicit_unknown"
	}
	evidence = append(evidence, model.CatalogEvidence{Source: "manual_override", ObservedAt: record.UpdatedAt, Stale: stale, Detail: detail})
	return evidence
}

func projectCatalogOverridePricing(override model.CatalogOverridePricing, previous model.ModelPricingFacts, record model.CatalogOverrideRecord, stale bool) model.ModelPricingFacts {
	status := catalogOverrideStatus(override.Status, stale)
	pricing := model.ModelPricingFacts{Status: status, Kind: "unknown", Tiers: []model.CatalogPriceTier{}, Sources: appendCatalogEvidence(previous.Sources, record, override.Status == model.CatalogFieldUnknown, stale), ObservedAt: record.UpdatedAt, Stale: stale && override.Status != model.CatalogFieldUnknown}
	if override.Status != model.CatalogFieldKnown {
		return pricing
	}
	pricing.Currency = override.Currency
	pricing.Kind = override.Kind
	pricing.InputPrice = cloneCatalogOverrideNumber(override.InputPrice)
	pricing.OutputPrice = cloneCatalogOverrideNumber(override.OutputPrice)
	pricing.CacheReadPrice = cloneCatalogOverrideNumber(override.CacheReadPrice)
	pricing.CacheWritePrice = cloneCatalogOverrideNumber(override.CacheWritePrice)
	pricing.PerCallPrice = cloneCatalogOverrideNumber(override.PerCallPrice)
	for _, tier := range override.Tiers {
		pricing.Tiers = append(pricing.Tiers, model.CatalogPriceTier{MaxInputTokens: tier.MaxInputTokens, InputPrice: tier.InputPrice, OutputPrice: tier.OutputPrice, CacheReadPrice: cloneCatalogOverrideNumber(tier.CacheReadPrice)})
	}
	return pricing
}

func cloneCatalogOverrideNumber(value *float64) *float64 {
	if value == nil {
		return nil
	}
	clone := *value
	return &clone
}
