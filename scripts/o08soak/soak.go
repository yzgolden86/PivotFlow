package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"net"
	"net/http"
	"os"
	"os/signal"
	"path/filepath"
	"strings"
	"time"
)

type runtimeHTTPEnvelope struct {
	Success bool            `json:"success"`
	Data    json.RawMessage `json:"data"`
}

func runSoak(root, output string, opts options) (runErr error) {
	runID, err := randomHex(8)
	if err != nil {
		return err
	}
	logFile, err := os.Create(filepath.Join(output, "logs", "runner.log"))
	if err != nil {
		return err
	}
	defer func() { _ = logFile.Close() }()
	logger := log.New(io.MultiWriter(os.Stdout, logFile), "", log.LstdFlags|log.LUTC|log.Lmicroseconds)

	source := currentSourceIdentity(root)
	runnerPath, _ := os.Executable()
	runnerHash, _ := sha256File(runnerPath)
	runnerStarted, err := processStartedAt(os.Getpid())
	if err != nil {
		return fmt.Errorf("inspect runner identity: %w", err)
	}
	state := runState{
		Version:               soakSchemaVersion,
		RunID:                 runID,
		Status:                statusBuilding,
		Purpose:               "synthetic_same_service_soak",
		SyntheticOnly:         true,
		SourceRoot:            root,
		SourceCommit:          source.Commit,
		SourceDirty:           source.Dirty,
		RunnerSHA256:          runnerHash,
		RunnerPID:             os.Getpid(),
		RunnerStartedAt:       runnerStarted,
		StartedAt:             time.Now().UTC(),
		TargetDurationSeconds: opts.Duration.Seconds(),
		SampleIntervalSeconds: opts.SampleInterval.Seconds(),
		LoadIntervalSeconds:   opts.LoadInterval.Seconds(),
		Deployment7Days:       false,
		Deployment7DaysReason: "requires a separately authorized real deployment observation; synthetic soak does not provide it",
		Discontinuities:       []string{},
		Boundaries: []string{
			"synthetic loopback upstream only",
			"single local process; restart never joins segments",
			"no real credentials, providers, billing, production database, deployment, or release",
			"72h wall clock is not accelerated; short runs remain partial evidence",
			"7-day deployment observation is not performed by this runner",
		},
	}
	statePath := filepath.Join(output, "state.json")
	var service *serviceManager
	defer func() {
		if state.FinishedAt != nil {
			return
		}
		var shutdown shutdownObservation
		if service != nil {
			shutdown = service.stopGracefully(20 * time.Second)
		}
		if runErr != nil {
			state.Status = statusFailed
			state.FinishedAt = new(time.Now().UTC())
			state.LastError = runErr.Error()
			state.Discontinuities = appendUnique(state.Discontinuities, "setup_or_build_failure")
			logger.Printf("soak setup failed: %v", runErr)
			report := soakReport{runState: state, Shutdown: shutdown, Result: "failed_before_soak"}
			runErr = errors.Join(runErr, writeFinalReport(output, report))
		}
	}()
	if err := writeJSONAtomic(statePath, state); err != nil {
		return err
	}

	upstream := newSyntheticUpstream()
	upstreamListener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		return err
	}
	upstreamServer := &http.Server{Handler: upstream, ReadHeaderTimeout: 5 * time.Second}
	go func() {
		_ = upstreamServer.Serve(upstreamListener)
	}()
	defer func() { _ = upstreamServer.Close() }()
	upstreamPort := upstreamListener.Addr().(*net.TCPAddr).Port
	upstreamURL := loopbackURL(upstreamPort)

	servicePort, err := reserveLoopbackPort()
	if err != nil {
		return err
	}
	baseURL := loopbackURL(servicePort)

	serviceBinary := opts.ServiceBinary
	serviceHash := ""
	if serviceBinary != "" {
		serviceHash, err = sha256File(serviceBinary)
	} else {
		serviceBinary, serviceHash, err = buildService(root, output, logger)
	}
	if err != nil {
		return err
	}
	state.ServiceBinary = serviceBinary
	state.ServiceSHA256 = serviceHash
	if err := writeJSONAtomic(statePath, state); err != nil {
		return err
	}
	manifest := map[string]any{
		"run_id": runID, "purpose": state.Purpose, "synthetic_only": true,
		"source_commit": source.Commit, "source_dirty": source.Dirty,
		"runner_sha256": runnerHash, "service_binary": serviceBinary, "service_sha256": serviceHash,
		"target_duration_seconds": opts.Duration.Seconds(),
		"sample_interval_seconds": opts.SampleInterval.Seconds(),
		"load_interval_seconds":   opts.LoadInterval.Seconds(),
		"boundaries":              state.Boundaries,
	}
	if err := writeJSONAtomic(filepath.Join(output, "manifest.json"), manifest); err != nil {
		return err
	}

	adminPassword, err := randomBase64URL(24)
	if err != nil {
		return err
	}
	masterKey, err := randomBase64URL(32)
	if err != nil {
		return err
	}
	upstreamKey, err := randomBase64URL(24)
	if err != nil {
		return err
	}
	databasePath := filepath.Join(output, "data", "pivotflow.db")
	if err := prepareIsolatedDatabase(databasePath); err != nil {
		return err
	}
	ctx, stopSignals := signal.NotifyContext(context.Background(), os.Interrupt)
	defer stopSignals()
	service, err = startService(output, serviceBinary, servicePort, upstreamPort, adminPassword, masterKey, logger)
	if err != nil {
		return err
	}
	state.Status = statusRunning
	state.ServicePID = service.pid
	state.ServiceStartedAt = service.startedAt
	state.TargetEndsAt = service.startedAt.Add(opts.Duration)
	if err := writeJSONAtomic(statePath, state); err != nil {
		return err
	}
	if err := service.waitReady(baseURL, 2*time.Minute); err != nil {
		return err
	}
	modelName := "o08-synthetic-model"
	setup, err := setupSyntheticService(baseURL, upstreamURL, "sk-o08-"+upstreamKey, modelName, adminPassword)
	if err != nil {
		return err
	}
	state.ModelCatalogSyncHours = setup.Settings[modelCatalogSyncIntervalSettingKey]
	state.ModelCatalogSyncOff = state.ModelCatalogSyncHours == "0"
	state.AutoUpdateHours = setup.Settings[autoUpdateIntervalSettingKey]
	state.ChannelCheckHours = setup.Settings[channelCheckIntervalSettingKey]
	if err := writeJSONAtomic(statePath, state); err != nil {
		return err
	}
	logger.Printf("synthetic service configured channel=%d model=%s settings=%v", setup.ChannelID, setup.Model, setup.Settings)

	sampleFile, err := os.OpenFile(filepath.Join(output, "samples", "samples.jsonl"), os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o600)
	if err != nil {
		return err
	}
	defer func() { _ = sampleFile.Close() }()
	encoder := json.NewEncoder(sampleFile)
	summary := sampleSummary{}
	load := newLoadGenerator(baseURL, setup.AuthToken, setup.Model, opts.LoadInterval)
	load.start()
	deadline := time.NewTimer(time.Until(state.TargetEndsAt))
	defer deadline.Stop()

	var firstSampleAt, lastSampleAt time.Time
	sample := func(scheduled time.Time, final bool) error {
		record := collectSample(state.Samples+1, scheduled, service, baseURL, setup.SystemToken, filepath.Join(output, "data"), load, upstream, lastSampleAt)
		record.Final = final
		if err := encoder.Encode(record); err != nil {
			return fmt.Errorf("write sample %d: %w", record.Index, err)
		}
		if err := sampleFile.Sync(); err != nil {
			return fmt.Errorf("sync sample %d: %w", record.Index, err)
		}
		if firstSampleAt.IsZero() {
			firstSampleAt = record.ObservedAt
		}
		lastSampleAt = record.ObservedAt
		updateSampleSummary(&summary, record)
		updateStateFromSample(&state, record, firstSampleAt, lastSampleAt)
		healthState := ""
		if record.Runtime != nil {
			healthState = record.Runtime.HealthState
		}
		logger.Printf("sample=%d offset=%.1fs health=%s errors=%d load=%d/%d upstream=%d", record.Index,
			record.OffsetSeconds, healthState, len(record.Errors), record.Load.Succeeded, record.Load.Attempted, record.Upstream.Requests)

		if !record.ServiceAlive {
			return errors.New("service exited during soak")
		}
		if state.ServiceRestarts > 0 {
			return errors.New("service process identity changed; refusing to join segments")
		}
		return sampleSafetyError(record, opts)
	}

	var fatalErr error
	var interrupted bool
