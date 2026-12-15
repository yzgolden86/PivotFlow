package main

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/yzgolden86/PivotFlow/internal/storage"
)

func TestO08SoakShortRunCannotClaimLongAcceptance(t *testing.T) {
	started := time.Date(2026, 12, 13, 0, 0, 0, 0, time.UTC)
	result := evaluateContinuity(continuityInput{
		ServicePID:     4242,
		ServiceStarted: started,
		FirstSampleAt:  started.Add(time.Second),
		LastSampleAt:   started.Add(71 * time.Hour),
		TargetDuration: 72 * time.Hour,
		SampleInterval: time.Minute,
		Samples:        4261,
	})
	if result.Continuous72Hours {
		t.Fatal("short run claimed continuous 72 hours")
	}
	if result.AcceptanceEligible {
		t.Fatal("a 71-hour run must not be promoted to a complete 72-hour acceptance")
	}
	if result.LastError == "" {
		t.Fatal("short run did not explain why acceptance is unavailable")
	}
}

func TestO08SoakProcessIdentityAndRestartBreakContinuity(t *testing.T) {
	started := time.Date(2026, 12, 13, 0, 0, 0, 0, time.UTC)
	result := evaluateContinuity(continuityInput{
		ServicePID:      4242,
		ServiceRestarts: 1,
		ServiceStarted:  started,
		FirstSampleAt:   started.Add(time.Second),
		LastSampleAt:    started.Add(73 * time.Hour),
		TargetDuration:  72 * time.Hour,
		SampleInterval:  time.Minute,
		Samples:         4381,
	})
	if result.SameServiceProcess || result.Continuous72Hours {
		t.Fatalf("restart was accepted as one service process: %+v", result)
	}
	if len(result.Discontinuities) == 0 {
		t.Fatal("restart discontinuity was not recorded")
	}
}

func TestO08SoakFinalSampleUpdatesLoadAndErrorCounters(t *testing.T) {
	started := time.Now().UTC()
	previous := started.Add(55 * time.Second)
	state := runState{ServicePID: 42, ServiceStartedAt: started, SampleIntervalSeconds: 5, Samples: 12, LastSampleAt: &previous, TotalLoadAttempted: 29}
	final := sampleRecord{
		Index: 13, ServicePID: 42, ServiceAlive: true, ObservedAt: started.Add(time.Minute),
		ScheduledAt: started.Add(time.Minute), Volume: volumeObservation{Available: true, FreeBytes: new(int64(1 << 30))},
		GapSeconds: 5, Process: processObservation{StartTime: &started},
		Runtime:  &runtimeObservation{HealthState: "working"},
		Load:     loadSnapshot{Attempted: 32, Succeeded: 30, Failed: 1, Canceled: 1},
		Upstream: upstreamSnapshot{StreamRequests: 10}, Errors: []string{"volume unavailable"},
	}
	updateStateFromSample(&state, final, started, final.ObservedAt)
	if state.TotalLoadAttempted != 32 || state.TotalLoadSucceeded != 30 || state.TotalLoadFailed != 1 || state.TotalLoadCanceled != 1 || state.TotalStreamRequests != 10 {
		t.Errorf("final counters do not match the persisted sample: %+v", state)
	}
	if state.ErrorSamples != 1 || state.ConsecutiveErrorSamples != 1 {
		t.Errorf("errors=%d consecutive=%d", state.ErrorSamples, state.ConsecutiveErrorSamples)
	}
	final.Index++
	final.ObservedAt = final.ObservedAt.Add(5 * time.Second)
	final.ScheduledAt = final.ObservedAt
	final.Errors = nil
	updateStateFromSample(&state, final, started, final.ObservedAt)
	if state.ErrorSamples != 1 || state.ConsecutiveErrorSamples != 0 || len(state.Discontinuities) != 0 {
		t.Fatalf("recovered sample lost error history or produced a gap: %+v", state)
	}
}

