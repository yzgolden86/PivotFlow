package main

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/tidwall/gjson"
)

func TestResolveOutputDefaultsToUTCArtifactDirectory(t *testing.T) {
	root := t.TempDir()
	now := time.Date(2026, 12, 13, 2, 11, 0, 0, time.FixedZone("CST", 8*60*60))
	got, err := resolveOutput(root, "", now)
	if err != nil {
		t.Fatal(err)
	}
	want := filepath.Join(root, "docs", "research", "2026-12-12", "l02-cli-matrix", "run-20261212T181100Z")
	if got != want {
		t.Fatalf("resolveOutput default=%q, want %q", got, want)
	}
}

func TestResolveOutputTreatsRelativePathAsRepositoryRelative(t *testing.T) {
	root := t.TempDir()
	got, err := resolveOutput(root, filepath.Join("docs", "custom-run"), time.Now())
	if err != nil {
		t.Fatal(err)
	}
	want := filepath.Join(root, "docs", "custom-run")
	if got != want {
		t.Fatalf("resolveOutput relative=%q, want %q", got, want)
	}
}

func TestCodexArgsDisableApprovalWithoutWeakeningSandbox(t *testing.T) {
	args := codexArgs(`C:\tmp\case`, "pf-codex-tool", `C:\tmp\last.txt`, "prompt")
	joined := strings.Join(args, "\n")
	if !strings.Contains(joined, "\nexec\n-c\napproval_policy=never\n") ||
		!strings.Contains(joined, "\n--sandbox\nread-only\n") || strings.Contains(joined, "danger-full-access") {
		t.Fatalf("codex args do not disable approval prompts while retaining read-only sandbox: %v", args)
	}
}

func TestCodexIsolationConfigEnablesWindowsSandbox(t *testing.T) {
	root := t.TempDir()
	directPath, err := writeCodexConfig(filepath.Join(root, "direct"), "http://127.0.0.1:1/v1", "pf-codex-tool")
	if err != nil {
		t.Fatal(err)
	}
	acpDir := filepath.Join(root, "acp")
	if err := writeCodexACPConfig(acpDir); err != nil {
		t.Fatal(err)
	}
	acpPath := filepath.Join(acpDir, "config.toml")
	directData, err := os.ReadFile(directPath)
	if err != nil {
		t.Fatal(err)
	}
	const sandbox = "[windows]\nsandbox = \"unelevated\"\n"
	if runtime.GOOS != "windows" {
		if strings.Contains(string(directData), "[windows]") {
			t.Fatalf("non-Windows Codex config contains Windows sandbox settings: %s", directData)
		}
		if _, err := os.Stat(acpPath); !os.IsNotExist(err) {
			t.Fatalf("non-Windows ACP config unexpectedly exists: err=%v", err)
		}
		return
	}
	if !strings.Contains(string(directData), sandbox) {
		t.Fatalf("direct Codex config does not enable Windows sandbox: %s", directData)
	}
	acpData, err := os.ReadFile(acpPath)
	if err != nil {
		t.Fatal(err)
	}
	if string(acpData) != sandbox {
		t.Fatalf("ACP Codex config=%q, want %q", acpData, sandbox)
	}
}

func TestCaseUpstreamSummarySeparatesApprovalReviews(t *testing.T) {
	records := []upstreamRecord{
		{ID: 1, Model: "pf-codex-tool", Scenario: "tool"},
		{ID: 2, Model: "pf-codex-tool", Scenario: "approval_review"},
		{ID: 3, Model: "pf-codex-tool", Scenario: "tool", ToolResult: true},
		{ID: 4, Model: "other", Scenario: "tool"},
	}
	ids, reviews, ordinary := summarizeCaseUpstream("pf-codex-tool", records)
	if len(ids) != 3 || len(reviews) != 1 || reviews[0] != 2 || len(ordinary) != 2 || ordinary[1].ID != 3 {
		t.Fatalf("ids=%v reviews=%v ordinary=%+v", ids, reviews, ordinary)
	}
}

