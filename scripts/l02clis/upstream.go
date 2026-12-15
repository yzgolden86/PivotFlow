package main

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"os"
	"runtime"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/tidwall/gjson"
)

type upstreamRecord struct {
	ID                 int               `json:"id"`
	ObservedAt         time.Time         `json:"observed_at"`
	Method             string            `json:"method"`
	Path               string            `json:"path"`
	RawQuery           string            `json:"raw_query,omitempty"`
	Headers            map[string]string `json:"headers"`
	Body               string            `json:"body"`
	BodySHA256         string            `json:"body_sha256"`
	Model              string            `json:"model"`
	Stream             bool              `json:"stream"`
	Scenario           string            `json:"scenario"`
	ToolName           string            `json:"tool_name,omitempty"`
	ToolResult         bool              `json:"tool_result"`
	ToolOutputOK       bool              `json:"tool_output_ok"`
	Status             int               `json:"status"`
	Completed          bool              `json:"completed"`
	ClientDisconnected bool              `json:"client_disconnected"`
	Error              string            `json:"error,omitempty"`
	SSEEvents          []string          `json:"sse_events,omitempty"`
	ElapsedMS          float64           `json:"elapsed_ms"`
}

type syntheticUpstream struct {
	expectedKey string
	mu          sync.Mutex
	records     []upstreamRecord
	sequence    atomic.Int64
	logFile     *os.File
	started     chan upstreamRecord
}

func newSyntheticUpstream(logPath, expectedKey string) (*syntheticUpstream, error) {
	file, err := os.OpenFile(logPath, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o600)
	if err != nil {
		return nil, err
	}
	return &syntheticUpstream{
		expectedKey: expectedKey, logFile: file,
		started: make(chan upstreamRecord, 64),
	}, nil
}

func (u *syntheticUpstream) Close() error {
	return u.logFile.Close()
}

func (u *syntheticUpstream) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	started := time.Now()
	body, err := io.ReadAll(io.LimitReader(r.Body, 16<<20))
	if err != nil {
		http.Error(w, "synthetic body read failed", http.StatusBadRequest)
		return
	}
	record := upstreamRecord{
		ID:         int(u.sequence.Add(1)),
		ObservedAt: time.Now().UTC(),
		Method:     r.Method,
		Path:       r.URL.Path,
		RawQuery:   r.URL.RawQuery,
		Headers:    redactedHeaders(r.Header),
		Body:       string(body),
		BodySHA256: sha256Hex(body),
		SSEEvents:  []string{},
	}
	record.Model, record.Stream = requestModelAndStream(body)
	if strings.HasPrefix(record.Path, geminiPrefix) && !parseGeminiRequest(r, body, &record) {
		record.Status = http.StatusBadRequest
		record.Error = "invalid Gemini streaming request"
		u.finish(&record, started)
		http.Error(w, record.Error, record.Status)
		return
	}
	record.Scenario = scenarioForModel(record.Model)
	if record.Path == "/v1/responses" && isApprovalReview(body) {
		record.Scenario = "approval_review"
	} else if record.Scenario == "tool" {
		record.ToolResult, record.ToolOutputOK = checkToolOutput(record.Path, record.Model, body)
	}
	expectedPath := expectedUpstreamPath(record.Model)
	if expectedPath != "" && r.URL.Path != expectedPath {
		record.Status = http.StatusBadRequest
		record.Error = fmt.Sprintf("upstream path %s does not match model %s", r.URL.Path, record.Model)
		u.finish(&record, started)
		http.Error(w, record.Error, record.Status)
		return
	}
	if !u.authorized(r) {
		record.Status = http.StatusUnauthorized
		record.Error = "synthetic upstream credential mismatch"
		u.finish(&record, started)
		http.Error(w, `{"error":{"message":"synthetic credential mismatch"}}`, record.Status)
		return
	}
	select {
	case u.started <- record:
	default:
	}

	writer := &recordWriter{w: w, flusher: http.NewResponseController(w), record: &record}
	switch record.Scenario {
	case "approval_review":
		record.Status = http.StatusBadRequest
		record.Error = "synthetic upstream cannot perform approval review"
		http.Error(w, record.Error, record.Status)
	case "cancel":
		u.serveCancel(writer, r, &record)
	case "tool":
		if record.ToolOutputOK {
			u.serveText(writer, &record, "PF_TOOL_DONE")
		} else if record.ToolResult {
			record.Status = http.StatusBadRequest
			record.Error = "unexpected synthetic tool result"
			http.Error(w, record.Error, record.Status)
		} else {
			u.serveTool(writer, &record, body)
		}
	default:
		u.serveText(writer, &record, "PF_OK")
	}
	u.finish(&record, started)
}