func TestO08SoakIncompleteSamplingCannotEarnAcceptance(t *testing.T) {
	started := time.Date(2026, 12, 13, 0, 0, 0, 0, time.UTC)
	last := started.Add(72 * time.Hour)
	for _, scenario := range []struct {
		name   string
		reason string
		change func(*runState, *sampleRecord)
	}{
		{"valid", "", func(state *runState, record *sampleRecord) {}},
		{"interval", "sample_interval_out_of_range", func(state *runState, record *sampleRecord) { state.SampleIntervalSeconds = 90 }},
		{"earlier_gap", "sample_gap", func(state *runState, record *sampleRecord) { state.Discontinuities = []string{"sample_gap"} }},
		{"missing_period", "sample_gap", func(state *runState, record *sampleRecord) { record.GapSeconds = 120 }},
		{"observed_gap", "sample_gap", func(state *runState, record *sampleRecord) { state.LastSampleAt = new(last.Add(-121 * time.Second)) }},
		{"backward_clock", "sample_time_regression", func(state *runState, record *sampleRecord) { record.GapSeconds = -1 }},
		{"repeated_time", "sample_time_regression", func(state *runState, record *sampleRecord) { state.LastSampleAt = &last }},
		{"missing_index", "sample_index_mismatch", func(state *runState, record *sampleRecord) { record.Index++ }},
		{"missing_start", "process_start_time_unavailable", func(state *runState, record *sampleRecord) { record.Process.StartTime = nil }},
		{"missing_runtime", "runtime_metrics_unavailable", func(state *runState, record *sampleRecord) { record.Runtime = nil }},
		{"missing_volume", "volume_free_bytes_unavailable", func(state *runState, record *sampleRecord) { record.Volume = volumeObservation{} }},
		{"missing_minute_before_close", "insufficient_samples", func(state *runState, record *sampleRecord) {
			state.Samples, record.Index = 4319, 4320
			state.LastSampleAt = new(last.Add(-119900 * time.Millisecond))
			record.GapSeconds = 119.9
		}},
		{"dead_service", "service_exited", func(state *runState, record *sampleRecord) { record.ServiceAlive = false }},
		{"wrong_pid", "service_pid_changed", func(state *runState, record *sampleRecord) { record.ServicePID++ }},
		{"wrong_start", "process_start_time_changed", func(state *runState, record *sampleRecord) {
			changed := started.Add(time.Second)
			record.Process.StartTime = &changed
		}},
		{"sparse", "insufficient_samples", func(state *runState, record *sampleRecord) { state.Samples, record.Index = 1, 2 }},
	} {
		t.Run(scenario.name, func(t *testing.T) {
			state := runState{Status: statusCompleted, ServicePID: 42, ServiceStartedAt: started, SampleIntervalSeconds: 60, TargetDurationSeconds: 259200,
				Samples: 4320, LastSampleAt: new(last.Add(-time.Minute))}
			record := sampleRecord{Index: 4321, Final: true, ServiceAlive: true, ServicePID: 42, ObservedAt: last, GapSeconds: 60, Process: processObservation{StartTime: &started}}
			record.ScheduledAt = last
			record.Volume = volumeObservation{Available: true, FreeBytes: new(int64(1 << 30))}
			record.Load = loadSnapshot{Attempted: 17280, Succeeded: 17280}
			record.Upstream = upstreamSnapshot{Requests: 17280, ChatRequests: 17280}
			record.Runtime = &runtimeObservation{HealthState: "healthy"}
			scenario.change(&state, &record)
			updateStateFromSample(&state, record, started.Add(time.Second), last)
			if scenario.reason == "" {
				if !state.AcceptanceEligible || !state.Continuous72Hours || len(state.Discontinuities) != 0 {
					t.Fatalf("complete evidence rejected: %+v", state)
				}
				return
			}
			if state.AcceptanceEligible || state.Continuous72Hours || !slices.Contains(state.Discontinuities, scenario.reason) {
				t.Fatalf("invalid evidence accepted: eligible=%t continuous=%t reasons=%v", state.AcceptanceEligible, state.Continuous72Hours, state.Discontinuities)
			}
		})
	}
}

