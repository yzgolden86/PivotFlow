package main

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"time"
)

const soakSchemaVersion = 2

const (
	statusBuilding           = "building"
	statusRunning            = "running"
	statusCompleted          = "completed"
	statusCompletedWithError = "completed_with_errors"
	statusInterrupted        = "interrupted"
	statusFailed             = "failed"
)

type fileObservation struct {
	Exists bool   `json:"exists"`
	Bytes  *int64 `json:"bytes"`
}

func observeFile(path string) fileObservation {
	info, err := os.Stat(path)
	if err != nil || !info.Mode().IsRegular() {
		return fileObservation{Exists: false}
	}
	bytes := info.Size()
	return fileObservation{Exists: true, Bytes: &bytes}
}

type continuityInput struct {
	ServicePID      int
	ServiceRestarts int
	ServiceStarted  time.Time
	FirstSampleAt   time.Time
	LastSampleAt    time.Time
	TargetDuration  time.Duration
	SampleInterval  time.Duration
	Samples         int
	Discontinuities []string
}

type continuityResult struct {
	SameServiceProcess    bool     `json:"same_service_process"`
	ContinuousWallSeconds float64  `json:"continuous_wall_seconds"`
	Continuous72Hours     bool     `json:"continuous_72_hours"`
	AcceptanceEligible    bool     `json:"acceptance_eligible"`
	Discontinuities       []string `json:"discontinuities"`
	LastError             string   `json:"last_error,omitempty"`
}

func evaluateContinuity(input continuityInput) continuityResult {
	result := continuityResult{Discontinuities: append([]string{}, input.Discontinuities...)}
	const requiredDuration = 72 * time.Hour

	if input.ServicePID <= 0 {
		result.Discontinuities = appendUnique(result.Discontinuities, "service_pid_unavailable")
	}
	if input.ServiceRestarts != 0 {
		result.Discontinuities = appendUnique(result.Discontinuities, fmt.Sprintf("service_restarts=%d", input.ServiceRestarts))
	}
	if input.ServiceStarted.IsZero() {
		result.Discontinuities = appendUnique(result.Discontinuities, "service_start_time_unavailable")
	}
	if input.Samples <= 0 || input.FirstSampleAt.IsZero() || input.LastSampleAt.IsZero() {
		result.Discontinuities = appendUnique(result.Discontinuities, "no_completed_samples")
	}
	if input.SampleInterval <= 0 || input.SampleInterval > time.Minute {
		result.Discontinuities = appendUnique(result.Discontinuities, "sample_interval_out_of_range")
	}

	if !input.ServiceStarted.IsZero() && !input.FirstSampleAt.IsZero() {
		delay := input.FirstSampleAt.Sub(input.ServiceStarted)
		if delay < 0 || delay >= input.SampleInterval {
			result.Discontinuities = appendUnique(result.Discontinuities, fmt.Sprintf("first_sample_delay=%s", delay.Round(time.Second)))
		}
		if input.LastSampleAt.Before(input.FirstSampleAt) {
			result.Discontinuities = appendUnique(result.Discontinuities, "sample_time_regression")
		}
	}
	if !input.ServiceStarted.IsZero() && !input.LastSampleAt.IsZero() {
		wall := input.LastSampleAt.Sub(input.ServiceStarted)
		if wall < 0 {
			wall = 0
		}
		result.ContinuousWallSeconds = wall.Seconds()
		if wall >= requiredDuration && input.SampleInterval > 0 && input.Samples <= int(min(wall, input.TargetDuration)/input.SampleInterval) {
			result.Discontinuities = appendUnique(result.Discontinuities, "insufficient_samples")
		}
	}

	result.SameServiceProcess = input.ServicePID > 0 && input.ServiceRestarts == 0 &&
		!input.ServiceStarted.IsZero() && len(result.Discontinuities) == 0
	result.Continuous72Hours = result.SameServiceProcess && result.ContinuousWallSeconds >= requiredDuration.Seconds()
	result.AcceptanceEligible = result.Continuous72Hours && input.TargetDuration >= requiredDuration

	switch {
	case result.ContinuousWallSeconds < requiredDuration.Seconds():
		result.LastError = fmt.Sprintf("continuous wall time %.3fs is below the required 72h", result.ContinuousWallSeconds)
	case !result.SameServiceProcess:
		result.LastError = "continuous same-service evidence was interrupted"
	case input.TargetDuration < requiredDuration:
		result.LastError = "target duration is below the required 72h"
	}
	return result
}

