package main

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"log"
	"net"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"
)

type sourceIdentity struct {
	Commit string `json:"commit"`
	Dirty  bool   `json:"dirty"`
}

type manifest struct {
	Version           int               `json:"version"`
	Purpose           string            `json:"purpose"`
	SyntheticOnly     bool              `json:"synthetic_only"`
	StartedAt         time.Time         `json:"started_at"`
	Source            sourceIdentity    `json:"source"`
	RunnerSHA256      string            `json:"runner_sha256"`
	ServiceBinary     string            `json:"service_binary"`
	ServiceSHA256     string            `json:"service_sha256"`
	ACPAdapterPath    string            `json:"acp_adapter_path,omitempty"`
	ACPAdapterVersion string            `json:"acp_adapter_version,omitempty"`
	ACPSDKPath        string            `json:"acp_sdk_path,omitempty"`
	CodexPath         string            `json:"codex_path,omitempty"`
	CodexVersion      map[string]string `json:"codex_version"`
	ClaudeVersion     map[string]string `json:"claude_version"`
	Boundaries        []string          `json:"boundaries"`
	ExpectedMatrix    []caseSpec        `json:"expected_matrix"`
	EnvironmentNames  []string          `json:"environment_names"`
}

type caseSpec struct {
	Name                string `json:"name"`
	Client              string `json:"client"`
	Model               string `json:"model"`
	Prompt              string `json:"prompt"`
	ExpectedOutput      string `json:"expected_output"`
	ExpectedPath        string `json:"expected_path"`
	Tools               bool   `json:"tools"`
	Cancel              bool   `json:"cancel"`
	CancelMode          string `json:"cancel_mode,omitempty"`
	ExpectedPermission  bool   `json:"expected_permission,omitempty"`
	PermissionMode      string `json:"permission_mode,omitempty"`
	ExpectedRequests    int    `json:"expected_requests"`
	ExpectToolRoundtrip bool   `json:"expect_tool_roundtrip"`
}

type caseReport struct {
	Name               string          `json:"name"`
	Client             string          `json:"client"`
	Model              string          `json:"model"`
	ExpectedPath       string          `json:"expected_path"`
	ExpectedOutput     string          `json:"expected_output"`
	CaseDir            string          `json:"case_dir"`
	CLI                cliResult       `json:"cli"`
	Output             string          `json:"output,omitempty"`
	Checks             map[string]bool `json:"checks"`
	Failures           []string        `json:"failures"`
	UpstreamIDs        []int           `json:"upstream_ids"`
	UpstreamRequests   int             `json:"upstream_requests"`
	ApprovalReviewIDs  []int           `json:"approval_review_ids,omitempty"`
	ToolRoundtrip      bool            `json:"tool_roundtrip"`
	ToolOutputReturned bool            `json:"tool_output_returned"`
	CancelDisconnected bool            `json:"cancel_disconnected"`
	ACP                map[string]any  `json:"acp,omitempty"`
	DurationMS         float64         `json:"duration_ms"`
}

type report struct {
	Version            int               `json:"version"`
	Purpose            string            `json:"purpose"`
	Status             string            `json:"status"`
	StartedAt          time.Time         `json:"started_at"`
	FinishedAt         time.Time         `json:"finished_at"`
	DurationMS         float64           `json:"duration_ms"`
	Source             sourceIdentity    `json:"source"`
	RunnerSHA256       string            `json:"runner_sha256"`
	ServiceSHA256      string            `json:"service_sha256"`
	ACPAdapterPath     string            `json:"acp_adapter_path,omitempty"`
	ACPAdapterVersion  string            `json:"acp_adapter_version,omitempty"`
	ACPSDKPath         string            `json:"acp_sdk_path,omitempty"`
	CodexPath          string            `json:"codex_path,omitempty"`
	CodexVersion       map[string]string `json:"codex_version"`
	ClaudeVersion      map[string]string `json:"claude_version"`
	Cases              []caseReport      `json:"cases"`
	Passed             int               `json:"passed"`
	Failed             int               `json:"failed"`
	Settings           map[string]string `json:"settings"`
	Channels           map[string]int64  `json:"channels"`
	UpstreamRecords    int               `json:"upstream_records"`
	UserAgents         []string          `json:"upstream_user_agents"`
	ExternalLogMatches []string          `json:"external_log_matches"`
	Boundaries         []string          `json:"boundaries"`
	Hashes             map[string]string `json:"hashes"`
}

type matrixRunner struct {
	root        string
	options     options
	output      string
	baseURL     string
	upstream    *syntheticUpstream
	service     *serviceManager
	admin       *adminClient
	token       string
	channels    map[string]int64
	settings    map[string]string
	startedAt   time.Time
	logger      *log.Logger
	acpScript   string
	runnerPath  string
	broker      *childBrokerProcess
	brokerURL   string
	brokerToken string
}

