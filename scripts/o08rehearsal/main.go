package main

import (
	"bufio"
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"io/fs"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"regexp"
	"runtime"
	"sort"
	"strings"
	"time"
)

type check struct {
	Package string   `json:"package"`
	Tests   []string `json:"tests"`
}

type scenario struct {
	ID       string  `json:"id"`
	Boundary string  `json:"boundary"`
	Checks   []check `json:"checks"`
}

type measurement struct {
	Status     string `json:"status"`
	Value      any    `json:"value"`
	Reason     string `json:"reason,omitempty"`
	Scope      string `json:"scope,omitempty"`
	Source     string `json:"source,omitempty"`
	Unit       string `json:"unit,omitempty"`
	ObservedAt string `json:"observed_at,omitempty"`
	SourceTest string `json:"source_test,omitempty"`
}

type report struct {
	Version            int                    `json:"version"`
	Status             string                 `json:"status"`
	Purpose            string                 `json:"purpose"`
	StartedAt          time.Time              `json:"started_at"`
	FinishedAt         time.Time              `json:"finished_at"`
	WallSeconds        float64                `json:"wall_seconds"`
	GoVersion          string                 `json:"go_version"`
	SourceBefore       string                 `json:"source_before"`
	SnapshotSHA256     string                 `json:"snapshot_sha256"`
	SourceAfter        string                 `json:"source_after"`
	SourceChanged      bool                   `json:"source_changed_during_run"`
	SnapshotRoot       string                 `json:"snapshot_root"`
	OutputRoot         string                 `json:"output_root"`
	Error              string                 `json:"error,omitempty"`
	LongAcceptance     bool                   `json:"long_acceptance"`
	SameServiceProcess bool                   `json:"same_service_process"`
	Continuous72Hours  bool                   `json:"continuous_72_hours"`
	Deployment7Days    bool                   `json:"deployment_7_days"`
	Measurements       map[string]measurement `json:"measurements"`
	Results            []scenarioResult       `json:"results"`
}

type scenarioResult struct {
	ID       string        `json:"id"`
	Cycle    int           `json:"cycle"`
	Status   string        `json:"status"`
	Boundary string        `json:"boundary"`
	Checks   []checkResult `json:"checks"`
}

type checkResult struct {
	Check         check                  `json:"check"`
	Command       []string               `json:"command"`
	Status        string                 `json:"status"`
	StartedAt     time.Time              `json:"started_at"`
	WallSeconds   float64                `json:"wall_seconds"`
	ExitCode      int                    `json:"exit_code"`
	TimedOut      bool                   `json:"timed_out"`
	Error         string                 `json:"error,omitempty"`
	VerifiedTests []string               `json:"verified_tests"`
	JSONPath      string                 `json:"json_path"`
	StderrPath    string                 `json:"stderr_path"`
	Measurements  map[string]measurement `json:"measurements,omitempty"`
}

type options struct {
	Cycles   int
	Timeout  time.Duration
	Interval time.Duration
	List     bool
}

type testJSON struct {
	Action  string
	Package string
	Test    string
	Output  string
}

const modulePath = "github.com/yzgolden86/PivotFlow"

