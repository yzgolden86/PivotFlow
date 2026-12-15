package protocol_test

import (
	"context"
	"encoding/json"
	"fmt"
	"reflect"
	"strings"
	"testing"

	"github.com/tidwall/gjson"
	"github.com/yzgolden86/PivotFlow/internal/protocol"
	"github.com/yzgolden86/PivotFlow/internal/protocol/builtin"
	modelregistry "github.com/yzgolden86/PivotFlow/internal/protocol/cliproxy/registry"
	"github.com/yzgolden86/PivotFlow/internal/testutil/l02replay"
)

func l02ReadReplayCorpus(test *testing.T) l02replay.Corpus {
	test.Helper()
	corpus, err := l02replay.Load("testdata/l02-replay-v1.json")
	if err != nil {
		test.Fatal(err)
	}
	return corpus
}

func l02RequestValues(raw []byte, target protocol.Protocol) (system, user, callID, resultID, result string, arguments gjson.Result, schema gjson.Result) {
	root := gjson.ParseBytes(raw)
	switch target {
	case protocol.OpenAI:
		for _, message := range root.Get("messages").Array() {
			switch message.Get("role").String() {
			case "system":
				system = message.Get("content").Raw
			case "user":
				if l02HasString(message.Get("content").Raw, "contract-user") {
					user = message.Get("content").Raw
				}
			case "assistant":
				call := message.Get("tool_calls.0")
				callID = call.Get("id").String()
				arguments = gjson.Parse(call.Get("function.arguments").String())
			case "tool":
				resultID = message.Get("tool_call_id").String()
				result = message.Get("content").Raw
			}
		}
		schema = root.Get("tools.0.function.parameters")
	case protocol.Codex:
		system = root.Get("instructions").Raw
		for _, item := range root.Get("input").Array() {
			switch item.Get("type").String() {
			case "message":
				if item.Get("role").String() == "user" {
					user = item.Get("content").Raw
				}
			case "function_call":
				callID = item.Get("call_id").String()
				arguments = gjson.Parse(item.Get("arguments").String())
			case "function_call_output":
				resultID = item.Get("call_id").String()
				result = item.Get("output").Raw
			}
		}
		schema = root.Get("tools.0.parameters")
	case protocol.Anthropic:
		system = root.Get("system").Raw
		for _, message := range root.Get("messages").Array() {
			if message.Get("role").String() == "user" && l02HasString(message.Get("content").Raw, "contract-user") {
				user = message.Get("content").Raw
			}
			for _, part := range message.Get("content").Array() {
				switch part.Get("type").String() {
				case "text":
					if part.Get("text").String() == "contract-user" {
						user = part.Get("text").Raw
					}
				case "tool_use":
					callID = part.Get("id").String()
					arguments = part.Get("input")
				case "tool_result":
					resultID = part.Get("tool_use_id").String()
					result = part.Get("content").Raw
				}
			}
		}
		schema = root.Get("tools.0.input_schema")
	case protocol.Gemini:
		system = root.Get("systemInstruction").Raw
		for _, content := range root.Get("contents").Array() {
			for _, part := range content.Get("parts").Array() {
				if part.Get("text").String() == "contract-user" {
					user = part.Get("text").Raw
				}
				if call := part.Get("functionCall"); call.Exists() {
					callID = call.Get("id").String()
					arguments = call.Get("args")
				}
				if response := part.Get("functionResponse"); response.Exists() {
					resultID = response.Get("id").String()
					result = response.Get("response").Raw
				}
			}
		}
		schema = root.Get("tools.0.functionDeclarations.0.parameters")
		if !schema.Exists() {
			schema = root.Get("tools.0.functionDeclarations.0.parametersJsonSchema")
		}
	}
	return
}