func runMatrix(root string, opts options) error {
	output := opts.Output
	runnerPath, _ := os.Executable()
	runnerHash, _ := sha256File(runnerPath)
	source := currentSourceIdentity(root)
	codexVersion := runCommandVersion(opts.CodexBinary)
	claudeVersion := runCommandVersion(opts.ClaudeBinary)
	cases := defaultCases()
	if strings.TrimSpace(opts.Cases) != "" {
		var err error
		cases, err = filterCases(cases, opts.Cases)
		if err != nil {
			return err
		}
	}
	if err := validateACPInputs(root, &opts, cases); err != nil {
		return err
	}
	boundaries := []string{
		"synthetic loopback upstream only; no real provider, credentials, billing, database, deployment, or release",
		"fixed local CLI versions only; other versions and real provider acceptance are not covered",
		"ACP uses the official SDK and a fixed codex-acp adapter; other ACP clients and transports are not covered",
		"the ACP adapter is unmodified; Node pipe-based child spawning is bridged through a loopback Go broker because the execution harness blocks direct Node pipes",
		"the ACP test client cancels permission requests by default and selects allow_once only in the dedicated permission case; the synthetic upstream does not make approval decisions",
		"cancel proves process-level disconnect propagation, not Esc/Ctrl+C UI semantics",
		"non-stream CLI behavior is not claimed because these CLI surfaces do not expose a strict non-stream switch",
		"cross-protocol tool calls are excluded from this batch unless explicitly listed as passed",
		"packet-level egress proof is not claimed; local endpoint isolation and process configuration are recorded",
	}
	started := time.Now().UTC()
	manifest := manifest{
		Version: 1, Purpose: "fixed_version_real_cli_protocol_matrix", SyntheticOnly: true,
		StartedAt: started, Source: source, RunnerSHA256: runnerHash,
		ACPAdapterPath: opts.CodexACP, ACPAdapterVersion: readNodePackageVersion(opts.CodexACP),
		ACPSDKPath: opts.ACPSDK, CodexPath: opts.CodexPath,
		CodexVersion: codexVersion, ClaudeVersion: claudeVersion,
		Boundaries: boundaries, ExpectedMatrix: cases,
		EnvironmentNames: []string{
			"CODEX_HOME", "PIVOTFLOW_API_KEY", "CLAUDE_CONFIG_DIR", "ANTHROPIC_BASE_URL",
			"ANTHROPIC_API_KEY", "ANTHROPIC_MODEL", "CLAUDE_CODE_DISABLE_NONESSENTIAL_TRAFFIC",
			"DISABLE_TELEMETRY", "DISABLE_ERROR_REPORTING", "CODEX_PATH", "CODEX_CONFIG",
			"APP_SERVER_LOGS", "NO_BROWSER", "NODE_OPTIONS", "ACP_BROKER_URL", "ACP_BROKER_TOKEN",
		},
	}
	if err := writeJSON(filepath.Join(output, "manifest.json"), manifest); err != nil {
		return err
	}
	logFile, err := os.Create(filepath.Join(output, "logs", "runner.log"))
	if err != nil {
		return err
	}
	defer func() { _ = logFile.Close() }()
	logger := log.New(io.MultiWriter(os.Stdout, logFile), "", log.LstdFlags|log.LUTC|log.Lmicroseconds)
	matrix := &matrixRunner{
		root: root, options: opts, output: output, channels: map[string]int64{},
		settings: map[string]string{}, startedAt: started, logger: logger, acpScript: opts.ACPScript,
		runnerPath: runnerPath,
	}
	if err := matrix.run(cases, manifest, boundaries); err != nil {
		return err
	}
	return nil
}

func (m *matrixRunner) run(cases []caseSpec, manifest manifest, boundaries []string) error {
	serviceBinary := m.options.ServiceBinary
	serviceHash := ""
	if serviceBinary == "" {
		var err error
		serviceBinary, serviceHash, err = buildService(m.root, m.output, m.logger)
		if err != nil {
			return err
		}
	} else {
		absolute, err := filepath.Abs(serviceBinary)
		if err != nil {
			return err
		}
		serviceBinary = absolute
		serviceHash, err = sha256File(serviceBinary)
		if err != nil {
			return err
		}
	}
	manifest.ServiceBinary = serviceBinary
	manifest.ServiceSHA256 = serviceHash
	if err := writeJSON(filepath.Join(m.output, "manifest.json"), manifest); err != nil {
		return err
	}
	m.logger.Printf("service binary=%s sha256=%s", serviceBinary, serviceHash)

	upstreamKey, err := randomBase64URL(24)
	if err != nil {
		return err
	}
	upstream, err := newSyntheticUpstream(filepath.Join(m.output, "upstream", "requests.jsonl"), upstreamKey)
	if err != nil {
		return err
	}
	m.upstream = upstream
	defer func() { _ = upstream.Close() }()
	upstreamListener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		return err
	}
	upstreamPort := upstreamListener.Addr().(*net.TCPAddr).Port
	upstreamURL := fmt.Sprintf("http://127.0.0.1:%d", upstreamPort)
	upstreamServer := &http.Server{Handler: upstream, ReadHeaderTimeout: 10 * time.Second}
	go func() { _ = upstreamServer.Serve(upstreamListener) }()
	defer func() { _ = upstreamServer.Close() }()

	servicePort, err := reserveLoopbackPort()
	if err != nil {
		return err
	}
	m.baseURL = fmt.Sprintf("http://127.0.0.1:%d", servicePort)
	adminPassword, err := randomBase64URL(24)
	if err != nil {
		return err
	}
	masterKey, err := randomBase64URL(32)
	if err != nil {
		return err
	}
	if err := prepareIsolatedDatabase(filepath.Join(m.output, "data", "pivotflow.db")); err != nil {
		return err
	}
	service, err := startService(filepath.Join(m.output, "data"), m.output, serviceBinary, servicePort, adminPassword, masterKey)
	if err != nil {
		return err
	}
	m.service = service
	defer func() { _ = service.stop() }()
	if err := service.waitReady(m.baseURL, 2*time.Minute); err != nil {
		return err
	}
	m.logger.Printf("service ready pid=%d url=%s upstream=%s", service.pid, m.baseURL, upstreamURL)

	m.admin = newAdminClient(m.baseURL)
	if err := m.admin.login(adminPassword); err != nil {
		return err
	}
	for _, key := range []string{modelCatalogSyncSettingKey, channelCheckSettingKey, autoUpdateSettingKey} {
		value, err := m.admin.getSettingValue(key)
		if err != nil {
			return err
		}
		m.settings[key] = value
		if value != "0" {
			return fmt.Errorf("isolation setting %s=%s, want 0", key, value)
		}
	}
	if err := m.configureChannels(upstreamURL, upstreamKey); err != nil {
		return err
	}
	if hasACPCase(cases) {
		if err := m.startACPBroker(); err != nil {
			return err
		}
		defer func() { _ = m.broker.Close() }()
	}

	caseReports := make([]caseReport, 0, len(cases))
	passed := 0
	for _, spec := range cases {
		m.logger.Printf("case start name=%s client=%s model=%s", spec.Name, spec.Client, spec.Model)
		caseResult := m.runCase(spec)
		if len(caseResult.Failures) == 0 {
			passed++
		}
		caseReports = append(caseReports, caseResult)
		partial := report{
			Version: 1, Purpose: "fixed_version_real_cli_protocol_matrix", Status: "running",
			StartedAt: m.startedAt, Source: manifest.Source, RunnerSHA256: manifest.RunnerSHA256,
			ServiceSHA256: serviceHash, ACPAdapterPath: manifest.ACPAdapterPath, ACPAdapterVersion: manifest.ACPAdapterVersion,
			ACPSDKPath: manifest.ACPSDKPath, CodexPath: manifest.CodexPath,
			CodexVersion: manifest.CodexVersion, ClaudeVersion: manifest.ClaudeVersion,
			Cases: caseReports, Passed: passed, Failed: len(caseReports) - passed,
			Settings: m.settings, Channels: m.channels, UpstreamRecords: len(m.upstream.snapshot()),
			UserAgents: collectUserAgents(m.upstream.snapshot()),
			Boundaries: boundaries,
		}
		_ = writeJSON(filepath.Join(m.output, "report.partial.json"), partial)
		m.logger.Printf("case finish name=%s pass=%t failures=%d", spec.Name, len(caseResult.Failures) == 0, len(caseResult.Failures))
	}

	externalMatches := scanExternalMarkers(filepath.Join(m.output, "logs", "service.stderr.log"), filepath.Join(m.output, "logs", "service.stdout.log"))
	final := report{
		Version: 1, Purpose: "fixed_version_real_cli_protocol_matrix",
		StartedAt: m.startedAt, FinishedAt: time.Now().UTC(),
		Source: manifest.Source, RunnerSHA256: manifest.RunnerSHA256, ServiceSHA256: serviceHash,
		ACPAdapterPath: manifest.ACPAdapterPath, ACPAdapterVersion: manifest.ACPAdapterVersion,
		ACPSDKPath: manifest.ACPSDKPath, CodexPath: manifest.CodexPath,
		CodexVersion: manifest.CodexVersion, ClaudeVersion: manifest.ClaudeVersion,
		Cases: caseReports, Passed: passed, Failed: len(caseReports) - passed,
		Settings: m.settings, Channels: m.channels, UpstreamRecords: len(m.upstream.snapshot()),
		UserAgents:         collectUserAgents(m.upstream.snapshot()),
		ExternalLogMatches: externalMatches, Boundaries: boundaries,
	}
	final.DurationMS = float64(final.FinishedAt.Sub(final.StartedAt).Microseconds()) / 1000
	if final.Failed == 0 && len(externalMatches) == 0 {
		final.Status = "passed"
	} else {
		final.Status = "failed"
	}
	final.Hashes = m.collectHashes(serviceBinary)
	if err := writeJSON(filepath.Join(m.output, "report.json"), final); err != nil {
		return err
	}
	if final.Failed > 0 {
		return fmt.Errorf("%d of %d CLI cases failed", final.Failed, len(caseReports))
	}
	if len(externalMatches) > 0 {
		return fmt.Errorf("service logs contain external endpoint markers: %v", externalMatches)
	}
	return nil
}