func (u *syntheticUpstream) serveText(w *recordWriter, record *upstreamRecord, text string) {
	if !record.Stream {
		record.Status = http.StatusOK
		w.w.Header().Set("Content-Type", "application/json")
		w.w.WriteHeader(http.StatusOK)
		if record.Path == "/v1/responses" {
			_, _ = w.w.Write(responsesJSON(record.Model, text))
		} else {
			_, _ = w.w.Write(anthropicJSON(record.Model, text))
		}
		return
	}
	record.Status = http.StatusOK
	w.startSSE()
	if strings.HasPrefix(record.Path, geminiPrefix) {
		writeGeminiFrame(w, map[string]any{"text": text}, true)
		return
	}
	if record.Path == "/v1/responses" {
		u.writeResponsesText(w, record, text)
		return
	}
	u.writeAnthropicText(w, record, text)
}

func (u *syntheticUpstream) serveTool(w *recordWriter, record *upstreamRecord, body []byte) {
	name := toolSelection(body, record.Model, record.Path)
	if name == "" {
		record.Status = http.StatusBadRequest
		record.Error = "missing synthetic tool declaration"
		http.Error(w.w, record.Error, record.Status)
		return
	}
	record.ToolName = name
	arguments := toolArgumentsForModel(name, record.Model)
	if !record.Stream {
		record.Status = http.StatusOK
		w.w.Header().Set("Content-Type", "application/json")
		w.w.WriteHeader(http.StatusOK)
		if record.Path == "/v1/responses" {
			_, _ = w.w.Write(responsesToolJSON(record.Model, name, arguments))
		} else {
			_, _ = w.w.Write(anthropicToolJSON(record.Model, name, arguments))
		}
		return
	}
	record.Status = http.StatusOK
	w.startSSE()
	if strings.HasPrefix(record.Path, geminiPrefix) {
		call := map[string]any{"name": name, "args": json.RawMessage(arguments)}
		writeGeminiFrame(w, map[string]any{"functionCall": call}, true)
		return
	}
	if record.Path == "/v1/responses" {
		u.writeResponsesTool(w, record, name, arguments)
		return
	}
	u.writeAnthropicTool(w, record, name, arguments)
}

func (u *syntheticUpstream) serveCancel(w *recordWriter, r *http.Request, record *upstreamRecord) {
	record.Status = http.StatusOK
	w.startSSE()
	if strings.HasPrefix(record.Path, geminiPrefix) {
		writeGeminiFrame(w, map[string]any{"text": "pending"}, false)
	} else if record.Path == "/v1/responses" {
		u.writeEvent(w, record, "response.created", map[string]any{
			"type": "response.created", "response": responseEnvelope(record.Model, "in_progress"),
		})
		u.writeEvent(w, record, "response.output_item.added", map[string]any{
			"type": "response.output_item.added", "output_index": 0,
			"item": map[string]any{"id": "msg_cancel", "type": "message", "role": "assistant", "content": []any{}},
		})
	} else {
		u.writeEvent(w, record, "message_start", map[string]any{
			"type": "message_start", "message": anthropicEnvelope(record.Model),
		})
		u.writeEvent(w, record, "content_block_start", map[string]any{
			"type": "content_block_start", "index": 0,
			"content_block": map[string]any{"type": "text", "text": ""},
		})
	}
	ticker := time.NewTicker(time.Second)
	defer ticker.Stop()
	for index := 0; index < 45; index++ {
		select {
		case <-r.Context().Done():
			record.ClientDisconnected = true
			record.Error = "client_disconnected"
			return
		case <-ticker.C:
			if err := w.heartbeat(); err != nil {
				record.ClientDisconnected = true
				record.Error = "client_disconnected"
				return
			}
		}
	}
	record.Completed = true
}

