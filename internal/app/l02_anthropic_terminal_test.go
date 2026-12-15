package app

import (
	"io"
	"net/http"
	"os"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/tidwall/gjson"
)

func TestL02AnthropicTruncatedSSEProxyDoesNotReturnSuccess(t *testing.T) {
	raw, err := os.ReadFile("../protocol/testdata/l02-replay-v1.json")
	if err != nil {
		t.Fatal(err)
	}
	var frames []string
	for _, frame := range gjson.GetBytes(raw, "streams.anthropic").Array() {
		frames = append(frames, frame.String())
	}
	for _, item := range []struct {
		name   string
		frames int
		valid  bool
	}{
		{"truncated_text", 3, false},
		{"missing_message_stop", 5, false},
		{"complete", 6, true},
	} {
		t.Run(item.name, func(t *testing.T) {
			var hits atomic.Int32
			upstream := newTestHTTPServer(t, http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
				hits.Add(1)
				body, _ := io.ReadAll(request.Body)
				if request.URL.Path != "/v1/messages" || gjson.GetBytes(body, "stream").Bool() {
					writer.WriteHeader(http.StatusBadRequest)
					return
				}
				writer.Header().Set("Content-Type", "text/event-stream")
				_, _ = io.WriteString(writer, strings.Join(frames[:item.frames], ""))
			}))
			env := setupProxyTestEnv(t, []testChannel{{name: "l02-terminal", upstreamProtocol: "anthropic", models: "contract-model"}}, map[int]string{0: upstream.URL})
			response := doProxyRequest(t, env.engine, "/v1/chat/completions", map[string]any{
				"model": "contract-model", "stream": false,
				"messages": []map[string]string{{"role": "user", "content": "contract-user"}},
			}, nil)
			if item.valid {
				if response.Code != http.StatusOK || gjson.GetBytes(response.Body.Bytes(), "choices.0.message.content").String() != "contract-answer" || gjson.GetBytes(response.Body.Bytes(), "choices.0.finish_reason").String() != "stop" {
					t.Fatalf("complete SSE failed: status=%d body=%s", response.Code, response.Body.String())
				}
				if hits.Load() != 1 {
					t.Fatalf("complete response replayed %d times", hits.Load())
				}
			} else {
				if response.Code >= 200 && response.Code < 300 {
					t.Fatalf("truncated upstream falsely succeeded: status=%d body=%s", response.Code, response.Body.String())
				}
				if strings.Contains(response.Body.String(), "contract-answer") {
					t.Fatalf("partial answer exposed as an error response: %s", response.Body.String())
				}
			}
			if hits.Load() == 0 {
				t.Fatal("contract did not reach the Anthropic upstream")
			}
		})
	}
}