type runState struct {
	Version                 int        `json:"version"`
	RunID                   string     `json:"run_id"`
	Status                  string     `json:"status"`
	Purpose                 string     `json:"purpose"`
	SyntheticOnly           bool       `json:"synthetic_only"`
	Boundaries              []string   `json:"boundaries"`
	SourceRoot              string     `json:"source_root"`
	SourceCommit            string     `json:"source_commit,omitempty"`
	SourceDirty             bool       `json:"source_dirty"`
	RunnerSHA256            string     `json:"runner_sha256,omitempty"`
	RunnerPID               int        `json:"runner_pid,omitempty"`
	RunnerStartedAt         time.Time  `json:"runner_started_at,omitempty"`
	ServiceBinary           string     `json:"service_binary"`
	ServiceSHA256           string     `json:"service_sha256"`
	ServicePID              int        `json:"service_pid"`
	ServiceStartedAt        time.Time  `json:"service_started_at"`
	StartedAt               time.Time  `json:"started_at"`
	TargetEndsAt            time.Time  `json:"target_ends_at"`
	FinishedAt              *time.Time `json:"finished_at,omitempty"`
	TargetDurationSeconds   float64    `json:"target_duration_seconds"`
	SampleIntervalSeconds   float64    `json:"sample_interval_seconds"`
	LoadIntervalSeconds     float64    `json:"load_interval_seconds"`
	ModelCatalogSyncHours   string     `json:"model_catalog_sync_interval_hours,omitempty"`
	AutoUpdateHours         string     `json:"auto_update_interval_hours,omitempty"`
	ChannelCheckHours       string     `json:"channel_check_interval_hours,omitempty"`
	ModelCatalogSyncOff     bool       `json:"model_catalog_network_sync_disabled"`
	Samples                 int        `json:"samples"`
	FinalSampleRecorded     bool       `json:"final_sample_recorded"`
	ErrorSamples            int        `json:"error_samples"`
	ConsecutiveErrorSamples int        `json:"consecutive_error_samples"`
	ServiceRestarts         int        `json:"service_restarts"`
	SameServiceProcess      bool       `json:"same_service_process"`
	ContinuousWallSeconds   float64    `json:"continuous_wall_seconds"`
	Continuous72Hours       bool       `json:"continuous_72_hours"`
	AcceptanceEligible      bool       `json:"acceptance_eligible"`
	Deployment7Days         bool       `json:"deployment_7_days"`
	Deployment7DaysReason   string     `json:"deployment_7_days_reason"`
	LastSampleAt            *time.Time `json:"last_sample_at,omitempty"`
	LastError               string     `json:"last_error,omitempty"`
	Discontinuities         []string   `json:"discontinuities"`
	TotalLoadAttempted      int64      `json:"total_load_attempted"`
	TotalLoadSucceeded      int64      `json:"total_load_succeeded"`
	TotalLoadFailed         int64      `json:"total_load_failed"`
	TotalLoadCanceled       int64      `json:"total_load_canceled"`
	TotalStreamRequests     int64      `json:"total_stream_requests"`
	TotalUpstreamInferences int64      `json:"total_upstream_inferences"`
	TotalUpstreamCanceled   int64      `json:"total_upstream_canceled"`
	LoadEvidenceError       string     `json:"load_evidence_error,omitempty"`
}

type processObservation struct {
	WorkingSetBytes *uint64    `json:"working_set_bytes"`
	PrivateBytes    *uint64    `json:"private_bytes"`
	StartTime       *time.Time `json:"start_time,omitempty"`
	Unavailable     string     `json:"unavailable,omitempty"`
}

