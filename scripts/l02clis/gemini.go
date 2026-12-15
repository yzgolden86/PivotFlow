package main

import (
	"encoding/json"
	"fmt"
	"net/http"
	"strings"

	"github.com/tidwall/gjson"
)

const geminiPrefix = "/v1beta/models/"
const geminiStreamSuffix = ":streamGenerateContent"

func geminiPath(model string) string {
	return geminiPrefix + model + geminiStreamSuffix
}

func parseGeminiRequest(request *http.Request, body []byte, record *upstreamRecord) bool {
	model := strings.TrimSuffix(strings.TrimPrefix(record.Path, geminiPrefix), geminiStreamSuffix)
	record.Model = model
	record.Stream = record.Path == geminiPath(model) && record.RawQuery == "alt=sse"
	root := gjson.ParseBytes(body)
	return request.Method == http.MethodPost && record.Stream && strings.HasPrefix(model, "pf-gemini-") &&
		json.Valid(body) && root.Get("contents.#").Int() > 0 && !root.Get("stream").Exists()
}

func geminiToolOutput(root gjson.Result, model string) (bool, bool) {
	name, _ := expectedTool(model)
	var call, response, image gjson.Result
	var calls, results int
	for _, content := range root.Get("contents").Array() {
		parts := content.Get("parts").Array()
		for index, part := range parts {
			if candidate := part.Get("functionCall"); candidate.Exists() && content.Get("role").String() == "model" {
				calls++
				call = candidate
			}
			if candidate := part.Get("functionResponse"); candidate.Exists() {
				results++
				if calls != 1 || content.Get("role").String() != "user" {
					return true, false
				}
				response = candidate
				if index+1 < len(parts) {
					image = parts[index+1].Get("inline_data")
				}
			}
		}
	}
	if results == 0 {
		return false, false
	}
	if calls != 1 || results != 1 || call.Get("name").String() != name || response.Get("name").String() != name ||
		call.Get("id").String() != response.Get("id").String() || response.Get("response.error").Exists() {
		return true, false
	}
	if !toolArgumentsMatch(name, call.Get("args")) {
		return true, false
	}
	if imageToolCase(model) {
		return true, call.Get("id").String() != "" &&
			image.Get("mime_type").String() == "image/png" && matchesImageFixture(image.Get("data").String())
	}
	return true, successfulToolOutput(response.Get("response.result"))
}

func writeGeminiFrame(writer *recordWriter, part map[string]any, finish bool) {
	record := writer.record
	candidate := map[string]any{"index": 0, "content": map[string]any{"role": "model", "parts": []any{part}}}
	frame := map[string]any{"candidates": []any{candidate}, "modelVersion": record.Model, "responseId": fmt.Sprintf("pf-%d", record.ID)}
	if finish {
		candidate["finishReason"] = "STOP"
		frame["usageMetadata"] = map[string]int{"promptTokenCount": 5, "candidatesTokenCount": 2, "totalTokenCount": 7}
	}
	payload, err := json.Marshal(frame)
	if err == nil {
		_, err = fmt.Fprintf(writer.w, "data: %s\n\n", payload)
	}
	if err == nil {
		err = writer.flusher.Flush()
	}
	if err != nil {
		record.Error = err.Error()
		return
	}
	record.SSEEvents = append(record.SSEEvents, "generateContent")
	record.Completed = finish
}
