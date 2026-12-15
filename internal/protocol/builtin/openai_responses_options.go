package builtin

import (
	"encoding/json"
	"fmt"

	"github.com/tidwall/gjson"
	"github.com/tidwall/sjson"
)

func ValidateOpenAIResponsesOptions(raw []byte) error {
	var fields map[string]json.RawMessage
	if err := json.Unmarshal(raw, &fields); err != nil {
		return err
	}
	for name := range fields {
		switch name {
		case "model", "messages", "stream", "tools", "tool_choice", "web_search_options", "reasoning_effort", "response_format", "text",
			"temperature", "top_p", "max_tokens", "max_completion_tokens", "parallel_tool_calls", "service_tier", "user", "store", "metadata", "safety_identifier", "prompt_cache_key", "prompt_cache_retention":
		case "n":
			if gjson.GetBytes(raw, name).Int() != 1 {
				return fmt.Errorf("cannot preserve Chat option %s in Responses", name)
			}
		default:
			return fmt.Errorf("cannot preserve Chat option %s in Responses", name)
		}
	}
	for _, message := range gjson.GetBytes(raw, "messages").Array() {
		for _, name := range []string{"name", "audio"} {
			if message.Get(name).Exists() {
				return fmt.Errorf("cannot preserve Chat message %s in Responses", name)
			}
		}
		for _, part := range message.Get("content").Array() {
			switch part.Get("type").String() {
			case "input_audio", "video_url":
				return fmt.Errorf("cannot preserve Chat content %s in Responses", part.Get("type").String())
			}
		}
	}
	if first, second := gjson.GetBytes(raw, "max_completion_tokens"), gjson.GetBytes(raw, "max_tokens"); first.Exists() && second.Exists() && first.Raw != second.Raw {
		return fmt.Errorf("cannot preserve two different Chat token limits in Responses")
	}
	if format := gjson.GetBytes(raw, "response_format"); format.Exists() {
		switch format.Get("type").String() {
		case "text", "json_object", "json_schema":
		default:
			return fmt.Errorf("cannot preserve Chat response format in Responses")
		}
	}
	return nil
}

func translateOpenAIResponsesOptions(raw, translated []byte) ([]byte, error) {
	if err := ValidateOpenAIResponsesOptions(raw); err != nil {
		return nil, err
	}
	var fields map[string]json.RawMessage
	if err := json.Unmarshal(raw, &fields); err != nil {
		return nil, err
	}
	var err error
	for _, name := range []string{"temperature", "top_p", "parallel_tool_calls", "service_tier", "user", "store", "metadata", "safety_identifier", "prompt_cache_key", "prompt_cache_retention"} {
		if value, exists := fields[name]; exists {
			translated, err = sjson.SetRawBytes(translated, name, value)
			if err != nil {
				return nil, err
			}
		}
	}
	limit, hasLimit := fields["max_completion_tokens"]
	legacyLimit, hasLegacyLimit := fields["max_tokens"]
	if !hasLimit {
		limit, hasLimit = legacyLimit, hasLegacyLimit
	}
	if hasLimit {
		translated, err = sjson.SetRawBytes(translated, "max_output_tokens", limit)
		if err != nil {
			return nil, err
		}
	}
	if format := gjson.GetBytes(raw, "response_format"); format.Exists() {
		switch format.Get("type").String() {
		case "text", "json_schema":
		case "json_object":
			translated, err = sjson.SetBytes(translated, "text.format.type", "json_object")
			if err != nil {
				return nil, err
			}
		default:
			return nil, fmt.Errorf("cannot preserve Chat response format in Responses")
		}
	}
	return cliproxyJSONRequest("openai request to responses", raw, translated)
}