sampling:
	for now := time.Now().UTC(); now.Before(state.TargetEndsAt); now = time.Now().UTC() {
		scheduled := state.ServiceStartedAt.Add(now.Sub(state.ServiceStartedAt).Truncate(opts.SampleInterval))
		if fatalErr = sample(scheduled, false); fatalErr != nil {
			break
		}
		if fatalErr = writeJSONAtomic(statePath, state); fatalErr != nil {
			break
		}
		select {
		case <-ctx.Done():
			interrupted = true
			fatalErr = context.Canceled
		case <-deadline.C:
			break sampling
		case <-time.After(time.Until(scheduled.Add(opts.SampleInterval))):
			continue
		case serviceErr := <-service.done:
			state.Discontinuities = appendUnique(state.Discontinuities, "service_exited")
			if serviceErr == nil {
				serviceErr = errors.New("service exited unexpectedly")
			}
			fatalErr = serviceErr
		}
		break
	}

	drainErr := load.stopAndWait(10 * time.Second)
	if fatalErr == nil || interrupted {
		finalAt := state.TargetEndsAt
		if interrupted {
			finalAt = time.Now().UTC()
		}
		fatalErr = errors.Join(fatalErr, sample(finalAt, true))
	}
	fatalErr = errors.Join(fatalErr, drainErr)
	shutdown := service.stopGracefully(20 * time.Second)
	if !shutdown.Graceful || shutdown.Error != "" {
		state.Discontinuities = appendUnique(state.Discontinuities, "service_shutdown_failed")
		fatalErr = errors.Join(fatalErr, fmt.Errorf("service shutdown: %s", shutdown.Error))
	}
	finished := time.Now().UTC()
	state.FinishedAt = &finished
	switch {
	case interrupted:
		state.Status = statusInterrupted
	case fatalErr != nil:
		state.Status = statusFailed
	case state.ErrorSamples > 0 || state.TotalLoadFailed > 0:
		state.Status = statusCompletedWithError
	default:
		state.Status = statusCompleted
	}
	if fatalErr != nil {
		state.LastError = fatalErr.Error()
		state.Discontinuities = appendUnique(state.Discontinuities, state.Status)
	}
	state.updateContinuity(firstSampleAt, lastSampleAt)
	if fatalErr == nil && (state.LoadEvidenceError != "" || (opts.Duration >= 72*time.Hour && !state.AcceptanceEligible)) {
		fatalErr = fmt.Errorf("soak acceptance failed: load=%q discontinuities=%v", state.LoadEvidenceError, state.Discontinuities)
		state.LastError = fatalErr.Error()
		state.Status = statusFailed
	}
	result := soakResult(state)
	report := soakReport{runState: state, Summary: summary, Shutdown: shutdown, Result: result}
	reportPath := filepath.Join(output, "report.json")
	if err := writeFinalReport(output, report); err != nil {
		return errors.Join(fatalErr, err)
	}
	logger.Printf("soak finished status=%s result=%s wall=%.3fs acceptance=%t report=%s", state.Status, result,
		state.ContinuousWallSeconds, state.AcceptanceEligible, reportPath)
	if fatalErr != nil {
		return fmt.Errorf("%w (report: %s)", fatalErr, reportPath)
	}
	return nil
}