func scenarios() []scenario {
	appCheck := func(names ...string) check { return check{Package: "./internal/app", Tests: names} }
	return []scenario{
		{ID: "sampling_checkin", Boundary: "real scheduler + synthetic adapter + temporary SQLite; compressed slots, no wall-clock soak", Checks: []check{appCheck(
			"TestIntervalBalanceDefaultAndDurableOncePerSlot", "TestIntervalBalanceFailedSlotRemainsUnknownAndDoesNotSpin",
			"TestDailyBalanceSchedulerSamplesOnceWithoutModelRefresh", "TestR07ManualSuccessSettlesTheScheduledDay")}},
		{ID: "credential_expiry", Boundary: "real credential lifecycle against loopback synthetic Sub2API; expired/rate_limited classifications, no real renewal", Checks: []check{appCheck(
			"TestCredentialLifecycleHourlyRecoversExpired", "TestCredentialLifecycleHourlyRecoveryBoundsAndRateLimit")}},
		{ID: "cancellation", Boundary: "real task/outcome cancellation; queued and sent POST; no real upstream", Checks: []check{appCheck(
			"TestSiteTaskOutcomeQueuedScheduledCancellationRecordsDailyAttempt", "TestR07CancelAfterPOSTCannotBecomeSafeToRetry",
			"TestSiteTaskOutcomeCancelAfterCheckinSuccessKeepsSavedFact")}},
		{ID: "offline_recovery", Boundary: "synthetic timeout + loopback HTTP response loss; real request recovery, no OS network disconnection", Checks: []check{appCheck(
			"TestRefreshAccountRetriesOnTimeout", "TestRefreshAccountGivesUpAfterTimeoutRetries", "TestR07RealHTTPResponseTimeoutSendsOnlyOnePOST")}},
		{ID: "storage_recovery", Boundary: "real SQLite/journal reopen, SQL write fault and lost commit; no remote DB or full recovery-set switch", Checks: []check{appCheck(
			"TestR07KnownResultSurvivesJournalReopenAndOnlyReplaysSQL", "TestR07LostPrimaryCommitUsesMatchingReceiptBeforeAck",
			"TestR07ScheduledBalanceWriteFailureCannotReportSuccessAndReplaysWithoutRead"),
			{Package: "./internal/accounting", Tests: []string{"TestJournalAppendPendingAckAndReopen", "TestJournalAppendRejectsConflictingPayloadWithoutOverwrite"}}}},
		{ID: "slow_notification", Boundary: "real notification worker + bounded queue + loopback webhook; no external channel delivery", Checks: []check{appCheck(
			"TestO02SlowNotificationDoesNotBlockBusinessOrConfig", "TestO02QueueBacklogAndFailuresAreVisibleAndBounded",
			"TestO02NotificationFailureIsVisibleWithoutInfiniteResend")}},
		{ID: "upgrade_before_after", Boundary: "real read-only readiness gate before upgrade and post-backup calls/credential rotation; no binary upgrade/migration/rollback", Checks: []check{
			{Package: "./internal/version", Tests: []string{"TestO07UpgradeReadinessBlocksUnsafeArtifactsAndBackups"}},
			{Package: "./internal/storage/sql", Tests: []string{"TestApplyTokenSettlement_ReceiptSurvivesReopen"}}}},
		{ID: "event_idempotency", Boundary: "real SQL receipts + concurrent duplicate/conflicting event replay; temporary SQLite only", Checks: []check{
			{Package: "./internal/storage/sql", Tests: []string{"TestApplyTokenSettlement_DuplicateDoesNotDoubleIncrement", "TestApplyTokenSettlement_DuplicateIDMismatchedPayloadConflicts", "TestApplyTokenSettlement_ConcurrentReplayAppliesOnce"}}}},
		{ID: "component_observations", Boundary: "real component queue snapshot and exact SQLite/journal/WAL/SHM file sizes; no service RSS or continuous trend", Checks: []check{
			appCheck("TestO08ObserveRealNotificationQueue"), {Package: "./internal/storage", Tests: []string{"TestO08ObserveRealSQLiteDiskAndSettlementReplay"}}}},
	}
}