type detachedProcessInfo struct {
	PID       int       `json:"pid"`
	StartedAt time.Time `json:"started_at"`
	InJob     *bool     `json:"in_job,omitempty"`
}

type volumeObservation struct {
	Available bool   `json:"available"`
	FreeBytes *int64 `json:"free_bytes"`
	Source    string `json:"source,omitempty"`
	Error     string `json:"error,omitempty"`
}

type queueObservation struct {
	Enabled       *bool                `json:"enabled"`
	Queued        *int                 `json:"queued"`
	Capacity      *int                 `json:"capacity"`
	Buffered      *int64               `json:"buffered"`
	Dropped       *uint64              `json:"dropped"`
	WriteFailed   uint64               `json:"write_failed"`
	Written       uint64               `json:"written"`
	LastDroppedAt int64                `json:"last_dropped_at"`
	Operation     operationObservation `json:"operation"`
}

type operationObservation struct {
	Active    int64  `json:"active"`
	Failed    uint64 `json:"failed"`
	Succeeded uint64 `json:"succeeded"`
}

type billingObservation struct {
	Enabled         *bool  `json:"enabled"`
	Pending         *int64 `json:"pending"`
	Unpersisted     int    `json:"unpersisted"`
	Blocked         bool   `json:"blocked"`
	JournalFailures uint64 `json:"journal_failures"`
	StoreFailures   uint64 `json:"store_failures"`
	InvalidCosts    uint64 `json:"invalid_cost_events"`
	Settled         uint64 `json:"settled"`
	LastSuccess     int64  `json:"last_success_at"`
	Closing         bool   `json:"closing"`
	OldestPendingAt *int64 `json:"oldest_pending_at"`
}

type journalCapacityObservation struct {
	Enabled            *bool  `json:"enabled"`
	State              string `json:"state"`
	AdmissionOpen      bool   `json:"admission_open"`
	FreeBytes          uint64 `json:"free_bytes"`
	Pending            *int64 `json:"pending"`
	PendingBytes       uint64 `json:"pending_bytes"`
	MaxPendingBytes    uint64 `json:"max_pending_bytes"`
	OldestPendingAgeMS *int64 `json:"oldest_pending_age_ms"`
}

type hybridReplicationObservation struct {
	Enabled               bool   `json:"enabled"`
	StateUnavailable      bool   `json:"state_unavailable"`
	GapCount              int    `json:"gap_count"`
	OldestMissingAt       int64  `json:"oldest_missing_at"`
	OutboxPending         int    `json:"outbox_pending"`
	DurableCursorLane     string `json:"durable_cursor_lane"`
	SettlementSeparate    bool   `json:"settlement_separate"`
	LocalHistoryAuthority bool   `json:"local_history_authority"`
}

type runtimeObservation struct {
	ObservedAt        int64                        `json:"observed_at"`
	HealthState       string                       `json:"health_state"`
	Process           processRuntimeObservation    `json:"process"`
	Billing           billingObservation           `json:"billing"`
	JournalCapacity   journalCapacityObservation   `json:"journal_capacity"`
	Notifications     queueObservation             `json:"notifications"`
	Logs              queueObservation             `json:"logs"`
	RequestTraces     queueObservation             `json:"request_traces"`
	TokenFailureStats queueObservation             `json:"token_failure_stats"`
	HybridReplication hybridReplicationObservation `json:"hybrid_replication"`
	Storage           json.RawMessage              `json:"storage,omitempty"`
}

type processRuntimeObservation struct {
	HeapAllocBytes uint64 `json:"heap_alloc_bytes"`
	HeapInuseBytes uint64 `json:"heap_inuse_bytes"`
	SysBytes       uint64 `json:"sys_bytes"`
	Goroutines     int    `json:"goroutines"`
	CompletedGC    uint32 `json:"completed_gc"`
}