func writeFinalReport(output string, report soakReport) error {
	writeErr := writeJSONAtomic(filepath.Join(output, "report.json"), report)
	if writeErr != nil {
		report.Status = statusFailed
		report.AcceptanceEligible = false
		report.Continuous72Hours = false
		report.LastError = strings.TrimSpace(report.LastError + "\n" + writeErr.Error())
		report.Discontinuities = appendUnique(report.Discontinuities, "report_write_failed")
	}
	return errors.Join(writeErr, writeJSONAtomic(filepath.Join(output, "state.json"), report.runState))
}

func collectSample(index int, scheduled time.Time, service *serviceManager, baseURL, systemToken, dataDir string, load *loadGenerator, upstream *syntheticUpstream, previous time.Time) sampleRecord {
	record := sampleRecord{
		Version: soakSchemaVersion, Index: index, ScheduledAt: scheduled,
		ServicePID: service.pid, Errors: []string{},
		Database: map[string]fileObservation{},
	}
	record.Process = observeProcess(service.pid)
	runtimeObservation, runtimeErr := fetchRuntimeMetrics(baseURL, systemToken)
	if runtimeErr != nil {
		record.Errors = append(record.Errors, runtimeErr.Error())
	} else {
		record.Runtime = &runtimeObservation
	}
	filePaths := map[string]string{
		"primary":          filepath.Join(dataDir, "pivotflow.db"),
		"primary_wal":      filepath.Join(dataDir, "pivotflow.db-wal"),
		"primary_shm":      filepath.Join(dataDir, "pivotflow.db-shm"),
		"billing_journal":  filepath.Join(dataDir, "billing-pending.db"),
		"billing_wal":      filepath.Join(dataDir, "billing-pending.db-wal"),
		"billing_shm":      filepath.Join(dataDir, "billing-pending.db-shm"),
		"site_outcome":     filepath.Join(dataDir, "site-outcomes.db"),
		"site_outcome_wal": filepath.Join(dataDir, "site-outcomes.db-wal"),
		"site_outcome_shm": filepath.Join(dataDir, "site-outcomes.db-shm"),
	}
	for name, path := range filePaths {
		record.Database[name] = observeFile(path)
	}
	record.Volume = observeVolume(dataDir)
	record.Load = load.snapshot()
	record.Upstream = upstream.statsSnapshot()
	record.ObservedAt = time.Now().UTC()
	if !previous.IsZero() {
		record.GapSeconds = record.ObservedAt.Sub(previous).Seconds()
	}
	record.OffsetSeconds = record.ObservedAt.Sub(service.startedAt).Seconds()
	record.ServiceAlive = service.alive.Load()
	if !record.ServiceAlive {
		record.Errors = append(record.Errors, "service_not_alive")
	}
	if !record.Volume.Available || record.Volume.FreeBytes == nil {
		record.Errors = append(record.Errors, "volume_free_bytes_unavailable")
	}
	if record.Process.StartTime == nil {
		record.Errors = append(record.Errors, "process_start_time_unavailable")
	}
	return record
}