func TestExpectedUpstreamPath(t *testing.T) {
	tests := map[string]string{
		"pf-codex-text":        "/v1/responses",
		"pf-codex-tool":        "/v1/responses",
		"pf-claude-text":       "/v1/messages",
		"pf-claude-tool":       "/v1/messages",
		"pf-cross-claude-text": "/v1/responses",
		"pf-cross-codex-text":  "/v1/messages",
	}
	for model, want := range tests {
		if got := expectedUpstreamPath(model); got != want {
			t.Fatalf("expectedUpstreamPath(%q)=%q, want %q", model, got, want)
		}
	}
}

func TestToolSelectionUsesAdvertisedShellTool(t *testing.T) {
	body := []byte(`{
		"tools": [
			{"type":"function","name":"exec_command","parameters":{"type":"object","properties":{"cmd":{"type":"string"}}}},
			{"type":"function","name":"apply_patch","parameters":{"type":"object","properties":{}}}
		]
	}`)
	name := toolSelection(body, "pf-codex-tool", "/v1/responses")
	if name != "exec_command" {
		t.Fatalf("toolSelection name=%q, want exec_command", name)
	}
	arguments := toolArguments(name)
	var payload map[string]any
	if json.Unmarshal([]byte(arguments), &payload) != nil || !strings.HasSuffix(mapString(payload, "cmd"), "pf-tool-output.txt") || len(payload) != 1 || strings.Contains(arguments, "PF_TOOL_OK") {
		t.Fatalf("toolArguments=%q", arguments)
	}
}

func TestSyntheticToolRejectsFalseSuccess(test *testing.T) {
	upstream, closeUpstream := newTestUpstream(test)
	defer closeUpstream()
	server := httptest.NewServer(upstream)
	defer server.Close()
	for _, scenario := range []struct{ name, path, body string }{
		{"argument_echo", "/v1/responses", `{"model":"pf-codex-tool","stream":true,"input":[{"type":"function_call","arguments":"echo PF_TOOL_OK"},{"type":"function_call_output","call_id":"call_pf-codex-tool","output":"failed to parse function arguments: missing field cmd"}]}`},
		{"wrong_call", "/v1/responses", `{"model":"pf-codex-tool","stream":true,"input":[{"type":"function_call_output","call_id":"other","output":"PF_TOOL_OK"}]}`},
		{"nonzero_exit", "/v1/responses", `{"model":"pf-codex-tool","stream":true,"input":[{"type":"function_call_output","call_id":"call_pf-codex-tool","output":"Process exited with code 1\nOutput:\nPF_TOOL_OK"}]}`},
		{"trailing_after_success", "/v1/responses", `{"model":"pf-codex-tool","stream":true,"input":[{"type":"function_call_output","call_id":"call_pf-codex-tool","output":"Process exited with code 0\nOutput:\nPF_TOOL_OK\nunexpected trailing line"}]}`},
		{"schema_decoy", "/v1/responses", `{"model":"pf-codex-tool","stream":true,"tools":[{"type":"function_call_output","output":"PF_TOOL_OK"}]}`},
		{"duplicate_result", "/v1/responses", `{"model":"pf-codex-tool","stream":true,"input":[{"type":"function_call_output","call_id":"call_pf-codex-tool","output":"failed"},{"type":"function_call_output","call_id":"call_pf-codex-tool","output":"PF_TOOL_OK"}]}`},
		{"error_flag", "/v1/messages", `{"model":"pf-claude-tool","stream":true,"messages":[{"role":"user","content":[{"type":"tool_result","tool_use_id":"toolu_pf-claude-tool","content":"PF_TOOL_OK","is_error":true}]}]}`},
		{"wrong_tool", "/v1/messages", `{"model":"pf-claude-tool","stream":true,"messages":[{"role":"user","content":[{"type":"tool_result","tool_use_id":"other","content":"PF_TOOL_OK"}]}]}`},
	} {
		test.Run(scenario.name, func(test *testing.T) {
			response := postSynthetic(test, server.URL+scenario.path, scenario.body)
			if strings.Contains(response.Body, "PF_TOOL_DONE") {
				test.Fatal("synthetic upstream acknowledged invalid tool output")
			}
		})
	}
}

