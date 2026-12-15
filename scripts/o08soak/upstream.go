package main

import (
	"encoding/json"
	"fmt"
	"net/http"
	"sync"
	"time"
)

type syntheticUpstream struct {
	mu       sync.Mutex
	counters upstreamSnapshot
}

func newSyntheticUpstream() *syntheticUpstream {
	return &syntheticUpstream{counters: upstreamSnapshot{ByPath: map[string]int64{}}}
}

func (u *syntheticUpstream) record(path string) {
	u.mu.Lock()
	defer u.mu.Unlock()
	u.counters.Requests++
	u.counters.ByPath[path]++
	switch path {
	case "/v1/chat/completions":
		u.counters.ChatRequests++
	case "/v1/responses":
		u.counters.Responses++
	case "/v1/models":
		u.counters.ModelsRequests++
	}
}

func (u *syntheticUpstream) recordStream() {
	u.mu.Lock()
	u.counters.StreamRequests++
	u.mu.Unlock()
}

func (u *syntheticUpstream) recordCancellation() {
	u.mu.Lock()
	u.counters.Cancellations++
	u.mu.Unlock()
}

func (u *syntheticUpstream) statsSnapshot() upstreamSnapshot {
	u.mu.Lock()
	defer u.mu.Unlock()
	result := u.counters
	result.ByPath = make(map[string]int64, len(u.counters.ByPath))
	for path, count := range u.counters.ByPath {
		result.ByPath[path] = count
	}
	return result
}

func (u *syntheticUpstream) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	u.record(r.URL.Path)
	switch r.URL.Path {
	case "/v1/models":
		writeJSON(w, http.StatusOK, map[string]any{
			"object": "list",
			"data": []any{map[string]any{
				"id": "o08-synthetic-model", "object": "model", "created": time.Now().Unix(),
			}},
		})
	case "/v1/chat/completions":
		var request struct {
			Model  string `json:"model"`
			Stream bool   `json:"stream"`
		}
		if err := json.NewDecoder(r.Body).Decode(&request); err != nil {
			writeJSON(w, http.StatusBadRequest, map[string]any{"error": map[string]any{"message": "invalid synthetic request"}})
			return
		}
		if request.Model == "" {
			request.Model = "o08-synthetic-model"
		}
		if request.Stream {
			u.recordStream()
			u.streamChat(w, r, request.Model)
			return
		}
		writeJSON(w, http.StatusOK, map[string]any{
			"id": "chatcmpl-o08", "object": "chat.completion", "created": time.Now().Unix(), "model": request.Model,
			"choices": []any{map[string]any{
				"index": 0, "message": map[string]any{"role": "assistant", "content": "o08 synthetic response"},
				"finish_reason": "stop",
			}},
			"usage": map[string]any{"prompt_tokens": 5, "completion_tokens": 3, "total_tokens": 8},
		})
	case "/v1/responses":
		var request struct {
			Model  string `json:"model"`
			Stream bool   `json:"stream"`
		}
		if err := json.NewDecoder(r.Body).Decode(&request); err != nil {
			writeJSON(w, http.StatusBadRequest, map[string]any{"error": map[string]any{"message": "invalid synthetic request"}})
			return
		}
		if request.Model == "" {
			request.Model = "o08-synthetic-model"
		}
		if request.Stream {
			u.recordStream()
			u.streamResponse(w, r, request.Model)
			return
		}
		writeJSON(w, http.StatusOK, responseObject(request.Model, "o08 synthetic response"))
	default:
		writeJSON(w, http.StatusNotFound, map[string]any{"error": map[string]any{"message": "synthetic upstream path not found"}})
	}
}

func responseObject(model, text string) map[string]any {
	return map[string]any{
		"id": "resp_o08", "object": "response", "created_at": time.Now().Unix(), "status": "completed", "model": model,
		"output": []any{map[string]any{
			"id": "msg_o08", "type": "message", "role": "assistant", "status": "completed",
			"content": []any{map[string]any{"type": "output_text", "text": text, "annotations": []any{}}},
		}},
		"usage": map[string]any{"input_tokens": 5, "output_tokens": 3, "total_tokens": 8},
	}
}

func (upstream *syntheticUpstream) streamChat(w http.ResponseWriter, r *http.Request, model string) {
	w.Header().Set("Content-Type", "text/event-stream")
	w.Header().Set("Cache-Control", "no-cache")
	w.WriteHeader(http.StatusOK)
	flusher, _ := w.(http.Flusher)
	for index, delta := range []string{"o08 ", "synthetic ", "response"} {
		select {
		case <-r.Context().Done():
			upstream.recordCancellation()
			return
		case <-time.After(75 * time.Millisecond):
		}
		payload := map[string]any{
			"id": "chatcmpl-o08", "object": "chat.completion.chunk", "created": time.Now().Unix(), "model": model,
			"choices": []any{map[string]any{"index": 0, "delta": map[string]any{"role": "assistant", "content": delta}}},
		}
		data, _ := json.Marshal(payload)
		_, _ = fmt.Fprintf(w, "data: %s\n\n", data)
		if flusher != nil {
			flusher.Flush()
		}
		if index == 2 {
			break
		}
	}
	final, _ := json.Marshal(map[string]any{
		"id": "chatcmpl-o08", "object": "chat.completion.chunk", "created": time.Now().Unix(), "model": model,
		"choices": []any{map[string]any{"index": 0, "delta": map[string]any{}, "finish_reason": "stop"}},
		"usage":   map[string]any{"prompt_tokens": 5, "completion_tokens": 3, "total_tokens": 8},
	})
	_, _ = fmt.Fprintf(w, "data: %s\n\ndata: [DONE]\n\n", final)
	if flusher != nil {
		flusher.Flush()
	}
}

func (upstream *syntheticUpstream) streamResponse(w http.ResponseWriter, r *http.Request, model string) {
	w.Header().Set("Content-Type", "text/event-stream")
	w.Header().Set("Cache-Control", "no-cache")
	w.WriteHeader(http.StatusOK)
	flusher, _ := w.(http.Flusher)
	events := []struct {
		name string
		body map[string]any
	}{
		{"response.created", map[string]any{"type": "response.created", "response": responseObject(model, "")}},
		{"response.output_text.delta", map[string]any{"type": "response.output_text.delta", "item_id": "msg_o08", "output_index": 0, "content_index": 0, "delta": "o08 synthetic response"}},
		{"response.completed", map[string]any{"type": "response.completed", "response": responseObject(model, "o08 synthetic response")}},
	}
	for _, event := range events {
		select {
		case <-r.Context().Done():
			upstream.recordCancellation()
			return
		case <-time.After(75 * time.Millisecond):
		}
		data, _ := json.Marshal(event.body)
		_, _ = fmt.Fprintf(w, "event: %s\ndata: %s\n\n", event.name, data)
		if flusher != nil {
			flusher.Flush()
		}
	}
	_, _ = fmt.Fprint(w, "data: [DONE]\n\n")
	if flusher != nil {
		flusher.Flush()
	}
}

func writeJSON(w http.ResponseWriter, status int, value any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(value)
}
