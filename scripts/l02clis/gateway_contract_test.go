package main

import (
	"bufio"
	"bytes"
	"encoding/json"
	"flag"
	"fmt"
	"io"
	"mime"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/gorilla/websocket"
	"github.com/tidwall/gjson"
	"github.com/tidwall/sjson"
	"github.com/yzgolden86/PivotFlow/internal/protocol"
	"github.com/yzgolden86/PivotFlow/internal/testutil/l02replay"
)

var gatewayBinary = flag.String("l02-service-binary", "", "existing local PivotFlow binary for the L02 gateway replay")
var curlBinary = flag.String("l02-curl-binary", "", "use a local curl executable for all non-streaming requests")

type gatewayProtocol struct {
	name, path, text, finish, terminal, input, output string
}

var gatewayProtocols = []gatewayProtocol{
	{"openai", "/v1/chat/completions", "choices.0.message.content", "choices.0.finish_reason", "stop", "usage.prompt_tokens", "usage.completion_tokens"},
	{"codex", "/v1/responses", `output.#(type=="message").content.#(type=="output_text").text`, "status", "completed", "usage.input_tokens", "usage.output_tokens"},
	{"anthropic", "/v1/messages", `content.#(type=="text").text`, "stop_reason", "end_turn", "usage.input_tokens", "usage.output_tokens"},
	{"gemini", "/v1beta/models/{model}:generateContent", "candidates.0.content.parts.0.text", "candidates.0.finishReason", "STOP", "usageMetadata.promptTokenCount", "usageMetadata.candidatesTokenCount"},
}

func startReplayGateway(test *testing.T) *adminClient {
	test.Helper()
	output := test.TempDir()
	if err := prepareOutput(output); err != nil {
		test.Fatal(err)
	}
	binary := *gatewayBinary
	if binary == "" {
		binary = filepath.Join(output, "pivotflow-replay.exe")
		build := exec.CommandContext(test.Context(), "go", "build", "-p", "2", "-tags", "sonic", "-mod=readonly", "-o", binary, "../..")
		build.Env = append(os.Environ(), "GOPROXY=off", "GOSUMDB=off", "GOTOOLCHAIN=local")
		if result, err := build.CombinedOutput(); err != nil {
			test.Fatalf("build gateway: %v: %s", err, result)
		}
	}
	binary, err := filepath.Abs(binary)
	if err != nil {
		test.Fatal(err)
	}
	digest, err := sha256File(binary)
	if err != nil {
		test.Fatal(err)
	}
	test.Logf("gateway SHA-256 %s", digest)
	data := filepath.Join(output, "data")
	if err := prepareIsolatedDatabase(filepath.Join(data, "pivotflow.db")); err != nil {
		test.Fatal(err)
	}
	port, err := reserveLoopbackPort()
	if err != nil {
		test.Fatal(err)
	}
	password, err := randomBase64URL(24)
	if err != nil {
		test.Fatal(err)
	}
	masterKey, err := randomBase64URL(32)
	if err != nil {
		test.Fatal(err)
	}
	service, err := startService(data, output, binary, port, password, masterKey)
	if err != nil {
		test.Fatal(err)
	}
	test.Cleanup(func() { _ = service.stop() })
	admin := newAdminClient(fmt.Sprintf("http://127.0.0.1:%d", port))
	admin.client.CheckRedirect = func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }
	test.Cleanup(admin.client.CloseIdleConnections)
	if err := service.waitReady(admin.baseURL, 30*time.Second); err != nil {
		test.Fatal(err)
	}
	if err := admin.login(password); err != nil {
		test.Fatal(err)
	}
	for _, key := range []string{modelCatalogSyncSettingKey, channelCheckSettingKey, autoUpdateSettingKey} {
		if value, err := admin.getSettingValue(key); err != nil || value != "0" {
			test.Fatalf("isolation setting %s=%q: %v", key, value, err)
		}
	}
	return admin
}

