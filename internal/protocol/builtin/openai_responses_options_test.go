package builtin

import (
	"testing"

	"github.com/tidwall/gjson"
)

func TestOpenAIResponsesOptionsPreserveConstraints(t *testing.T) {
	raw := []byte(`{"model":"gpt-review","messages":[{"role":"user","content":"hello"}],"max_tokens":16,"temperature":0,"top_p":0.5,"parallel_tool_calls":false,"service_tier":"priority","store":true,"user":"caller","metadata":{"origin":"test"},"response_format":{"type":"json_object"}}`)
	translated, err := cliproxyOpenAIRequestToCodex("gpt-review", raw, false)
	if err != nil {
		t.Fatal(err)
	}
	for _, fixture := range []struct {
		path string
		want string
	}{
		{path: "max_output_tokens", want: "16"},
		{path: "temperature", want: "0"},
		{path: "top_p", want: "0.5"},
		{path: "parallel_tool_calls", want: "false"},
		{path: "service_tier", want: "priority"},
		{path: "store", want: "true"},
		{path: "user", want: "caller"},
		{path: "metadata.origin", want: "test"},
		{path: "text.format.type", want: "json_object"},
	} {
		if value := gjson.GetBytes(translated, fixture.path); !value.Exists() || value.String() != fixture.want {
			t.Errorf("%s=%s want %s; body=%s", fixture.path, value, fixture.want, translated)
		}
	}
}

func TestOpenAIResponsesOptionsRejectUnsupportedConstraints(t *testing.T) {
	for _, raw := range []string{
		`{"messages":[{"role":"user","content":"hello"}],"stop":["END"]}`,
		`{"messages":[{"role":"user","content":"hello"}],"max_tokens":16,"max_completion_tokens":32}`,
		`{"messages":[{"role":"user","content":"hello"}],"modalities":["audio"]}`,
		`{"messages":[{"role":"user","name":"a","content":"hello"}]}`,
		`{"messages":[{"role":"user","content":[{"type":"input_audio","input_audio":{"data":"abc","format":"wav"}}]}]}`,
	} {
		if translated, err := cliproxyOpenAIRequestToCodex("gpt-review", []byte(raw), false); err == nil {
			t.Errorf("unrepresentable constraint was silently accepted: request=%s translated=%s", raw, translated)
		}
	}
}