func fetchRuntimeMetrics(baseURL, token string) (runtimeObservation, error) {
	client := &http.Client{Timeout: 15 * time.Second, Transport: &http.Transport{Proxy: nil, DisableKeepAlives: true}}
	request, err := http.NewRequest(http.MethodGet, baseURL+"/system-api/runtime-metrics", nil)
	if err != nil {
		return runtimeObservation{}, err
	}
	request.Header.Set("Authorization", "Bearer "+token)
	response, err := client.Do(request)
	if err != nil {
		return runtimeObservation{}, err
	}
	defer func() { _ = response.Body.Close() }()
	raw, err := io.ReadAll(io.LimitReader(response.Body, 4<<20))
	if err != nil {
		return runtimeObservation{}, err
	}
	if response.StatusCode != http.StatusOK {
		return runtimeObservation{}, fmt.Errorf("runtime metrics status=%d: %s", response.StatusCode, truncate(string(raw), 400))
	}
	var envelope runtimeHTTPEnvelope
	if err := json.Unmarshal(raw, &envelope); err != nil {
		return runtimeObservation{}, err
	}
	if !envelope.Success || len(envelope.Data) == 0 {
		return runtimeObservation{}, errors.New("runtime metrics response has no successful snapshot")
	}
	var snapshot struct {
		runtimeObservation
		Health struct {
			State string `json:"state"`
		} `json:"health"`
	}
	if err := json.Unmarshal(envelope.Data, &snapshot); err != nil {
		return runtimeObservation{}, err
	}
	if snapshot.ObservedAt <= 0 || snapshot.Health.State == "" || snapshot.Process.Goroutines <= 0 || snapshot.Process.HeapAllocBytes == 0 {
		return runtimeObservation{}, errors.New("incomplete runtime metrics snapshot")
	}
	if snapshot.Billing.Enabled == nil || snapshot.Billing.Pending == nil || snapshot.Billing.OldestPendingAt == nil {
		return runtimeObservation{}, errors.New("incomplete billing metrics")
	}
	journal := snapshot.JournalCapacity
	if journal.Enabled == nil || journal.State == "" || journal.Pending == nil || journal.OldestPendingAgeMS == nil {
		return runtimeObservation{}, errors.New("incomplete journal capacity metrics")
	}
	for name, queue := range map[string]queueObservation{
		"logs": snapshot.Logs, "notifications": snapshot.Notifications,
		"request_traces": snapshot.RequestTraces, "token_failure_stats": snapshot.TokenFailureStats,
	} {
		if queue.Enabled == nil || queue.Queued == nil || queue.Capacity == nil || queue.Buffered == nil || queue.Dropped == nil {
			return runtimeObservation{}, fmt.Errorf("incomplete %s queue metrics", name)
		}
	}
	snapshot.HealthState = snapshot.Health.State
	return snapshot.runtimeObservation, nil
}