func TestL02CompiledGateway(test *testing.T) {
	corpus, err := l02replay.Load(filepath.Join("..", "..", "internal", "protocol", "testdata", "l02-replay-v1.json"))
	if err != nil {
		test.Fatal(err)
	}
	admin := startReplayGateway(test)
	if *curlBinary != "" {
		version, err := exec.CommandContext(test.Context(), *curlBinary, "-q", "--version").Output()
		if err != nil {
			test.Fatal(err)
		}
		test.Logf("non-stream client %s", bytes.SplitN(version, []byte("\n"), 2)[0])
	}
	for _, upstream := range gatewayProtocols {
		for _, client := range gatewayProtocols {
			test.Run(client.name+"_to_"+upstream.name, func(test *testing.T) {
				replayHTTP(test, admin, corpus, client, upstream, false)
			})
			test.Run("sse_"+client.name+"_to_"+upstream.name, func(test *testing.T) {
				replayHTTP(test, admin, corpus, client, upstream, true)
			})
		}
	}
	for _, scenario := range []string{"unavailable", "truncated", "cancel_reconnect", "native_retry", "native_truncated"} {
		test.Run("websocket_"+scenario, func(test *testing.T) {
			replayWebsocket(test, admin, scenario)
		})
	}
	if *codexTransportBinary != "" {
		for _, transport := range []string{"http", "websocket"} {
			test.Run("cli_"+transport, func(test *testing.T) {
				replayCodexTransport(test, admin, transport)
			})
		}
	}
}

func postReplay(test *testing.T, admin *adminClient, path, input, token string, streaming bool) (*http.Response, error) {
	test.Helper()
	request, err := http.NewRequestWithContext(test.Context(), http.MethodPost, admin.baseURL+path, strings.NewReader(input))
	if err != nil {
		return nil, err
	}
	request.Header.Set("Authorization", "Bearer "+token)
	request.Header.Set("Content-Type", "application/json")
	if streaming {
		request.Header.Set("Accept", "text/event-stream")
		return admin.client.Do(request)
	}
	if *curlBinary == "" {
		return admin.client.Do(request)
	}
	workspace := test.TempDir()
	if err := os.WriteFile(filepath.Join(workspace, "input.json"), []byte(input), 0o600); err != nil {
		return nil, err
	}
	command := exec.CommandContext(test.Context(), *curlBinary, "-q", "--noproxy", "*", "--silent", "--show-error", "--max-time", "20",
		"--http1.1", "--raw", "--include", "--header", "@-", "--data-binary", "@input.json", request.URL.String())
	command.Dir = workspace
	command.Env = cliEnvironment(workspace, nil)
	var headers bytes.Buffer
	if err := request.Header.Write(&headers); err != nil {
		return nil, err
	}
	command.Stdin = &headers
	raw, err := command.Output()
	if err != nil {
		return nil, err
	}
	return http.ReadResponse(bufio.NewReader(bytes.NewReader(raw)), request)
}

func (target gatewayProtocol) endpoint(model string, streaming bool) string {
	if streaming && target.name == "gemini" {
		return "/v1beta/models/" + model + ":streamGenerateContent?alt=sse"
	}
	return strings.Replace(target.path, "{model}", model, 1)
}

