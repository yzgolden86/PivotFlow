package model

import (
	"fmt"
	"math"
	"strings"
	"time"
	"unicode"
)

const (
	ModelCatalogOverridesSettingKey = "model_catalog_overrides"
	CatalogOverrideDocumentVersion  = 1
	CatalogOverrideMaxRecords       = 512
	CatalogOverrideMaxHistory       = 10
	CatalogOverrideMaxTiers         = 20
)

// CatalogOverrideField is an explicit replacement for one catalog field.
// A nil pointer in CatalogOverrideFields means inherit the projected sources.
type CatalogOverrideField[T any] struct {
	Status CatalogFieldStatus `json:"status"`
	Value  T                  `json:"value"`
}

type CatalogOverridePriceTier struct {
	MaxInputTokens int      `json:"max_input_tokens"`
	InputPrice     float64  `json:"input_price"`
	OutputPrice    float64  `json:"output_price"`
	CacheReadPrice *float64 `json:"cache_read_price,omitempty"`
}

type CatalogOverridePricing struct {
	Status          CatalogFieldStatus         `json:"status"`
	Kind            string                     `json:"kind"`
	Currency        string                     `json:"currency,omitempty"`
	InputPrice      *float64                   `json:"input_price,omitempty"`
	OutputPrice     *float64                   `json:"output_price,omitempty"`
	CacheReadPrice  *float64                   `json:"cache_read_price,omitempty"`
	CacheWritePrice *float64                   `json:"cache_write_price,omitempty"`
	PerCallPrice    *float64                   `json:"per_call_price,omitempty"`
	Tiers           []CatalogOverridePriceTier `json:"tiers,omitempty"`
}

type CatalogOverrideFields struct {
	Provider         *CatalogOverrideField[string]   `json:"provider,omitempty"`
	InputModalities  *CatalogOverrideField[[]string] `json:"input_modalities,omitempty"`
	OutputModalities *CatalogOverrideField[[]string] `json:"output_modalities,omitempty"`
	ContextTokens    *CatalogOverrideField[int]      `json:"context_tokens,omitempty"`
	MaxOutputTokens  *CatalogOverrideField[int]      `json:"max_output_tokens,omitempty"`
	Tools            *CatalogOverrideField[bool]     `json:"tools,omitempty"`
	StructuredOutput *CatalogOverrideField[bool]     `json:"structured_output,omitempty"`
	Reasoning        *CatalogOverrideField[bool]     `json:"reasoning,omitempty"`
	Pricing          *CatalogOverridePricing         `json:"pricing,omitempty"`
}

type CatalogOverrideHistory struct {
	Revision  uint64                `json:"revision"`
	UpdatedAt time.Time             `json:"updated_at"`
	Note      string                `json:"note,omitempty"`
	Previous  CatalogOverrideFields `json:"previous"`
}

type CatalogOverrideRecord struct {
	Model     string                   `json:"model"`
	Revision  uint64                   `json:"revision"`
	Fields    CatalogOverrideFields    `json:"fields"`
	UpdatedAt time.Time                `json:"updated_at,omitzero"`
	Note      string                   `json:"note,omitempty"`
	History   []CatalogOverrideHistory `json:"history"`
}

type CatalogOverrideSummary struct {
	Revision  uint64    `json:"revision"`
	Fields    []string  `json:"fields,omitempty"`
	UpdatedAt time.Time `json:"updated_at,omitzero"`
}

type CatalogOverrideDocument struct {
	Version int                              `json:"version"`
	Records map[string]CatalogOverrideRecord `json:"records"`
}

var allowedCatalogOverrideModalities = map[string]bool{
	"text": true, "image": true, "audio": true, "video": true, "pdf": true,
}