func verifyEvidence(data []byte, pkg string, tests []string, exitCode int) ([]string, error) {
	if exitCode != 0 {
		return nil, fmt.Errorf("go test exited %d", exitCode)
	}
	active, finished, passed := map[string]bool{}, map[string]bool{}, map[string]bool{}
	phase := "absent"
	packagePassed := false
	scanner := bufio.NewScanner(bytes.NewReader(data))
	scanner.Buffer(make([]byte, 4096), 4*1024*1024)
	for scanner.Scan() {
		var event testJSON
		if err := json.Unmarshal(scanner.Bytes(), &event); err != nil {
			return nil, fmt.Errorf("invalid test JSON: %w", err)
		}
		if event.Action == "" {
			return nil, errors.New("test event lacks action")
		}
		if event.Action == "fail" || event.Action == "skip" || event.Action == "build-fail" {
			return nil, fmt.Errorf("%s: %s %s", event.Action, event.Package, event.Test)
		}
		if strings.Contains(event.Output, "(cached)") {
			return nil, errors.New("cached execution is not fresh evidence")
		}
		if event.Package != pkg {
			continue
		}
		switch event.Action {
		case "start":
			if phase != "absent" || event.Test != "" {
				return nil, errors.New("duplicate or malformed package start")
			}
			phase = "running"
		case "run":
			if phase != "running" || event.Test == "" || active[event.Test] || finished[event.Test] {
				return nil, fmt.Errorf("test started outside valid execution: %s", event.Test)
			}
			if parent, _, child := strings.Cut(event.Test, "/"); child && !active[parent] {
				return nil, fmt.Errorf("subtest started without active parent: %s", event.Test)
			}
			active[event.Test] = true
		case "pass":
			if event.Test == "" {
				if phase != "running" || len(active) != 0 {
					return nil, errors.New("package passed early or more than once")
				}
				phase = "finished"
				packagePassed = true
				continue
			}
			if phase != "running" || !active[event.Test] {
				return nil, fmt.Errorf("pass without preceding run: %s", event.Test)
			}
			for child := range active {
				if strings.HasPrefix(child, event.Test+"/") {
					return nil, fmt.Errorf("parent passed with unfinished child: %s", child)
				}
			}
			delete(active, event.Test)
			finished[event.Test] = true
			passed[event.Test] = true
		}
	}
	if err := scanner.Err(); err != nil {
		return nil, err
	}
	if !packagePassed || phase != "finished" || len(active) != 0 {
		return nil, errors.New("missing successful package terminal event")
	}
	for _, name := range tests {
		if !finished[name] || !passed[name] {
			return nil, fmt.Errorf("required exact test did not run and pass: %s", name)
		}
	}
	return append([]string(nil), tests...), nil
}

func isolatedEnvironment(inherited []string, temporary string) []string {
	allowed := map[string]bool{"PATH": true, "SYSTEMROOT": true, "WINDIR": true, "COMSPEC": true, "PATHEXT": true, "GOROOT": true, "GOMODCACHE": true, "GOCACHE": true}
	result := []string{}
	present := map[string]bool{}
	for _, setting := range inherited {
		name, _, ok := strings.Cut(setting, "=")
		if ok && allowed[strings.ToUpper(name)] {
			result = append(result, setting)
			present[strings.ToUpper(name)] = true
		}
	}
	if !present["GOMODCACHE"] {
		userRoot, err := os.UserHomeDir()
		if err == nil {
			result = append(result, "GOMODCACHE="+filepath.Join(userRoot, "go", "pkg", "mod"))
		}
	}
	if !present["GOCACHE"] {
		result = append(result, "GOCACHE="+filepath.Join(temporary, "go-build"))
	}
	return append(result, "GOPROXY=off", "GOSUMDB=off", "GOTOOLCHAIN=local", "GOENV=off", "GOWORK=off", "GOFLAGS=", "CGO_ENABLED=0",
		"TEMP="+temporary, "TMP="+temporary, "TMPDIR="+temporary, "GOTMPDIR="+temporary,
		"HOME="+temporary, "USERPROFILE="+temporary, "XDG_CONFIG_HOME="+temporary,
		"FUSION_MASTER_KEY_FILE="+filepath.Join(temporary, "synthetic-master.key"), "FUSION_MASTER_KEY_VERSION=o08-synthetic-only")
}

func newReport() report {
	measurements := map[string]measurement{}
	for _, key := range []string{"service_memory_bytes", "database_disk_bytes", "service_queue", "event_idempotency"} {
		measurements[key] = measurement{Status: "unavailable", Value: nil, Reason: "no successful instrumented real component observation yet"}
	}
	measurements["service_memory_bytes"] = measurement{Status: "unavailable", Value: nil, Reason: "tests restart processes; no resident service PID/RSS/heap source; runner memory is excluded"}
	return report{Version: 1, Status: "unavailable", Purpose: "runner_preparation_only", StartedAt: time.Now().UTC(), GoVersion: runtime.Version(), Measurements: measurements, Results: []scenarioResult{}}
}