func replayHTTP(test *testing.T, admin *adminClient, corpus l02replay.Corpus, client, upstream gatewayProtocol, streaming bool) {
	model := "replay-" + client.name + "-" + upstream.name
	if streaming {
		model += "-sse"
	}
	input := strings.ReplaceAll(string(corpus.Requests[protocol.Protocol(client.name)]), "source-model", model)
	var err error
	if client.name == "gemini" {
		input, err = sjson.Delete(input, "model")
	} else if streaming {
		input, err = sjson.Set(input, "stream", true)
	}
	if err != nil {
		test.Fatal(err)
	}
	upstreamProtocol := protocol.Protocol(upstream.name)
	var attempts atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
		attempts.Add(1)
		raw, err := io.ReadAll(http.MaxBytesReader(writer, request.Body, 1<<20))
		path := upstream.endpoint(model, streaming)
		if err != nil || request.Method != http.MethodPost || request.URL.RequestURI() != path || !json.Valid(raw) {
			test.Errorf("unexpected upstream %s %s, want POST %s, read error %v", request.Method, request.URL.RequestURI(), path, err)
			http.Error(writer, "unexpected request", http.StatusBadRequest)
			return
		}
		stream := gjson.GetBytes(raw, "stream")
		if upstream.name == "gemini" {
			if stream.Exists() {
				test.Error("Gemini must not receive a stream field")
			}
		} else if stream.Raw != fmt.Sprint(streaming) || gjson.GetBytes(raw, "model").String() != model {
			test.Errorf("expected model %s and stream=%t, got %s", model, streaming, raw)
		}
		for _, marker := range []string{"contract-user", "contract-system", "contract-tool-result", "lookup"} {
			if !bytes.Contains(raw, []byte(marker)) {
				test.Errorf("missing %s in upstream payload", marker)
			}
		}
		if streaming {
			writer.Header().Set("Content-Type", "text/event-stream")
			controller := http.NewResponseController(writer)
			for _, frame := range corpus.Streams[upstreamProtocol] {
				if _, err := io.WriteString(writer, strings.ReplaceAll(frame, "source-model", model)); err != nil {
					test.Error(err)
					return
				}
				if err := controller.Flush(); err != nil {
					test.Error(err)
					return
				}
			}
			return
		}
		writer.Header().Set("Content-Type", "application/json")
		_, _ = io.WriteString(writer, strings.ReplaceAll(string(corpus.Responses[upstreamProtocol]), "source-model", model))
	}))
	defer server.Close()
	channel, err := admin.createChannel(model, server.URL, "synthetic-loopback", []string{upstream.name}, "local", []string{model})
	if err != nil {
		test.Fatal(err)
	}
	token, err := admin.createToken(model, []string{model}, []string{client.name}, []int64{channel})
	if err != nil {
		test.Fatal(err)
	}
	response, err := postReplay(test, admin, client.endpoint(model, streaming), input, token, streaming)
	if err != nil {
		test.Fatal(err)
	}
	defer func() { _ = response.Body.Close() }()
	raw, err := io.ReadAll(io.LimitReader(response.Body, (1<<20)+1))
	media, _, mediaErr := mime.ParseMediaType(response.Header.Get("Content-Type"))
	if err != nil || mediaErr != nil || len(raw) > 1<<20 || response.StatusCode != http.StatusOK || attempts.Load() != 1 {
		test.Fatalf("status=%d type=%s transfer=%v attempts=%d read=%v body=%s", response.StatusCode, media, response.TransferEncoding, attempts.Load(), err, raw)
	}
	if streaming {
		if media != "text/event-stream" {
			test.Fatalf("expected SSE, got %s", media)
		}
		if err := l02replay.CheckStream(protocol.Protocol(client.name), string(raw)); err != nil {
			test.Fatal(err)
		}
		return
	}
	if media != "application/json" || !json.Valid(raw) {
		test.Fatalf("expected JSON, got %s: %s", media, raw)
	}
	result := gjson.ParseBytes(raw)
	if result.Get(client.text).String() != "contract-answer" || result.Get(client.finish).String() != client.terminal || result.Get(client.input).Raw != "3" || result.Get(client.output).Raw != "5" {
		test.Fatalf("unexpected completion or usage: %s", raw)
	}
}