func TestO08SoakScheduledSlotCannotBeReplacedByLateObservation(test *testing.T) {
	started := time.Date(2026, 12, 13, 0, 0, 0, 0, time.UTC)
	for _, timing := range []struct {
		name      string
		scheduled time.Duration
		observed  time.Duration
	}{
		{"skipped_tick", 2 * time.Minute, 120900 * time.Millisecond},
		{"expired_tick", time.Minute, 120900 * time.Millisecond},
		{"duplicate_tick", 0, time.Minute + time.Second},
	} {
		test.Run(timing.name, func(test *testing.T) {
			first := started.Add(time.Second)
			state := runState{Status: statusRunning, ServicePID: 42, ServiceStartedAt: started, SampleIntervalSeconds: 60, Samples: 1, LastSampleAt: &first}
			record := sampleRecord{Index: 2, ServicePID: 42, ServiceAlive: true, Process: processObservation{StartTime: &started},
				ScheduledAt: started.Add(timing.scheduled), ObservedAt: started.Add(timing.observed), GapSeconds: (timing.observed - time.Second).Seconds(),
				Runtime: &runtimeObservation{}, Volume: volumeObservation{Available: true, FreeBytes: new(int64(1 << 30))}}
			updateStateFromSample(&state, record, first, record.ObservedAt)
			if !slices.Contains(state.Discontinuities, "sample_slot_missed") {
				test.Fatalf("missed slot hidden by %.1fs gap: %v", record.GapSeconds, state.Discontinuities)
			}
		})
	}
}

func TestO08SoakRejectsMissingOrUnrecoveredLoad(test *testing.T) {
	started := time.Date(2026, 12, 13, 0, 0, 0, 0, time.UTC)
	last := started.Add(72 * time.Hour)
	for _, scenario := range []struct {
		name     string
		load     loadSnapshot
		upstream upstreamSnapshot
	}{
		{"no_attempts", loadSnapshot{}, upstreamSnapshot{}},
		{"all_failed", loadSnapshot{Attempted: 40, Failed: 40}, upstreamSnapshot{Requests: 40, ChatRequests: 40}},
		{"models_only", loadSnapshot{Attempted: 40, Succeeded: 40}, upstreamSnapshot{Requests: 40, ModelsRequests: 40}},
		{"unrecovered", loadSnapshot{Attempted: 40, Succeeded: 1, Failed: 39, LastStatus: 503}, upstreamSnapshot{Requests: 40, ChatRequests: 40}},
		{"still_in_flight", loadSnapshot{Attempted: 40, Succeeded: 38}, upstreamSnapshot{Requests: 40, ChatRequests: 40}},
	} {
		test.Run(scenario.name, func(test *testing.T) {
			state := runState{Status: statusCompletedWithError, ServicePID: 42, ServiceStartedAt: started, SampleIntervalSeconds: 60,
				TargetDurationSeconds: 259200, Samples: 4320, LastSampleAt: new(last.Add(-time.Minute))}
			record := sampleRecord{Index: 4321, Final: true, ServicePID: 42, ServiceAlive: true, Process: processObservation{StartTime: &started},
				ScheduledAt: last, ObservedAt: last, GapSeconds: 60, Runtime: &runtimeObservation{}, Load: scenario.load, Upstream: scenario.upstream,
				Volume: volumeObservation{Available: true, FreeBytes: new(int64(1 << 30))}}
			updateStateFromSample(&state, record, started.Add(time.Second), last)
			if !state.Continuous72Hours || state.AcceptanceEligible || state.LoadEvidenceError == "" || strings.Contains(soakResult(state), "verified") {
				test.Fatalf("72h of metrics alone earned business acceptance: wall=%t eligible=%t result=%s", state.Continuous72Hours, state.AcceptanceEligible, soakResult(state))
			}
		})
	}
}

func TestO08SoakUnavailableVolumeCannotBypassSafetyThreshold(test *testing.T) {
	for _, volume := range []volumeObservation{{}, {Available: true}, {FreeBytes: new(int64(200))}} {
		if err := sampleSafetyError(sampleRecord{Volume: volume}, options{MinFreeBytes: 100, MaxDataBytes: 1000}); err == nil {
			test.Fatalf("missing space measurement bypassed safety threshold: %+v", volume)
		}
	}
}

