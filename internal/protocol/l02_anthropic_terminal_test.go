package protocol_test

import (
	"context"
	"fmt"
	"strings"
	"testing"

	"github.com/tidwall/gjson"
	"github.com/yzgolden86/PivotFlow/internal/protocol"
	"github.com/yzgolden86/PivotFlow/internal/protocol/builtin"
	translatorcommon "github.com/yzgolden86/PivotFlow/internal/protocol/cliproxy/common"
)

func TestL02AnthropicNonStreamRequiresTerminalSSE(t *testing.T) {
	corpus := l02ReadReplayCorpus(t)
	frames := corpus.Streams[protocol.Anthropic]
	complete := strings.Join(frames, "")
	invalid := []struct {
		name string
		raw  string
	}{
		{"missing_stop_reason", strings.Join(append(append([]string(nil), frames[:4]...), frames[5]), "")},
		{"null_stop_reason", strings.ReplaceAll(complete, `"stop_reason":"end_turn"`, `"stop_reason":null`)},
		{"empty_stop_reason", strings.ReplaceAll(complete, `"stop_reason":"end_turn"`, `"stop_reason":""`)},
		{"blank_stop_reason", strings.ReplaceAll(complete, `"stop_reason":"end_turn"`, `"stop_reason":"  "`)},
		{"wrong_type_stop_reason", strings.ReplaceAll(complete, `"stop_reason":"end_turn"`, `"stop_reason":true`)},
		{"duplicate_start", frames[0] + complete},
		{"duplicate_stop", complete + frames[5]},
		{"content_before_start", frames[1] + complete},
		{"stop_before_start", frames[5] + complete},
		{"content_after_stop", complete + frames[2]},
		{"usage_after_stop", complete + frames[4]},
		{"done_before_start", "data: [DONE]\n\n" + complete},
		{"done_instead_of_stop", strings.Join(frames[:5], "") + "data: [DONE]\n\n"},
	}
	for prefix := 1; prefix < len(frames); prefix++ {
		invalid = append(invalid, struct {
			name string
			raw  string
		}{fmt.Sprintf("truncated_after_%d_frames", prefix), strings.Join(frames[:prefix], "")})
	}
	registry := protocol.NewRegistry()
	builtin.Register(registry)
	for _, client := range []protocol.Protocol{protocol.OpenAI, protocol.Codex, protocol.Gemini} {
		for _, item := range invalid {
			t.Run(fmt.Sprintf("%s/%s", client, item.name), func(t *testing.T) {
				response, err := registry.TranslateResponseNonStream(context.Background(), protocol.Anthropic, client, "contract-target-model", corpus.Requests[client], corpus.Requests[protocol.Anthropic], []byte(item.raw))
				if err == nil || len(response) != 0 {
					t.Fatalf("incomplete or contradictory SSE produced successful %s JSON: err=%v response=%s", client, err, response)
				}
			})
		}
		for _, item := range []struct {
			name string
			raw  string
			text string
		}{
			{"complete", complete, "contract-answer"},
			{"ping_comments_and_done", ": heartbeat\n\n" + "event: ping\ndata: {\"type\":\"ping\"}\n\n" + complete + "event: ping\ndata: {\"type\":\"ping\"}\n\ndata: [DONE]\n\n", "contract-answer"},
			{"missing_optional_block_stop", strings.Join(append(append([]string(nil), frames[:3]...), frames[4:]...), ""), "contract-answer"},
			{"empty_answer", strings.ReplaceAll(complete, "contract-answer", ""), ""},
		} {
			t.Run(fmt.Sprintf("%s/%s", client, item.name), func(t *testing.T) {
				response, err := registry.TranslateResponseNonStream(context.Background(), protocol.Anthropic, client, "contract-target-model", corpus.Requests[client], corpus.Requests[protocol.Anthropic], []byte(item.raw))
				if err != nil {
					t.Fatal(err)
				}
				var textField, inputField, outputField, finishField, finish string
				switch client {
				case protocol.OpenAI:
					textField, inputField, outputField = "choices.0.message.content", "usage.prompt_tokens", "usage.completion_tokens"
					finishField, finish = "choices.0.finish_reason", "stop"
				case protocol.Codex:
					textField, inputField, outputField = `output.#(type=="message").content.0.text`, "usage.input_tokens", "usage.output_tokens"
					finishField, finish = "status", "completed"
				case protocol.Gemini:
					textField, inputField, outputField = "candidates.0.content.parts.0.text", "usageMetadata.promptTokenCount", "usageMetadata.candidatesTokenCount"
					finishField, finish = "candidates.0.finishReason", "STOP"
				}
				if gjson.GetBytes(response, textField).String() != item.text || gjson.GetBytes(response, inputField).Int() != 3 || gjson.GetBytes(response, outputField).Int() != 5 || gjson.GetBytes(response, finishField).String() != finish {
					t.Fatalf("complete SSE lost text, usage or finish: %s", response)
				}
			})
		}
	}
}

func TestL02AnthropicSSEPreservesNonemptyStopReasons(t *testing.T) {
	corpus := l02ReadReplayCorpus(t)
	complete := strings.Join(corpus.Streams[protocol.Anthropic], "")
	for _, reason := range []string{"end_turn", "max_tokens", "stop_sequence", "tool_use", "pause_turn", "refusal", "provider_extension"} {
		t.Run(reason, func(t *testing.T) {
			input := strings.ReplaceAll(complete, `"stop_reason":"end_turn"`, `"stop_reason":"`+reason+`"`)
			response, err := translatorcommon.NormalizeAnthropicResponse([]byte(input))
			if err != nil {
				t.Fatal(err)
			}
			if gjson.GetBytes(response, "stop_reason").String() != reason {
				t.Fatalf("stop reason changed: %s", response)
			}
		})
	}
}