func TestL02ReplayRequestDirections(t *testing.T) {
	corpus := l02ReadReplayCorpus(t)
	registry := protocol.NewRegistry()
	builtin.Register(registry)
	for _, source := range protocol.AllProtocols() {
		for _, target := range protocol.AllProtocols() {
			if source == target {
				continue
			}
			for _, stream := range []bool{false, true} {
				t.Run(fmt.Sprintf("%s_to_%s/stream_%t", source, target, stream), func(t *testing.T) {
					translated, err := registry.TranslateRequest(source, target, "contract-target-model", corpus.Requests[source], stream)
					if err != nil {
						t.Fatal(err)
					}
					if !json.Valid(translated) || (target != protocol.Gemini && gjson.GetBytes(translated, "model").String() != "contract-target-model") {
						t.Fatalf("invalid target request: %s", translated)
					}
					if err := l02ToolSequenceError(translated, target); err != nil {
						t.Fatal(err)
					}
					system, user, callID, resultID, result, arguments, schema := l02RequestValues(translated, target)
					declarationName, callName, resultName := l02RequestToolNames(translated, target)
					if declarationName != "lookup" || callName != "lookup" || (target == protocol.Gemini && resultName != "lookup") {
						t.Fatalf("tool names changed: %s", translated)
					}
					if !l02HasString(system, "contract-system") || !l02HasString(user, "contract-user") || !l02HasString(result, "contract-tool-result") {
						t.Fatalf("lost system/user/tool result: %s", translated)
					}
					if target != protocol.Gemini && (callID != "call_contract_1" || resultID != callID) {
						t.Fatalf("call/result identity mismatch: %s", translated)
					}
					if target == protocol.Gemini && (callID != resultID || (callID != "" && callID != "call_contract_1")) {
						t.Fatalf("Gemini call/result identity mismatch: %s", translated)
					}
					if !reflect.DeepEqual(arguments.Value(), map[string]any{"query": "go", "limit": float64(2)}) {
						t.Fatalf("tool arguments changed: %s", translated)
					}
					if schema.Get("properties.query.type").String() != "string" || schema.Get("properties.limit.type").String() != "integer" {
						t.Fatalf("tool schema changed: %s", translated)
					}
					if !reflect.DeepEqual(schema.Get("required").Value(), []any{"query", "limit"}) {
						t.Fatalf("required tool parameters changed: %s", translated)
					}
					if target != protocol.Gemini {
						streamField := gjson.GetBytes(translated, "stream")
						if !streamField.Exists() || streamField.Bool() != stream {
							t.Fatalf("stream argument not preserved: %s", translated)
						}
					}
				})
			}
		}
	}
}

func l02RequestToolNames(raw []byte, target protocol.Protocol) (declaration, call, result string) {
	root := gjson.ParseBytes(raw)
	switch target {
	case protocol.OpenAI:
		declaration = root.Get("tools.0.function.name").String()
		call = root.Get(`messages.#(role=="assistant").tool_calls.0.function.name`).String()
	case protocol.Codex:
		declaration = root.Get("tools.0.name").String()
		call = root.Get(`input.#(type=="function_call").name`).String()
	case protocol.Anthropic:
		declaration = root.Get("tools.0.name").String()
		call = root.Get(`messages.#(role=="assistant").content.#(type=="tool_use").name`).String()
	case protocol.Gemini:
		declaration = root.Get("tools.0.functionDeclarations.0.name").String()
		for _, content := range root.Get("contents").Array() {
			for _, part := range content.Get("parts").Array() {
				if function := part.Get("functionCall"); function.Exists() {
					call = function.Get("name").String()
				}
				if response := part.Get("functionResponse"); response.Exists() {
					result = response.Get("name").String()
				}
			}
		}
	}
	return
}

func l02HasString(raw, expected string) bool {
	value := gjson.Parse(raw)
	if value.Type == gjson.String {
		if value.String() == expected {
			return true
		}
		if json.Valid([]byte(value.String())) {
			return l02HasString(value.String(), expected)
		}
		return false
	}
	matched := false
	value.ForEach(func(_, child gjson.Result) bool {
		if l02HasString(child.Raw, expected) {
			matched = true
			return false
		}
		return true
	})
	return matched
}