func TestO08SoakFullTimelineRequiresEveryMinuteAndRecovery(test *testing.T) {
	started := time.Date(2026, 12, 13, 0, 0, 0, 0, time.UTC)
	for _, scenario := range []struct {
		name     string
		skip     int
		failure  int
		eligible bool
	}{
		{"all_minutes", -1, -1, true},
		{"missing_middle_minute", 2160, -1, false},
		{"missing_last_minute", 4319, -1, false},
		{"recovered_after_503", -1, 2160, true},
		{"last_request_failed", -1, 4319, false},
	} {
		test.Run(scenario.name, func(test *testing.T) {
			state := runState{Status: statusRunning, ServicePID: 42, ServiceStartedAt: started, TargetDurationSeconds: 259200, SampleIntervalSeconds: 60}
			first := started.Add(time.Second)
			record := sampleRecord{ServicePID: 42, ServiceAlive: true, Process: processObservation{StartTime: &started},
				Runtime: &runtimeObservation{HealthState: "healthy"}, Volume: volumeObservation{Available: true, FreeBytes: new(int64(1 << 30))}}
			for minute := 0; minute <= 4320; minute++ {
				if minute == scenario.skip {
					continue
				}
				record.Index++
				record.ScheduledAt = started.Add(time.Duration(minute) * time.Minute)
				record.ObservedAt = record.ScheduledAt.Add(time.Second)
				if scenario.skip >= 0 && minute == scenario.skip+1 {
					record.ObservedAt = record.ObservedAt.Add(-100 * time.Millisecond)
				}
				if state.LastSampleAt != nil {
					record.GapSeconds = record.ObservedAt.Sub(*state.LastSampleAt).Seconds()
				}
				record.Final = minute == 4320
				if !record.Final {
					record.Upstream.ChatRequests++
					record.Upstream.Requests++
					record.Load.Attempted++
					if minute == scenario.failure {
						record.Load.Failed++
						record.Load.LastFailureAttempt = record.Load.Attempted
					} else {
						record.Load.Succeeded++
						record.Load.LastSuccessAttempt = record.Load.Attempted
					}
				}
				updateStateFromSample(&state, record, first, record.ObservedAt)
				if state.AcceptanceEligible {
					test.Fatalf("accepted running state at minute %d", minute)
				}
			}
			state.Status = statusCompleted
			if scenario.failure >= 0 {
				state.Status = statusCompletedWithError
			}
			state.updateContinuity(first, record.ObservedAt)
			if state.AcceptanceEligible != scenario.eligible || strings.Contains(soakResult(state), "verified") != scenario.eligible {
				test.Fatalf("unexpected timeline result %q with reasons %v and load error %q", soakResult(state), state.Discontinuities, state.LoadEvidenceError)
			}
		})
	}
}

func TestO08SoakAtomicWritePreservesExistingDirectory(test *testing.T) {
	path := filepath.Join(test.TempDir(), "report.json")
	if err := os.Mkdir(path, 0700); err != nil {
		test.Fatal(err)
	}
	if err := writeJSONAtomic(path, runState{}); err == nil {
		test.Fatal("write replaced an existing directory")
	}
	if info, err := os.Stat(path); err != nil || !info.IsDir() {
		test.Fatalf("unexpected destination change: %v", err)
	}
}