type loadSnapshot struct {
	Attempted          int64   `json:"attempted"`
	Succeeded          int64   `json:"succeeded"`
	Failed             int64   `json:"failed"`
	Canceled           int64   `json:"canceled"`
	StreamRequests     int64   `json:"stream_requests"`
	LastLatencyMS      float64 `json:"last_latency_ms"`
	LastStatus         int     `json:"last_status"`
	LastError          string  `json:"last_error,omitempty"`
	LastSuccessAttempt int64   `json:"last_success_attempt,omitempty"`
	LastFailureAttempt int64   `json:"last_failure_attempt,omitempty"`
}

type upstreamSnapshot struct {
	Requests       int64            `json:"requests"`
	ChatRequests   int64            `json:"chat_requests"`
	Responses      int64            `json:"responses_requests"`
	ModelsRequests int64            `json:"models_requests"`
	StreamRequests int64            `json:"stream_requests"`
	Cancellations  int64            `json:"cancellations"`
	ByPath         map[string]int64 `json:"by_path"`
}

type sampleRecord struct {
	Version       int                        `json:"version"`
	Index         int                        `json:"index"`
	Final         bool                       `json:"final"`
	ScheduledAt   time.Time                  `json:"scheduled_at"`
	ObservedAt    time.Time                  `json:"observed_at"`
	OffsetSeconds float64                    `json:"offset_seconds"`
	ServicePID    int                        `json:"service_pid"`
	ServiceAlive  bool                       `json:"service_alive"`
	Process       processObservation         `json:"process"`
	Runtime       *runtimeObservation        `json:"runtime,omitempty"`
	Database      map[string]fileObservation `json:"database"`
	Volume        volumeObservation          `json:"volume"`
	Load          loadSnapshot               `json:"load"`
	Upstream      upstreamSnapshot           `json:"upstream"`
	Errors        []string                   `json:"errors"`
	GapSeconds    float64                    `json:"gap_seconds"`
}

type sampleSummary struct {
	Samples            int        `json:"samples"`
	ErrorSamples       int        `json:"error_samples"`
	FirstSampleAt      *time.Time `json:"first_sample_at,omitempty"`
	LastSampleAt       *time.Time `json:"last_sample_at,omitempty"`
	MaxGapSeconds      float64    `json:"max_gap_seconds"`
	WorkingSetMinBytes *uint64    `json:"working_set_min_bytes,omitempty"`
	WorkingSetMaxBytes *uint64    `json:"working_set_max_bytes,omitempty"`
	HeapAllocMinBytes  *uint64    `json:"heap_alloc_min_bytes,omitempty"`
	HeapAllocMaxBytes  *uint64    `json:"heap_alloc_max_bytes,omitempty"`
	GoroutinesMin      *int       `json:"goroutines_min,omitempty"`
	GoroutinesMax      *int       `json:"goroutines_max,omitempty"`
	PrimaryMaxBytes    *int64     `json:"primary_max_bytes,omitempty"`
	JournalMaxBytes    *int64     `json:"billing_journal_max_bytes,omitempty"`
	VolumeFreeMinBytes *int64     `json:"volume_free_min_bytes,omitempty"`
	LastHealthState    string     `json:"last_health_state,omitempty"`
}

type soakReport struct {
	runState
	Summary  sampleSummary       `json:"sample_summary"`
	Shutdown shutdownObservation `json:"shutdown"`
	Result   string              `json:"result"`
}

func writeJSONAtomic(path string, value any) error {
	data, err := json.MarshalIndent(value, "", "  ")
	if err != nil {
		return err
	}
	data = append(data, '\n')
	directory := filepath.Dir(path)
	if err := os.MkdirAll(directory, 0o700); err != nil {
		return err
	}
	temporary, err := os.CreateTemp(directory, filepath.Base(path)+".tmp-*")
	if err != nil {
		return err
	}
	temporaryPath := temporary.Name()
	defer func() { _ = os.Remove(temporaryPath) }()
	if err := temporary.Chmod(0o600); err != nil {
		_ = temporary.Close()
		return err
	}
	if _, err := temporary.Write(data); err != nil {
		_ = temporary.Close()
		return err
	}
	if err := temporary.Sync(); err != nil {
		_ = temporary.Close()
		return err
	}
	if err := temporary.Close(); err != nil {
		return err
	}
	return os.Rename(temporaryPath, path)
}