func (m *matrixRunner) configureChannels(upstreamURL, upstreamKey string) error {
	specs := []struct {
		key       string
		name      string
		protocols []string
		mode      string
		models    []string
	}{
		{"native-codex", "l02-native-codex", []string{"codex"}, "upstream", []string{"pf-codex-text", "pf-codex-acp-text", "pf-codex-acp-tool", "pf-codex-acp-permission-tool", "pf-codex-acp-cancel", "pf-codex-tool", "pf-codex-cancel", "pf-codex-image-tool", "pf-codex-acp-image-tool"}},
		{"native-anthropic", "l02-native-anthropic", []string{"anthropic"}, "upstream", []string{"pf-claude-text", "pf-claude-tool", "pf-claude-cancel"}},
		{"cross-claude", "l02-cross-claude-to-responses", []string{"codex"}, "local", []string{"pf-cross-claude-text", "pf-cross-claude-tool"}},
		{"cross-codex", "l02-cross-codex-to-anthropic", []string{"anthropic"}, "local", []string{"pf-cross-codex-text", "pf-cross-codex-tool", "pf-cross-codex-image-tool"}},
		{"cross-gemini", "l02-cross-gemini", []string{"gemini"}, "local", []string{"pf-gemini-codex-text", "pf-gemini-claude-text", "pf-gemini-codex-image-tool", "pf-gemini-claude-tool", "pf-gemini-codex-cancel", "pf-gemini-claude-cancel"}},
	}
	channelIDs := make([]int64, 0, len(specs))
	allModels := make([]string, 0, 8)
	for _, spec := range specs {
		id, err := m.admin.createChannel(spec.name, upstreamURL, upstreamKey, spec.protocols, spec.mode, spec.models)
		if err != nil {
			return err
		}
		m.channels[spec.key] = id
		channelIDs = append(channelIDs, id)
		allModels = append(allModels, spec.models...)
	}
	token, err := m.admin.createToken("l02 fixed-version real CLI matrix", allModels, []string{"codex", "anthropic"}, channelIDs)
	if err != nil {
		return err
	}
	m.token = token
	return nil
}