func updateSampleSummary(summary *sampleSummary, record sampleRecord) {
	summary.Samples++
	if len(record.Errors) > 0 || !record.ServiceAlive {
		summary.ErrorSamples++
	}
	if summary.FirstSampleAt == nil {
		value := record.ObservedAt
		summary.FirstSampleAt = &value
	}
	value := record.ObservedAt
	summary.LastSampleAt = &value
	if record.GapSeconds > summary.MaxGapSeconds {
		summary.MaxGapSeconds = record.GapSeconds
	}
	updateUint64Range(&summary.WorkingSetMinBytes, &summary.WorkingSetMaxBytes, record.Process.WorkingSetBytes)
	if record.Runtime != nil {
		updateUint64Range(&summary.HeapAllocMinBytes, &summary.HeapAllocMaxBytes, &record.Runtime.Process.HeapAllocBytes)
		updateIntRange(&summary.GoroutinesMin, &summary.GoroutinesMax, record.Runtime.Process.Goroutines)
		summary.LastHealthState = record.Runtime.HealthState
	}
	if primary := record.Database["primary"].Bytes; primary != nil {
		summary.PrimaryMaxBytes = maxInt64Pointer(summary.PrimaryMaxBytes, *primary)
	}
	if journal := record.Database["billing_journal"].Bytes; journal != nil {
		summary.JournalMaxBytes = maxInt64Pointer(summary.JournalMaxBytes, *journal)
	}
	if record.Volume.FreeBytes != nil {
		summary.VolumeFreeMinBytes = minInt64Pointer(summary.VolumeFreeMinBytes, *record.Volume.FreeBytes)
	}
}

