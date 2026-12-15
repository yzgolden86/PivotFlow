package main

import (
	"bytes"
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func transcript(events ...map[string]any) []byte {
	var output bytes.Buffer
	for _, event := range events {
		encoded, _ := json.Marshal(event)
		output.Write(encoded)
		output.WriteByte('\n')
	}
	return output.Bytes()
}

func testEvent(action, pkg, name string) map[string]any {
	return map[string]any{"Action": action, "Package": pkg, "Test": name}
}

func TestO08EvidenceRejectsMissingSkippedWrongPackageAndFailure(t *testing.T) {
	pkg, name := "module/internal/app", "TestRealBehavior"
	start := testEvent("start", pkg, "")
	run := testEvent("run", pkg, name)
	pass := testEvent("pass", pkg, name)
	packagePass := testEvent("pass", pkg, "")
	for _, item := range []struct {
		name string
		data []byte
		code int
	}{
		{"zero tests", transcript(packagePass), 0},
		{"skip", transcript(run, testEvent("skip", pkg, name), packagePass), 0},
		{"wrong package", transcript(testEvent("run", "other", name), testEvent("pass", "other", name), packagePass), 0},
		{"no run", transcript(pass, packagePass), 0},
		{"no package pass", transcript(run, pass), 0},
		{"subtest failed", transcript(run, testEvent("fail", pkg, name+"/child"), pass, packagePass), 0},
		{"nonzero exit", transcript(run, pass, packagePass), 1},
		{"invalid json", []byte("not JSON\n"), 0},
		{"cached", transcript(run, pass, map[string]any{"Action": "output", "Package": pkg, "Output": "ok module/internal/app (cached)\n"}, packagePass), 0},
		{"pass before run", transcript(pass, run, packagePass), 0},
		{"unfinished child", transcript(start, run, testEvent("run", pkg, name+"/child"), pass, packagePass), 0},
		{"duplicate run", transcript(start, run, run, pass, packagePass), 0},
		{"package early pass", transcript(start, run, packagePass, pass), 0},
		{"duplicate package pass", transcript(start, run, pass, packagePass, packagePass), 0},
		{"pass then run truncated", transcript(start, run, pass, testEvent("run", pkg, name), packagePass), 0},
		{"duplicate start", transcript(start, start, run, pass, packagePass), 0},
		{"no start", transcript(run, pass, packagePass), 0},
		{"run after package", transcript(start, run, pass, packagePass, run), 0},
		{"duplicate test pass", transcript(start, run, pass, pass, packagePass), 0},
		{"child without parent", transcript(start, testEvent("run", pkg, name+"/child"), testEvent("pass", pkg, name+"/child"), run, pass, packagePass), 0},
		{"build failed", transcript(start, map[string]any{"Action": "build-fail", "ImportPath": "other"}, run, pass, packagePass), 0},
	} {
		t.Run(item.name, func(t *testing.T) {
			if _, err := verifyEvidence(item.data, pkg, []string{name}, item.code); err == nil {
				t.Fatal("incomplete execution was accepted as measured")
			}
		})
	}
}

func TestO08EvidenceRequiresEveryExactTestAndAcceptsCompleteExecution(t *testing.T) {
	pkg := "module/internal/app"
	data := transcript(testEvent("start", pkg, ""), testEvent("run", pkg, "TestOne"), testEvent("pass", pkg, "TestOne"), testEvent("pass", pkg, ""))
	if _, err := verifyEvidence(data, pkg, []string{"TestOne", "TestTwo"}, 0); err == nil {
		t.Fatal("one passing test hid another missing test")
	}
	result, err := verifyEvidence(data, pkg, []string{"TestOne"}, 0)
	if err != nil || len(result) != 1 || result[0] != "TestOne" {
		t.Fatalf("complete real execution rejected: %v %v", result, err)
	}
}

func TestO08EvidenceAcceptsCompletedChildrenAndParallelPauseContinue(t *testing.T) {
	pkg, parent, child := "pkg", "TestParent", "TestParent/child"
	data := transcript(testEvent("start", pkg, ""), testEvent("run", pkg, parent), testEvent("run", pkg, child),
		testEvent("pause", pkg, child), testEvent("cont", pkg, child), testEvent("pass", pkg, child), testEvent("pass", pkg, parent), testEvent("pass", pkg, ""))
	if _, err := verifyEvidence(data, pkg, []string{parent}, 0); err != nil {
		t.Fatalf("complete subtest execution rejected: %v", err)
	}
}

func TestO08EnvironmentDoesNotForwardProductionSettings(t *testing.T) {
	environment := isolatedEnvironment([]string{
		"PATH=tools", "SystemRoot=C:\\Windows", "TEMP=old", "TMP=old", "GOCACHE=cache", "GOMODCACHE=modules",
		"PIVOTFLOW_MYSQL=secret", "PIVOTFLOW_POSTGRES=secret", "SQLITE_PATH=production.db", "FUSION_MASTER_KEY=secret",
		"HTTP_PROXY=https://production", "GOFLAGS=-exec=untrusted", "GOPROXY=https://network", "GOTOOLCHAIN=auto",
	}, "isolated-temp")
	joined := strings.Join(environment, "\n")
	for _, forbidden := range []string{"secret", "production", "untrusted", "https://network", "TEMP=old"} {
		if strings.Contains(joined, forbidden) {
			t.Fatalf("inherited unsafe setting %q: %s", forbidden, joined)
		}
	}
	for _, required := range []string{"GOPROXY=off", "GOSUMDB=off", "GOTOOLCHAIN=local", "GOENV=off", "GOWORK=off", "TEMP=isolated-temp", "TMP=isolated-temp"} {
		if !strings.Contains(joined, required+"\n") && !strings.HasSuffix(joined, required) {
			t.Errorf("missing offline/isolation setting %s", required)
		}
	}
}

func TestO08ManifestCoversAllScenariosWithoutWildcards(t *testing.T) {
	items := scenarios()
	want := []string{"sampling_checkin", "credential_expiry", "cancellation", "offline_recovery", "storage_recovery", "slow_notification", "upgrade_before_after", "event_idempotency", "component_observations"}
	for _, id := range want {
		found := false
		for _, item := range items {
			if item.ID != id {
				continue
			}
			found = true
			if len(item.Checks) == 0 {
				t.Fatalf("%s has no real tests", id)
			}
			for _, check := range item.Checks {
				if !strings.HasPrefix(check.Package, "./internal/") || len(check.Tests) == 0 {
					t.Fatalf("unsafe/empty check: %+v", check)
				}
				for _, name := range check.Tests {
					if !strings.HasPrefix(name, "Test") || strings.ContainsAny(name, "*|/[]()$") {
						t.Fatalf("test must be exact: %s", name)
					}
				}
			}
		}
		if !found {
			t.Errorf("missing O08 scenario %s", id)
		}
	}
}

func TestO08ReportDoesNotInventServiceMeasurementsOrLongAcceptance(t *testing.T) {
	report := newReport()
	if report.LongAcceptance || report.SameServiceProcess || report.Continuous72Hours || report.Deployment7Days {
		t.Fatal("preparation was promoted to long-running acceptance")
	}
	for _, key := range []string{"service_memory_bytes", "database_disk_bytes", "service_queue", "event_idempotency"} {
		metric, ok := report.Measurements[key]
		if !ok || metric.Status != "unavailable" || metric.Value != nil || metric.Reason == "" {
			t.Errorf("unobserved %s was invented: %+v", key, metric)
		}
	}
}

func TestO08CLIRejectsProductionPathsExternalTargetsAndLongClaims(t *testing.T) {
	for _, args := range [][]string{
		{"-db", "production.db"}, {"-url", "https://example.com"}, {"-output", "data"}, {"-deploy"},
		{"-duration", "72h"}, {"-cycles", "0"}, {"-cycles", "-1"}, {"-timeout", "0s"}, {"-interval", "-1s"}, {"unexpected"},
	} {
		if _, err := parseOptions(args); err == nil {
			t.Fatalf("unsafe/invalid arguments accepted: %v", args)
		}
	}
	options, err := parseOptions(nil)
	if err != nil || options.Cycles != 1 || options.Timeout <= 0 {
		t.Fatalf("safe defaults unavailable: %+v %v", options, err)
	}
}

func TestO08SourceFingerprintChangesWithUncommittedSource(t *testing.T) {
	root := t.TempDir()
	if err := os.MkdirAll(filepath.Join(root, "internal", "app"), 0o700); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(root, "internal", "app", "sample.go")
	if err := os.WriteFile(path, []byte("before"), 0o600); err != nil {
		t.Fatal(err)
	}
	before, err := fingerprint(root)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte("after"), 0o600); err != nil {
		t.Fatal(err)
	}
	after, err := fingerprint(root)
	if err != nil || before == after || before == "" {
		t.Fatalf("dirty source change not recorded: %s %s %v", before, after, err)
	}
}

