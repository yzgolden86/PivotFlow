package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"sync"
	"time"
)

type cliProcess struct {
	name       string
	command    *exec.Cmd
	tree       *processTree
	stdoutPath string
	stderrPath string
	stdout     *os.File
	stderr     *os.File
	started    time.Time
	done       chan error
	once       sync.Once
}

type cliResult struct {
	Name         string   `json:"name"`
	Binary       string   `json:"binary"`
	Args         []string `json:"args"`
	Dir          string   `json:"dir"`
	ExitCode     int      `json:"exit_code"`
	TimedOut     bool     `json:"timed_out"`
	Canceled     bool     `json:"canceled"`
	DurationMS   float64  `json:"duration_ms"`
	Error        string   `json:"error,omitempty"`
	StdoutPath   string   `json:"stdout_path"`
	StderrPath   string   `json:"stderr_path"`
	TreeIsolated bool     `json:"process_tree_isolation"`
	Stdout       string   `json:"-"`
	Stderr       string   `json:"-"`
	Output       string   `json:"output,omitempty"`
	DeadlineMS   float64  `json:"deadline_ms"`
}

func startCLI(name, binary string, args []string, dir string, env map[string]string) (*cliProcess, error) {
	if _, err := exec.LookPath(binary); err != nil {
		return nil, fmt.Errorf("locate %s: %w", binary, err)
	}
	stdoutPath := filepath.Join(dir, "cli.stdout.jsonl")
	stderrPath := filepath.Join(dir, "cli.stderr.txt")
	stdout, err := os.Create(stdoutPath)
	if err != nil {
		return nil, err
	}
	stderr, err := os.Create(stderrPath)
	if err != nil {
		_ = stdout.Close()
		return nil, err
	}
	command := exec.Command(binary, args...)
	command.Dir = dir
	command.Env = cliEnvironment(dir, env)
	command.Stdout = stdout
	command.Stderr = stderr
	tree, err := startCommandTree(command)
	if err != nil {
		_ = stdout.Close()
		_ = stderr.Close()
		return nil, err
	}
	process := &cliProcess{
		name: name, command: command, tree: tree, stdoutPath: stdoutPath, stderrPath: stderrPath,
		stdout: stdout, stderr: stderr, started: time.Now(), done: make(chan error, 1),
	}
	go func() {
		process.done <- command.Wait()
	}()
	return process, nil
}

func (p *cliProcess) wait(timeout time.Duration) cliResult {
	result := cliResult{
		Name: p.name, Binary: p.command.Path, Args: redactCLIArgs(p.command.Args[1:]),
		Dir: p.command.Dir, StdoutPath: p.stdoutPath, StderrPath: p.stderrPath,
		TreeIsolated: p.tree != nil, DeadlineMS: float64(timeout.Microseconds()) / 1000,
	}
	var err error
	select {
	case err = <-p.done:
	case <-time.After(timeout):
		result.TimedOut = true
		p.killTree()
		select {
		case err = <-p.done:
		case <-time.After(10 * time.Second):
			err = errors.New("process did not exit after tree kill")
		}
	}
	p.closeTree()
	result.DurationMS = float64(time.Since(p.started).Microseconds()) / 1000
	_ = p.stdout.Close()
	_ = p.stderr.Close()
	result.Stdout = readTextFile(p.stdoutPath)
	result.Stderr = readTextFile(p.stderrPath)
	if err != nil {
		var exitError *exec.ExitError
		if errors.As(err, &exitError) {
			result.ExitCode = exitError.ExitCode()
		} else {
			result.ExitCode = -1
			result.Error = err.Error()
		}
	}
	return result
}

func redactCLIArgs(args []string) []string {
	result := append([]string(nil), args...)
	for index := 0; index < len(result); index++ {
		if result[index] == "--api-key" && index+1 < len(result) {
			result[index+1] = "[REDACTED]"
			index++
			continue
		}
		if strings.HasPrefix(result[index], "--api-key=") {
			result[index] = "--api-key=[REDACTED]"
		}
	}
	return result
}

func (p *cliProcess) killTree() {
	p.once.Do(func() {
		if p.tree != nil {
			_ = p.tree.kill()
		}
		_ = killProcessTree(p.command.Process.Pid)
	})
}

func (p *cliProcess) closeTree() {
	if p.tree != nil {
		_ = p.tree.close()
		p.tree = nil
	}
}

func cliEnvironment(caseDir string, extra map[string]string) []string {
	allowed := map[string]bool{
		"PATH": true, "PATHEXT": true, "SYSTEMROOT": true, "WINDIR": true, "COMSPEC": true,
		"SYSTEMDRIVE": true, "PROGRAMFILES": true, "PROGRAMFILES(X86)": true, "PROGRAMDATA": true,
		"TEMP": true, "TMP": true, "LOCALAPPDATA": true, "APPDATA": true,
	}
	home := filepath.Join(caseDir, "home")
	_ = os.MkdirAll(home, 0o700)
	result := make([]string, 0, len(extra)+24)
	for _, setting := range os.Environ() {
		name, _, ok := strings.Cut(setting, "=")
		if ok && allowed[strings.ToUpper(name)] {
			result = append(result, setting)
		}
	}
	base := map[string]string{
		"HOME":            home,
		"USERPROFILE":     home,
		"XDG_CONFIG_HOME": filepath.Join(home, ".config"),
		"NO_COLOR":        "1",
		"TERM":            "dumb",
	}
	for name, value := range base {
		result = append(result, name+"="+value)
	}
	for name, value := range extra {
		result = append(result, name+"="+value)
	}
	return result
}

