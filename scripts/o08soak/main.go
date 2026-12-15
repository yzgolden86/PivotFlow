package main

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"log"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"time"
)

const modulePath = "github.com/yzgolden86/PivotFlow"

type options struct {
	Duration       time.Duration
	SampleInterval time.Duration
	LoadInterval   time.Duration
	Output         string
	ServiceBinary  string
	MinFreeBytes   int64
	MaxDataBytes   int64
	Status         string
	List           bool
}

type sourceIdentity struct {
	Commit string
	Dirty  bool
}

func parseOptions(args []string) (options, error) {
	var parsed options
	flags := flag.NewFlagSet("o08-soak", flag.ContinueOnError)
	flags.SetOutput(io.Discard)
	flags.DurationVar(&parsed.Duration, "duration", 72*time.Hour, "real wall-clock target duration; never accelerated")
	flags.DurationVar(&parsed.SampleInterval, "sample-interval", time.Minute, "sample interval; acceptance requires <= 1m")
	flags.DurationVar(&parsed.LoadInterval, "load-interval", 15*time.Second, "synthetic successful request interval")
	flags.StringVar(&parsed.Output, "output", "", "new evidence directory; defaults under docs/research/<date>/o08-soak")
	flags.StringVar(&parsed.ServiceBinary, "service-binary", "", "fixed PivotFlow executable; omitted means build once")
	flags.Int64Var(&parsed.MinFreeBytes, "min-free-bytes", 1<<30, "stop before the data volume falls below this threshold")
	flags.Int64Var(&parsed.MaxDataBytes, "max-data-bytes", 4<<30, "stop before observed database files exceed this size")
	flags.StringVar(&parsed.Status, "status", "", "print an existing run's state.json and exit")
	flags.BoolVar(&parsed.List, "list", false, "print the fixed soak contract and exit")
	if err := flags.Parse(args); err != nil {
		return parsed, err
	}
	if flags.NArg() != 0 {
		return parsed, errors.New("no positional arguments are accepted")
	}
	if parsed.List || parsed.Status != "" {
		return parsed, nil
	}
	if parsed.Duration < time.Minute || parsed.Duration > 30*24*time.Hour {
		return parsed, errors.New("duration must be between 1m and 30d")
	}
	if parsed.SampleInterval < 5*time.Second || parsed.SampleInterval > time.Hour {
		return parsed, errors.New("sample-interval must be between 5s and 1h")
	}
	if parsed.LoadInterval < time.Second || parsed.LoadInterval > time.Hour {
		return parsed, errors.New("load-interval must be between 1s and 1h")
	}
	if parsed.SampleInterval > parsed.Duration {
		return parsed, errors.New("sample-interval must not exceed duration")
	}
	if parsed.MinFreeBytes < 0 || parsed.MaxDataBytes <= 0 {
		return parsed, errors.New("min-free-bytes must be >=0 and max-data-bytes must be >0")
	}
	if parsed.ServiceBinary != "" {
		absolute, err := filepath.Abs(parsed.ServiceBinary)
		if err != nil {
			return parsed, err
		}
		parsed.ServiceBinary = absolute
	}
	return parsed, nil
}