func TestL02ReplayGeminiResponsesControls(t *testing.T) {
	corpus := l02ReadReplayCorpus(t)
	registry := protocol.NewRegistry()
	builtin.Register(registry)
	for _, stream := range []bool{false, true} {
		t.Run(fmt.Sprintf("gemini_to_responses_%t", stream), func(t *testing.T) {
			translated, err := registry.TranslateRequest(protocol.Gemini, protocol.Codex, "gpt-5-codex", corpus.Requests[protocol.Gemini], stream)
			if err != nil {
				t.Fatal(err)
			}
			root := gjson.ParseBytes(translated)
			if root.Get("stream").Bool() != stream || root.Get("reasoning.summary").String() != "auto" || root.Get("include.0").String() != "reasoning.encrypted_content" {
				t.Fatalf("Responses transport/reasoning controls lost: %s", translated)
			}
		})
		t.Run(fmt.Sprintf("responses_to_gemini_%t", stream), func(t *testing.T) {
			var request map[string]json.RawMessage
			if err := json.Unmarshal(corpus.Requests[protocol.Codex], &request); err != nil {
				t.Fatal(err)
			}
			request["reasoning"] = json.RawMessage(`{"effort":"high","summary":"auto"}`)
			request["include"] = json.RawMessage(`["reasoning.encrypted_content"]`)
			request["stream"] = json.RawMessage(`true`)
			raw, err := json.Marshal(request)
			if err != nil {
				t.Fatal(err)
			}
			translated, err := registry.TranslateRequest(protocol.Codex, protocol.Gemini, "gemini-2.5-pro", raw, stream)
			if err != nil {
				t.Fatal(err)
			}
			root := gjson.ParseBytes(translated)
			if root.Get("stream").Exists() || root.Get("reasoning").Exists() || root.Get("include").Exists() {
				t.Fatalf("Responses controls leaked into Gemini JSON: %s", translated)
			}
		})
	}
}

func TestL02ReplayJSONResponseDirections(t *testing.T) {
	corpus := l02ReadReplayCorpus(t)
	registry := protocol.NewRegistry()
	builtin.Register(registry)
	for _, upstream := range protocol.AllProtocols() {
		for _, client := range protocol.AllProtocols() {
			if upstream == client {
				continue
			}
			t.Run(fmt.Sprintf("%s_to_%s", upstream, client), func(t *testing.T) {
				original := corpus.Requests[client]
				translated, err := registry.TranslateRequest(client, upstream, "contract-target-model", original, false)
				if err != nil {
					t.Fatal(err)
				}
				response, err := registry.TranslateResponseNonStream(context.Background(), upstream, client, "contract-target-model", original, translated, corpus.Responses[upstream])
				if err != nil {
					t.Fatal(err)
				}
				if !json.Valid(response) {
					t.Fatalf("invalid response JSON: %s", response)
				}
				root := gjson.ParseBytes(response)
				var text, finish string
				var inputTokens, outputTokens int64
				switch client {
				case protocol.OpenAI:
					text = root.Get("choices.0.message.content").String()
					finish = root.Get("choices.0.finish_reason").String()
					inputTokens, outputTokens = root.Get("usage.prompt_tokens").Int(), root.Get("usage.completion_tokens").Int()
				case protocol.Codex:
					for _, item := range root.Get("output").Array() {
						if item.Get("type").String() == "message" {
							for _, part := range item.Get("content").Array() {
								if part.Get("type").String() == "output_text" {
									text += part.Get("text").String()
								}
							}
						}
					}
					finish = root.Get("status").String()
					inputTokens, outputTokens = root.Get("usage.input_tokens").Int(), root.Get("usage.output_tokens").Int()
				case protocol.Anthropic:
					for _, part := range root.Get("content").Array() {
						if part.Get("type").String() == "text" {
							text += part.Get("text").String()
						}
					}
					finish = root.Get("stop_reason").String()
					inputTokens, outputTokens = root.Get("usage.input_tokens").Int(), root.Get("usage.output_tokens").Int()
				case protocol.Gemini:
					for _, part := range root.Get("candidates.0.content.parts").Array() {
						if !part.Get("thought").Bool() {
							text += part.Get("text").String()
						}
					}
					finish = root.Get("candidates.0.finishReason").String()
					inputTokens, outputTokens = root.Get("usageMetadata.promptTokenCount").Int(), root.Get("usageMetadata.candidatesTokenCount").Int()
				}
				wantFinish := map[protocol.Protocol]string{protocol.OpenAI: "stop", protocol.Codex: "completed", protocol.Anthropic: "end_turn", protocol.Gemini: "STOP"}[client]
				if text != "contract-answer" || finish != wantFinish || inputTokens != 3 || outputTokens != 5 {
					t.Fatalf("response contract changed: text=%q finish=%q usage=%d/%d; raw=%s", text, finish, inputTokens, outputTokens, response)
				}
			})
		}
	}
}