func writeCodexConfig(dir, baseURL, model string) (string, error) {
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return "", err
	}
	path := filepath.Join(dir, "config.toml")
	content := fmt.Sprintf(`model = %q
model_provider = "pivotflow"

[model_providers.pivotflow]
name = "PivotFlow"
base_url = %q
env_key = "PIVOTFLOW_API_KEY"
wire_api = "responses"
requires_openai_auth = false
`, model, baseURL) + codexWindowsSandboxConfig()
	return path, os.WriteFile(path, []byte(content), 0o600)
}

func codexWindowsSandboxConfig() string {
	if runtime.GOOS != "windows" {
		return ""
	}
	return fmt.Sprintf("\n[windows]\nsandbox = %q\n", "unelevated")
}

func writeClaudeSettings(dir, baseURL, model string) (string, error) {
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return "", err
	}
	settings := map[string]any{
		"env": map[string]string{
			"ANTHROPIC_BASE_URL":                       baseURL,
			"ANTHROPIC_MODEL":                          model,
			"ANTHROPIC_DEFAULT_OPUS_MODEL":             model,
			"ANTHROPIC_DEFAULT_FABLE_MODEL":            model,
			"ANTHROPIC_DEFAULT_SONNET_MODEL":           model,
			"ANTHROPIC_DEFAULT_HAIKU_MODEL":            model,
			"ANTHROPIC_SMALL_FAST_MODEL":               model,
			"CLAUDE_CODE_SUBAGENT_MODEL":               model,
			"CLAUDE_CODE_DISABLE_NONESSENTIAL_TRAFFIC": "1",
			"CLAUDE_CODE_DISABLE_UPDATE_CHECK":         "1",
			"DISABLE_TELEMETRY":                        "1",
			"DISABLE_ERROR_REPORTING":                  "1",
		},
	}
	data, err := json.MarshalIndent(settings, "", "  ")
	if err != nil {
		return "", err
	}
	path := filepath.Join(dir, "settings.json")
	return path, os.WriteFile(path, append(data, '\n'), 0o600)
}

func codexArgs(caseDir, model, outputPath, prompt string) []string {
	return []string{
		"--strict-config", "exec",
		"-c", "approval_policy=never",
		"--json", "--ephemeral", "--skip-git-repo-check",
		"-C", caseDir,
		"--sandbox", "read-only",
		"--color", "never",
		"-m", model,
		"-o", outputPath,
		prompt,
	}
}

func claudeArgs(settingsPath, model, prompt string, tools bool) []string {
	args := []string{
		"--bare", "--settings", settingsPath,
		"-p", "--no-session-persistence",
		"--output-format", "stream-json", "--verbose", "--include-partial-messages",
		"--model", model,
		"--strict-mcp-config", "--disable-slash-commands", "--no-chrome",
	}
	if tools {
		args = append(args,
			"--tools", "Bash",
			"--allowedTools", "Bash(echo *)",
			"--permission-mode", "dontAsk",
			"--permission-prompts", "none",
		)
	} else {
		args = append(args, "--tools", "")
	}
	return append(args, "--", prompt)
}

func parseCodexOutput(stdout, lastMessagePath string) string {
	if text := strings.TrimSpace(readTextFile(lastMessagePath)); text != "" {
		return text
	}
	for _, line := range strings.Split(stdout, "\n") {
		line = strings.TrimSpace(line)
		if line == "" {
			continue
		}
		var event map[string]any
		if json.Unmarshal([]byte(line), &event) != nil {
			continue
		}
		item, _ := event["item"].(map[string]any)
		if item == nil {
			continue
		}
		itemType, _ := item["type"].(string)
		if itemType == "agent_message" {
			if text, _ := item["text"].(string); strings.TrimSpace(text) != "" {
				return strings.TrimSpace(text)
			}
		}
	}
	return ""
}

func parseClaudeOutput(stdout string) string {
	var fallback string
	for _, line := range strings.Split(stdout, "\n") {
		line = strings.TrimSpace(line)
		if line == "" {
			continue
		}
		var event map[string]any
		if json.Unmarshal([]byte(line), &event) != nil {
			continue
		}
		if eventType, _ := event["type"].(string); eventType == "result" {
			if text, _ := event["result"].(string); strings.TrimSpace(text) != "" {
				return strings.TrimSpace(text)
			}
		}
		if eventType, _ := event["type"].(string); eventType == "assistant" {
			message, _ := event["message"].(map[string]any)
			content, _ := message["content"].([]any)
			for _, block := range content {
				typed, _ := block.(map[string]any)
				if text, _ := typed["text"].(string); strings.TrimSpace(text) != "" {
					fallback = strings.TrimSpace(text)
				}
			}
		}
	}
	return fallback
}

func readTextFile(path string) string {
	data, err := os.ReadFile(path)
	if err != nil {
		return ""
	}
	return string(data)
}

func processExitCode(err error) int {
	if err == nil {
		return 0
	}
	var exitError *exec.ExitError
	if errors.As(err, &exitError) {
		return exitError.ExitCode()
	}
	return -1
}

func runCommandVersion(binary string) map[string]string {
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	command := exec.CommandContext(ctx, binary, "--version")
	output, err := command.CombinedOutput()
	result := map[string]string{
		"binary": binary,
		"output": strings.TrimSpace(string(output)),
	}
	if err != nil {
		result["error"] = err.Error()
		result["exit_code"] = strconv.Itoa(processExitCode(err))
	}
	if path, err := exec.LookPath(binary); err == nil {
		result["resolved_path"] = path
	}
	return result
}