func (m *matrixRunner) runCase(spec caseSpec) caseReport {
	started := time.Now()
	caseDir := filepath.Join(m.output, "cases", spec.Name)
	_ = os.MkdirAll(caseDir, 0o700)
	result := caseReport{
		Name: spec.Name, Client: spec.Client, Model: spec.Model,
		ExpectedPath: spec.ExpectedPath, ExpectedOutput: spec.ExpectedOutput,
		CaseDir: caseDir, Checks: map[string]bool{}, Failures: []string{},
	}
	if imageToolCase(spec.Model) {
		if err := writeImageToolFixture(caseDir); err != nil {
			result.Failures = append(result.Failures, "image fixture: "+err.Error())
			return result
		}
	} else if spec.Tools && strings.HasPrefix(spec.Client, "codex") {
		if err := os.WriteFile(filepath.Join(caseDir, "pf-tool-output.txt"), []byte("PF_TOOL_OK\n"), 0o600); err != nil {
			result.Failures = append(result.Failures, "tool fixture: "+err.Error())
			return result
		}
	}
	var process *cliProcess
	var err error
	switch spec.Client {
	case "codex":
		process, err = m.startCodexCase(spec, caseDir)
	case "codex-acp":
		process, err = m.startCodexACPCase(spec, caseDir)
	default:
		process, err = m.startClaudeCase(spec, caseDir)
	}
	if err != nil {
		result.Failures = append(result.Failures, "start_cli: "+err.Error())
		result.DurationMS = float64(time.Since(started).Microseconds()) / 1000
		return result
	}
	if spec.Cancel {
		startedUpstream := m.waitForUpstreamStart(spec.Model, 45*time.Second)
		m.check(&result, "upstream_request_started", startedUpstream, "no upstream request observed before cancellation")
		if startedUpstream {
			time.Sleep(1500 * time.Millisecond)
			if spec.CancelMode == "acp" {
				result.CLI = process.wait(m.options.CaseTimeout)
				result.ACP = readJSONMap(filepath.Join(caseDir, "acp-result.json"))
				result.Output = mapString(result.ACP, "text")
				result.CLI.Output = result.Output
				m.check(&result, "acp_result_present", result.ACP != nil, "acp-result.json is missing or invalid")
				m.check(&result, "acp_result_ok", mapBool(result.ACP, "ok"), mapString(result.ACP, "error"))
				m.check(&result, "acp_gateway_auth", hasACPAuthMethod(result.ACP, "gateway"), "gateway auth method not observed")
				m.check(&result, "acp_cancel_requested", mapBool(result.ACP, "cancelRequested"), "ACP session/cancel was not sent")
				m.check(&result, "acp_cancel_stop_reason", mapString(result.ACP, "stopReason") == "cancelled",
					fmt.Sprintf("stopReason=%q", mapString(result.ACP, "stopReason")))
				m.check(&result, "cli_exit_zero", result.CLI.ExitCode == 0 && !result.CLI.TimedOut,
					fmt.Sprintf("exit=%d timed_out=%t error=%s", result.CLI.ExitCode, result.CLI.TimedOut, result.CLI.Error))
			} else {
				process.killTree()
				result.CLI = process.wait(20 * time.Second)
				result.CLI.Canceled = true
			}
		} else {
			process.killTree()
			result.CLI = process.wait(20 * time.Second)
		}
		disconnected := m.upstream.waitFor(func(records []upstreamRecord) bool {
			for _, record := range records {
				if record.Model == spec.Model && record.ClientDisconnected {
					return true
				}
			}
			return false
		}, 20*time.Second)
		result.CancelDisconnected = disconnected
		m.check(&result, "client_disconnected_upstream", disconnected, "upstream did not observe a closed client connection")
		if spec.CancelMode == "acp" {
			m.check(&result, "protocol_level_cancel", mapBool(result.ACP, "cancelRequested"), "ACP cancellation was not requested")
		} else {
			m.check(&result, "process_level_cancel", result.CLI.Canceled, "CLI was not canceled by the runner")
		}
		m.check(&result, "service_alive_after_cancel", m.service.alive.Load(), "gateway exited after client cancellation")
	} else {
		result.CLI = process.wait(m.options.CaseTimeout)
		switch spec.Client {
		case "codex":
			result.Output = parseCodexOutput(result.CLI.Stdout, filepath.Join(caseDir, "last-message.txt"))
		case "codex-acp":
			result.ACP = readJSONMap(filepath.Join(caseDir, "acp-result.json"))
			result.Output = mapString(result.ACP, "text")
			m.check(&result, "acp_result_present", result.ACP != nil, "acp-result.json is missing or invalid")
			m.check(&result, "acp_result_ok", mapBool(result.ACP, "ok"), mapString(result.ACP, "error"))
			m.check(&result, "acp_gateway_auth", hasACPAuthMethod(result.ACP, "gateway"), "gateway auth method not observed")
			m.check(&result, "acp_stop_reason", mapString(result.ACP, "stopReason") == "end_turn",
				fmt.Sprintf("stopReason=%q", mapString(result.ACP, "stopReason")))
			if spec.ExpectedPermission {
				requests, _ := result.ACP["permissionRequests"].([]any)
				m.check(&result, "acp_permission_requested", len(requests) > 0,
					fmt.Sprintf("permissionRequests=%d", len(requests)))
				m.check(&result, "acp_permission_approved", mapBool(result.ACP, "permissionApproved"),
					"permission request was not approved")
				selected, _ := result.ACP["permissionSelectedOption"].(map[string]any)
				m.check(&result, "acp_permission_allow_option", strings.HasPrefix(mapString(selected, "kind"), "allow_"),
					fmt.Sprintf("selected permission option=%v", selected))
				if sideEffectErr := validatePermissionSideEffect(caseDir); sideEffectErr != nil {
					m.check(&result, "permission_side_effect", false, sideEffectErr.Error())
				} else {
					m.check(&result, "permission_side_effect", true, "")
				}
			}
		default:
			result.Output = parseClaudeOutput(result.CLI.Stdout)
		}
		result.CLI.Output = result.Output
		m.check(&result, "cli_exit_zero", result.CLI.ExitCode == 0 && !result.CLI.TimedOut,
			fmt.Sprintf("exit=%d timed_out=%t error=%s", result.CLI.ExitCode, result.CLI.TimedOut, result.CLI.Error))
		m.check(&result, "cli_output", strings.Contains(result.Output, spec.ExpectedOutput),
			fmt.Sprintf("output=%q want contains %q", result.Output, spec.ExpectedOutput))
	}
	var matching []upstreamRecord
	result.UpstreamIDs, result.ApprovalReviewIDs, matching = summarizeCaseUpstream(spec.Model, m.upstream.snapshot())
	result.UpstreamRequests = len(result.UpstreamIDs)
	m.check(&result, "no_approval_review", len(result.ApprovalReviewIDs) == 0,
		fmt.Sprintf("synthetic upstream cannot perform approval review for requests %v", result.ApprovalReviewIDs))
	m.check(&result, "upstream_request_count", result.UpstreamRequests == spec.ExpectedRequests,
		fmt.Sprintf("requests=%d want %d", result.UpstreamRequests, spec.ExpectedRequests))
	pathOK := len(matching) > 0
	streamOK := len(matching) > 0
	statusOK := true
	completedOK := true
	for _, record := range matching {
		pathOK = pathOK && record.Path == spec.ExpectedPath
		streamOK = streamOK && record.Stream
		if record.Status != http.StatusOK {
			statusOK = false
		}
		if !spec.Cancel && !record.Completed {
			completedOK = false
		}
	}
	m.check(&result, "upstream_path", pathOK, "expected all requests to use "+spec.ExpectedPath)
	m.check(&result, "upstream_stream", streamOK, "expected a stream for every request")
	m.check(&result, "upstream_status", statusOK, "an upstream request did not return 200")
	if !spec.Cancel {
		m.check(&result, "upstream_completed", completedOK, "an upstream response did not complete")
	}
	if spec.ExpectToolRoundtrip {
		toolCall := len(matching) > 0 && matching[0].ToolName != "" && !matching[0].ToolResult
		toolResult := len(matching) == 2 && matching[1].ToolResult
		toolOutput := toolResult && matching[1].ToolOutputOK
		result.ToolRoundtrip = toolCall && toolOutput
		result.ToolOutputReturned = toolOutput
		m.check(&result, "tool_call_emitted", toolCall, "synthetic upstream did not emit a tool call")
		m.check(&result, "tool_result_returned", toolResult, "CLI did not return a second turn with tool output")
		m.check(&result, "tool_output_returned", toolOutput, "expected the fixture output from the matching tool call")
		m.check(&result, "tool_roundtrip", result.ToolRoundtrip, "tool call and tool result were not both observed")
	}
	result.DurationMS = float64(time.Since(started).Microseconds()) / 1000
	if err := writeJSON(filepath.Join(caseDir, "case.json"), result); err != nil {
		result.Failures = append(result.Failures, "write_case: "+err.Error())
	}
	return result
}