func TestSyntheticApprovalReviewCannotIssueOrAcknowledgeCommands(test *testing.T) {
	const review = `{"model":"pf-codex-acp-tool","stream":true,"tools":[{"name":"exec_command","parameters":{"properties":{"cmd":{"type":"string"}}}}],"text":{"format":{"type":"json_schema","name":"codex_output_schema","schema":{"properties":{"risk_level":{},"user_authorization":{},"outcome":{},"rationale":{}},"required":["outcome"]}}},"input":`
	for _, scenario := range []struct{ name, input string }{
		{"request", `[{"role":"user","content":"review"}]`},
		{"result", `[{"type":"function_call_output","call_id":"call_pf-codex-acp-tool","output":"PF_TOOL_OK"}]`},
	} {
		test.Run(scenario.name, func(test *testing.T) {
			upstream, closeUpstream := newTestUpstream(test)
			defer closeUpstream()
			server := httptest.NewServer(upstream)
			defer server.Close()
			response := postSynthetic(test, server.URL+"/v1/responses", review+scenario.input+"}")
			records := upstream.snapshot()
			if len(records) != 1 {
				test.Fatalf("expected one review request, got %d", len(records))
			}
			if response.StatusCode != http.StatusBadRequest || !strings.Contains(response.Body, "approval review") ||
				records[0].Scenario != "approval_review" || records[0].ToolName != "" ||
				records[0].ToolOutputOK || records[0].ToolResult || len(records[0].SSEEvents) != 0 {
				test.Fatalf("approval request handled as an ordinary tool turn: status=%d scenario=%s tool=%s result=%v", response.StatusCode, records[0].Scenario, records[0].ToolName, records[0].ToolResult)
			}
		})
	}
}

func TestSyntheticToolRequiresAdvertisedCommand(test *testing.T) {
	upstream, closeUpstream := newTestUpstream(test)
	defer closeUpstream()
	server := httptest.NewServer(upstream)
	defer server.Close()
	for _, name := range []string{"view_image", "not_a_shell", "write_stdin", "exec_command"} {
		test.Run(name, func(test *testing.T) {
			body := `{"model":"pf-codex-tool","stream":true,"tools":[{"name":"` + name + `","parameters":{"properties":{"path":{"type":"string"}}}}]}`
			response := postSynthetic(test, server.URL+"/v1/responses", body)
			if response.StatusCode != http.StatusBadRequest || !strings.Contains(response.Body, "missing synthetic tool declaration") {
				test.Fatalf("unsupported command declaration accepted: status=%d", response.StatusCode)
			}
		})
	}
}

func TestSyntheticResponsesTextShape(t *testing.T) {
	upstream, closeUpstream := newTestUpstream(t)
	defer closeUpstream()
	server := httptest.NewServer(upstream)
	defer server.Close()

	body := `{"model":"pf-codex-text","stream":true,"input":[{"role":"user","content":"hello"}]}`
	response := postSynthetic(t, server.URL+"/v1/responses", body)
	if response.StatusCode != http.StatusOK {
		t.Fatalf("status=%d body=%s", response.StatusCode, response.Body)
	}
	for _, event := range []string{"response.created", "response.output_text.delta", "response.output_item.done", "response.completed"} {
		if !strings.Contains(response.Body, "event: "+event) {
			t.Fatalf("missing %s in %s", event, response.Body)
		}
	}
	records := upstream.snapshot()
	if len(records) != 1 || records[0].Path != "/v1/responses" || !records[0].Completed || records[0].ClientDisconnected {
		t.Fatalf("record=%+v", records)
	}
}

func TestSyntheticAnthropicToolShape(t *testing.T) {
	upstream, closeUpstream := newTestUpstream(t)
	defer closeUpstream()
	server := httptest.NewServer(upstream)
	defer server.Close()

	body := `{"model":"pf-claude-tool","stream":true,"tools":[{"name":"Bash","input_schema":{"type":"object","properties":{"command":{"type":"string"}}}}],"messages":[{"role":"user","content":"run"}]}`
	response := postSynthetic(t, server.URL+"/v1/messages", body)
	if response.StatusCode != http.StatusOK {
		t.Fatalf("status=%d body=%s", response.StatusCode, response.Body)
	}
	for _, event := range []string{"message_start", "content_block_start", "input_json_delta", "content_block_stop", "message_stop"} {
		if !strings.Contains(response.Body, event) {
			t.Fatalf("missing %s in %s", event, response.Body)
		}
	}
	records := upstream.snapshot()
	if len(records) != 1 || records[0].ToolName != "Bash" || records[0].ToolResult {
		t.Fatalf("record=%+v", records)
	}
}