func replayNativeChannel(test *testing.T, admin *adminClient, model string, attempts *atomic.Int32, truncate bool) int64 {
	test.Helper()
	server := httptest.NewServer(http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
		attempt := attempts.Add(1)
		if request.URL.Path != "/v1/responses" || !websocket.IsWebSocketUpgrade(request) {
			test.Errorf("unexpected native upstream request %s %s", request.Method, request.URL.Path)
			writer.WriteHeader(http.StatusBadRequest)
			return
		}
		upgrader := websocket.Upgrader{}
		connection, err := upgrader.Upgrade(writer, request, nil)
		if err != nil {
			test.Errorf("native upgrade: %v", err)
			return
		}
		defer func() { _ = connection.Close() }()
		_ = connection.SetReadDeadline(time.Now().Add(5 * time.Second))
		kind, raw, err := connection.ReadMessage()
		payload := gjson.ParseBytes(raw)
		if err != nil || kind != websocket.TextMessage || payload.Get("type").String() != "response.create" || payload.Get("stream").Raw != "true" || payload.Get("model").String() != model || !bytes.Contains(raw, []byte("initial-turn")) {
			test.Errorf("unexpected native request: %s (%v)", raw, err)
			return
		}
		if attempt == 1 && !truncate {
			return
		}
		delta := "recovered"
		if truncate {
			delta = "partial"
		}
		if err := connection.WriteJSON(map[string]string{"type": "response.output_text.delta", "delta": delta}); err != nil {
			test.Errorf("write native delta: %v", err)
			return
		}
		if !truncate {
			result := responseEnvelopeWithOutput(model, "completed", "msg_recovered", delta)
			if err := connection.WriteJSON(map[string]any{"type": "response.completed", "response": result}); err != nil {
				test.Errorf("write native completion: %v", err)
			}
		}
	}))
	test.Cleanup(server.Close)
	channel, err := admin.createChannelWithTransport(model, server.URL, "synthetic-loopback", []string{"codex"}, "local", []string{model}, true)
	if err != nil {
		test.Fatal(err)
	}
	return channel
}

type websocketObservations struct {
	attempts atomic.Int32
	hits     [2]atomic.Int32
	canceled chan struct{}
}

func replayBridgeChannels(test *testing.T, admin *adminClient, model, scenario string, observed *websocketObservations) []int64 {
	test.Helper()
	var channels []int64
	for index := range observed.hits {
		upstream := httptest.NewServer(http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
			observed.hits[index].Add(1)
			attempt := observed.attempts.Add(1)
			body, err := io.ReadAll(http.MaxBytesReader(writer, request.Body, 1<<20))
			payload := gjson.ParseBytes(body)
			if err != nil || request.Method != http.MethodPost || request.URL.Path != "/v1/responses" || payload.Get("model").String() != model || payload.Get("stream").Raw != "true" || payload.Get("type").Exists() {
				test.Errorf("invalid WebSocket to SSE request: %s %s", request.URL.Path, body)
				writer.WriteHeader(http.StatusBadRequest)
				return
			}
			if attempt == 1 && scenario == "unavailable" {
				writer.Header().Set("Content-Type", "application/json")
				writer.WriteHeader(http.StatusServiceUnavailable)
				_, _ = io.WriteString(writer, `{"error":{"message":"temporarily unavailable"}}`)
				return
			}
			stream := &recordWriter{w: writer, flusher: http.NewResponseController(writer)}
			stream.startSSE()
			if attempt == 1 {
				_, _ = io.WriteString(writer, "data: {\"type\":\"response.output_text.delta\",\"delta\":\"partial\"}\n\n")
				if err := stream.flusher.Flush(); err != nil {
					test.Errorf("flush partial response: %v", err)
				}
				if scenario == "cancel_reconnect" {
					select {
					case <-request.Context().Done():
						close(observed.canceled)
					case <-time.After(5 * time.Second):
						test.Error("upstream cancellation timed out")
					}
				}
				return
			}
			if scenario == "cancel_reconnect" && (!bytes.Contains(body, []byte("fresh-turn")) || bytes.Contains(body, []byte("initial-turn"))) {
				test.Errorf("reconnected turn retained the canceled request: %s", body)
			}
			upstreamFixture := syntheticUpstream{}
			upstreamFixture.writeResponsesText(stream, &upstreamRecord{Model: model}, "recovered")
		}))
		test.Cleanup(upstream.Close)
		channel, err := admin.createChannel(fmt.Sprintf("%s-%d", model, index), upstream.URL, "synthetic-loopback", []string{"codex"}, "local", []string{model})
		if err != nil {
			test.Fatal(err)
		}
		channels = append(channels, channel)
	}
	return channels
}