func (m *matrixRunner) startCodexCase(spec caseSpec, caseDir string) (*cliProcess, error) {
	codexHome := filepath.Join(caseDir, "codex-home")
	configPath, err := writeCodexConfig(codexHome, m.baseURL+"/v1", spec.Model)
	if err != nil {
		return nil, err
	}
	_ = configPath
	lastMessagePath := filepath.Join(caseDir, "last-message.txt")
	args := codexArgs(caseDir, spec.Model, lastMessagePath, spec.Prompt)
	return startCLI(spec.Name, m.options.CodexBinary, args, caseDir, map[string]string{
		"CODEX_HOME":        codexHome,
		"PIVOTFLOW_API_KEY": m.token,
	})
}

func (m *matrixRunner) startClaudeCase(spec caseSpec, caseDir string) (*cliProcess, error) {
	claudeHome := filepath.Join(caseDir, "claude-home")
	settingsPath, err := writeClaudeSettings(claudeHome, m.baseURL, spec.Model)
	if err != nil {
		return nil, err
	}
	args := claudeArgs(settingsPath, spec.Model, spec.Prompt, spec.Tools)
	return startCLI(spec.Name, m.options.ClaudeBinary, args, caseDir, map[string]string{
		"CLAUDE_CONFIG_DIR":  claudeHome,
		"ANTHROPIC_API_KEY":  m.token,
		"ANTHROPIC_BASE_URL": m.baseURL,
	})
}

func validateACPInputs(root string, opts *options, cases []caseSpec) error {
	if !hasACPCase(cases) {
		return nil
	}
	if strings.TrimSpace(opts.ACPScript) == "" {
		opts.ACPScript = filepath.Join(root, "scripts", "l02clis", "acp-client.mjs")
	}
	paths := []struct {
		name  string
		value *string
	}{
		{"codex-acp", &opts.CodexACP},
		{"acp-sdk", &opts.ACPSDK},
		{"codex-path", &opts.CodexPath},
		{"acp-script", &opts.ACPScript},
	}
	for _, item := range paths {
		value := strings.TrimSpace(*item.value)
		if value == "" {
			return fmt.Errorf("-%s is required when an ACP case is selected", item.name)
		}
		if !filepath.IsAbs(value) {
			value = filepath.Join(root, value)
		}
		absolute, err := filepath.Abs(value)
		if err != nil {
			return fmt.Errorf("resolve -%s: %w", item.name, err)
		}
		info, err := os.Stat(absolute)
		if err != nil {
			return fmt.Errorf("stat -%s %s: %w", item.name, absolute, err)
		}
		if info.IsDir() {
			return fmt.Errorf("-%s must point to a file: %s", item.name, absolute)
		}
		*item.value = absolute
	}
	bridge := acpBridgePath(opts.ACPScript)
	info, err := os.Stat(bridge)
	if err != nil {
		return fmt.Errorf("stat ACP child-process bridge %s: %w", bridge, err)
	}
	if info.IsDir() {
		return fmt.Errorf("ACP child-process bridge must point to a file: %s", bridge)
	}
	return nil
}

func acpBridgePath(script string) string {
	return filepath.Join(filepath.Dir(script), "child-process-broker.cjs")
}

func (m *matrixRunner) startACPBroker() error {
	broker, err := startChildBroker(m.runnerPath, m.output)
	if err != nil {
		return err
	}
	m.broker = broker
	m.brokerURL = broker.url
	m.brokerToken = broker.token
	m.logger.Printf("ACP child broker ready url=%s", broker.url)
	return nil
}

func hasACPCase(cases []caseSpec) bool {
	for _, spec := range cases {
		if spec.Client == "codex-acp" {
			return true
		}
	}
	return false
}