func TestSyntheticToolSecondTurn(t *testing.T) {
	upstream, closeUpstream := newTestUpstream(t)
	defer closeUpstream()
	server := httptest.NewServer(upstream)
	defer server.Close()

	body := `{"model":"pf-codex-tool","stream":true,"input":[{"type":"function_call_output","call_id":"call_pf-codex-tool","output":"Process exited with code 0\nOriginal token count: 3\nOutput:\nPF_TOOL_OK\r\n"}]}`
	response := postSynthetic(t, server.URL+"/v1/responses", body)
	if response.StatusCode != http.StatusOK {
		t.Fatalf("status=%d body=%s", response.StatusCode, response.Body)
	}
	if !strings.Contains(response.Body, "PF_TOOL_DONE") {
		t.Fatalf("second turn did not return PF_TOOL_DONE: %s", response.Body)
	}
	records := upstream.snapshot()
	if len(records) != 1 || !records[0].ToolResult || !records[0].Completed {
		t.Fatalf("record=%+v", records)
	}
}

func TestSyntheticToolResultContentBlock(test *testing.T) {
	upstream, closeUpstream := newTestUpstream(test)
	defer closeUpstream()
	server := httptest.NewServer(upstream)
	defer server.Close()
	body := `{"model":"pf-claude-tool","stream":true,"messages":[{"role":"user","content":[{"type":"tool_result","tool_use_id":"toolu_pf-claude-tool","content":[{"type":"text","text":"PF_TOOL_OK"}]}]}]}`
	response := postSynthetic(test, server.URL+"/v1/messages", body)
	if !strings.Contains(response.Body, "PF_TOOL_DONE") {
		test.Fatalf("tool output rejected: %s", response.Body)
	}
}

func TestSyntheticToolSecondTurnAllowsShellProfileNoiseBeforeFixtureOutput(test *testing.T) {
	upstream, closeUpstream := newTestUpstream(test)
	defer closeUpstream()
	server := httptest.NewServer(upstream)
	defer server.Close()

	body := `{"model":"pf-codex-tool","stream":true,"input":[{"type":"function_call_output","call_id":"call_pf-codex-tool","output":"Chunk ID: 8c1778\nWall time: 8.6558 seconds\nProcess exited with code 0\nOriginal token count: 39\nOutput:\nMicrosoft.PowerShell_profile.ps1: profile warning\r\nPF_TOOL_OK\r\n"}]}`
	response := postSynthetic(test, server.URL+"/v1/responses", body)
	if response.StatusCode != http.StatusOK {
		test.Fatalf("status=%d body=%s", response.StatusCode, response.Body)
	}
	if !strings.Contains(response.Body, "PF_TOOL_DONE") {
		test.Fatalf("second turn did not return PF_TOOL_DONE: %s", response.Body)
	}
}

func TestParseCodexAndClaudeOutputs(t *testing.T) {
	codex := `{"type":"item.completed","item":{"type":"agent_message","text":"PF_OK"}}`
	if got := parseCodexOutput(codex, filepath.Join(t.TempDir(), "missing.txt")); got != "PF_OK" {
		t.Fatalf("codex output=%q", got)
	}
	claude := `{"type":"result","result":"PF_OK"}`
	if got := parseClaudeOutput(claude); got != "PF_OK" {
		t.Fatalf("claude output=%q", got)
	}
}

func newTestUpstream(t *testing.T) (*syntheticUpstream, func()) {
	t.Helper()
	upstream, err := newSyntheticUpstream(filepath.Join(t.TempDir(), "requests.jsonl"), "synthetic-key")
	if err != nil {
		t.Fatal(err)
	}
	return upstream, func() { _ = upstream.Close() }
}

type syntheticResponse struct {
	StatusCode int
	Body       string
}

func postSynthetic(t *testing.T, url, body string) syntheticResponse {
	t.Helper()
	request, err := http.NewRequest(http.MethodPost, url, strings.NewReader(body))
	if err != nil {
		t.Fatal(err)
	}
	request.Header.Set("Authorization", "Bearer synthetic-key")
	request.Header.Set("Content-Type", "application/json")
	response, err := http.DefaultClient.Do(request)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = response.Body.Close() }()
	raw, err := io.ReadAll(response.Body)
	if err != nil {
		t.Fatal(err)
	}
	return syntheticResponse{StatusCode: response.StatusCode, Body: string(raw)}
}

