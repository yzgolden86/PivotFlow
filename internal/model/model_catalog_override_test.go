package model

import (
	"encoding/json"
	"strings"
	"testing"
)

func TestCatalogOverrideCloneNormalizesEmptyModalitiesIncludingLegacyHistory(t *testing.T) {
	for _, status := range []CatalogFieldStatus{CatalogFieldUnknown, CatalogFieldUnsupported} {
		for _, value := range [][]string{nil, {}} {
			fields := CatalogOverrideFields{
				InputModalities:  &CatalogOverrideField[[]string]{Status: status, Value: value},
				OutputModalities: &CatalogOverrideField[[]string]{Status: status, Value: value},
			}
			record := CatalogOverrideRecord{Model: "empty-modality", Fields: fields}
			for index := range CatalogOverrideMaxHistory {
				record.History = append(record.History, CatalogOverrideHistory{Revision: uint64(index + 1), Previous: fields})
			}
			cloned := record.Clone()
			for _, actual := range append([]CatalogOverrideFields{cloned.Fields}, func() []CatalogOverrideFields {
				previous := make([]CatalogOverrideFields, 0, len(cloned.History))
				for _, entry := range cloned.History {
					previous = append(previous, entry.Previous)
				}
				return previous
			}()...) {
				if actual.InputModalities.Value == nil || actual.OutputModalities.Value == nil {
					t.Fatalf("%s empty modalities became nil in current record or history", status)
				}
				if err := actual.Validate(); err != nil {
					t.Fatal(err)
				}
			}
			payload, err := json.Marshal(cloned)
			if err != nil {
				t.Fatal(err)
			}
			if strings.Contains(string(payload), `"value":null`) {
				t.Fatalf("null escaped clone: %s", payload)
			}
		}
	}
}

func TestCatalogOverrideFieldsValidatePreservesInheritanceAndExplicitUnknown(t *testing.T) {
	known := CatalogOverrideField[bool]{Status: CatalogFieldKnown, Value: true}
	unknown := CatalogOverrideField[bool]{Status: CatalogFieldUnknown}
	fields := CatalogOverrideFields{
		Tools:            &known,
		StructuredOutput: &unknown,
	}
	if err := fields.Validate(); err != nil {
		t.Fatalf("valid inherited/explicit fields rejected: %v", err)
	}
	if fields.Reasoning != nil || fields.Tools == nil || fields.StructuredOutput == nil {
		t.Fatal("validation changed field presence")
	}
	unknownTrue := CatalogOverrideField[bool]{Status: CatalogFieldUnknown, Value: true}
	invalidUnknown := CatalogOverrideFields{Tools: &unknownTrue}
	if err := invalidUnknown.Validate(); err == nil {
		t.Fatal("unknown capability must not smuggle a support value")
	}

	invalid := fields
	unsupported := CatalogOverrideField[bool]{Status: CatalogFieldUnsupported, Value: true}
	invalid.Reasoning = &unsupported
	if err := invalid.Validate(); err == nil {
		t.Fatal("unsupported=true should be rejected")
	}
}

func TestCatalogOverridePricingValidateRejectsIncompleteAndUnboundedValues(t *testing.T) {
	valid := CatalogOverridePricing{
		Status:         CatalogFieldKnown,
		Kind:           "token",
		Currency:       "USD",
		InputPrice:     float64Ptr(0),
		OutputPrice:    float64Ptr(0.0000001),
		CacheReadPrice: nil,
		Tiers:          []CatalogOverridePriceTier{{MaxInputTokens: 1000, InputPrice: 0, OutputPrice: 1}},
	}
	if err := valid.Validate(); err != nil {
		t.Fatalf("valid zero/tiny pricing rejected: %v", err)
	}
	invalid := valid
	invalid.InputPrice = nil
	if err := invalid.Validate(); err == nil {
		t.Fatal("known token pricing without input price should be rejected")
	}
	invalid = valid
	invalid.Tiers = make([]CatalogOverridePriceTier, 21)
	if err := invalid.Validate(); err == nil {
		t.Fatal("more than twenty tiers should be rejected")
	}
}

func TestCatalogOverrideRecordValidateRequiresExactModelIdentityAndBoundedNote(t *testing.T) {
	record := CatalogOverrideRecord{Model: "gpt-5.4", Revision: 3, Note: "manual check"}
	if err := record.Validate(); err != nil {
		t.Fatalf("valid record rejected: %v", err)
	}
	for _, name := range []string{"", " gpt-5.4 ", "gpt*", "gpt?", strings.Repeat("x", 513)} {
		record.Model = name
		if err := record.Validate(); err == nil {
			t.Fatalf("invalid exact model %q accepted", name)
		}
	}
}

func TestCloneCatalogOverrideRecordDeepCopiesNestedPricesAndHistory(t *testing.T) {
	cacheRead := 0.25
	input := 0.5
	fields := CatalogOverrideFields{Pricing: &CatalogOverridePricing{
		Status: CatalogFieldKnown, Kind: "token", Currency: "USD", InputPrice: &input,
		Tiers: []CatalogOverridePriceTier{{MaxInputTokens: 1024, InputPrice: 1, OutputPrice: 2, CacheReadPrice: &cacheRead}},
	}}
	record := CatalogOverrideRecord{Model: "clone-model", Fields: fields, History: []CatalogOverrideHistory{{Previous: fields}}}
	cloned := record.Clone()
	*cloned.Fields.Pricing.InputPrice = 8
	*cloned.Fields.Pricing.Tiers[0].CacheReadPrice = 9
	*cloned.History[0].Previous.Pricing.InputPrice = 10
	if input != 0.5 || cacheRead != 0.25 || *record.History[0].Previous.Pricing.InputPrice != 0.5 {
		t.Fatalf("clone mutated original record: %+v", record)
	}
	if cloned.History == nil {
		t.Fatal("empty override history must serialize as an array")
	}
}

func float64Ptr(value float64) *float64 { return &value }
