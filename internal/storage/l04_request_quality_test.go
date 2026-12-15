package storage

import (
	"context"
	"database/sql"
	"math"
	"path/filepath"
	"testing"
	"time"

	"github.com/yzgolden86/PivotFlow/internal/model"
)

func l04QualityTrace(
	id, modelName, protocol, outcome string,
	startedAt time.Time,
	qualityVersion int,
	firstOutcome string,
	upstreamAttempts, upstreamSuccesses int,
	duration, ttfb, ttft float64,
) *model.RequestTrace {
	return &model.RequestTrace{
		RequestID:            id,
		StartedAt:            startedAt.UnixMilli(),
		Model:                modelName,
		ClientProtocol:       protocol,
		Transport:            "http",
		Outcome:              outcome,
		FinalStatus:          200,
		Duration:             duration,
		AttemptCount:         upstreamAttempts,
		UpstreamAttemptCount: upstreamAttempts,
		UpstreamSuccessCount: upstreamSuccesses,
		QualityVersion:       qualityVersion,
		FirstUpstreamOutcome: firstOutcome,
		UpstreamTTFBSeconds:  ttfb,
		ClientTTFTSeconds:    ttft,
		CacheStatus:          "bypass",
		CacheReason:          "client_bypass",
	}
}

func requirePercentile(t *testing.T, got *float64, want float64, label string) {
	t.Helper()
	if got == nil || math.Abs(*got-want) > 1e-9 {
		t.Fatalf("%s=%v, want %.3f", label, got, want)
	}
}

func TestL04RequestQualitySeparatesFirstTryRecoveryFailuresAndUnknownHistory(t *testing.T) {
	store := createTestSQLiteStore(t)
	defer func() { _ = store.Close() }()
	ctx := context.Background()
	now := time.Now().Truncate(time.Millisecond)

	direct := l04QualityTrace(
		"pf_req_l04_direct", "model-a", "openai", "success", now.Add(-6*time.Minute),
		1, "success", 1, 1, 1, 0.2, 0.3,
	)
	recovered := l04QualityTrace(
		"pf_req_l04_recovered", "model-a", "openai", "success", now.Add(-5*time.Minute),
		1, "error", 2, 1, 2, 0.4, 0.5,
	)
	recovered.Upstream401Count = 1
	failed := l04QualityTrace(
		"pf_req_l04_failed", "model-a", "openai", "error", now.Add(-4*time.Minute),
		1, "error", 2, 0, 3, 0, 0,
	)
	failed.Upstream429Count = 1
	failed.UpstreamTimeoutCount = 1
	canceled := l04QualityTrace(
		"pf_req_l04_canceled", "model-b", "anthropic", "canceled", now.Add(-3*time.Minute),
		1, "canceled", 1, 0, 0.5, 0, 0,
	)
	cached := l04QualityTrace(
		"pf_req_l04_cached", "model-c", "openai", "success", now.Add(-2*time.Minute),
		1, "none", 0, 0, 0.1, 0, 0.05,
	)
	cached.CacheStatus = "hit"
	cached.CacheReason = "reused"
	legacy := l04QualityTrace(
		"pf_req_l04_legacy", "model-legacy", "openai", "success", now.Add(-time.Minute),
		0, "", 1, 1, 4, 0.7, 0.8,
	)
	if err := store.BatchAddRequestTraces(ctx, []*model.RequestTrace{
		direct, recovered, failed, canceled, cached, legacy,
	}); err != nil {
		t.Fatalf("seed quality traces: %v", err)
	}

	quality, err := store.GetRequestTraceQuality(ctx, now.Add(-time.Hour), now, nil)
	if err != nil {
		t.Fatalf("GetRequestTraceQuality: %v", err)
	}
	if quality.Requests != 6 || quality.KnownRequests != 5 || quality.UnknownRequests != 1 {
		t.Fatalf("coverage=%+v, want 6 requests with 5 known and 1 legacy unknown", quality)
	}
	if quality.FirstAttemptSuccesses != 1 || quality.FirstAttemptFailures != 2 ||
		quality.FirstAttemptCanceled != 1 || quality.FirstAttemptNoUpstream != 1 {
		t.Fatalf("first-attempt split=%+v", quality)
	}
	if quality.RecoveredRequests != 1 || quality.FinalSuccesses != 4 || quality.FinalErrors != 1 || quality.FinalCanceled != 1 {
		t.Fatalf("outcome split=%+v", quality)
	}
	if quality.Upstream401 != 1 || quality.Upstream429 != 1 || quality.UpstreamTimeouts != 1 {
		t.Fatalf("upstream error split=%+v, want 401/429/timeout=1/1/1", quality)
	}
	if quality.CacheHits != 1 || quality.NoUpstreamRequests != 1 {
		t.Fatalf("cache/no-upstream split=%+v, want 1/1", quality)
	}
	if quality.Latency.SampleLimit != 2000 || quality.Latency.Truncated {
		t.Fatalf("latency coverage=%+v, want bounded 2000 without truncation", quality.Latency)
	}
	if quality.Latency.SuccessDuration.Samples != 3 ||
		quality.Latency.UpstreamTTFB.Samples != 2 ||
		quality.Latency.ClientTTFT.Samples != 3 {
		t.Fatalf("latency sample counts=%+v", quality.Latency)
	}
	requirePercentile(t, quality.Latency.SuccessDuration.P50, 1, "success p50")
	requirePercentile(t, quality.Latency.SuccessDuration.P90, 2, "success p90")
	requirePercentile(t, quality.Latency.UpstreamTTFB.P50, 0.2, "ttfb p50")
	requirePercentile(t, quality.Latency.UpstreamTTFB.P90, 0.4, "ttfb p90")
	requirePercentile(t, quality.Latency.ClientTTFT.P50, 0.3, "ttft p50")
	requirePercentile(t, quality.Latency.ClientTTFT.P90, 0.5, "ttft p90")

	if quality.GroupLimit != 12 || quality.GroupsTruncated || len(quality.Groups) != 4 {
		t.Fatalf("groups=%+v limit=%d truncated=%v, want four groups", quality.Groups, quality.GroupLimit, quality.GroupsTruncated)
	}
	if quality.Groups[0].Model != "model-a" || quality.Groups[0].ClientProtocol != "openai" ||
		quality.Groups[0].Requests != 3 || quality.Groups[0].RecoveredRequests != 1 ||
		quality.Groups[0].Upstream401 != 1 || quality.Groups[0].Upstream429 != 1 ||
		quality.Groups[0].UpstreamTimeouts != 1 {
		t.Fatalf("largest group=%+v", quality.Groups[0])
	}
	var legacyGroup *model.RequestTraceQualityGroup
	for index := range quality.Groups {
		if quality.Groups[index].Model == "model-legacy" {
			legacyGroup = &quality.Groups[index]
			break
		}
	}
	if legacyGroup == nil || legacyGroup.Requests != 1 || legacyGroup.KnownRequests != 0 ||
		legacyGroup.FirstAttemptSuccesses != 0 || legacyGroup.Latency.SuccessDuration.Samples != 0 {
		t.Fatalf("legacy group fabricated quality evidence: %+v", legacyGroup)
	}
}