func main() {
	log.SetFlags(log.LstdFlags | log.LUTC | log.Lmicroseconds)
	if len(os.Args) > 1 && os.Args[1] == "--launch-detached" {
		if err := launchDetachedCommand(os.Args[2:]); err != nil {
			fmt.Fprintln(os.Stderr, err)
			os.Exit(1)
		}
		return
	}
	parsed, err := parseOptions(os.Args[1:])
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(2)
	}
	if parsed.List {
		manifest := map[string]any{
			"purpose": "synthetic_same_service_soak",
			"acceptance": map[string]any{
				"minimum_real_wall_clock_hours":   72,
				"maximum_sample_interval_seconds": 60,
				"sample_gap_policy":               "require an on-time observation for every full interval from service start plus a separate final sample",
				"load_policy":                     "require completed load, successful requests, upstream inference and a success after the last failure",
				"same_process_required":           true,
				"restart_policy":                  "stop and mark discontinuity; never concatenate restarts",
				"deployment_7_days":               false,
			},
			"sample_fields": []string{
				"service_pid", "rss_working_set", "private_bytes", "go_heap", "goroutines",
				"real_runtime_queues", "billing_pending_and_age", "journal_pending_and_age",
				"database_wal_shm_bytes", "volume_free_bytes", "load_and_upstream_counters",
			},
			"excluded_claims": []string{
				"real deployment", "real upstream", "real credentials", "signed release", "7-day observation",
			},
		}
		data, _ := json.MarshalIndent(manifest, "", "  ")
		fmt.Println(string(data))
		return
	}
	if parsed.Status != "" {
		if err := printRunStatus(parsed.Status); err != nil {
			fmt.Fprintln(os.Stderr, err)
			os.Exit(1)
		}
		return
	}

	root, err := os.Getwd()
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
	module, err := os.ReadFile(filepath.Join(root, "go.mod"))
	if err != nil || !strings.Contains(string(module), "module "+modulePath) {
		fmt.Fprintln(os.Stderr, "run from the PivotFlow repository root")
		os.Exit(2)
	}
	output, err := prepareOutput(root, parsed.Output)
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
	if err := runSoak(root, output, parsed); err != nil {
		fmt.Fprintln(os.Stderr, "O08_SOAK_ERROR="+err.Error())
		os.Exit(1)
	}
	fmt.Println("O08_SOAK_REPORT=" + filepath.Join(output, "report.json"))
}

func prepareOutput(root, requested string) (string, error) {
	var output string
	if strings.TrimSpace(requested) == "" {
		output = filepath.Join(root, "docs", "research", time.Now().UTC().Format("2006-01-02"), "o08-soak",
			"run-"+time.Now().UTC().Format("20060102T150405Z"))
	} else {
		absolute, err := filepath.Abs(requested)
		if err != nil {
			return "", err
		}
		output = absolute
	}
	entries, err := os.ReadDir(output)
	if err == nil && len(entries) != 0 {
		return "", fmt.Errorf("output directory is not empty: %s", output)
	}
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		return "", err
	}
	for _, directory := range []string{"", "data", "logs", "samples"} {
		if err := os.MkdirAll(filepath.Join(output, directory), 0o700); err != nil {
			return "", err
		}
	}
	return output, nil
}

func printRunStatus(path string) error {
	info, err := os.Stat(path)
	if err != nil {
		return err
	}
	if info.IsDir() {
		reportPath := filepath.Join(path, "report.json")
		if reportInfo, err := os.Stat(reportPath); err == nil && reportInfo.Mode().IsRegular() {
			path = reportPath
		} else {
			path = filepath.Join(path, "state.json")
		}
	}
	data, err := os.ReadFile(path)
	if err != nil {
		return err
	}
	var state runState
	if err := json.Unmarshal(data, &state); err != nil {
		return err
	}
	var output map[string]any
	if err := json.Unmarshal(data, &output); err != nil {
		return err
	}
	observedAt := time.Now().UTC()
	observedStatus, observationErr := observeRunStatus(state, observedAt)
	output["recorded_status"] = state.Status
	output["observed_at"] = observedAt
	output["status"] = observedStatus
	if observationErr != nil {
		output["observation_error"] = observationErr.Error()
		output["continuous_72_hours"] = false
		output["acceptance_eligible"] = false
		output["same_service_process"] = false
	}
	if state.LastSampleAt != nil && output["status"] == statusRunning {
		output["sample_age_seconds"] = observedAt.Sub(*state.LastSampleAt).Seconds()
	}
	pretty, err := json.MarshalIndent(output, "", "  ")
	if err != nil {
		return err
	}
	if _, err := fmt.Println(string(pretty)); err != nil {
		return err
	}
	return observationErr
}