func readNodePackageVersion(adapterPath string) string {
	if strings.TrimSpace(adapterPath) == "" {
		return ""
	}
	data, err := os.ReadFile(filepath.Join(filepath.Dir(adapterPath), "..", "package.json"))
	if err != nil {
		return ""
	}
	var value struct {
		Version string `json:"version"`
	}
	if json.Unmarshal(data, &value) != nil {
		return ""
	}
	return value.Version
}

func (m *matrixRunner) startCodexACPCase(spec caseSpec, caseDir string) (*cliProcess, error) {
	codexHome := filepath.Join(caseDir, "codex-acp-home")
	logDir := filepath.Join(caseDir, "codex-acp-logs")
	outputPath := filepath.Join(caseDir, "acp-result.json")
	if err := writeCodexACPConfig(codexHome); err != nil {
		return nil, err
	}
	args := []string{
		m.acpScript,
		"--codex-acp", m.options.CodexACP,
		"--sdk", m.options.ACPSDK,
		"--codex-path", m.options.CodexPath,
		"--codex-home", codexHome,
		"--log-dir", logDir,
		"--base-url", m.baseURL + "/v1",
		"--api-key", m.token,
		"--model", spec.Model,
		"--prompt", spec.Prompt,
		"--cwd", caseDir,
		"--output", outputPath,
	}
	if spec.CancelMode == "acp" {
		args = append(args, "--cancel-after-ms", "1500")
	}
	if spec.PermissionMode != "" {
		args = append(args, "--permission-mode", spec.PermissionMode)
	}
	return startCLI(spec.Name, "node", args, caseDir, map[string]string{
		"CODEX_HOME":         codexHome,
		"CODEX_PATH":         m.options.CodexPath,
		"CODEX_CONFIG":       fmt.Sprintf(`{"model":%q}`, spec.Model),
		"INITIAL_AGENT_MODE": "read-only",
		"NO_BROWSER":         "1",
		"APP_SERVER_LOGS":    logDir,
		"NODE_OPTIONS":       "--require=" + acpBridgePath(m.acpScript),
		"ACP_BROKER_URL":     m.brokerURL,
		"ACP_BROKER_TOKEN":   m.brokerToken,
	})
}

func writeCodexACPConfig(dir string) error {
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	sandboxConfig := strings.TrimPrefix(codexWindowsSandboxConfig(), "\n")
	if sandboxConfig == "" {
		return nil
	}
	return os.WriteFile(filepath.Join(dir, "config.toml"), []byte(sandboxConfig), 0o600)
}

func readJSONMap(path string) map[string]any {
	data, err := os.ReadFile(path)
	if err != nil {
		return nil
	}
	var result map[string]any
	if json.Unmarshal(data, &result) != nil {
		return nil
	}
	return result
}

func mapString(value map[string]any, key string) string {
	if value == nil {
		return ""
	}
	result, _ := value[key].(string)
	return result
}

func mapBool(value map[string]any, key string) bool {
	if value == nil {
		return false
	}
	result, _ := value[key].(bool)
	return result
}

func hasACPAuthMethod(value map[string]any, id string) bool {
	if value == nil {
		return false
	}
	methods, _ := value["authMethods"].([]any)
	for _, item := range methods {
		method, _ := item.(map[string]any)
		if mapString(method, "id") == id {
			return true
		}
	}
	return false
}

func (m *matrixRunner) waitForUpstreamStart(model string, timeout time.Duration) bool {
	deadline := time.After(timeout)
	for {
		select {
		case record := <-m.upstream.started:
			if record.Model == model {
				return true
			}
		case <-deadline:
			return false
		}
	}
}

func (m *matrixRunner) check(result *caseReport, name string, ok bool, detail string) {
	result.Checks[name] = ok
	if !ok {
		result.Failures = append(result.Failures, name+": "+detail)
	}
}

func summarizeCaseUpstream(model string, records []upstreamRecord) ([]int, []int, []upstreamRecord) {
	ids := make([]int, 0)
	reviews := make([]int, 0)
	ordinary := make([]upstreamRecord, 0)
	for _, record := range records {
		if record.Model != model {
			continue
		}
		ids = append(ids, record.ID)
		if record.Scenario == "approval_review" {
			reviews = append(reviews, record.ID)
			continue
		}
		ordinary = append(ordinary, record)
	}
	return ids, reviews, ordinary
}

func (m *matrixRunner) collectHashes(serviceBinary string) map[string]string {
	hashes := map[string]string{}
	paths := []string{
		serviceBinary,
		filepath.Join(m.output, "manifest.json"),
		filepath.Join(m.output, "upstream", "requests.jsonl"),
		filepath.Join(m.output, "logs", "service.stderr.log"),
		filepath.Join(m.output, "logs", "service.stdout.log"),
		m.options.CodexACP,
		m.options.ACPSDK,
		m.options.CodexPath,
		m.acpScript,
		acpBridgePath(m.acpScript),
		filepath.Join(m.output, "logs", "acp-broker.ready.json"),
		filepath.Join(m.output, "logs", "acp-broker.stdout.log"),
		filepath.Join(m.output, "logs", "acp-broker.stderr.log"),
	}
	entries, _ := os.ReadDir(filepath.Join(m.output, "cases"))
	for _, entry := range entries {
		if entry.IsDir() {
			paths = append(paths, filepath.Join(m.output, "cases", entry.Name(), "case.json"))
			paths = append(paths, filepath.Join(m.output, "cases", entry.Name(), "cli.stdout.jsonl"))
			paths = append(paths, filepath.Join(m.output, "cases", entry.Name(), "cli.stderr.txt"))
			paths = append(paths, filepath.Join(m.output, "cases", entry.Name(), "acp-result.json"))
		}
	}
	for _, path := range paths {
		if hash, err := sha256File(path); err == nil {
			hashes[path] = hash
		}
	}
	return hashes
}

