package util

import (
	"testing"

	"github.com/tidwall/gjson"
)

func TestL02SchemaNameMapClassification(t *testing.T) {
	for _, item := range []struct {
		path string
		want bool
	}{
		{"", false},
		{"properties", true},
		{"properties.properties", false},
		{"properties.properties.properties", true},
		{"properties.records.items.properties", true},
		{"properties.records.items", false},
		{"schema.properties", true},
		{"request.tools.0.functionDeclarations.0.parameters", false},
		{"request.tools.0.functionDeclarations.0.parameters.properties", true},
		{"request.tools.0.functionDeclarations.0.parameters.properties.properties", false},
		{"$defs", true},
		{"$defs.properties", false},
		{"properties.$defs", false},
		{"definitions", true},
		{"dependentSchemas", true},
		{"patternProperties", true},
		{"properties.a.patternProperties", true},
		{"properties.patternProperties", false},
		{`properties.record\.properties`, false},
		{`properties.record\.properties.properties`, true},
	} {
		t.Run(item.path, func(t *testing.T) {
			if got := isPropertyDefinition(item.path); got != item.want {
				t.Fatalf("isPropertyDefinition(%q) = %t, want %t", item.path, got, item.want)
			}
		})
	}
}

func TestL02SchemaKeywordCleaning(t *testing.T) {
	for _, item := range []struct {
		name string
		raw  string
		path string
	}{
		{
			name: "array_item",
			raw:  `{"type":"object","properties":{"records":{"type":"array","items":{"type":"object","properties":{"value":{"type":"string"}},"propertyNames":{"type":"string"},"additionalProperties":true}}}}`,
			path: "properties.records.items",
		},
		{
			name: "property_named_properties",
			raw:  `{"type":"object","properties":{"properties":{"type":"object","properties":{"value":{"type":"string"}},"propertyNames":{"type":"string"},"additionalProperties":true}}}`,
			path: "properties.properties",
		},
		{
			name: "nested_property_named_properties",
			raw:  `{"type":"object","properties":{"pages":{"type":"array","items":{"type":"object","properties":{"properties":{"type":"object","properties":{"value":{"type":"string"}},"propertyNames":{"type":"string"},"additionalProperties":true}}}}}}`,
			path: "properties.pages.items.properties.properties",
		},
		{
			name: "escaped_property_name",
			raw:  `{"type":"object","properties":{"record.properties":{"type":"object","properties":{"value":{"type":"string"}},"propertyNames":{"type":"string"},"additionalProperties":true}}}`,
			path: `properties.record\.properties`,
		},
	} {
		for name, clean := range map[string]func(string) string{
			"gemini": CleanJSONSchemaForGemini, "antigravity": CleanJSONSchemaForAntigravity, "antigravity_response": CleanJSONSchemaForAntigravityResponse,
		} {
			t.Run(item.name+"/"+name, func(t *testing.T) {
				output := clean(item.raw)
				object := gjson.Get(output, item.path)
				if object.Get("type").String() != "object" || object.Get("properties.value.type").String() != "string" {
					t.Fatalf("schema or author parameter lost: %s", output)
				}
				if object.Get("propertyNames").Exists() || object.Get("additionalProperties").Exists() {
					t.Fatalf("unsupported schema keywords survived cleaning: %s", output)
				}
			})
		}
	}
}

func TestL02SchemaKeywordNamedPropertiesSurvive(t *testing.T) {
	input := `{"type":"object","properties":{"propertyNames":{"type":"string"},"patternProperties":{"type":"string"},"properties":{"type":"object","properties":{"propertyNames":{"type":"string"},"patternProperties":{"type":"string"}}}}}`
	for name, clean := range map[string]func(string) string{
		"gemini": CleanJSONSchemaForGemini, "antigravity": CleanJSONSchemaForAntigravity, "antigravity_response": CleanJSONSchemaForAntigravityResponse,
	} {
		t.Run(name, func(t *testing.T) {
			output := clean(input)
			for _, path := range []string{"properties.propertyNames", "properties.patternProperties", "properties.properties.properties.propertyNames", "properties.properties.properties.patternProperties"} {
				if gjson.Get(output, path+".type").String() != "string" {
					t.Errorf("author parameter %q was removed: %s", path, output)
				}
			}
		})
	}
}