func observeRunStatus(state runState, now time.Time) (string, error) {
	if state.Status != statusRunning && state.Status != statusBuilding {
		return state.Status, nil
	}
	if state.RunnerPID <= 0 || state.RunnerStartedAt.IsZero() {
		return statusInterrupted, errors.New("live state has no recorded runner process identity")
	}
	checks := []struct {
		name    string
		pid     int
		started time.Time
	}{
		{"runner", state.RunnerPID, state.RunnerStartedAt},
	}
	if state.Status == statusRunning {
		if state.ServicePID <= 0 || state.ServiceStartedAt.IsZero() {
			return statusInterrupted, errors.New("running state has no recorded service process identity")
		}
		checks = append(checks, struct {
			name    string
			pid     int
			started time.Time
		}{"service", state.ServicePID, state.ServiceStartedAt})
	}
	for _, check := range checks {
		started, err := processStartedAt(check.pid)
		if err != nil {
			return statusInterrupted, fmt.Errorf("%s process %d is unavailable: %w", check.name, check.pid, err)
		}
		legacyEstimate := check.name == "service" && state.Version < 2 && started.Sub(check.started).Abs() <= 2*time.Second
		if !started.Equal(check.started) && !legacyEstimate {
			return statusInterrupted, fmt.Errorf("%s process identity changed (pid %d was reused)", check.name, check.pid)
		}
	}
	if state.Status == statusBuilding && (state.StartedAt.IsZero() || now.Sub(state.StartedAt) > 20*time.Minute || state.StartedAt.Sub(now) > time.Minute) {
		return statusInterrupted, errors.New("build has no recent start evidence (maximum 20 minutes)")
	}
	if state.Status == statusRunning {
		lastSample := state.ServiceStartedAt
		if state.LastSampleAt != nil {
			lastSample = *state.LastSampleAt
		}
		maxSampleAge := max(5*time.Minute, 3*time.Duration(state.SampleIntervalSeconds*float64(time.Second)))
		age := now.Sub(lastSample)
		if age < -time.Minute || age > maxSampleAge {
			return statusInterrupted, fmt.Errorf("last sample is stale or in the future (age %s, limit %s)", age.Round(time.Second), maxSampleAge)
		}
	}
	return state.Status, nil
}

func randomHex(bytes int) (string, error) {
	raw := make([]byte, bytes)
	if _, err := rand.Read(raw); err != nil {
		return "", err
	}
	return hex.EncodeToString(raw), nil
}

func randomBase64URL(bytes int) (string, error) {
	raw := make([]byte, bytes)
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
	address, ok := listener.Addr().(*net.TCPAddr)
	if !ok {
		return 0, errors.New("unexpected listener address")
	}
	return address.Port, nil
}

func loopbackURL(port int) string {
	return fmt.Sprintf("http://127.0.0.1:%d", port)
}

func buildService(root, output string, logger *log.Logger) (string, string, error) {
	binary := filepath.Join(output, "pivotflow-o08.exe")
	if runtime.GOOS != "windows" {
		binary = filepath.Join(output, "pivotflow-o08")
	}
	logPath := filepath.Join(output, "logs", "build.log")
	file, err := os.Create(logPath)
	if err != nil {
		return "", "", err
	}
	defer func() { _ = file.Close() }()
	writer := io.MultiWriter(file, logger.Writer())
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Minute)
	defer cancel()
	command := exec.CommandContext(ctx, "go", "build", "-tags", "sonic", "-mod=readonly", "-trimpath", "-o", binary, ".")
	command.Dir = root
	command.Stdout = writer
	command.Stderr = writer
	command.Env = append(os.Environ(), "GOPROXY=off", "GOSUMDB=off", "GOTOOLCHAIN=local", "CGO_ENABLED=0")
	if err := command.Run(); err != nil {
		return "", "", fmt.Errorf("build service: %w (log: %s)", err, logPath)
	}
	digest, err := sha256File(binary)
	if err != nil {
		return "", "", err
	}
	return binary, digest, nil
}