func parseOptions(args []string) (options, error) {
	var parsed options
	flags := flag.NewFlagSet("o08-rehearsal", flag.ContinueOnError)
	flags.SetOutput(io.Discard)
	flags.IntVar(&parsed.Cycles, "cycles", 1, "fresh regression cycles; never same-service soak")
	flags.DurationVar(&parsed.Timeout, "timeout", 5*time.Minute, "maximum per test command")
	flags.DurationVar(&parsed.Interval, "interval", 0, "wall-clock gap between regression cycles")
	flags.BoolVar(&parsed.List, "list", false, "print audited scenario manifest only")
	if err := flags.Parse(args); err != nil {
		return parsed, err
	}
	if flags.NArg() != 0 || parsed.Cycles < 1 || parsed.Cycles > 1000 || parsed.Timeout <= 0 || parsed.Timeout > time.Hour || parsed.Interval < 0 {
		return parsed, errors.New("invalid options: cycles 1..1000, timeout (0,1h], interval >=0, no positional args")
	}
	return parsed, nil
}

func sourceFiles(root string) ([]string, error) {
	files := []string{}
	for _, top := range []string{"go.mod", "go.sum", "internal", "scripts/o08rehearsal"} {
		path := filepath.Join(root, filepath.FromSlash(top))
		if _, err := os.Stat(path); os.IsNotExist(err) {
			continue
		} else if err != nil {
			return nil, err
		}
		err := filepath.WalkDir(path, func(path string, entry fs.DirEntry, walkErr error) error {
			if walkErr != nil {
				return walkErr
			}
			if entry.IsDir() {
				if entry.Name() == "logs" {
					return filepath.SkipDir
				}
				return nil
			}
			if entry.Type()&os.ModeSymlink != 0 {
				return fmt.Errorf("source symlink refused: %s", path)
			}
			info, err := entry.Info()
			if err != nil {
				return err
			}
			if !info.Mode().IsRegular() {
				return fmt.Errorf("non-regular source refused: %s", path)
			}
			relative, err := filepath.Rel(root, path)
			if err == nil {
				files = append(files, relative)
			}
			return err
		})
		if err != nil {
			return nil, err
		}
	}
	sort.Strings(files)
	return files, nil
}

func fingerprint(root string) (string, error) {
	files, err := sourceFiles(root)
	if err != nil {
		return "", err
	}
	hash := sha256.New()
	for _, relative := range files {
		data, err := os.ReadFile(filepath.Join(root, relative))
		if err != nil {
			return "", err
		}
		sum := sha256.Sum256(data)
		_, _ = fmt.Fprintf(hash, "%s\x00%x\n", filepath.ToSlash(relative), sum)
	}
	return hex.EncodeToString(hash.Sum(nil)), nil
}

func copySnapshot(root, target string) error {
	files, err := sourceFiles(root)
	if err != nil {
		return err
	}
	for _, relative := range files {
		data, err := os.ReadFile(filepath.Join(root, relative))
		if err != nil {
			return err
		}
		path := filepath.Join(target, relative)
		if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
			return err
		}
		if err := os.WriteFile(path, data, 0o600); err != nil {
			return err
		}
	}
	return nil
}

type executeTest func(context.Context, string, string, []string, *os.File, *os.File) int

func executeGo(ctx context.Context, root, temp string, args []string, stdout, stderr *os.File) int {
	command := exec.CommandContext(ctx, "go", args...)
	command.Dir = root
	inherited := os.Environ()
	if os.Getenv("GOCACHE") == "" {
		inherited = append(inherited, "GOCACHE="+filepath.Join(filepath.Dir(root), "go-cache"))
	}
	command.Env = isolatedEnvironment(inherited, temp)
	command.Stdout, command.Stderr = stdout, stderr
	command.WaitDelay = 3 * time.Second
	if err := command.Run(); err != nil {
		var exit *exec.ExitError
		if errors.As(err, &exit) {
			return exit.ExitCode()
		}
		_, _ = fmt.Fprintln(stderr, err)
		return -1
	}
	return 0
}