func TestL04RequestQualityFiltersAndBoundsGroupsAndLatencySamples(t *testing.T) {
	store := createTestSQLiteStore(t)
	defer func() { _ = store.Close() }()
	ctx := context.Background()
	now := time.Now().Truncate(time.Millisecond)

	base := now.Add(-time.Hour)
	traces := make([]*model.RequestTrace, 0, 2013)
	for group := 0; group < 13; group++ {
		trace := l04QualityTrace(
			"pf_req_l04_group_"+string(rune('a'+group)),
			"group-"+string(rune('a'+group)),
			"openai",
			"success",
			base.Add(time.Duration(group)*time.Second),
			1,
			"success",
			1,
			1,
			float64(group+1),
			0.1,
			0.2,
		)
		traces = append(traces, trace)
	}
	for i := 0; i < 2001; i++ {
		trace := l04QualityTrace(
			"pf_req_l04_sample_"+time.Duration(i).String(),
			"sample-model",
			"anthropic",
			"success",
			base.Add(time.Duration(i)*time.Millisecond),
			1,
			"success",
			1,
			1,
			float64(i+1)/1000,
			0.01,
			0.02,
		)
		traces = append(traces, trace)
	}
	traces = append(traces, l04QualityTrace(
		"pf_req_l04_filter_other",
		"sample-model",
		"openai",
		"error",
		base.Add(time.Minute),
		1,
		"error",
		1,
		0,
		9,
		0,
		0,
	))
	traces[len(traces)-1].Upstream429Count = 1
	if err := store.BatchAddRequestTraces(ctx, traces); err != nil {
		t.Fatalf("seed bounded quality data: %v", err)
	}

	quality, err := store.GetRequestTraceQuality(
		ctx,
		now.Add(-2*time.Hour),
		now,
		&model.RequestTraceFilter{Model: "sample-model", ClientProtocol: "anthropic"},
	)
	if err != nil {
		t.Fatalf("filtered quality: %v", err)
	}
	if quality.Requests != 2001 || quality.Upstream429 != 0 || quality.GroupsTruncated || len(quality.Groups) != 1 {
		t.Fatalf("exact filter leaked rows or groups: %+v", quality)
	}
	if !quality.Latency.Truncated || quality.Latency.SuccessDuration.Samples != 2000 ||
		quality.Latency.UpstreamTTFB.Samples != 2000 || quality.Latency.ClientTTFT.Samples != 2000 {
		t.Fatalf("latency sample cap=%+v, want 2000 and truncated", quality.Latency)
	}

	all, err := store.GetRequestTraceQuality(ctx, now.Add(-2*time.Hour), now, nil)
	if err != nil {
		t.Fatalf("all quality: %v", err)
	}
	if all.Requests != 2015 || !all.GroupsTruncated || len(all.Groups) != 12 {
		t.Fatalf("group cap requests=%d truncated=%v groups=%d, want 2015/true/12", all.Requests, all.GroupsTruncated, len(all.Groups))
	}
}