func TestL02ReplaySSEResponseDirections(t *testing.T) {
	corpus := l02ReadReplayCorpus(t)
	registry := protocol.NewRegistry()
	builtin.Register(registry)
	for _, upstream := range protocol.AllProtocols() {
		for _, client := range protocol.AllProtocols() {
			if upstream == client {
				continue
			}
			t.Run(fmt.Sprintf("%s_to_%s", upstream, client), func(t *testing.T) {
				original := corpus.Requests[client]
				translated, err := registry.TranslateRequest(client, upstream, "contract-target-model", original, true)
				if err != nil {
					t.Fatal(err)
				}
				var state any
				var output strings.Builder
				for _, frame := range corpus.Streams[upstream] {
					chunks, err := registry.TranslateResponseStream(context.Background(), upstream, client, "contract-target-model", original, translated, []byte(frame), &state)
					if err != nil {
						t.Fatal(err)
					}
					for _, chunk := range chunks {
						output.Write(chunk)
					}
				}
				if err := l02replay.CheckStream(client, output.String()); err != nil {
					t.Fatal(err)
				}
			})
		}
	}
}

func l02ToolSequenceError(raw []byte, target protocol.Protocol) error {
	var calls, results int
	consume := func(isCall bool, role string) error {
		var wantRole string
		if isCall {
			calls++
			if calls != 1 || results != 0 {
				return fmt.Errorf("duplicate or late tool call: %s", raw)
			}
			wantRole = map[protocol.Protocol]string{protocol.OpenAI: "assistant", protocol.Anthropic: "assistant", protocol.Gemini: "model"}[target]
		} else {
			results++
			if calls != 1 || results != 1 {
				return fmt.Errorf("tool result before call or duplicated: %s", raw)
			}
			wantRole = map[protocol.Protocol]string{protocol.OpenAI: "tool", protocol.Anthropic: "user", protocol.Gemini: "user"}[target]
		}
		if wantRole != "" && role != wantRole {
			return fmt.Errorf("tool turn role=%q want=%q: %s", role, wantRole, raw)
		}
		return nil
	}
	root := gjson.ParseBytes(raw)
	field := map[protocol.Protocol]string{protocol.OpenAI: "messages", protocol.Codex: "input", protocol.Anthropic: "messages", protocol.Gemini: "contents"}[target]
	for _, turn := range root.Get(field).Array() {
		role := turn.Get("role").String()
		switch target {
		case protocol.OpenAI:
			for range turn.Get("tool_calls").Array() {
				if err := consume(true, role); err != nil {
					return err
				}
			}
			if turn.Get("tool_call_id").Exists() || role == "tool" {
				if err := consume(false, role); err != nil {
					return err
				}
			}
		case protocol.Codex:
			if kind := turn.Get("type").String(); kind == "function_call" || kind == "function_call_output" {
				if err := consume(kind == "function_call", role); err != nil {
					return err
				}
			}
		case protocol.Anthropic:
			for _, part := range turn.Get("content").Array() {
				if kind := part.Get("type").String(); kind == "tool_use" || kind == "tool_result" {
					if err := consume(kind == "tool_use", role); err != nil {
						return err
					}
				}
			}
		case protocol.Gemini:
			for _, part := range turn.Get("parts").Array() {
				if part.Get("functionCall").Exists() {
					if err := consume(true, role); err != nil {
						return err
					}
				}
				if part.Get("functionResponse").Exists() {
					if err := consume(false, role); err != nil {
						return err
					}
				}
			}
		}
	}
	if calls != 1 || results != 1 {
		return fmt.Errorf("tool turn counts=%d/%d want=1/1: %s", calls, results, raw)
	}
	return nil
}

