package app

import (
	"encoding/json"
	"io"
	"net/http"
	"sync/atomic"
	"testing"

	"github.com/tidwall/gjson"
	"github.com/yzgolden86/PivotFlow/internal/model"
)

func TestL02ReplayAnthropicNonStreamUsesNativeResponsesJSON(t *testing.T) {
	var hits atomic.Int32
	observed := make(chan []byte, 1)
	upstream := newTestHTTPServer(t, http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
		hits.Add(1)
		raw, _ := io.ReadAll(request.Body)
		select {
		case observed <- raw:
		default:
		}
		writer.Header().Set("Content-Type", "application/json")
		if request.URL.Path != "/v1/responses" || gjson.GetBytes(raw, "stream").Bool() {
			writer.WriteHeader(http.StatusBadRequest)
			_, _ = io.WriteString(writer, `{"error":{"code":"invalid_request","message":"this contract requires non-stream Responses JSON"}}`)
			return
		}
		_, _ = io.WriteString(writer, `{"id":"resp_contract","object":"response","created_at":1796947200,"status":"completed","model":"contract-model","output":[{"id":"msg_contract","type":"message","role":"assistant","status":"completed","content":[{"type":"output_text","text":"contract-answer","annotations":[]}]}],"usage":{"input_tokens":3,"output_tokens":5,"total_tokens":8}}`)
	}))
	t.Cleanup(upstream.Close)
	env := setupProxyTestEnv(t, []testChannel{{name: "l02-native-responses", upstreamProtocol: "codex", protocolTransformMode: model.ProtocolTransformModeLocal, models: "contract-model"}}, map[int]string{0: upstream.URL})
	response := doProxyRequest(t, env.engine, "/v1/messages", map[string]any{
		"model": "contract-model", "stream": false, "max_tokens": 64,
		"messages": []map[string]string{{"role": "user", "content": "contract-user"}},
	}, nil)
	if response.Code != http.StatusOK {
		t.Fatalf("status=%d body=%s", response.Code, response.Body.String())
	}
	if !json.Valid(response.Body.Bytes()) || gjson.GetBytes(response.Body.Bytes(), "content.0.text").String() != "contract-answer" || gjson.GetBytes(response.Body.Bytes(), "stop_reason").String() != "end_turn" {
		t.Fatalf("invalid Anthropic JSON completion: %s", response.Body.String())
	}
	if gjson.GetBytes(response.Body.Bytes(), "usage.input_tokens").Int() != 3 || gjson.GetBytes(response.Body.Bytes(), "usage.output_tokens").Int() != 5 {
		t.Fatalf("usage changed: %s", response.Body.String())
	}
	if hits.Load() != 1 {
		t.Fatalf("request replayed %d times", hits.Load())
	}
	select {
	case raw := <-observed:
		if gjson.GetBytes(raw, "model").String() != "contract-model" || gjson.GetBytes(raw, "stream").Bool() {
			t.Fatalf("unexpected upstream body: %s", raw)
		}
	default:
		t.Fatal("upstream request was not observed")
	}
}