func TestReportJSONShape(t *testing.T) {
	value := report{Version: 1, Status: "passed", Cases: []caseReport{}}
	data, err := json.Marshal(value)
	if err != nil || !strings.Contains(string(data), `"status":"passed"`) {
		t.Fatalf("report json=%s err=%v", data, err)
	}
}

func TestRedactCLIArgs(t *testing.T) {
	got := redactCLIArgs([]string{"--api-key", "secret", "--model", "pf", "--api-key=other"})
	want := []string{"--api-key", "[REDACTED]", "--model", "pf", "--api-key=[REDACTED]"}
	if len(got) != len(want) {
		t.Fatalf("args=%v want=%v", got, want)
	}
	for index := range want {
		if got[index] != want[index] {
			t.Fatalf("args=%v want=%v", got, want)
		}
	}
}

func TestACPResultParsing(t *testing.T) {
	path := filepath.Join(t.TempDir(), "acp-result.json")
	value := `{"ok":true,"text":"PF_OK","stopReason":"end_turn","authMethods":[{"id":"gateway","name":"Custom"}],"permissionRequests":[{"toolCallId":"call_1"}],"permissionApproved":true,"cancelRequested":false}`
	if err := os.WriteFile(path, []byte(value), 0o600); err != nil {
		t.Fatal(err)
	}
	result := readJSONMap(path)
	if !mapBool(result, "ok") || mapString(result, "text") != "PF_OK" || mapString(result, "stopReason") != "end_turn" {
		t.Fatalf("ACP result=%v", result)
	}
	if !hasACPAuthMethod(result, "gateway") {
		t.Fatal("gateway auth method was not detected")
	}
	if !mapBool(result, "permissionApproved") {
		t.Fatal("permission approval was not detected")
	}
}