func (u *syntheticUpstream) writeResponsesText(w *recordWriter, record *upstreamRecord, text string) {
	messageID := "msg_" + record.Model
	u.writeEvent(w, record, "response.created", map[string]any{
		"type": "response.created", "response": responseEnvelope(record.Model, "in_progress"),
	})
	u.writeEvent(w, record, "response.in_progress", map[string]any{
		"type": "response.in_progress", "response": responseEnvelope(record.Model, "in_progress"),
	})
	u.writeEvent(w, record, "response.output_item.added", map[string]any{
		"type": "response.output_item.added", "output_index": 0,
		"item": map[string]any{"id": messageID, "type": "message", "role": "assistant", "content": []any{}},
	})
	u.writeEvent(w, record, "response.content_part.added", map[string]any{
		"type": "response.content_part.added", "item_id": messageID, "output_index": 0, "content_index": 0,
		"part": map[string]any{"type": "output_text", "text": ""},
	})
	u.writeEvent(w, record, "response.output_text.delta", map[string]any{
		"type": "response.output_text.delta", "item_id": messageID, "output_index": 0,
		"content_index": 0, "delta": text,
	})
	u.writeEvent(w, record, "response.output_text.done", map[string]any{
		"type": "response.output_text.done", "item_id": messageID, "output_index": 0,
		"content_index": 0, "text": text,
	})
	u.writeEvent(w, record, "response.content_part.done", map[string]any{
		"type": "response.content_part.done", "item_id": messageID, "output_index": 0, "content_index": 0,
		"part": map[string]any{"type": "output_text", "text": text},
	})
	u.writeEvent(w, record, "response.output_item.done", map[string]any{
		"type": "response.output_item.done", "output_index": 0,
		"item": map[string]any{"id": messageID, "type": "message", "role": "assistant", "status": "completed",
			"content": []any{map[string]any{"type": "output_text", "text": text}}},
	})
	u.writeEvent(w, record, "response.completed", map[string]any{
		"type": "response.completed", "response": responseEnvelopeWithOutput(record.Model, "completed", messageID, text),
	})
	record.Completed = true
}

func (u *syntheticUpstream) writeResponsesTool(w *recordWriter, record *upstreamRecord, name, arguments string) {
	callID := "call_" + record.Model
	itemID := "fc_" + record.Model
	u.writeEvent(w, record, "response.created", map[string]any{
		"type": "response.created", "response": responseEnvelope(record.Model, "in_progress"),
	})
	u.writeEvent(w, record, "response.in_progress", map[string]any{
		"type": "response.in_progress", "response": responseEnvelope(record.Model, "in_progress"),
	})
	u.writeEvent(w, record, "response.output_item.added", map[string]any{
		"type": "response.output_item.added", "output_index": 0,
		"item": map[string]any{"id": itemID, "type": "function_call", "call_id": callID, "name": name, "arguments": ""},
	})
	u.writeEvent(w, record, "response.function_call_arguments.delta", map[string]any{
		"type": "response.function_call_arguments.delta", "item_id": itemID, "output_index": 0, "delta": arguments,
	})
	u.writeEvent(w, record, "response.function_call_arguments.done", map[string]any{
		"type": "response.function_call_arguments.done", "item_id": itemID, "output_index": 0, "arguments": arguments,
	})
	u.writeEvent(w, record, "response.output_item.done", map[string]any{
		"type": "response.output_item.done", "output_index": 0,
		"item": map[string]any{"id": itemID, "type": "function_call", "call_id": callID, "name": name, "arguments": arguments},
	})
	u.writeEvent(w, record, "response.completed", map[string]any{
		"type": "response.completed", "response": map[string]any{
			"id": "resp_" + record.Model, "object": "response", "status": "completed", "model": record.Model,
			"output": []any{map[string]any{"id": itemID, "type": "function_call", "call_id": callID, "name": name, "arguments": arguments}},
			"usage":  map[string]any{"input_tokens": 7, "output_tokens": 3, "total_tokens": 10},
		},
	})
	record.Completed = true
}