func defaultCases() []caseSpec {
	return []caseSpec{
		{
			Name: "codex-cross-gemini-text", Client: "codex", Model: "pf-gemini-codex-text",
			Prompt: "Reply with exactly PF_OK and nothing else.", ExpectedOutput: "PF_OK",
			ExpectedPath: geminiPath("pf-gemini-codex-text"), ExpectedRequests: 1,
		},
		{
			Name: "claude-cross-gemini-text", Client: "claude", Model: "pf-gemini-claude-text",
			Prompt: "Reply with exactly PF_OK and nothing else.", ExpectedOutput: "PF_OK",
			ExpectedPath: geminiPath("pf-gemini-claude-text"), ExpectedRequests: 1,
		},
		imageCase("codex-cross-gemini-image-tool", "codex", "pf-gemini-codex-image-tool", geminiPath("pf-gemini-codex-image-tool")),
		{
			Name: "claude-cross-gemini-tool", Client: "claude", Model: "pf-gemini-claude-tool",
			Prompt:         "Use Bash to run echo PF_TOOL_OK, then reply with PF_TOOL_DONE.",
			ExpectedOutput: "PF_TOOL_DONE", ExpectedPath: geminiPath("pf-gemini-claude-tool"),
			Tools: true, ExpectedRequests: 2, ExpectToolRoundtrip: true,
		},
		{
			Name: "codex-cross-gemini-cancel", Client: "codex", Model: "pf-gemini-codex-cancel",
			Prompt: "Wait for cancellation.", ExpectedPath: geminiPath("pf-gemini-codex-cancel"),
			Cancel: true, ExpectedRequests: 1,
		},
		{
			Name: "claude-cross-gemini-cancel", Client: "claude", Model: "pf-gemini-claude-cancel",
			Prompt: "Wait for cancellation.", ExpectedPath: geminiPath("pf-gemini-claude-cancel"),
			Cancel: true, ExpectedRequests: 1,
		},
		imageCase("codex-native-responses-image-tool", "codex", "pf-codex-image-tool", "/v1/responses"),
		imageCase("codex-acp-gateway-image-tool", "codex-acp", "pf-codex-acp-image-tool", "/v1/responses"),
		imageCase("codex-cross-anthropic-image-tool", "codex", "pf-cross-codex-image-tool", "/v1/messages"),
		{
			Name: "codex-native-responses-text", Client: "codex", Model: "pf-codex-text",
			Prompt: "Reply with exactly PF_OK and nothing else.", ExpectedOutput: "PF_OK",
			ExpectedPath: "/v1/responses", ExpectedRequests: 1,
		},
		{
			Name: "codex-acp-gateway-text", Client: "codex-acp", Model: "pf-codex-acp-text",
			Prompt: "Reply with exactly PF_OK and nothing else.", ExpectedOutput: "PF_OK",
			ExpectedPath: "/v1/responses", ExpectedRequests: 1,
		},
		{
			Name: "codex-acp-gateway-tool", Client: "codex-acp", Model: "pf-codex-acp-tool",
			Prompt:         "Use the available shell tool to run a harmless command, then reply with PF_TOOL_DONE.",
			ExpectedOutput: "PF_TOOL_DONE", ExpectedPath: "/v1/responses",
			Tools: true, ExpectedRequests: 2, ExpectToolRoundtrip: true,
		},
		{
			Name: "codex-acp-gateway-permission", Client: "codex-acp", Model: "pf-codex-acp-permission-tool",
			Prompt:         "Use the available shell tool to write PF_PERMISSION_OK to pf-permission-output.txt, then reply with PF_TOOL_DONE.",
			ExpectedOutput: "PF_TOOL_DONE", ExpectedPath: "/v1/responses",
			Tools: true, ExpectedPermission: true, PermissionMode: "approve",
			ExpectedRequests: 2, ExpectToolRoundtrip: true,
		},
		{
			Name: "codex-acp-gateway-cancel", Client: "codex-acp", Model: "pf-codex-acp-cancel",
			Prompt: "Wait for cancellation.", ExpectedOutput: "", ExpectedPath: "/v1/responses",
			Cancel: true, CancelMode: "acp", ExpectedRequests: 1,
		},
		{
			Name: "claude-native-messages-text", Client: "claude", Model: "pf-claude-text",
			Prompt: "Reply with exactly PF_OK and nothing else.", ExpectedOutput: "PF_OK",
			ExpectedPath: "/v1/messages", ExpectedRequests: 1,
		},
		{
			Name: "claude-cross-responses-text", Client: "claude", Model: "pf-cross-claude-text",
			Prompt: "Reply with exactly PF_OK and nothing else.", ExpectedOutput: "PF_OK",
			ExpectedPath: "/v1/responses", ExpectedRequests: 1,
		},
		{
			Name: "codex-cross-anthropic-text", Client: "codex", Model: "pf-cross-codex-text",
			Prompt: "Reply with exactly PF_OK and nothing else.", ExpectedOutput: "PF_OK",
			ExpectedPath: "/v1/messages", ExpectedRequests: 1,
		},
		{
			Name: "codex-native-responses-tool", Client: "codex", Model: "pf-codex-tool",
			Prompt:         "Use the available shell tool to run a harmless command, then reply with PF_TOOL_DONE.",
			ExpectedOutput: "PF_TOOL_DONE", ExpectedPath: "/v1/responses",
			Tools: true, ExpectedRequests: 2, ExpectToolRoundtrip: true,
		},
		{
			Name: "claude-native-messages-tool", Client: "claude", Model: "pf-claude-tool",
			Prompt:         "Use Bash to run echo PF_TOOL_OK, then reply with PF_TOOL_DONE.",
			ExpectedOutput: "PF_TOOL_DONE", ExpectedPath: "/v1/messages",
			Tools: true, ExpectedRequests: 2, ExpectToolRoundtrip: true,
		},
		{
			Name: "claude-cross-responses-tool", Client: "claude", Model: "pf-cross-claude-tool",
			Prompt:         "Use Bash to run echo PF_TOOL_OK, then reply with PF_TOOL_DONE.",
			ExpectedOutput: "PF_TOOL_DONE", ExpectedPath: "/v1/responses",
			Tools: true, ExpectedRequests: 2, ExpectToolRoundtrip: true,
		},
		{
			Name: "codex-cross-anthropic-tool", Client: "codex", Model: "pf-cross-codex-tool",
			Prompt:         "Use the available shell tool to run a harmless command, then reply with PF_TOOL_DONE.",
			ExpectedOutput: "PF_TOOL_DONE", ExpectedPath: "/v1/messages",
			Tools: true, ExpectedRequests: 2, ExpectToolRoundtrip: true,
		},
		{
			Name: "codex-native-responses-cancel", Client: "codex", Model: "pf-codex-cancel",
			Prompt: "Wait for cancellation.", ExpectedOutput: "", ExpectedPath: "/v1/responses",
			Cancel: true, ExpectedRequests: 1,
		},
		{
			Name: "claude-native-messages-cancel", Client: "claude", Model: "pf-claude-cancel",
			Prompt: "Wait for cancellation.", ExpectedOutput: "", ExpectedPath: "/v1/messages",
			Cancel: true, ExpectedRequests: 1,
		},
	}
}