func (f CatalogOverrideFields) Validate() error {
	if f.Provider != nil {
		if err := validateCatalogOverrideField(f.Provider, "provider"); err != nil {
			return err
		}
		if f.Provider.Status != CatalogFieldKnown && f.Provider.Status != CatalogFieldUnknown {
			return fmt.Errorf("provider must be known or unknown")
		}
		if f.Provider.Status != CatalogFieldUnknown && (strings.TrimSpace(f.Provider.Value) == "" || len(f.Provider.Value) > 128) {
			return fmt.Errorf("provider value is required")
		}
		if f.Provider.Status == CatalogFieldUnknown && f.Provider.Value != "" {
			return fmt.Errorf("unknown provider value must be empty")
		}
		for _, runeValue := range f.Provider.Value {
			if unicode.IsControl(runeValue) {
				return fmt.Errorf("provider contains control character")
			}
		}
	}
	for name, field := range map[string]*CatalogOverrideField[[]string]{"input_modalities": f.InputModalities, "output_modalities": f.OutputModalities} {
		if field == nil {
			continue
		}
		if err := validateCatalogOverrideField(field, name); err != nil {
			return err
		}
		if field.Status == CatalogFieldKnown {
			if len(field.Value) == 0 {
				return fmt.Errorf("%s must not be empty", name)
			}
			seen := make(map[string]bool, len(field.Value))
			for _, modality := range field.Value {
				if !allowedCatalogOverrideModalities[modality] || seen[modality] {
					return fmt.Errorf("invalid %s value", name)
				}
				seen[modality] = true
			}
		}
		if field.Status != CatalogFieldKnown && len(field.Value) != 0 {
			return fmt.Errorf("unsupported %s value must be empty", name)
		}
	}
	for name, field := range map[string]*CatalogOverrideField[int]{"context_tokens": f.ContextTokens, "max_output_tokens": f.MaxOutputTokens} {
		if field == nil {
			continue
		}
		if err := validateCatalogOverrideField(field, name); err != nil {
			return err
		}
		if field.Status == CatalogFieldKnown && (field.Value <= 0 || int64(field.Value) > 1<<53-1) {
			return fmt.Errorf("invalid %s value", name)
		}
		if field.Status != CatalogFieldKnown && field.Value != 0 {
			return fmt.Errorf("unknown %s value must be zero", name)
		}
	}
	for name, field := range map[string]*CatalogOverrideField[bool]{"tools": f.Tools, "structured_output": f.StructuredOutput, "reasoning": f.Reasoning} {
		if field == nil {
			continue
		}
		if err := validateCatalogOverrideField(field, name); err != nil {
			return err
		}
		if field.Status == CatalogFieldUnsupported && field.Value {
			return fmt.Errorf("%s unsupported value must be false", name)
		}
		if field.Status == CatalogFieldKnown && !field.Value {
			return fmt.Errorf("%s known value must be true", name)
		}
		if field.Status == CatalogFieldUnknown && field.Value {
			return fmt.Errorf("unknown %s value must be false", name)
		}
	}
	if f.Pricing != nil {
		if err := f.Pricing.Validate(); err != nil {
			return err
		}
	}
	return nil
}

func validateCatalogOverrideField[T any](field *CatalogOverrideField[T], name string) error {
	if field == nil {
		return nil
	}
	switch field.Status {
	case CatalogFieldKnown, CatalogFieldUnknown, CatalogFieldUnsupported:
		return nil
	default:
		return fmt.Errorf("%s has invalid override status", name)
	}
}

func (p CatalogOverridePricing) Validate() error {
	switch p.Status {
	case CatalogFieldUnknown:
		if p.Kind != "" && p.Kind != "unknown" {
			return fmt.Errorf("unknown pricing must have unknown kind")
		}
		if p.Currency != "" || p.InputPrice != nil || p.OutputPrice != nil || p.CacheReadPrice != nil || p.CacheWritePrice != nil || p.PerCallPrice != nil || len(p.Tiers) > 0 {
			return fmt.Errorf("unknown pricing must not contain price values")
		}
		return nil
	case CatalogFieldKnown:
		if p.Kind != "token" && p.Kind != "call" && p.Kind != "mixed" {
			return fmt.Errorf("invalid pricing kind")
		}
		if p.Currency != "USD" {
			return fmt.Errorf("pricing currency must be USD")
		}
	default:
		return fmt.Errorf("pricing has invalid override status")
	}
	for name, value := range map[string]*float64{"input_price": p.InputPrice, "output_price": p.OutputPrice, "cache_read_price": p.CacheReadPrice, "cache_write_price": p.CacheWritePrice, "per_call_price": p.PerCallPrice} {
		if value != nil && (math.IsNaN(*value) || math.IsInf(*value, 0) || *value < 0) {
			return fmt.Errorf("invalid %s", name)
		}
	}
	if p.Kind == "token" || p.Kind == "mixed" {
		if p.InputPrice == nil || p.OutputPrice == nil {
			return fmt.Errorf("token pricing requires input and output prices")
		}
	}
	if p.Kind == "call" || p.Kind == "mixed" {
		if p.PerCallPrice == nil {
			return fmt.Errorf("call pricing requires per-call price")
		}
	}
	if p.Kind == "call" && (p.InputPrice != nil || p.OutputPrice != nil || p.CacheReadPrice != nil || p.CacheWritePrice != nil || len(p.Tiers) > 0) {
		return fmt.Errorf("call pricing must not contain token prices")
	}
	if p.Kind == "token" && p.PerCallPrice != nil {
		return fmt.Errorf("token pricing must not contain a per-call price")
	}
	if len(p.Tiers) > CatalogOverrideMaxTiers {
		return fmt.Errorf("too many pricing tiers")
	}
	previous := 0
	for index, tier := range p.Tiers {
		if tier.MaxInputTokens <= previous || tier.MaxInputTokens <= 0 || int64(tier.MaxInputTokens) > 1<<53-1 || math.IsNaN(tier.InputPrice) || math.IsInf(tier.InputPrice, 0) || tier.InputPrice < 0 || math.IsNaN(tier.OutputPrice) || math.IsInf(tier.OutputPrice, 0) || tier.OutputPrice < 0 {
			return fmt.Errorf("invalid pricing tier %d", index)
		}
		if tier.CacheReadPrice != nil && (math.IsNaN(*tier.CacheReadPrice) || math.IsInf(*tier.CacheReadPrice, 0) || *tier.CacheReadPrice < 0) {
			return fmt.Errorf("invalid pricing tier cache price")
		}
		previous = tier.MaxInputTokens
	}
	return nil
}