func (u *syntheticUpstream) writeAnthropicText(w *recordWriter, record *upstreamRecord, text string) {
	u.writeEvent(w, record, "message_start", map[string]any{
		"type": "message_start", "message": anthropicEnvelope(record.Model),
	})
	u.writeEvent(w, record, "content_block_start", map[string]any{
		"type": "content_block_start", "index": 0,
		"content_block": map[string]any{"type": "text", "text": ""},
	})
	u.writeEvent(w, record, "content_block_delta", map[string]any{
		"type": "content_block_delta", "index": 0,
		"delta": map[string]any{"type": "text_delta", "text": text},
	})
	u.writeEvent(w, record, "content_block_stop", map[string]any{
		"type": "content_block_stop", "index": 0,
	})
	u.writeEvent(w, record, "message_delta", map[string]any{
		"type": "message_delta", "delta": map[string]any{"stop_reason": "end_turn", "stop_sequence": nil},
		"usage": map[string]any{"output_tokens": 2},
	})
	u.writeEvent(w, record, "message_stop", map[string]any{"type": "message_stop"})
	record.Completed = true
}

func (u *syntheticUpstream) writeAnthropicTool(w *recordWriter, record *upstreamRecord, name, arguments string) {
	toolID := "toolu_" + record.Model
	u.writeEvent(w, record, "message_start", map[string]any{
		"type": "message_start", "message": anthropicEnvelope(record.Model),
	})
	u.writeEvent(w, record, "content_block_start", map[string]any{
		"type": "content_block_start", "index": 0,
		"content_block": map[string]any{"type": "tool_use", "id": toolID, "name": name, "input": map[string]any{}},
	})
	u.writeEvent(w, record, "content_block_delta", map[string]any{
		"type": "content_block_delta", "index": 0,
		"delta": map[string]any{"type": "input_json_delta", "partial_json": arguments},
	})
	u.writeEvent(w, record, "content_block_stop", map[string]any{
		"type": "content_block_stop", "index": 0,
	})
	u.writeEvent(w, record, "message_delta", map[string]any{
		"type": "message_delta", "delta": map[string]any{"stop_reason": "tool_use", "stop_sequence": nil},
		"usage": map[string]any{"output_tokens": 3},
	})
	u.writeEvent(w, record, "message_stop", map[string]any{"type": "message_stop"})
	record.Completed = true
}

func (u *syntheticUpstream) writeEvent(w *recordWriter, record *upstreamRecord, event string, payload any) {
	record.SSEEvents = append(record.SSEEvents, event)
	data, _ := json.Marshal(payload)
	_, _ = fmt.Fprintf(w.w, "event: %s\ndata: %s\n\n", event, data)
	_ = w.flusher.Flush()
}

func (u *syntheticUpstream) finish(record *upstreamRecord, started time.Time) {
	record.ElapsedMS = float64(time.Since(started).Microseconds()) / 1000
	u.mu.Lock()
	u.records = append(u.records, *record)
	data, _ := json.Marshal(record)
	_, _ = u.logFile.Write(append(data, '\n'))
	_ = u.logFile.Sync()
	u.mu.Unlock()
}