func updateStateFromSample(state *runState, record sampleRecord, first, last time.Time) {
	if record.Index != state.Samples+1 {
		state.Discontinuities = appendUnique(state.Discontinuities, "sample_index_mismatch")
	}
	interval := time.Duration(state.SampleIntervalSeconds * float64(time.Second))
	if record.Final {
		state.FinalSampleRecorded = true
		target := time.Duration(state.TargetDurationSeconds * float64(time.Second))
		if interval > 0 && target > 0 && record.ScheduledAt.Equal(state.ServiceStartedAt.Add(target)) && state.Samples != int((target-1)/interval)+1 {
			state.Discontinuities = appendUnique(state.Discontinuities, "insufficient_samples")
		}
	} else if !record.ScheduledAt.Equal(state.ServiceStartedAt.Add(time.Duration(state.Samples)*interval)) ||
		record.ObservedAt.Before(record.ScheduledAt) || record.ObservedAt.Sub(record.ScheduledAt) >= interval {
		state.Discontinuities = appendUnique(state.Discontinuities, "sample_slot_missed")
	}
	if state.LastSampleAt != nil {
		gap := record.ObservedAt.Sub(*state.LastSampleAt).Seconds()
		if gap <= 0 || record.GapSeconds <= 0 {
			state.Discontinuities = appendUnique(state.Discontinuities, "sample_time_regression")
		}
		if max(gap, record.GapSeconds) >= 2*state.SampleIntervalSeconds {
			state.Discontinuities = appendUnique(state.Discontinuities, "sample_gap")
		}
	} else if state.Samples != 0 {
		state.Discontinuities = appendUnique(state.Discontinuities, "previous_sample_unavailable")
	}
	if !record.ServiceAlive {
		state.Discontinuities = appendUnique(state.Discontinuities, "service_exited")
	}
	if record.Runtime == nil {
		state.Discontinuities = appendUnique(state.Discontinuities, "runtime_metrics_unavailable")
	}
	if !record.Volume.Available || record.Volume.FreeBytes == nil {
		state.Discontinuities = appendUnique(state.Discontinuities, "volume_free_bytes_unavailable")
	}
	switch {
	case record.ServicePID != state.ServicePID:
		state.ServiceRestarts++
		state.Discontinuities = appendUnique(state.Discontinuities, "service_pid_changed")
	case record.Process.StartTime == nil || record.Process.StartTime.IsZero():
		state.Discontinuities = appendUnique(state.Discontinuities, "process_start_time_unavailable")
	case !record.Process.StartTime.Equal(state.ServiceStartedAt):
		state.ServiceRestarts++
		state.Discontinuities = appendUnique(state.Discontinuities, "process_start_time_changed")
	}
	state.Samples++
	state.TotalLoadAttempted = record.Load.Attempted
	state.TotalLoadSucceeded = record.Load.Succeeded
	state.TotalLoadFailed = record.Load.Failed
	state.TotalLoadCanceled = record.Load.Canceled
	state.TotalStreamRequests = record.Upstream.StreamRequests
	state.TotalUpstreamInferences = record.Upstream.ChatRequests + record.Upstream.Responses
	state.TotalUpstreamCanceled = record.Upstream.Cancellations
	if record.Final {
		switch {
		case record.Load.Attempted <= 0 || record.Load.Succeeded <= 0:
			state.LoadEvidenceError = "no successful synthetic requests"
		case state.TotalUpstreamInferences <= 0:
			state.LoadEvidenceError = "no upstream inference requests"
		case record.Load.Attempted != record.Load.Succeeded+record.Load.Failed+record.Load.Canceled:
			state.LoadEvidenceError = "incomplete synthetic request counts"
		case record.Load.Failed > 0 && (record.Load.LastFailureAttempt <= 0 || record.Load.LastSuccessAttempt <= record.Load.LastFailureAttempt):
			state.LoadEvidenceError = "no successful request after the last failure"
		}
	}
	if len(record.Errors) > 0 || !record.ServiceAlive {
		state.ErrorSamples++
		state.ConsecutiveErrorSamples++
	} else {
		state.ConsecutiveErrorSamples = 0
	}
	if len(record.Errors) > 0 {
		state.LastError = strings.Join(record.Errors, "; ")
	}
	observed := record.ObservedAt
	state.LastSampleAt = &observed
	state.updateContinuity(first, last)
}