func TestL02ReplayRejectsSSEAfterDone(t *testing.T) {
	corpus := l02ReadReplayCorpus(t)
	frames := corpus.Streams[protocol.OpenAI]
	if err := l02replay.CheckStream(protocol.OpenAI, strings.Join(frames, "")); err != nil {
		t.Fatal(err)
	}
	malformed := frames[len(frames)-1] + strings.Join(frames[:len(frames)-1], "")
	if err := l02replay.CheckStream(protocol.OpenAI, malformed); err == nil {
		t.Fatal("accepted text, usage and completion after the terminal DONE sentinel")
	}
}

func TestL02ReplayRejectsContradictorySSE(test *testing.T) {
	corpus := l02ReadReplayCorpus(test)
	for _, client := range protocol.AllProtocols() {
		test.Run(string(client), func(test *testing.T) {
			frames := corpus.Streams[client]
			valid := strings.Join(frames, "")
			if err := l02replay.CheckStream(client, valid); err != nil {
				test.Fatal(err)
			}
			failure := "data: {\"error\":{\"message\":\"interrupted\"}}\n\n"
			if client == protocol.Codex {
				failure = "event: response.failed\ndata: {\"type\":\"response.failed\",\"response\":{\"status\":\"failed\"}}\n\n"
			}
			if err := l02replay.CheckStream(client, failure+valid); err == nil {
				test.Error("accepted a successful completion after a failure")
			}
			if client == protocol.Gemini {
				return
			}
			terminal := len(frames) - 1
			if client == protocol.OpenAI {
				terminal--
			}
			reordered := append([]string(nil), frames...)
			reordered[terminal], reordered[terminal-1] = reordered[terminal-1], reordered[terminal]
			if err := l02replay.CheckStream(client, strings.Join(reordered, "")); err == nil {
				test.Error("accepted output or a stop reason after completion")
			}
		})
	}
}