func (r CatalogOverrideRecord) Validate() error {
	if strings.TrimSpace(r.Model) != r.Model || r.Model == "" || len(r.Model) > 512 || strings.ContainsAny(r.Model, "*?\r\n\t") {
		return fmt.Errorf("invalid exact model")
	}
	for _, runeValue := range r.Model {
		if unicode.IsControl(runeValue) {
			return fmt.Errorf("model contains control character")
		}
	}
	if len(r.Note) > 1024 {
		return fmt.Errorf("invalid override note")
	}
	for _, runeValue := range r.Note {
		if unicode.IsControl(runeValue) {
			return fmt.Errorf("override note contains control character")
		}
	}
	return r.Fields.Validate()
}

func (h CatalogOverrideHistory) Validate() error {
	if len(h.Note) > 1024 {
		return fmt.Errorf("invalid override history note")
	}
	for _, runeValue := range h.Note {
		if unicode.IsControl(runeValue) {
			return fmt.Errorf("override history note contains control character")
		}
	}
	return h.Previous.Validate()
}

func (r CatalogOverrideRecord) Clone() CatalogOverrideRecord {
	clone := r
	clone.Fields = cloneCatalogOverrideFields(r.Fields)
	clone.History = append([]CatalogOverrideHistory{}, r.History...)
	for index := range clone.History {
		clone.History[index].Previous = cloneCatalogOverrideFields(clone.History[index].Previous)
	}
	return clone
}

func cloneCatalogOverrideFields(fields CatalogOverrideFields) CatalogOverrideFields {
	clone := fields
	if fields.Provider != nil {
		value := *fields.Provider
		clone.Provider = &value
	}
	if fields.InputModalities != nil {
		value := *fields.InputModalities
		value.Value = append([]string{}, value.Value...)
		clone.InputModalities = &value
	}
	if fields.OutputModalities != nil {
		value := *fields.OutputModalities
		value.Value = append([]string{}, value.Value...)
		clone.OutputModalities = &value
	}
	if fields.ContextTokens != nil {
		value := *fields.ContextTokens
		clone.ContextTokens = &value
	}
	if fields.MaxOutputTokens != nil {
		value := *fields.MaxOutputTokens
		clone.MaxOutputTokens = &value
	}
	if fields.Tools != nil {
		value := *fields.Tools
		clone.Tools = &value
	}
	if fields.StructuredOutput != nil {
		value := *fields.StructuredOutput
		clone.StructuredOutput = &value
	}
	if fields.Reasoning != nil {
		value := *fields.Reasoning
		clone.Reasoning = &value
	}
	if fields.Pricing != nil {
		value := *fields.Pricing
		value.InputPrice = copyCatalogNumber(value.InputPrice)
		value.OutputPrice = copyCatalogNumber(value.OutputPrice)
		value.CacheReadPrice = copyCatalogNumber(value.CacheReadPrice)
		value.CacheWritePrice = copyCatalogNumber(value.CacheWritePrice)
		value.PerCallPrice = copyCatalogNumber(value.PerCallPrice)
		value.Tiers = append([]CatalogOverridePriceTier(nil), value.Tiers...)
		for index := range value.Tiers {
			if value.Tiers[index].CacheReadPrice != nil {
				cacheReadPrice := *value.Tiers[index].CacheReadPrice
				value.Tiers[index].CacheReadPrice = &cacheReadPrice
			}
		}
		clone.Pricing = &value
	}
	return clone
}