func TestO08SoakManifestFailureFinalizesBuildingState(test *testing.T) {
	output, err := prepareOutput("", test.TempDir())
	if err != nil {
		test.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(output, "manifest.json", "blocked"), 0700); err != nil {
		test.Fatal(err)
	}
	binary := filepath.Join(output, "unused")
	if err := os.WriteFile(binary, []byte("unused"), 0600); err != nil {
		test.Fatal(err)
	}
	if err := runSoak(output, output, options{ServiceBinary: binary}); err == nil || !strings.Contains(err.Error(), "manifest.json") {
		test.Fatalf("expected manifest write failure, got %v", err)
	}
	for _, name := range []string{"state.json", "report.json"} {
		data, err := os.ReadFile(filepath.Join(output, name))
		if err != nil {
			test.Fatal(err)
		}
		var state runState
		if err := json.Unmarshal(data, &state); err != nil {
			test.Fatal(err)
		}
		if state.Status != statusFailed || state.FinishedAt == nil || state.AcceptanceEligible || !strings.Contains(state.LastError, "manifest.json") {
			test.Fatalf("incomplete failure state in %s: %+v", name, state)
		}
	}
}

func TestO08ReportFailurePreservesFinalSampleAndFailure(test *testing.T) {
	output := test.TempDir()
	if err := os.MkdirAll(filepath.Join(output, "report.json", "blocked"), 0700); err != nil {
		test.Fatal(err)
	}
	state := runState{Status: statusRunning, Samples: 12}
	path := filepath.Join(output, "state.json")
	if err := writeJSONAtomic(path, state); err != nil {
		test.Fatal(err)
	}
	state.Status, state.Samples = statusCompleted, 13
	state.FinishedAt = new(time.Now().UTC())
	state.AcceptanceEligible, state.Continuous72Hours = true, true
	state.TotalLoadSucceeded = 31
	if err := writeFinalReport(output, soakReport{runState: state}); err == nil {
		test.Fatal("missing report write error")
	}
	data, err := os.ReadFile(path)
	if err != nil {
		test.Fatal(err)
	}
	var got runState
	if err := json.Unmarshal(data, &got); err != nil {
		test.Fatal(err)
	}
	if got.Status != statusFailed || got.FinishedAt == nil || got.AcceptanceEligible || got.Continuous72Hours ||
		got.Samples != 13 || got.TotalLoadSucceeded != 31 || !slices.Contains(got.Discontinuities, "report_write_failed") {
		test.Fatalf("report failure left incorrect state: %+v", got)
	}
}

func TestO08SoakStopDrainsTimedOutRequestBeforeSnapshot(test *testing.T) {
	entered := make(chan struct{})
	release := make(chan struct{})
	server := httptest.NewServer(http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
		close(entered)
		select {
		case <-request.Context().Done():
		case <-release:
		}
	}))
	defer server.Close()
	defer close(release)
	load := newLoadGenerator(server.URL, "synthetic", "test", time.Hour)
	load.start()
	select {
	case <-entered:
	case <-time.After(5 * time.Second):
		test.Fatal("load did not begin")
	}
	if err := load.stopAndWait(20 * time.Millisecond); err == nil {
		test.Fatal("expected timeout while draining blocked request")
	}
	select {
	case <-load.done:
	default:
		test.Error("stop returned with a request still in flight")
	}
	if got := load.snapshot(); got.Attempted != 1 || got.Failed != 1 || got.Canceled != 0 || got.Succeeded != 0 {
		test.Fatalf("incomplete final load snapshot: %+v", got)
	}
}