func TestL02ReplayRejectsMalformedToolTurns(t *testing.T) {
	corpus := l02ReadReplayCorpus(t)
	registry := protocol.NewRegistry()
	builtin.Register(registry)
	for _, target := range protocol.AllProtocols() {
		source := protocol.Codex
		if source == target {
			source = protocol.Anthropic
		}
		translated, err := registry.TranslateRequest(source, target, "contract-target-model", corpus.Requests[source], false)
		if err != nil {
			t.Fatal(err)
		}
		field := map[protocol.Protocol]string{protocol.OpenAI: "messages", protocol.Codex: "input", protocol.Anthropic: "messages", protocol.Gemini: "contents"}[target]
		var root map[string]json.RawMessage
		if err := json.Unmarshal(translated, &root); err != nil {
			t.Fatal(err)
		}
		var turns []json.RawMessage
		if err := json.Unmarshal(root[field], &turns); err != nil {
			t.Fatal(err)
		}
		callIndex, resultIndex := -1, -1
		for index, turn := range turns {
			item := gjson.ParseBytes(turn)
			if item.Get("tool_calls.0").Exists() || item.Get("type").String() == "function_call" || item.Get(`content.#(type=="tool_use")`).Exists() || item.Get("parts.0.functionCall").Exists() {
				callIndex = index
			}
			if item.Get("role").String() == "tool" || item.Get("type").String() == "function_call_output" || item.Get(`content.#(type=="tool_result")`).Exists() || item.Get("parts.0.functionResponse").Exists() {
				resultIndex = index
			}
		}
		if callIndex < 0 || resultIndex <= callIndex {
			t.Fatalf("baseline tool turns invalid for %s: %s", target, translated)
		}
		mutations := []string{"result_before_call", "duplicate_call", "duplicate_result"}
		if target != protocol.Codex {
			mutations = append(mutations, "wrong_call_role", "wrong_result_role")
		}
		for _, mutation := range mutations {
			t.Run(fmt.Sprintf("%s/%s", target, mutation), func(t *testing.T) {
				changed := append([]json.RawMessage(nil), turns...)
				switch mutation {
				case "result_before_call":
					changed[callIndex], changed[resultIndex] = changed[resultIndex], changed[callIndex]
				case "duplicate_call":
					changed = append(changed, turns[callIndex])
				case "duplicate_result":
					changed = append(changed, turns[resultIndex])
				case "wrong_call_role", "wrong_result_role":
					index := callIndex
					if mutation == "wrong_result_role" {
						index = resultIndex
					}
					var item map[string]json.RawMessage
					if err := json.Unmarshal(changed[index], &item); err != nil {
						t.Fatal(err)
					}
					item["role"] = json.RawMessage(`"system"`)
					changed[index], err = json.Marshal(item)
					if err != nil {
						t.Fatal(err)
					}
				}
				root[field], err = json.Marshal(changed)
				if err != nil {
					t.Fatal(err)
				}
				malformed, err := json.Marshal(root)
				if err != nil {
					t.Fatal(err)
				}
				if err := l02ToolSequenceError(malformed, target); err == nil {
					t.Fatalf("accepted %s malformed tool turn: %s", mutation, malformed)
				}
			})
		}
	}
}

func TestL02ReplayModelLookupIsolation(t *testing.T) {
	first := modelregistry.LookupModelInfo("gemini-3-pro", "gemini")
	if first == nil || first.Thinking == nil || !reflect.DeepEqual(first.Thinking.Levels, []string{"low", "high"}) {
		t.Fatalf("missing Gemini level capability: %+v", first)
	}
	first.ID = "caller-mutated"
	first.Thinking.Min = -1
	first.Thinking.Levels[0] = "caller-mutated"
	second := modelregistry.LookupModelInfo("gemini-3-pro", "gemini")
	if second == nil || second.ID != "gemini-3-pro" || second.Thinking == nil || second.Thinking.Min < 0 || !reflect.DeepEqual(second.Thinking.Levels, []string{"low", "high"}) {
		t.Fatalf("caller mutation escaped the lookup copy: %+v", second)
	}
	registry := protocol.NewRegistry()
	builtin.Register(registry)
	request := []byte(`{"messages":[{"role":"user","content":"contract-user"}],"thinking":{"type":"adaptive"},"output_config":{"effort":"medium"}}`)
	translated, err := registry.TranslateRequest(protocol.Anthropic, protocol.Gemini, "gemini-3-pro", request, false)
	if err != nil {
		t.Fatal(err)
	}
	if gjson.GetBytes(translated, "generationConfig.thinkingConfig.thinkingLevel").String() != "low" {
		t.Fatalf("lookup mutation affected actual conversion: %s", translated)
	}
	if modelregistry.LookupModelInfo("l02-unknown-model") != nil || modelregistry.LookupModelInfo("gemini-3-pro", "anthropic") != nil {
		t.Fatal("unknown model or wrong provider returned capabilities")
	}
}