func TestValidateACPInputsRequiresBridge(t *testing.T) {
	root := t.TempDir()
	scriptDir := filepath.Join(root, "scripts", "l02clis")
	if err := os.MkdirAll(scriptDir, 0o700); err != nil {
		t.Fatal(err)
	}
	for _, path := range []string{
		filepath.Join(root, "codex-acp.js"),
		filepath.Join(root, "acp-sdk.js"),
		filepath.Join(root, "codex.exe"),
		filepath.Join(scriptDir, "acp-client.mjs"),
	} {
		if err := os.WriteFile(path, []byte("fixture"), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	opts := options{
		CodexACP:  filepath.Join(root, "codex-acp.js"),
		ACPSDK:    filepath.Join(root, "acp-sdk.js"),
		CodexPath: filepath.Join(root, "codex.exe"),
		ACPScript: filepath.Join(scriptDir, "acp-client.mjs"),
	}
	if err := validateACPInputs(root, &opts, []caseSpec{{Client: "codex-acp"}}); err == nil {
		t.Fatal("missing child-process bridge was accepted")
	}
	bridge := filepath.Join(scriptDir, "child-process-broker.cjs")
	if err := os.WriteFile(bridge, []byte("fixture"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := validateACPInputs(root, &opts, []caseSpec{{Client: "codex-acp"}}); err != nil {
		t.Fatalf("valid ACP inputs rejected: %v", err)
	}
	if !hasACPCase([]caseSpec{{Client: "codex-acp"}}) {
		t.Fatal("ACP case was not detected")
	}
}

func TestDefaultCasesIncludeACPToolAndCancel(t *testing.T) {
	var tool, cancel, permission *caseSpec
	cases := defaultCases()
	for index := range cases {
		spec := &cases[index]
		switch spec.Name {
		case "codex-acp-gateway-image-tool":
			tool = spec
		case "codex-acp-gateway-cancel":
			cancel = spec
		case "codex-acp-gateway-permission":
			permission = spec
		}
	}
	if tool == nil || !tool.ExpectToolRoundtrip || tool.ExpectedRequests != 2 || !tool.Tools {
		t.Fatalf("ACP tool case=%+v", tool)
	}
	if cancel == nil || !cancel.Cancel || cancel.CancelMode != "acp" {
		t.Fatalf("ACP cancel case=%+v", cancel)
	}
	if permission == nil || !permission.ExpectedPermission || permission.PermissionMode != "approve" ||
		!permission.Tools || !permission.ExpectToolRoundtrip || permission.ExpectedRequests != 2 {
		t.Fatalf("ACP permission case=%+v", permission)
	}
}

func TestPermissionToolUsesWriteCommandAndValidatesExit(t *testing.T) {
	const model = "pf-codex-acp-permission-tool"
	if !permissionToolCase(model) || permissionToolCase("pf-codex-acp-tool") {
		t.Fatal("permission tool model classification is incorrect")
	}
	arguments := toolArgumentsForModel("exec_command", model)
	var payload map[string]any
	if err := json.Unmarshal([]byte(arguments), &payload); err != nil || len(payload) != 3 {
		t.Fatalf("permission arguments=%q err=%v", arguments, err)
	}
	command, _ := payload["cmd"].(string)
	justification, _ := payload["justification"].(string)
	if !strings.Contains(command, "pf-permission-output.txt") || !strings.Contains(command, "PF_PERMISSION_OK") ||
		payload["sandbox_permissions"] != "require_escalated" || !strings.Contains(justification, "synthetic") ||
		arguments == toolArguments("exec_command") {
		t.Fatalf("permission command=%q", command)
	}
	if got := toolArgumentsForModel("exec_command", "pf-codex-acp-tool"); got != toolArguments("exec_command") {
		t.Fatalf("ordinary tool command changed: %q", got)
	}
	for _, scenario := range []struct {
		name   string
		output gjson.Result
		want   bool
	}{
		{"success", gjson.Parse(`"Chunk ID: x\nProcess exited with code 0\nOutput:\n\r\n"`), true},
		{"nonzero", gjson.Parse(`"Chunk ID: x\nProcess exited with code 1\nOutput:\n"`), false},
		{"parse_error", gjson.Parse(`"failed to parse function arguments"`), false},
		{"object", gjson.Parse(`{"Process exited with code 0":true}`), false},
	} {
		t.Run(scenario.name, func(t *testing.T) {
			if got := successfulPermissionToolOutput(scenario.output); got != scenario.want {
				t.Fatalf("successfulPermissionToolOutput=%t want %t", got, scenario.want)
			}
		})
	}
}

func TestPermissionSideEffectMustMatchExactValue(t *testing.T) {
	directory := t.TempDir()
	if err := validatePermissionSideEffect(directory); err == nil {
		t.Fatal("missing permission output was accepted")
	}
	path := filepath.Join(directory, "pf-permission-output.txt")
	if err := os.WriteFile(path, []byte("WRONG\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := validatePermissionSideEffect(directory); err == nil {
		t.Fatal("wrong permission output was accepted")
	}
	if err := os.WriteFile(path, []byte("PF_PERMISSION_OK\r\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := validatePermissionSideEffect(directory); err != nil {
		t.Fatalf("valid permission output rejected: %v", err)
	}
}

func TestSyntheticImageToolSelectsOnlyDeclaredReader(test *testing.T) {
	upstream, closeUpstream := newTestUpstream(test)
	defer closeUpstream()
	server := httptest.NewServer(upstream)
	defer server.Close()
	for _, scenario := range []struct {
		name, declarations string
		wantStatus         int
	}{
		{"present", `[{"name":"exec_command"},{"name":"view_image","parameters":{"properties":{"path":{"type":"string"}}}}]`, 200},
		{"absent", `[{"name":"exec_command"}]`, 400},
	} {
		test.Run(scenario.name, func(test *testing.T) {
			body := `{"model":"pf-codex-image-tool","stream":true,"tools":` + scenario.declarations + `}`
			response := postSynthetic(test, server.URL+"/v1/responses", body)
			if response.StatusCode != scenario.wantStatus || strings.Contains(response.Body, "exec_command") {
				test.Fatalf("unexpected image tool selection, status=%d", response.StatusCode)
			}
			if scenario.wantStatus == 200 && (!strings.Contains(response.Body, "view_image") || !strings.Contains(response.Body, "pf-tool.png")) {
				test.Fatal("missing image reader or fixture path")
			}
		})
	}
}