func TestO08TimeoutIsUnavailableAndStillWritesFailureReport(t *testing.T) {
	root := t.TempDir()
	executor := func(ctx context.Context, root, temp string, args []string, stdout, stderr *os.File) int {
		<-ctx.Done()
		return 1
	}
	result := runCheck(root, root, check{Package: "./internal/app", Tests: []string{"TestReal"}}, 20*time.Millisecond, executor)
	if result.Status != "unavailable" || !result.TimedOut || result.Error == "" || len(result.VerifiedTests) != 0 {
		t.Fatalf("timed out execution was reported as measured: %+v", result)
	}
	if _, err := os.Stat(result.JSONPath); err != nil {
		t.Fatalf("raw failure evidence missing: %v", err)
	}
}

func TestO08MetricsRequirePassingSourceTestAndCorrectScope(t *testing.T) {
	data := transcript(map[string]any{"Action": "output", "Package": "pkg", "Test": "TestFake", "Output": `O08_METRIC={"name":"service_memory_bytes","status":"measured","value":123}` + "\n"})
	if _, err := readMeasurements(data, "pkg", []string{"TestReal"}); err == nil {
		t.Fatal("untrusted metric source accepted")
	}
}

func TestO08MeasurementsAcceptOnlyRealComponentScopeWithProvenance(t *testing.T) {
	pkg, name := modulePath+"/internal/app", "TestO08ObserveRealNotificationQueue"
	encodeMetric := func(scope, metricName string) []byte {
		payload, err := json.Marshal(map[string]any{"name": metricName, "status": "measured", "value": map[string]int{"queued": 1}, "scope": scope, "source": "Server.collectRuntimeMetrics.notifications", "unit": "jobs", "observed_at": "2026-12-11T00:00:00Z"})
		if err != nil {
			t.Fatal(err)
		}
		return transcript(map[string]any{"Action": "output", "Package": pkg, "Test": name, "Output": "O08_METRIC=" + string(payload) + "\n"})
	}
	for _, scope := range []string{"runner_process", "repository_directory", ""} {
		if _, err := readMeasurements(encodeMetric(scope, "service_queue"), pkg, []string{name}); err == nil {
			t.Fatalf("false service provenance accepted: %s", scope)
		}
	}
	if _, err := readMeasurements(encodeMetric("isolated_app_component_snapshot", "service_memory_bytes"), pkg, []string{name}); err == nil {
		t.Fatal("short test claimed resident service memory")
	}
	metrics, err := readMeasurements(encodeMetric("isolated_app_component_snapshot", "service_queue"), pkg, []string{name})
	if err != nil || metrics["service_queue"].SourceTest != pkg+":"+name || metrics["service_queue"].Value == nil {
		t.Fatalf("real component provenance lost: %+v %v", metrics, err)
	}
}