func TestL04RequestQualityRecoveryRequiresFailedFirstUpstreamAttempt(t *testing.T) {
	store := createTestSQLiteStore(t)
	defer func() { _ = store.Close() }()
	now := time.Now().Truncate(time.Millisecond)

	laterFailure := l04QualityTrace(
		"pf_req_l04_recovery_edge", "model-recovery-edge", "openai", "success", now,
		1, "success", 2, 1, 1, 0.2, 0.3,
	)
	if err := store.BatchAddRequestTraces(context.Background(), []*model.RequestTrace{laterFailure}); err != nil {
		t.Fatalf("seed recovery edge trace: %v", err)
	}
	quality, err := store.GetRequestTraceQuality(
		context.Background(),
		now.Add(-time.Hour),
		now.Add(time.Minute),
		&model.RequestTraceFilter{Model: "model-recovery-edge", ClientProtocol: "openai"},
	)
	if err != nil {
		t.Fatalf("read recovery edge quality: %v", err)
	}
	if quality.RecoveredRequests != 0 || quality.FirstAttemptSuccesses != 1 || quality.FinalSuccesses != 1 {
		t.Fatalf("a later failure was mislabeled as first-attempt recovery: %+v", quality)
	}
}

func TestL04RequestQualityMigrationLeavesOldRowsUnknownAndWritesNewEvidence(t *testing.T) {
	path := filepath.Join(t.TempDir(), "l04-old.db")
	db, err := sql.Open("sqlite", path)
	if err != nil {
		t.Fatal(err)
	}
	_, err = db.Exec(`
		CREATE TABLE request_traces(
			request_id VARCHAR(64) PRIMARY KEY,
			started_at BIGINT NOT NULL,
			auth_token_id BIGINT NOT NULL DEFAULT 0,
			model VARCHAR(191) NOT NULL DEFAULT '',
			actual_model VARCHAR(191) NOT NULL DEFAULT '',
			channel_id BIGINT NOT NULL DEFAULT 0,
			channel_name VARCHAR(191) NOT NULL DEFAULT '',
			client_protocol VARCHAR(32) NOT NULL DEFAULT '',
			transport VARCHAR(16) NOT NULL DEFAULT '',
			is_streaming TINYINT NOT NULL DEFAULT 0,
			final_status INT NOT NULL DEFAULT 0,
			outcome VARCHAR(16) NOT NULL DEFAULT '',
			duration DOUBLE NOT NULL DEFAULT 0,
			wait_duration DOUBLE NOT NULL DEFAULT 0,
			attempt_count INT NOT NULL DEFAULT 0,
			upstream_attempt_count INT NOT NULL DEFAULT 0,
			upstream_success_count INT NOT NULL DEFAULT 0,
			truncated TINYINT NOT NULL DEFAULT 0,
			cache_status VARCHAR(16) NOT NULL DEFAULT '',
			cache_reason VARCHAR(64) NOT NULL DEFAULT '',
			attempts_json LONGTEXT NOT NULL
		)`)
	if err != nil {
		_ = db.Close()
		t.Fatalf("create old request_traces schema: %v", err)
	}
	if _, err := db.Exec(`
		INSERT INTO request_traces(
			request_id, started_at, model, client_protocol, transport, final_status,
			outcome, duration, attempt_count, upstream_attempt_count,
			upstream_success_count, attempts_json
		) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		"pf_req_l04_old_before_upgrade",
		time.Now().Add(-time.Minute).UnixMilli(),
		"legacy-model",
		"openai",
		"http",
		200,
		"success",
		1.2,
		1,
		1,
		1,
		"[]",
	); err != nil {
		_ = db.Close()
		t.Fatalf("insert old trace: %v", err)
	}
	if err := db.Close(); err != nil {
		t.Fatal(err)
	}

	store, err := CreateSQLiteStore(path)
	if err != nil {
		t.Fatalf("upgrade old store: %v", err)
	}
	defer func() { _ = store.Close() }()
	ctx := context.Background()
	old, err := store.GetRequestTrace(ctx, "pf_req_l04_old_before_upgrade", nil)
	if err != nil || old == nil {
		t.Fatalf("read migrated old trace: trace=%+v err=%v", old, err)
	}
	if old.QualityVersion != 0 || old.FirstUpstreamOutcome != "" {
		t.Fatalf("old trace fabricated quality evidence: %+v", old)
	}

	fresh := l04QualityTrace(
		"pf_req_l04_after_upgrade", "fresh-model", "codex", "success", time.Now(),
		1, "success", 1, 1, 0.5, 0.1, 0.2,
	)
	if err := store.BatchAddRequestTraces(ctx, []*model.RequestTrace{fresh}); err != nil {
		t.Fatalf("write fresh quality trace after migration: %v", err)
	}
	quality, err := store.GetRequestTraceQuality(ctx, time.Now().Add(-time.Hour), time.Now().Add(time.Minute), nil)
	if err != nil {
		t.Fatalf("quality after migration: %v", err)
	}
	if quality.Requests != 2 || quality.KnownRequests != 1 || quality.UnknownRequests != 1 ||
		quality.FirstAttemptSuccesses != 1 {
		t.Fatalf("migration coverage=%+v", quality)
	}
}
