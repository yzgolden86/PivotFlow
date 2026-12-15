package l02replay

import (
	"encoding/json"
	"fmt"
	"os"
	"strings"

	"github.com/tidwall/gjson"
	"github.com/yzgolden86/PivotFlow/internal/protocol"
)

type Corpus struct {
	Contract  string                                `json:"contract"`
	Requests  map[protocol.Protocol]json.RawMessage `json:"requests"`
	Responses map[protocol.Protocol]json.RawMessage `json:"responses"`
	Streams   map[protocol.Protocol][]string        `json:"streams"`
}

func Load(path string) (Corpus, error) {
	raw, err := os.ReadFile(path)
	if err != nil {
		return Corpus{}, err
	}
	var corpus Corpus
	if err := json.Unmarshal(raw, &corpus); err != nil {
		return Corpus{}, err
	}
	if corpus.Contract != "pivotflow_four_protocol_replay_v1" || len(corpus.Requests) != 4 || len(corpus.Responses) != 4 || len(corpus.Streams) != 4 {
		return Corpus{}, fmt.Errorf("invalid replay corpus identity or coverage")
	}
	for _, name := range protocol.AllProtocols() {
		if len(corpus.Requests[name]) == 0 || len(corpus.Responses[name]) == 0 || len(corpus.Streams[name]) == 0 {
			return Corpus{}, fmt.Errorf("missing %s replay data", name)
		}
	}
	return corpus, nil
}

func CheckStream(client protocol.Protocol, output string) error {
	var text strings.Builder
	var inputTokens, outputTokens int64
	var completions, stopReasons, doneMarkers int
	for _, frame := range strings.Split(strings.ReplaceAll(output, "\r\n", "\n"), "\n\n") {
		var event string
		var data []string
		for _, line := range strings.Split(frame, "\n") {
			if strings.HasPrefix(line, "event:") {
				event = strings.TrimSpace(strings.TrimPrefix(line, "event:"))
			}
			if strings.HasPrefix(line, "data:") {
				data = append(data, strings.TrimSpace(strings.TrimPrefix(line, "data:")))
			}
		}
		payload := strings.Join(data, "\n")
		if payload == "" {
			continue
		}
		if doneMarkers > 0 {
			return fmt.Errorf("substantive SSE event after DONE: %s", frame)
		}
		if payload == "[DONE]" {
			doneMarkers++
			continue
		}
		if !json.Valid([]byte(payload)) {
			return fmt.Errorf("invalid SSE JSON payload: %s", frame)
		}
		root := gjson.Parse(payload)
		kind := root.Get("type").String()
		if event != "" && root.Get("type").Exists() && event != kind {
			return fmt.Errorf("SSE event/payload mismatch: %s", frame)
		}
		if event == "error" || kind == "error" || kind == "response.failed" || kind == "response.incomplete" || root.Get("error").Type > gjson.Null {
			return fmt.Errorf("unexpected SSE failure: %s", frame)
		}
		if completions > 0 && (client != protocol.OpenAI || root.Get("choices").Raw != "[]" || !root.Get("usage").IsObject()) {
			return fmt.Errorf("unexpected SSE data after completion: %s", frame)
		}
		switch client {
		case protocol.OpenAI:
			text.WriteString(root.Get("choices.0.delta.content").String())
			if root.Get("choices.0.finish_reason").String() == "stop" {
				completions++
			}
			if usage := root.Get("usage"); usage.Exists() {
				inputTokens, outputTokens = usage.Get("prompt_tokens").Int(), usage.Get("completion_tokens").Int()
			}
		case protocol.Codex:
			switch kind {
			case "response.output_text.delta":
				text.WriteString(root.Get("delta").String())
			case "response.completed":
				completions++
				if root.Get("response.status").String() != "completed" {
					return fmt.Errorf("missing Responses completion status: %s", frame)
				}
				inputTokens, outputTokens = root.Get("response.usage.input_tokens").Int(), root.Get("response.usage.output_tokens").Int()
			}
		case protocol.Anthropic:
			switch kind {
			case "message_start":
				inputTokens = root.Get("message.usage.input_tokens").Int()
			case "content_block_start":
				if root.Get("content_block.type").String() == "text" {
					text.WriteString(root.Get("content_block.text").String())
				}
			case "content_block_delta":
				if root.Get("delta.type").String() == "text_delta" {
					text.WriteString(root.Get("delta.text").String())
				}
			case "message_delta":
				if root.Get("delta.stop_reason").String() == "end_turn" {
					stopReasons++
				}
				if usage := root.Get("usage"); usage.Exists() {
					outputTokens = usage.Get("output_tokens").Int()
					if usage.Get("input_tokens").Exists() {
						inputTokens = usage.Get("input_tokens").Int()
					}
				}
			case "message_stop":
				completions++
			}
		case protocol.Gemini:
			for _, part := range root.Get("candidates.0.content.parts").Array() {
				if !part.Get("thought").Bool() {
					text.WriteString(part.Get("text").String())
				}
			}
			if root.Get("candidates.0.finishReason").String() == "STOP" {
				completions++
			}
			if usage := root.Get("usageMetadata"); usage.Exists() {
				inputTokens, outputTokens = usage.Get("promptTokenCount").Int(), usage.Get("candidatesTokenCount").Int()
			}
		}
	}
	if text.String() != "contract-answer" || inputTokens != 3 || outputTokens != 5 || completions != 1 {
		return fmt.Errorf("SSE contract changed: text=%q usage=%d/%d completions=%d; raw=%s", text.String(), inputTokens, outputTokens, completions, output)
	}
	if (client == protocol.OpenAI && doneMarkers != 1) || (client == protocol.Anthropic && stopReasons != 1) {
		return fmt.Errorf("SSE terminators changed: DONE=%d stopReasons=%d; raw=%s", doneMarkers, stopReasons, output)
	}
	return nil
}