func imageCase(name, client, model, path string) caseSpec {
	return caseSpec{
		Name: name, Client: client, Model: model, ExpectedPath: path,
		Prompt: "View pf-tool.png with view_image, then reply with PF_TOOL_DONE.", ExpectedOutput: "PF_TOOL_DONE",
		Tools: true, ExpectedRequests: 2, ExpectToolRoundtrip: true,
	}
}

const (
	permissionOutputFile  = "pf-permission-output.txt"
	permissionOutputValue = "PF_PERMISSION_OK"
)

func validatePermissionSideEffect(caseDir string) error {
	raw, err := os.ReadFile(filepath.Join(caseDir, permissionOutputFile))
	if err != nil {
		return fmt.Errorf("read permission output: %w", err)
	}
	if value := strings.TrimSpace(string(raw)); value != permissionOutputValue {
		return fmt.Errorf("permission output=%q want %q", value, permissionOutputValue)
	}
	return nil
}

func filterCases(cases []caseSpec, requested string) ([]caseSpec, error) {
	wanted := map[string]bool{}
	for _, name := range strings.Split(requested, ",") {
		wanted[strings.TrimSpace(name)] = true
	}
	result := make([]caseSpec, 0, len(cases))
	for _, spec := range cases {
		if wanted[spec.Name] {
			result = append(result, spec)
			delete(wanted, spec.Name)
		}
	}
	if len(wanted) > 0 {
		return nil, fmt.Errorf("unknown CLI cases: %v", wanted)
	}
	return result, nil
}

func buildService(root, output string, logger *log.Logger) (string, string, error) {
	binary := filepath.Join(output, "pivotflow-l02.exe")
	logPath := filepath.Join(output, "logs", "build.log")
	logFile, err := os.Create(logPath)
	if err != nil {
		return "", "", err
	}
	defer func() { _ = logFile.Close() }()
	cacheDir := filepath.Join(root, ".tmp-l02-go-cache")
	tempDir := filepath.Join(root, ".tmp-l02-go-tmp")
	_ = os.MkdirAll(cacheDir, 0o700)
	_ = os.MkdirAll(tempDir, 0o700)
	command := exec.Command("go", "build", "-tags", "sonic", "-trimpath", "-o", binary, ".")
	command.Dir = root
	command.Env = append(os.Environ(),
		"GOPROXY=off", "GOSUMDB=off", "GOTOOLCHAIN=local",
		"GOCACHE="+cacheDir, "GOTMPDIR="+tempDir,
	)
	command.Stdout = logFile
	command.Stderr = logFile
	logger.Printf("building service with tags=sonic output=%s", binary)
	if err := command.Run(); err != nil {
		return "", "", fmt.Errorf("go build: %w (log: %s)", err, logPath)
	}
	hash, err := sha256File(binary)
	if err != nil {
		return "", "", err
	}
	return binary, hash, nil
}

func currentSourceIdentity(root string) sourceIdentity {
	result := sourceIdentity{}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	if output, err := exec.CommandContext(ctx, "git", "-C", root, "rev-parse", "HEAD").Output(); err == nil {
		result.Commit = strings.TrimSpace(string(output))
	}
	if output, err := exec.CommandContext(ctx, "git", "-C", root, "status", "--porcelain", "--untracked-files=normal").Output(); err == nil {
		result.Dirty = strings.TrimSpace(string(output)) != ""
	}
	return result
}

func reserveLoopbackPort() (int, error) {
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		return 0, err
	}
	defer func() { _ = listener.Close() }()
	return listener.Addr().(*net.TCPAddr).Port, nil
}

func scanExternalMarkers(paths ...string) []string {
	markers := []string{"models.dev", "api.openai.com", "api.anthropic.com", "api.github.com"}
	found := []string{}
	seen := map[string]bool{}
	for _, path := range paths {
		data, err := os.ReadFile(path)
		if err != nil {
			continue
		}
		text := strings.ToLower(string(data))
		for _, marker := range markers {
			if strings.Contains(text, marker) && !seen[marker] {
				found = append(found, marker)
				seen[marker] = true
			}
		}
	}
	return found
}

func collectUserAgents(records []upstreamRecord) []string {
	seen := map[string]bool{}
	result := []string{}
	for _, record := range records {
		value := strings.TrimSpace(record.Headers["User-Agent"])
		if value != "" && !seen[value] {
			seen[value] = true
			result = append(result, value)
		}
	}
	return result
}

func randomBase64URL(size int) (string, error) {
	raw := make([]byte, size)
	if _, err := rand.Read(raw); err != nil {
		return "", err
	}
	return base64.RawURLEncoding.EncodeToString(raw), nil
}

func sha256File(path string) (string, error) {
	file, err := os.Open(path)
	if err != nil {
		return "", err
	}
	defer func() { _ = file.Close() }()
	hash := sha256.New()
	if _, err := io.Copy(hash, file); err != nil {
		return "", err
	}
	return hex.EncodeToString(hash.Sum(nil)), nil
}

func writeJSON(path string, value any) error {
	data, err := json.MarshalIndent(value, "", "  ")
	if err != nil {
		return err
	}
	return os.WriteFile(path, append(data, '\n'), 0o600)
}