func (state *runState) updateContinuity(first, last time.Time) {
	continuity := evaluateContinuity(continuityInput{
		ServicePID: state.ServicePID, ServiceRestarts: state.ServiceRestarts, ServiceStarted: state.ServiceStartedAt,
		FirstSampleAt: first, LastSampleAt: last, TargetDuration: time.Duration(state.TargetDurationSeconds * float64(time.Second)),
		SampleInterval: time.Duration(state.SampleIntervalSeconds * float64(time.Second)),
		Samples:        state.Samples, Discontinuities: state.Discontinuities,
	})
	state.SameServiceProcess = continuity.SameServiceProcess
	state.ContinuousWallSeconds = continuity.ContinuousWallSeconds
	state.Continuous72Hours = continuity.Continuous72Hours
	state.AcceptanceEligible = continuity.AcceptanceEligible && state.FinalSampleRecorded && state.LoadEvidenceError == "" &&
		(state.Status == statusCompleted || state.Status == statusCompletedWithError)
	state.Discontinuities = continuity.Discontinuities
}

func sampleSafetyError(record sampleRecord, opts options) error {
	if opts.MinFreeBytes > 0 && (!record.Volume.Available || record.Volume.FreeBytes == nil) {
		return errors.New("volume free bytes unavailable for safety check")
	}
	if record.Volume.FreeBytes != nil && *record.Volume.FreeBytes < opts.MinFreeBytes {
		return fmt.Errorf("volume free bytes %d below safety threshold %d", *record.Volume.FreeBytes, opts.MinFreeBytes)
	}
	var total int64
	for _, observation := range record.Database {
		if observation.Bytes != nil {
			total += *observation.Bytes
		}
	}
	if total > opts.MaxDataBytes {
		return fmt.Errorf("observed database bytes %d exceed safety threshold %d", total, opts.MaxDataBytes)
	}
	return nil
}

func soakResult(state runState) string {
	switch {
	case state.Status == statusInterrupted:
		return "interrupted"
	case state.Status == statusFailed:
		return "failed"
	case state.AcceptanceEligible && state.Status == statusCompleted:
		return "continuous_72h_verified"
	case state.AcceptanceEligible:
		return "continuous_72h_verified_with_degraded_samples"
	case state.SameServiceProcess:
		return "partial_same_service_run"
	default:
		return "discontinuous_run"
	}
}

func appendUnique(values []string, additions ...string) []string {
	seen := make(map[string]bool, len(values))
	for _, value := range values {
		seen[value] = true
	}
	for _, value := range additions {
		if value != "" && !seen[value] {
			values = append(values, value)
			seen[value] = true
		}
	}
	return values
}

func updateUint64Range(minimum, maximum **uint64, value *uint64) {
	if value == nil {
		return
	}
	if *minimum == nil || *value < **minimum {
		copy := *value
		*minimum = &copy
	}
	if *maximum == nil || *value > **maximum {
		copy := *value
		*maximum = &copy
	}
}

func updateIntRange(minimum, maximum **int, value int) {
	if value <= 0 {
		return
	}
	if *minimum == nil || value < **minimum {
		copy := value
		*minimum = &copy
	}
	if *maximum == nil || value > **maximum {
		copy := value
		*maximum = &copy
	}
}

func maxInt64Pointer(current *int64, value int64) *int64 {
	if current == nil || value > *current {
		copy := value
		return &copy
	}
	return current
}

func minInt64Pointer(current *int64, value int64) *int64 {
	if current == nil || value < *current {
		copy := value
		return &copy
	}
	return current
}
