package main

import (
	"bytes"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestO08StatusHelper(t *testing.T) {
	if path := os.Getenv("O08_STATUS_TEST_PATH"); path != "" {
		if err := printRunStatus(path); err != nil {
			fmt.Fprintln(os.Stderr, err)
			os.Exit(4)
		}
		os.Exit(0)
	}
}

func TestO08StatusInspectsHeartbeatAndProcessIdentityWithoutRewritingEvidence(t *testing.T) {
	started, err := processStartedAt(os.Getpid())
	if err != nil {
		t.Fatal(err)
	}
	now := time.Now().UTC()
	for _, scenario := range []struct {
		name       string
		update     func(map[string]any)
		wantStatus string
		wantError  bool
	}{
		{"fresh", func(state map[string]any) {}, "running", false},
		{"stale", func(state map[string]any) { state["last_sample_at"] = now.Add(-10 * time.Minute) }, "interrupted", true},
		{"runner_missing", func(state map[string]any) { state["runner_pid"] = 2147483647 }, "interrupted", true},
		{"service_missing", func(state map[string]any) { state["service_pid"] = 2147483647 }, "interrupted", true},
		{"runner_reused", func(state map[string]any) { state["runner_started_at"] = started.Add(-time.Hour) }, "interrupted", true},
		{"service_reused", func(state map[string]any) { state["service_started_at"] = started.Add(-time.Hour) }, "interrupted", true},
		{"runner_reused_within_second", func(state map[string]any) { state["runner_started_at"] = started.Add(-time.Second) }, "interrupted", true},
		{"measured_service_reused", func(state map[string]any) {
			state["version"] = 2
			state["service_started_at"] = started.Add(-time.Second)
		}, "interrupted", true},
		{"legacy_estimated_service_start", func(state map[string]any) { state["service_started_at"] = started.Add(-time.Second) }, "running", false},
		{"service_identity_missing", func(state map[string]any) { delete(state, "service_pid") }, "interrupted", true},
		{"legacy_runner_identity_missing", func(state map[string]any) { delete(state, "runner_pid") }, "interrupted", true},
		{"completed_history", func(state map[string]any) {
			state["status"] = "completed"
			state["runner_pid"] = 2147483647
			state["service_pid"] = 2147483647
			state["last_sample_at"] = now.Add(-time.Hour)
			state["acceptance_eligible"] = true
			state["continuous_wall_seconds"] = 259201
		}, "completed", false},
	} {
		t.Run(scenario.name, func(t *testing.T) {
			state := map[string]any{
				"version": 1, "run_id": "status-fixture", "status": "running",
				"runner_pid": os.Getpid(), "runner_started_at": started,
				"service_pid": os.Getpid(), "service_started_at": started,
				"started_at": started, "last_sample_at": now,
				"sample_interval_seconds": 60, "continuous_wall_seconds": 60,
				"continuous_72_hours": false, "acceptance_eligible": false,
			}
			scenario.update(state)
			payload, err := json.Marshal(state)
			if err != nil {
				t.Fatal(err)
			}
			path := filepath.Join(t.TempDir(), "state.json")
			if err := os.WriteFile(path, payload, 0600); err != nil {
				t.Fatal(err)
			}
			command := exec.Command(os.Args[0], "-test.run=^TestO08StatusHelper$")
			command.Env = append(os.Environ(), "O08_STATUS_TEST_PATH="+path)
			var stdout, stderr bytes.Buffer
			command.Stdout, command.Stderr = &stdout, &stderr
			runErr := command.Run()
			if (runErr != nil) != scenario.wantError {
				t.Errorf("status exit err=%v stdout=%s stderr=%s", runErr, &stdout, &stderr)
			}
			var result map[string]any
			if err := json.Unmarshal(stdout.Bytes(), &result); err != nil {
				t.Fatalf("status output is not JSON: %v output=%s", err, &stdout)
			}
			if result["status"] != scenario.wantStatus {
				t.Errorf("status=%v want %s; output=%s", result["status"], scenario.wantStatus, &stdout)
			}
			if result["recorded_status"] != state["status"] {
				t.Errorf("status observation lost recorded status: %s", &stdout)
			}
			if result["continuous_wall_seconds"] != float64(state["continuous_wall_seconds"].(int)) || result["acceptance_eligible"] != state["acceptance_eligible"] {
				t.Errorf("status query invented new continuity evidence: %s", &stdout)
			}
			after, err := os.ReadFile(path)
			if err != nil || !bytes.Equal(payload, after) {
				t.Errorf("status query rewrote recorded evidence: %v", err)
			}
		})
	}
}

func TestO08DetachedLaunchRejectsInvalidContractBeforeCreatingFiles(t *testing.T) {
	directory := t.TempDir()
	record := filepath.Join(directory, "identity.json")
	stdout := filepath.Join(directory, "runner.stdout.log")
	stderr := filepath.Join(directory, "runner.stderr.log")
	output := filepath.Join(directory, "output")
	for _, args := range [][]string{
		{"-record", record, "-stdout", stdout, "-stderr", stderr, "-directory", directory},
		{"-record", record, "-stdout", stdout, "-stderr", stderr, "-directory", directory, "--", "-duration", "0s", "-output", output},
		{"-record", record, "-stdout", stdout, "-stderr", stderr, "-directory", directory, "--", "-duration", "1m", "-output", "relative-output"},
	} {
		if err := launchDetachedCommand(args); err == nil {
			t.Fatalf("accepted invalid detached launch: %v", args)
		}
		for _, path := range []string{record, stdout, stderr} {
			if _, err := os.Stat(path); !os.IsNotExist(err) {
				t.Fatalf("invalid launch created process evidence file %q: %v", path, err)
			}
		}
	}
}

func TestO08DetachedEnvironmentRetainsOnlyProcessRequirements(t *testing.T) {
	input := []string{
		"Path=C:\\Windows\\System32",
		"SYSTEMROOT=C:\\Windows",
		"GOMODCACHE=C:\\go\\pkg\\mod",
		"GOCACHE=C:\\go-build",
		"GOTMPDIR=C:\\go-tmp",
		"PIVOTFLOW_PASS=operator-secret",
		"FUSION_MASTER_KEY=credential-secret",
		"HTTPS_PROXY=http://private-proxy",
		"GITHUB_TOKEN=runner-secret",
		"CODEX_HOME=C:\\Users\\private\\.codex",
	}
	settings := detachedEnvironment(input, filepath.Join(t.TempDir(), "run-home"))
	environment := strings.ToUpper(strings.Join(settings, "\n"))
	for _, required := range []string{"PATH=C:\\Windows\\System32", "SYSTEMROOT=C:\\Windows", "HOME=", "GOMODCACHE=C:\\go\\pkg\\mod", "GOCACHE=C:\\go-build", "GOTMPDIR=C:\\go-tmp", "GOPROXY=off", "GOTOOLCHAIN=local"} {
		if !strings.Contains(environment, strings.ToUpper(required)) {
			t.Fatalf("detached runner environment lost %q: %s", required, environment)
		}
	}
	for _, forbidden := range []string{"operator-secret", "credential-secret", "private-proxy", "runner-secret", ".codex"} {
		if strings.Contains(environment, forbidden) {
			t.Fatalf("detached runner inherited %q: %s", forbidden, environment)
		}
	}
}
