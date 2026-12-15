package protocol_test

import (
	"fmt"
	"strings"
	"testing"

	"github.com/tidwall/gjson"
	"github.com/yzgolden86/PivotFlow/internal/protocol"
	"github.com/yzgolden86/PivotFlow/internal/protocol/builtin"
)

func TestL02GeminiSchemaNameMapContract(t *testing.T) {
	registry := protocol.NewRegistry()
	builtin.Register(registry)
	cases := []struct {
		name          string
		schema        string
		objectPath    string
		propertyNames []string
		rootRequired  []string
	}{
		{
			name:          "nested_schema",
			schema:        `{"type":"object","description":"contract-schema","properties":{"properties":{"type":"object","description":"contract-object","properties":{"value":{"type":"string"}},"required":["value"],"propertyNames":{"type":"string"},"additionalProperties":false}},"required":["properties"]}`,
			objectPath:    "properties.properties",
			propertyNames: []string{"value"},
			rootRequired:  []string{"properties"},
		},
		{
			name:          "escaped_property_name",
			schema:        `{"type":"object","description":"contract-schema","properties":{"record.properties":{"type":"object","description":"contract-object","properties":{"value":{"type":"string"}},"required":["value"],"propertyNames":{"type":"string"},"additionalProperties":false}},"required":["record.properties"]}`,
			objectPath:    `properties.record\.properties`,
			propertyNames: []string{"value"},
			rootRequired:  []string{"record.properties"},
		},
		{
			name:          "keyword_named_parameters",
			schema:        `{"type":"object","description":"contract-schema","properties":{"propertyNames":{"type":"string"},"patternProperties":{"type":"string"},"properties":{"type":"object","description":"contract-object","properties":{"propertyNames":{"type":"string"},"patternProperties":{"type":"string"}},"required":["propertyNames","patternProperties"]}},"required":["propertyNames","patternProperties","properties"]}`,
			objectPath:    "properties.properties",
			propertyNames: []string{"propertyNames", "patternProperties"},
			rootRequired:  []string{"propertyNames", "patternProperties", "properties"},
		},
	}
	for _, source := range []protocol.Protocol{protocol.OpenAI, protocol.Anthropic, protocol.Codex} {
		for _, item := range cases {
			for _, stream := range []bool{false, true} {
				t.Run(fmt.Sprintf("%s/%s/stream_%t", source, item.name, stream), func(t *testing.T) {
					var request string
					switch source {
					case protocol.OpenAI:
						request = fmt.Sprintf(`{"messages":[{"role":"user","content":"contract-user"}],"tools":[{"type":"function","function":{"name":"lookup","parameters":%s}}]}`, item.schema)
					case protocol.Anthropic:
						request = fmt.Sprintf(`{"messages":[{"role":"user","content":"contract-user"}],"tools":[{"name":"lookup","input_schema":%s}]}`, item.schema)
					case protocol.Codex:
						request = fmt.Sprintf(`{"input":[{"role":"user","content":"contract-user"}],"tools":[{"type":"function","name":"lookup","parameters":%s}]}`, item.schema)
					}
					translated, err := registry.TranslateRequest(source, protocol.Gemini, "contract-target-model", []byte(request), stream)
					if err != nil {
						t.Fatal(err)
					}
					schema := gjson.GetBytes(translated, "tools.0.functionDeclarations.0.parametersJsonSchema")
					if !schema.Exists() {
						schema = gjson.GetBytes(translated, "tools.0.functionDeclarations.0.parameters")
					}
					if schema.Get("type").String() != "object" || schema.Get("description").String() != "contract-schema" {
						t.Fatalf("root schema changed: %s", translated)
					}
					rootRequired := schema.Get("required")
					if !rootRequired.IsArray() || len(rootRequired.Array()) != len(item.rootRequired) {
						t.Fatalf("root required changed: %s", translated)
					}
					for index, name := range item.rootRequired {
						if rootRequired.Array()[index].String() != name {
							t.Fatalf("root required member %q changed: %s", name, translated)
						}
					}
					object := schema.Get(item.objectPath)
					if object.Get("type").String() != "object" || !strings.Contains(object.Get("description").String(), "contract-object") {
						t.Fatalf("nested schema lost type or description: %s", translated)
					}
					if object.Get("propertyNames").Exists() || object.Get("additionalProperties").Exists() {
						t.Errorf("schema keywords survived Gemini cleaning: %s", translated)
					}
					if len(object.Get("required").Array()) != len(item.propertyNames) {
						t.Fatalf("nested required changed: %s", translated)
					}
					for index, name := range item.propertyNames {
						if object.Get("properties."+name+".type").String() != "string" || object.Get("required").Array()[index].String() != name {
							t.Errorf("author parameter %q changed: %s", name, translated)
						}
					}
					if item.name == "keyword_named_parameters" {
						for _, name := range []string{"propertyNames", "patternProperties"} {
							if schema.Get("properties."+name+".type").String() != "string" {
								t.Errorf("root author parameter %q was removed: %s", name, translated)
							}
						}
					}
				})
			}
		}
	}
}