func replayWebsocket(test *testing.T, admin *adminClient, scenario string) {
	model := "replay-ws-" + scenario
	observed := websocketObservations{canceled: make(chan struct{})}
	var channels []int64
	if strings.HasPrefix(scenario, "native_") {
		channels = []int64{replayNativeChannel(test, admin, model, &observed.attempts, scenario == "native_truncated")}
	} else {
		channels = replayBridgeChannels(test, admin, model, scenario, &observed)
	}
	token, err := admin.createToken(model, []string{model}, []string{"codex"}, channels)
	if err != nil {
		test.Fatal(err)
	}
	connect := func(prompt string) *websocket.Conn {
		test.Helper()
		dialer := websocket.Dialer{HandshakeTimeout: 5 * time.Second}
		connection, response, err := dialer.DialContext(test.Context(), "ws"+strings.TrimPrefix(admin.baseURL, "http")+"/v1/responses", http.Header{"Authorization": {"Bearer " + token}})
		if response != nil {
			_ = response.Body.Close()
		}
		if err != nil {
			test.Fatal(err)
		}
		test.Cleanup(func() { _ = connection.Close() })
		if err := connection.SetReadDeadline(time.Now().Add(10 * time.Second)); err != nil {
			test.Fatal(err)
		}
		if err := connection.WriteJSON(map[string]any{"type": "response.create", "model": model, "input": []map[string]string{{"role": "user", "content": prompt}}}); err != nil {
			test.Fatal(err)
		}
		return connection
	}
	connection := connect("initial-turn")
	read := func() gjson.Result {
		test.Helper()
		kind, event, err := connection.ReadMessage()
		if err != nil || kind != websocket.TextMessage || !json.Valid(event) {
			test.Fatalf("unexpected WebSocket frame %d: %v", kind, err)
		}
		return gjson.ParseBytes(event)
	}
	if scenario != "unavailable" && scenario != "native_retry" {
		if event := read(); event.Get("type").String() != "response.output_text.delta" || event.Get("delta").String() != "partial" {
			test.Fatalf("missing committed output: %s", event.Raw)
		}
		if scenario == "truncated" || scenario == "native_truncated" {
			event := read()
			if event.Get("type").String() != "error" || event.Get("status").Int() != http.StatusBadRequest || event.Get("error.code").String() != "upstream_error" || observed.attempts.Load() != 1 {
				test.Fatalf("truncated stream terminal=%s attempts=%d", event.Raw, observed.attempts.Load())
			}
			return
		}
		_ = connection.Close()
		select {
		case <-observed.canceled:
		case <-time.After(6 * time.Second):
			test.Fatal("upstream did not observe client disconnect")
		}
		if observed.attempts.Load() != 1 {
			test.Fatal("canceled turn was retried")
		}
		connection = connect("fresh-turn")
	}
	var deltas []string
	for range 24 {
		event := read()
		switch event.Get("type").String() {
		case "response.output_text.delta":
			deltas = append(deltas, event.Get("delta").String())
		case "response.completed":
			if len(deltas) != 1 || deltas[0] != "recovered" || observed.attempts.Load() != 2 || event.Get("response.status").String() != "completed" {
				test.Fatalf("unexpected recovery: output=%v attempts=%d terminal=%s", deltas, observed.attempts.Load(), event.Raw)
			}
			if scenario == "unavailable" && (observed.hits[0].Load() != 1 || observed.hits[1].Load() != 1) {
				test.Fatal("503 did not switch to the alternate channel")
			}
			return
		case "error", "response.failed":
			test.Fatalf("unexpected failure: %s", event.Raw)
		}
	}
	test.Fatal("missing response.completed")
}