func runCheck(root, output string, selected check, timeout time.Duration, executor executeTest) checkResult {
	result := checkResult{Check: selected, Status: "unavailable", StartedAt: time.Now().UTC(), VerifiedTests: []string{}}
	result.JSONPath, result.StderrPath = filepath.Join(output, "test.jsonl"), filepath.Join(output, "stderr.txt")
	if err := os.MkdirAll(output, 0o700); err != nil {
		result.Error = err.Error()
		return result
	}
	temp := filepath.Join(output, "tmp")
	if err := os.MkdirAll(temp, 0o700); err != nil {
		result.Error = err.Error()
		return result
	}
	stdout, err := os.OpenFile(result.JSONPath, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o600)
	if err != nil {
		result.Error = err.Error()
		return result
	}
	defer func() { _ = stdout.Close() }()
	stderr, err := os.OpenFile(result.StderrPath, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o600)
	if err != nil {
		result.Error = err.Error()
		return result
	}
	defer func() { _ = stderr.Close() }()
	quoted := make([]string, 0, len(selected.Tests))
	for _, name := range selected.Tests {
		quoted = append(quoted, regexp.QuoteMeta(name))
	}
	args := []string{"test", "-json", "-tags", "sonic,o08rehearsal", "-mod=readonly", "-count=1", "-p=1", "-parallel=1", "-timeout", timeout.String(), "-run", "^(" + strings.Join(quoted, "|") + ")$", selected.Package}
	result.Command = append([]string{"go"}, args...)
	ctx, cancel := context.WithTimeout(context.Background(), timeout)
	defer cancel()
	result.ExitCode = executor(ctx, root, temp, args, stdout, stderr)
	result.TimedOut = errors.Is(ctx.Err(), context.DeadlineExceeded)
	result.WallSeconds = time.Since(result.StartedAt).Seconds()
	if err := stdout.Close(); err != nil {
		result.Error = err.Error()
		return result
	}
	data, err := os.ReadFile(result.JSONPath)
	if err != nil {
		result.Error = err.Error()
		return result
	}
	if result.TimedOut {
		result.Error = "command timed out; no acceptance evidence"
		return result
	}
	pkg := modulePath + strings.TrimPrefix(selected.Package, ".")
	verified, err := verifyEvidence(data, pkg, selected.Tests, result.ExitCode)
	if err != nil {
		result.Error = err.Error()
		return result
	}
	metrics, err := readMeasurements(data, pkg, verified)
	if err != nil {
		result.Error = err.Error()
		return result
	}
	result.Status, result.VerifiedTests, result.Measurements = "measured", verified, metrics
	return result
}

func readMeasurements(data []byte, pkg string, verified []string) (map[string]measurement, error) {
	allowedSources := map[string]string{
		modulePath + "/internal/app:TestO08ObserveRealNotificationQueue":                 "isolated_app_component_snapshot",
		modulePath + "/internal/storage:TestO08ObserveRealSQLiteDiskAndSettlementReplay": "isolated_storage_component_snapshot",
	}
	result := map[string]measurement{}
	scanner := bufio.NewScanner(bytes.NewReader(data))
	scanner.Buffer(make([]byte, 4096), 4*1024*1024)
	for scanner.Scan() {
		var event testJSON
		if err := json.Unmarshal(scanner.Bytes(), &event); err != nil {
			return nil, err
		}
		_, text, found := strings.Cut(event.Output, "O08_METRIC=")
		if !found {
			continue
		}
		accepted := false
		for _, name := range verified {
			if name == event.Test {
				accepted = true
			}
		}
		scope, trusted := allowedSources[event.Package+":"+event.Test]
		if !accepted || !trusted || event.Package != pkg || event.Action != "output" {
			return nil, errors.New("metric did not originate in verified instrumented component test")
		}
		var envelope struct {
			Name string `json:"name"`
			measurement
		}
		if err := json.Unmarshal([]byte(strings.TrimSpace(text)), &envelope); err != nil {
			return nil, err
		}
		if envelope.Name == "service_memory_bytes" || (envelope.Name != "service_queue" && envelope.Name != "database_disk_bytes" && envelope.Name != "event_idempotency") || envelope.Scope != scope || envelope.Status != "measured" || envelope.Value == nil || envelope.Source == "" || envelope.Unit == "" || envelope.ObservedAt == "" {
			return nil, errors.New("metric lacks trustworthy scope/source/value or claims resident service memory")
		}
		envelope.SourceTest = event.Package + ":" + event.Test
		result[envelope.Name] = envelope.measurement
	}
	return result, scanner.Err()
}