func TestO08SoakRuntimeRequiresRealObservation(test *testing.T) {
	queue := `{"enabled":true,"capacity":10,"queued":0,"buffered":0,"dropped":0}`
	valid := `{"observed_at":123,"process":{"goroutines":35,"heap_alloc_bytes":2048},"health":{"state":"healthy"},
		"logs":` + queue + `,"notifications":` + queue + `,"request_traces":` + queue + `,"token_failure_stats":` + queue + `,
		"billing":{"enabled":true,"pending":0,"oldest_pending_at":0},
		"journal_capacity":{"enabled":false,"state":"disabled","pending":0,"oldest_pending_age_ms":0}}`
	for _, field := range []string{"logs", "notifications", "request_traces", "token_failure_stats", "billing", "journal_capacity", "capacity", "buffered", "dropped", "queued", "pending", "oldest_pending_at", "oldest_pending_age_ms"} {
		body := strings.Replace(valid, `"`+field+`":`, `"omitted":`, 1)
		server := httptest.NewServer(http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
			_, _ = writer.Write([]byte(`{"success":true,"data":` + body + `}`))
		}))
		_, err := fetchRuntimeMetrics(server.URL, "synthetic")
		server.Close()
		if err == nil {
			test.Errorf("missing %s became a measured zero", field)
		}
	}
	for _, body := range []string{`{}`, `{"success":false,"error":"not ready"}`, `{"success":true,"data":{}}`, `{"observed_at":1,"health":{"state":"healthy"}}`, `{"success":false,"data":` + valid + `}`} {
		server := httptest.NewServer(http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
			_, _ = writer.Write([]byte(body))
		}))
		_, err := fetchRuntimeMetrics(server.URL, "synthetic")
		server.Close()
		if err == nil {
			test.Errorf("accepted empty runtime observation %s", body)
		}
	}
	server := httptest.NewServer(http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
		_, _ = writer.Write([]byte(`{"success":true,"data":` + valid + `}`))
	}))
	defer server.Close()
	observation, err := fetchRuntimeMetrics(server.URL, "synthetic")
	if err != nil || observation.HealthState != "healthy" || observation.Process.Goroutines != 35 {
		test.Fatalf("lost valid observation: %+v, err=%v", observation, err)
	}
}

func TestO08UpstreamRecordsObservedStreamCancellation(test *testing.T) {
	for _, path := range []string{"/v1/chat/completions", "/v1/responses"} {
		test.Run(path, func(test *testing.T) {
			upstream := newSyntheticUpstream()
			server := httptest.NewServer(upstream)
			defer server.Close()
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			request, err := http.NewRequestWithContext(ctx, http.MethodPost, server.URL+path, strings.NewReader(`{"model":"synthetic","stream":true}`))
			if err != nil {
				test.Fatal(err)
			}
			response, err := server.Client().Do(request)
			if err != nil {
				test.Fatal(err)
			}
			defer func() { _ = response.Body.Close() }()
			if _, err := bufio.NewReader(response.Body).ReadString('\n'); err != nil {
				test.Fatal(err)
			}
			cancel()
			server.Close()
			if got := upstream.statsSnapshot(); got.Cancellations != 1 || got.StreamRequests != 1 {
				test.Fatalf("upstream lost stream cancellation: %+v", got)
			}
		})
	}
}

func TestO08SoakFailedCancellationProbeIsNotReportedAsCanceled(test *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
		http.Error(writer, "not ready", http.StatusServiceUnavailable)
	}))
	defer server.Close()
	load := newLoadGenerator(server.URL, "synthetic", "test", time.Hour)
	load.sequence.Store(46)
	load.sendOne()
	if got := load.snapshot(); got.Attempted != 1 || got.Failed != 1 || got.Canceled != 0 || got.LastStatus != 503 {
		test.Fatalf("failed probe counted as cancellation: %+v", got)
	}
}

func TestO08SoakMissingDatabaseFileIsUnavailableNotZero(t *testing.T) {
	missing := filepath.Join(t.TempDir(), "missing.db")
	observation := observeFile(missing)
	if observation.Exists || observation.Bytes != nil {
		t.Fatalf("missing database file became a fabricated observation: %+v", observation)
	}
}