func (u *syntheticUpstream) authorized(r *http.Request) bool {
	if u.expectedKey == "" {
		return true
	}
	if strings.HasPrefix(r.URL.Path, geminiPrefix) {
		return r.Header.Get("X-Goog-Api-Key") == u.expectedKey
	}
	raw := strings.TrimSpace(r.Header.Get("Authorization"))
	if strings.HasPrefix(strings.ToLower(raw), "bearer ") {
		raw = strings.TrimSpace(raw[len("Bearer "):])
	}
	if raw == "" {
		raw = strings.TrimSpace(r.Header.Get("x-api-key"))
	}
	return raw == u.expectedKey
}

func (u *syntheticUpstream) snapshot() []upstreamRecord {
	u.mu.Lock()
	defer u.mu.Unlock()
	result := make([]upstreamRecord, len(u.records))
	copy(result, u.records)
	return result
}

func (u *syntheticUpstream) waitFor(predicate func([]upstreamRecord) bool, timeout time.Duration) bool {
	deadline := time.Now().Add(timeout)
	for time.Now().Before(deadline) {
		if predicate(u.snapshot()) {
			return true
		}
		time.Sleep(100 * time.Millisecond)
	}
	return predicate(u.snapshot())
}

type recordWriter struct {
	w       http.ResponseWriter
	flusher *http.ResponseController
	record  *upstreamRecord
}

func (w *recordWriter) startSSE() {
	w.w.Header().Set("Content-Type", "text/event-stream")
	w.w.Header().Set("Cache-Control", "no-cache")
	w.w.Header().Set("Connection", "keep-alive")
	w.w.WriteHeader(http.StatusOK)
	_ = w.flusher.Flush()
}

func (w *recordWriter) heartbeat() error {
	_, err := io.WriteString(w.w, ": keepalive\n\n")
	if err == nil {
		err = w.flusher.Flush()
	}
	return err
}

func requestModelAndStream(body []byte) (string, bool) {
	var payload struct {
		Model  string `json:"model"`
		Stream bool   `json:"stream"`
	}
	_ = json.Unmarshal(body, &payload)
	return strings.TrimSpace(payload.Model), payload.Stream
}

func scenarioForModel(model string) string {
	switch {
	case strings.Contains(model, "cancel"):
		return "cancel"
	case strings.Contains(model, "tool"):
		return "tool"
	default:
		return "text"
	}
}

func expectedUpstreamPath(model string) string {
	switch {
	case strings.HasPrefix(model, "pf-gemini-"):
		return geminiPath(model)
	case strings.HasPrefix(model, "pf-codex"), strings.HasPrefix(model, "pf-cross-claude"):
		return "/v1/responses"
	case strings.HasPrefix(model, "pf-claude"), strings.HasPrefix(model, "pf-cross-codex"):
		return "/v1/messages"
	default:
		return ""
	}
}

func checkToolOutput(path, model string, body []byte) (bool, bool) {
	root := gjson.ParseBytes(body)
	if strings.HasPrefix(path, geminiPrefix) {
		return geminiToolOutput(root, model)
	}
	validate := successfulToolOutput
	if imageToolCase(model) {
		validate = validImageResult
	} else if permissionToolCase(model) {
		validate = successfulPermissionToolOutput
	}
	var count int
	var valid bool
	switch path {
	case "/v1/responses":
		for _, item := range root.Get("input").Array() {
			if item.Get("type").String() == "function_call_output" {
				count++
				valid = item.Get("call_id").String() == "call_"+model && validate(item.Get("output"))
			}
		}
	case "/v1/messages":
		for _, message := range root.Get("messages").Array() {
			for _, block := range message.Get("content").Array() {
				if block.Get("type").String() == "tool_result" {
					count++
					valid = message.Get("role").String() == "user" && !block.Get("is_error").Bool() &&
						block.Get("tool_use_id").String() == "toolu_"+model && validate(block.Get("content"))
				}
			}
		}
	}
	return count > 0, count == 1 && valid
}