func writeReport(path string, current report) error {
	data, err := json.MarshalIndent(current, "", "  ")
	if err != nil {
		return err
	}
	if err := os.WriteFile(path+".tmp", append(data, '\n'), 0o600); err != nil {
		return err
	}
	return os.Rename(path+".tmp", path)
}

func run(options options) (reportPath string, runErr error) {
	root, err := os.Getwd()
	if err != nil {
		return "", err
	}
	module, err := os.ReadFile(filepath.Join(root, "go.mod"))
	if err != nil || !strings.Contains(string(module), "module "+modulePath) {
		return "", errors.New("run from the PivotFlow repository root")
	}
	output, err := os.MkdirTemp("", "pivotflow-o08-")
	if err != nil {
		return "", err
	}
	reportPath = filepath.Join(output, "report.json")
	current := newReport()
	current.OutputRoot, current.SnapshotRoot = output, filepath.Join(output, "source")
	defer func() {
		current.FinishedAt = time.Now().UTC()
		current.WallSeconds = current.FinishedAt.Sub(current.StartedAt).Seconds()
		if runErr != nil {
			current.Error = runErr.Error()
			current.Status = "unavailable"
		}
		current.SourceAfter, err = fingerprint(root)
		current.SourceChanged = current.SourceAfter != current.SourceBefore
		if err != nil {
			runErr = errors.Join(runErr, err)
		}
		if err := writeReport(reportPath, current); err != nil {
			runErr = errors.Join(runErr, err)
		}
	}()
	current.SourceBefore, err = fingerprint(root)
	if err != nil {
		return reportPath, err
	}
	if err := copySnapshot(root, current.SnapshotRoot); err != nil {
		return reportPath, err
	}
	current.SnapshotSHA256, err = fingerprint(current.SnapshotRoot)
	if err != nil {
		return reportPath, err
	}
	if current.SnapshotSHA256 != current.SourceBefore {
		return reportPath, errors.New("source changed during snapshot; retry when files are stable")
	}
	stop, cancel := signal.NotifyContext(context.Background(), os.Interrupt)
	defer cancel()
	failures := 0
	for cycle := 1; cycle <= options.Cycles; cycle++ {
		for _, selected := range scenarios() {
			if stop.Err() != nil {
				return reportPath, stop.Err()
			}
			row := scenarioResult{ID: selected.ID, Cycle: cycle, Status: "measured", Boundary: selected.Boundary}
			for index, check := range selected.Checks {
				directory := filepath.Join(output, fmt.Sprintf("cycle-%03d", cycle), selected.ID, fmt.Sprintf("check-%02d", index+1))
				result := runCheck(current.SnapshotRoot, directory, check, options.Timeout, executeGo)
				row.Checks = append(row.Checks, result)
				if result.Status != "measured" {
					row.Status = "unavailable"
					failures++
				}
				for name, metric := range result.Measurements {
					current.Measurements[name] = metric
				}
				fmt.Printf("cycle=%d scenario=%s status=%s tests=%d exit=%d error=%s\n", cycle, selected.ID, result.Status, len(result.VerifiedTests), result.ExitCode, result.Error)
			}
			current.Results = append(current.Results, row)
			if err := writeReport(reportPath, current); err != nil {
				return reportPath, err
			}
		}
		if cycle < options.Cycles {
			select {
			case <-stop.Done():
				return reportPath, stop.Err()
			case <-time.After(options.Interval):
			}
		}
	}
	if failures != 0 {
		return reportPath, fmt.Errorf("%d test commands unavailable/failed; inspect raw JSON and stderr", failures)
	}
	current.Status = "preparation_verified"
	return reportPath, nil
}

func main() {
	options, err := parseOptions(os.Args[1:])
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(2)
	}
	if options.List {
		data, err := json.MarshalIndent(scenarios(), "", "  ")
		if err != nil {
			fmt.Fprintln(os.Stderr, err)
			os.Exit(1)
		}
		fmt.Println(string(data))
		return
	}
	path, err := run(options)
	fmt.Printf("O08_REPORT=%s\n", path)
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}
