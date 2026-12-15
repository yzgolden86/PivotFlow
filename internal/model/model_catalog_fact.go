package model

import "time"

type CatalogFieldStatus string

const (
	CatalogFieldKnown       CatalogFieldStatus = "known"
	CatalogFieldUnknown     CatalogFieldStatus = "unknown"
	CatalogFieldUnsupported CatalogFieldStatus = "unsupported"
	CatalogFieldStale       CatalogFieldStatus = "stale"
	CatalogFieldConflict    CatalogFieldStatus = "conflict"
)

type CatalogEvidence struct {
	Source     string    `json:"source"`
	ObservedAt time.Time `json:"observed_at,omitzero"`
	Stale      bool      `json:"stale,omitempty"`
	Detail     string    `json:"detail,omitempty"`
}

type CatalogField[T any] struct {
	Value    T                  `json:"value"`
	Status   CatalogFieldStatus `json:"status"`
	Evidence []CatalogEvidence  `json:"evidence,omitempty"`
}

type ModelCapabilities struct {
	InputModalities     CatalogField[[]string] `json:"input_modalities"`
	OutputModalities    CatalogField[[]string] `json:"output_modalities"`
	ContextTokens       CatalogField[int]      `json:"context_tokens"`
	MaxOutputTokens     CatalogField[int]      `json:"max_output_tokens"`
	Tools               CatalogField[bool]     `json:"tools"`
	StructuredOutput    CatalogField[bool]     `json:"structured_output"`
	Reasoning           CatalogField[bool]     `json:"reasoning"`
	TranslationThinking CatalogField[bool]     `json:"translation_thinking"`
}

type ModelPricingFacts struct {
	Status          CatalogFieldStatus `json:"status"`
	Currency        string             `json:"currency,omitempty"`
	InputPrice      *float64           `json:"input_price"`
	OutputPrice     *float64           `json:"output_price"`
	CacheReadPrice  *float64           `json:"cache_read_price"`
	CacheWritePrice *float64           `json:"cache_write_price"`
	PerCallPrice    *float64           `json:"per_call_price"`
	Kind            string             `json:"kind"`
	Tiers           []CatalogPriceTier `json:"tiers"`
	Sources         []CatalogEvidence  `json:"sources,omitempty"`
	ObservedAt      time.Time          `json:"observed_at,omitzero"`
	Stale           bool               `json:"stale,omitempty"`
}

type CatalogPriceTier struct {
	MaxInputTokens int      `json:"max_input_tokens"`
	InputPrice     float64  `json:"input_price"`
	OutputPrice    float64  `json:"output_price"`
	CacheReadPrice *float64 `json:"cache_read_price"`
}

type ModelCatalogFact struct {
	Model              string                  `json:"model"`
	CanonicalModel     string                  `json:"canonical_model"`
	Aliases            []string                `json:"aliases,omitempty"`
	SearchNames        []string                `json:"-"`
	AliasCount         int                     `json:"alias_count"`
	VariantFamily      string                  `json:"variant_family,omitempty"`
	Sources            []CatalogEvidence       `json:"sources"`
	ConfiguredChannels int                     `json:"configured_channels"`
	EnabledChannels    int                     `json:"enabled_channels"`
	Provider           CatalogField[string]    `json:"provider"`
	Capabilities       ModelCapabilities       `json:"capabilities"`
	Pricing            ModelPricingFacts       `json:"pricing"`
	Override           *CatalogOverrideSummary `json:"override,omitempty"`
}

func CloneModelCatalogFacts(facts []ModelCatalogFact) []ModelCatalogFact {
	cloned := make([]ModelCatalogFact, len(facts))
	for index, fact := range facts {
		cloned[index] = cloneModelCatalogFact(fact)
	}
	return cloned
}

func cloneModelCatalogFact(fact ModelCatalogFact) ModelCatalogFact {
	fact.Aliases = append([]string(nil), fact.Aliases...)
	fact.SearchNames = append([]string(nil), fact.SearchNames...)
	fact.Sources = append([]CatalogEvidence(nil), fact.Sources...)
	fact.Provider.Evidence = append([]CatalogEvidence(nil), fact.Provider.Evidence...)
	fact.Pricing.Sources = append([]CatalogEvidence(nil), fact.Pricing.Sources...)
	fact.Pricing.InputPrice = copyCatalogNumber(fact.Pricing.InputPrice)
	fact.Pricing.OutputPrice = copyCatalogNumber(fact.Pricing.OutputPrice)
	fact.Pricing.CacheReadPrice = copyCatalogNumber(fact.Pricing.CacheReadPrice)
	fact.Pricing.CacheWritePrice = copyCatalogNumber(fact.Pricing.CacheWritePrice)
	fact.Pricing.PerCallPrice = copyCatalogNumber(fact.Pricing.PerCallPrice)
	fact.Pricing.Tiers = append([]CatalogPriceTier(nil), fact.Pricing.Tiers...)
	for index := range fact.Pricing.Tiers {
		fact.Pricing.Tiers[index].CacheReadPrice = copyCatalogNumber(fact.Pricing.Tiers[index].CacheReadPrice)
	}
	fact.Capabilities.InputModalities = cloneCatalogFieldSlice(fact.Capabilities.InputModalities)
	fact.Capabilities.OutputModalities = cloneCatalogFieldSlice(fact.Capabilities.OutputModalities)
	fact.Capabilities.ContextTokens.Evidence = append([]CatalogEvidence(nil), fact.Capabilities.ContextTokens.Evidence...)
	fact.Capabilities.MaxOutputTokens.Evidence = append([]CatalogEvidence(nil), fact.Capabilities.MaxOutputTokens.Evidence...)
	fact.Capabilities.Tools.Evidence = append([]CatalogEvidence(nil), fact.Capabilities.Tools.Evidence...)
	fact.Capabilities.StructuredOutput.Evidence = append([]CatalogEvidence(nil), fact.Capabilities.StructuredOutput.Evidence...)
	fact.Capabilities.Reasoning.Evidence = append([]CatalogEvidence(nil), fact.Capabilities.Reasoning.Evidence...)
	fact.Capabilities.TranslationThinking.Evidence = append([]CatalogEvidence(nil), fact.Capabilities.TranslationThinking.Evidence...)
	if fact.Override != nil {
		override := *fact.Override
		override.Fields = append([]string(nil), fact.Override.Fields...)
		fact.Override = &override
	}
	return fact
}

func copyCatalogNumber(value *float64) *float64 {
	if value == nil {
		return nil
	}
	cloned := *value
	return &cloned
}

func cloneCatalogFieldSlice(field CatalogField[[]string]) CatalogField[[]string] {
	if field.Value != nil {
		field.Value = append([]string{}, field.Value...)
	}
	field.Evidence = append([]CatalogEvidence(nil), field.Evidence...)
	return field
}