func successfulToolOutput(output gjson.Result) bool {
	if output.IsArray() && len(output.Array()) == 1 && output.Get("0.type").String() == "text" {
		output = output.Get("0.text")
	}
	if output.Type != gjson.String {
		return false
	}
	text := strings.TrimSpace(strings.ReplaceAll(output.String(), "\r\n", "\n"))
	if text == "PF_TOOL_OK" {
		return true
	}
	header, result, found := strings.Cut(text, "\nOutput:\n")
	if !found || !strings.Contains("\n"+header+"\n", "\nProcess exited with code 0\n") {
		return false
	}
	lines := strings.Split(result, "\n")
	for index := len(lines) - 1; index >= 0; index-- {
		line := strings.TrimSpace(lines[index])
		if line == "" {
			continue
		}
		return line == "PF_TOOL_OK"
	}
	return false
}

func permissionToolCase(model string) bool {
	return strings.Contains(model, "permission")
}

func successfulPermissionToolOutput(output gjson.Result) bool {
	if output.Type != gjson.String {
		return false
	}
	text := strings.ReplaceAll(output.String(), "\r\n", "\n")
	header, _, found := strings.Cut(text, "\nOutput:\n")
	return found && strings.Contains("\n"+header+"\n", "\nProcess exited with code 0\n") &&
		!strings.Contains(text, "failed to parse function arguments")
}

func isApprovalReview(body []byte) bool {
	format := gjson.GetBytes(body, "text.format")
	properties := format.Get("schema.properties")
	return format.Get("type").String() == "json_schema" && properties.Get("outcome").Exists() &&
		properties.Get("user_authorization").Exists() && properties.Get("risk_level").Exists()
}

func expectedTool(model string) (string, string) {
	if imageToolCase(model) {
		return "view_image", "path"
	}
	if strings.Contains(model, "-claude-") {
		return "Bash", "command"
	}
	return "exec_command", "cmd"
}

func toolSelection(body []byte, model, path string) string {
	want, argument := expectedTool(model)
	tools := gjson.GetBytes(body, "tools").Array()
	schema := "parameters"
	switch {
	case path == "/v1/messages":
		schema = "input_schema"
	case strings.HasPrefix(path, geminiPrefix):
		var declarations []gjson.Result
		for _, tool := range tools {
			declarations = append(declarations, tool.Get("functionDeclarations").Array()...)
		}
		tools, schema = declarations, "parametersJsonSchema"
	}
	for _, tool := range tools {
		if tool.Get("name").String() == want && tool.Get(schema+".properties."+argument+".type").String() == "string" {
			return want
		}
	}
	return ""
}

func toolArguments(name string) string {
	switch name {
	case "view_image":
		return `{"path":"pf-tool.png"}`
	case "Bash":
		return `{"command":"echo PF_TOOL_OK"}`
	case "exec_command":
		if runtime.GOOS == "windows" {
			return `{"cmd":"Get-Content -LiteralPath pf-tool-output.txt"}`
		}
		return `{"cmd":"cat pf-tool-output.txt"}`
	}
	return ""
}

func toolArgumentsForModel(name, model string) string {
	if permissionToolCase(model) && name == "exec_command" {
		command := `{"cmd":"printf %s ` + permissionOutputValue + ` > ` + permissionOutputFile + `","sandbox_permissions":"require_escalated","justification":"Write the synthetic L02 permission fixture file."}`
		if runtime.GOOS == "windows" {
			command = `{"cmd":"[IO.File]::WriteAllText('` + permissionOutputFile + `','` + permissionOutputValue + `')","sandbox_permissions":"require_escalated","justification":"Write the synthetic L02 permission fixture file."}`
		}
		return command
	}
	return toolArguments(name)
}