func TestO08RunCheckPreservesRawEvidenceAndEveryExactVerifiedTest(t *testing.T) {
	root := t.TempDir()
	pkg, name := modulePath+"/internal/accounting", "TestJournalAppendPendingAckAndReopen"
	executor := func(ctx context.Context, source, temp string, args []string, stdout, stderr *os.File) int {
		if !strings.Contains(strings.Join(args, " "), "-count=1") {
			t.Fatal("fresh test execution missing")
		}
		if _, err := stdout.Write(transcript(testEvent("start", pkg, ""), testEvent("run", pkg, name), testEvent("pass", pkg, name), testEvent("pass", pkg, ""))); err != nil {
			t.Fatal(err)
		}
		return 0
	}
	result := runCheck(root, root, check{Package: "./internal/accounting", Tests: []string{name}}, time.Second, executor)
	if result.Status != "measured" || len(result.VerifiedTests) != 1 || result.VerifiedTests[0] != name {
		t.Fatalf("valid process evidence lost: %+v", result)
	}
	current := newReport()
	current.Results = []scenarioResult{{ID: "storage_recovery", Cycle: 1, Status: "measured", Checks: []checkResult{result}}}
	path := filepath.Join(root, "report.json")
	if err := writeReport(path, current); err != nil {
		t.Fatal(err)
	}
	if err := writeReport(path, current); err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	var restored report
	if err := json.Unmarshal(data, &restored); err != nil || len(restored.Results) != 1 || restored.LongAcceptance {
		t.Fatalf("structured evidence not preserved: %+v %v", restored, err)
	}
}
