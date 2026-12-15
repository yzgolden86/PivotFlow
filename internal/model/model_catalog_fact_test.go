package model_test

import (
	"encoding/json"
	"strings"
	"testing"
	"time"

	"github.com/yzgolden86/PivotFlow/internal/model"
)

func TestCloneModelCatalogFactsDeepCopiesNestedEvidence(t *testing.T) {
	facts := []model.ModelCatalogFact{{
		Model:          "gpt-5",
		CanonicalModel: "gpt-5",
		Aliases:        []string{"vendor/gpt-5"},
		Provider: model.CatalogField[string]{
			Value:  "openai",
			Status: model.CatalogFieldKnown,
			Evidence: []model.CatalogEvidence{{
				Source:     "models.dev",
				ObservedAt: time.Unix(100, 0).UTC(),
			}},
		},
		Capabilities: model.ModelCapabilities{
			Reasoning: model.CatalogField[bool]{Value: true, Status: model.CatalogFieldKnown},
		},
		Pricing: model.ModelPricingFacts{
			Status:   model.CatalogFieldKnown,
			Sources:  []model.CatalogEvidence{{Source: "models.dev"}},
			Currency: "USD",
		},
	}}

	cloned := model.CloneModelCatalogFacts(facts)
	cloned[0].Aliases[0] = "mutated"
	cloned[0].Provider.Evidence[0].Source = "mutated"
	cloned[0].Pricing.Sources[0].Source = "mutated"

	if facts[0].Aliases[0] != "vendor/gpt-5" {
		t.Fatalf("alias mutation leaked into source: %#v", facts[0].Aliases)
	}
	if facts[0].Provider.Evidence[0].Source != "models.dev" {
		t.Fatalf("provider evidence mutation leaked: %#v", facts[0].Provider.Evidence)
	}
	if facts[0].Pricing.Sources[0].Source != "models.dev" {
		t.Fatalf("pricing evidence mutation leaked: %#v", facts[0].Pricing.Sources)
	}
}

func TestCloneModelCatalogFactsPreservesEmptyModalityArrays(t *testing.T) {
	for _, status := range []model.CatalogFieldStatus{model.CatalogFieldUnknown, model.CatalogFieldUnsupported} {
		facts := []model.ModelCatalogFact{{
			Model:          "empty-modality",
			CanonicalModel: "empty-modality",
			Capabilities: model.ModelCapabilities{
				InputModalities:  model.CatalogField[[]string]{Value: []string{}, Status: status},
				OutputModalities: model.CatalogField[[]string]{Value: []string{}, Status: status},
			},
		}}

		cloned := model.CloneModelCatalogFacts(facts)
		for name, field := range map[string]model.CatalogField[[]string]{
			"input":  cloned[0].Capabilities.InputModalities,
			"output": cloned[0].Capabilities.OutputModalities,
		} {
			if field.Value == nil {
				t.Fatalf("%s %s empty modality became nil", status, name)
			}
			encoded, err := json.Marshal(field)
			if err != nil {
				t.Fatal(err)
			}
			if strings.Contains(string(encoded), `"value":null`) {
				t.Fatalf("%s %s null escaped clone: %s", status, name, encoded)
			}
		}
	}

	legacy := model.CloneModelCatalogFacts([]model.ModelCatalogFact{{Model: "legacy", CanonicalModel: "legacy"}})
	if legacy[0].Capabilities.InputModalities.Value != nil || legacy[0].Capabilities.OutputModalities.Value != nil {
		t.Fatal("legacy nil modalities must remain nil")
	}
}