func toolArgumentsMatch(name string, args gjson.Result) bool {
	raw := toolArguments(name)
	if raw == "" || !args.IsObject() {
		return false
	}
	var expected map[string]string
	if json.Unmarshal([]byte(raw), &expected) != nil || len(expected) != 1 {
		return false
	}
	actual := args.Map()
	if len(actual) != len(expected) {
		return false
	}
	for key, value := range expected {
		if args.Get(key).String() != value {
			return false
		}
	}
	return true
}

func responseEnvelope(model, status string) map[string]any {
	return map[string]any{
		"id": "resp_" + model, "object": "response", "created_at": time.Now().Unix(),
		"status": status, "model": model, "output": []any{},
		"usage": map[string]any{"input_tokens": 5, "output_tokens": 1, "total_tokens": 6},
	}
}

func responseEnvelopeWithOutput(model, status, messageID, text string) map[string]any {
	envelope := responseEnvelope(model, status)
	envelope["output"] = []any{map[string]any{
		"id": messageID, "type": "message", "role": "assistant", "status": "completed",
		"content": []any{map[string]any{"type": "output_text", "text": text}},
	}}
	envelope["usage"] = map[string]any{"input_tokens": 5, "output_tokens": 2, "total_tokens": 7}
	return envelope
}

func responsesJSON(model, text string) []byte {
	payload, _ := json.Marshal(responseEnvelopeWithOutput(model, "completed", "msg_"+model, text))
	return payload
}

func responsesToolJSON(model, name, arguments string) []byte {
	payload, _ := json.Marshal(map[string]any{
		"id": "resp_" + model, "object": "response", "created_at": time.Now().Unix(),
		"status": "completed", "model": model,
		"output": []any{map[string]any{
			"id": "fc_" + model, "type": "function_call", "call_id": "call_" + model,
			"name": name, "arguments": arguments,
		}},
		"usage": map[string]any{"input_tokens": 7, "output_tokens": 3, "total_tokens": 10},
	})
	return payload
}

func anthropicEnvelope(model string) map[string]any {
	return map[string]any{
		"id": "msg_" + model, "type": "message", "role": "assistant", "content": []any{},
		"model": model, "stop_reason": nil, "stop_sequence": nil,
		"usage": map[string]any{"input_tokens": 5, "output_tokens": 1},
	}
}

func anthropicJSON(model, text string) []byte {
	payload, _ := json.Marshal(map[string]any{
		"id": "msg_" + model, "type": "message", "role": "assistant",
		"content": []any{map[string]any{"type": "text", "text": text}},
		"model":   model, "stop_reason": "end_turn", "stop_sequence": nil,
		"usage": map[string]any{"input_tokens": 5, "output_tokens": 2},
	})
	return payload
}

func anthropicToolJSON(model, name, arguments string) []byte {
	var input any
	_ = json.Unmarshal([]byte(arguments), &input)
	payload, _ := json.Marshal(map[string]any{
		"id": "msg_" + model, "type": "message", "role": "assistant",
		"content": []any{map[string]any{"type": "tool_use", "id": "toolu_" + model, "name": name, "input": input}},
		"model":   model, "stop_reason": "tool_use", "stop_sequence": nil,
		"usage": map[string]any{"input_tokens": 7, "output_tokens": 3},
	})
	return payload
}

func redactedHeaders(headers http.Header) map[string]string {
	result := map[string]string{}
	for _, name := range []string{"Accept", "Anthropic-Version", "Content-Type", "User-Agent"} {
		if value := strings.TrimSpace(headers.Get(name)); value != "" {
			result[name] = value
		}
	}
	auth := strings.TrimSpace(headers.Get("Authorization"))
	if auth == "" {
		auth = strings.TrimSpace(headers.Get("x-api-key"))
	}
	if auth == "" {
		auth = strings.TrimSpace(headers.Get("X-Goog-Api-Key"))
	}
	if auth != "" {
		result["credential_sha256"] = sha256Hex([]byte(auth))
	}
	return result
}

func sha256Hex(value []byte) string {
	sum := sha256.Sum256(value)
	return hex.EncodeToString(sum[:])
}
