package main

import (
	"flag"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strconv"
	"testing"
	"time"

	"github.com/yzgolden86/PivotFlow/internal/model"
)

var codexTransportBinary = flag.String("l02-codex-binary", "", "opt into actual Codex HTTP and WebSocket checks with a local CLI executable")

func replayCodexTransport(test *testing.T, admin *adminClient, transport string) {
	workspace := test.TempDir()
	modelName := "pf-codex-" + transport
	key, err := randomBase64URL(24)
	if err != nil {
		test.Fatal(err)
	}
	upstream, err := newSyntheticUpstream(filepath.Join(workspace, "requests.jsonl"), key)
	if err != nil {
		test.Fatal(err)
	}
	defer func() { _ = upstream.Close() }()
	server := httptest.NewServer(upstream)
	defer server.Close()
	channel, err := admin.createChannel(modelName, server.URL, key, []string{"codex"}, "upstream", []string{modelName})
	if err != nil {
		test.Fatal(err)
	}
	token, err := admin.createToken(modelName, []string{modelName}, []string{"codex"}, []int64{channel})
	if err != nil {
		test.Fatal(err)
	}
	home := filepath.Join(workspace, "codex-home")
	if _, err := writeCodexConfig(home, admin.baseURL+"/v1", modelName); err != nil {
		test.Fatal(err)
	}
	last := filepath.Join(workspace, "last-message.txt")
	args := codexArgs(workspace, modelName, last, "Reply with exactly PF_OK and nothing else.")
	args = append([]string{"-c", "model_providers.pivotflow.supports_websockets=" + strconv.FormatBool(transport == "websocket")}, args...)
	process, err := startCLI(modelName, *codexTransportBinary, args, workspace, map[string]string{"CODEX_HOME": home, "PIVOTFLOW_API_KEY": token})
	if err != nil {
		test.Fatal(err)
	}
	result := process.wait(time.Minute)
	if result.TimedOut || result.ExitCode != 0 || parseCodexOutput(result.Stdout, last) != "PF_OK" {
		test.Fatalf("CLI did not complete the synthetic turn: exit=%d timeout=%t", result.ExitCode, result.TimedOut)
	}
	records := upstream.snapshot()
	if len(records) != 1 || records[0].Model != modelName || records[0].Path != "/v1/responses" || !records[0].Stream || !records[0].Completed || records[0].Status != http.StatusOK {
		test.Fatalf("expected one completed Responses stream, observed %d upstream calls", len(records))
	}
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		var traces []model.RequestTrace
		if err := admin.call(http.MethodGet, "/admin/request-traces?model="+modelName, nil, admin.token, &traces); err != nil {
			test.Fatal(err)
		}
		for _, trace := range traces {
			if trace.Model != modelName || trace.UpstreamAttemptCount == 0 {
				continue
			}
			test.Logf("client=%s protocol=%s transport=%s status=%d attempts=%d success=%d", runCommandVersion(*codexTransportBinary)["output"], trace.ClientProtocol, trace.Transport, trace.FinalStatus, trace.UpstreamAttemptCount, trace.UpstreamSuccessCount)
			if trace.Transport != transport || trace.ClientProtocol != "codex" || trace.FinalStatus != http.StatusOK || !trace.IsStreaming || trace.UpstreamAttemptCount != 1 || trace.UpstreamSuccessCount != 1 {
				test.Fatalf("expected one successful %s inference", transport)
			}
			return
		}
		time.Sleep(50 * time.Millisecond)
	}
	test.Fatal("missing gateway inference trace")
}