func TestO08SyntheticUpstreamServesJSONAndSSE(t *testing.T) {
	upstream := newSyntheticUpstream()
	server := httptest.NewServer(upstream)
	defer server.Close()

	body := []byte(`{"model":"o08-synthetic-model","stream":false,"messages":[{"role":"user","content":"probe"}]}`)
	response, err := http.Post(server.URL+"/v1/chat/completions", "application/json", bytes.NewReader(body))
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = response.Body.Close() }()
	if response.StatusCode != http.StatusOK {
		t.Fatalf("non-stream status=%d", response.StatusCode)
	}
	var payload map[string]any
	if err := json.NewDecoder(response.Body).Decode(&payload); err != nil {
		t.Fatal(err)
	}
	if payload["object"] != "chat.completion" {
		t.Fatalf("non-stream payload=%+v", payload)
	}

	body = []byte(`{"model":"o08-synthetic-model","stream":true,"messages":[{"role":"user","content":"probe"}]}`)
	request, err := http.NewRequest(http.MethodPost, server.URL+"/v1/chat/completions", bytes.NewReader(body))
	if err != nil {
		t.Fatal(err)
	}
	request.Header.Set("Content-Type", "application/json")
	response, err = http.DefaultClient.Do(request)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = response.Body.Close() }()
	if response.StatusCode != http.StatusOK {
		t.Fatalf("stream status=%d", response.StatusCode)
	}
	scanner := bufio.NewScanner(response.Body)
	foundData := false
	foundDone := false
	for scanner.Scan() {
		line := scanner.Text()
		if strings.HasPrefix(line, "data: ") && line != "data: [DONE]" {
			foundData = true
		}
		if line == "data: [DONE]" {
			foundDone = true
		}
	}
	if err := scanner.Err(); err != nil {
		t.Fatal(err)
	}
	if !foundData || !foundDone {
		t.Fatalf("stream evidence data=%v done=%v", foundData, foundDone)
	}
	stats := upstream.statsSnapshot()
	if stats.ChatRequests != 2 || stats.StreamRequests != 1 {
		t.Fatalf("upstream request counters=%+v", stats)
	}
}

func TestO08SoakAtomicStateWrite(t *testing.T) {
	path := filepath.Join(t.TempDir(), "state.json")
	want := runState{Version: 1, RunID: "o08-test", Status: "running", Samples: 3}
	if err := writeJSONAtomic(path, want); err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	var got runState
	if err := json.Unmarshal(data, &got); err != nil {
		t.Fatal(err)
	}
	if got.RunID != want.RunID || got.Samples != want.Samples || got.Status != want.Status {
		t.Fatalf("state roundtrip=%+v, want %+v", got, want)
	}
	if _, err := os.Stat(path + ".tmp"); !os.IsNotExist(err) {
		t.Fatalf("atomic state write left temporary file: %v", err)
	}
}

func TestO08SoakPreseedDisablesBackgroundNetworkChecks(t *testing.T) {
	path := filepath.Join(t.TempDir(), "pivotflow.db")
	if err := prepareIsolatedDatabase(path); err != nil {
		t.Fatal(err)
	}

	store, err := storage.CreateSQLiteStore(path)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = store.Close() }()
	for _, key := range []string{"auto_update_interval_hours", "channel_check_interval_hours", "model_catalog_sync_interval_hours"} {
		setting, err := store.GetSetting(context.Background(), key)
		if err != nil {
			t.Fatal(err)
		}
		if setting == nil || setting.Value != "0" {
			t.Errorf("%s=%+v, want value 0 before startup", key, setting)
		}
	}
}

func TestO08SoakSetupRejectsEnabledBackgroundChecksBeforeChannelCreation(test *testing.T) {
	for _, enabled := range []string{"auto_update_interval_hours", "channel_check_interval_hours", "model_catalog_sync_interval_hours"} {
		test.Run(enabled, func(test *testing.T) {
			server := httptest.NewServer(http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
				switch {
				case request.URL.Path == "/login":
					_, _ = writer.Write([]byte(`{"success":true,"data":{"token":"synthetic"}}`))
				case strings.HasPrefix(request.URL.Path, "/admin/settings/"):
					key := strings.TrimPrefix(request.URL.Path, "/admin/settings/")
					value := "0"
					if key == enabled {
						value = "12"
					}
					writeJSON(writer, http.StatusOK, map[string]any{"success": true, "data": map[string]string{"key": key, "value": value}})
				default:
					test.Errorf("unexpected setup call with %s enabled: %s", enabled, request.URL.Path)
					http.NotFound(writer, request)
				}
			}))
			defer server.Close()
			_, err := setupSyntheticService(server.URL, server.URL, "synthetic", "model", "synthetic")
			if err == nil || !strings.Contains(err.Error(), enabled) {
				test.Fatalf("expected rejection of %s, got %v", enabled, err)
			}
		})
	}
}
