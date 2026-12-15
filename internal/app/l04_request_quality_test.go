package app

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"testing"
	"time"

	"github.com/yzgolden86/PivotFlow/internal/cooldown"
	"github.com/yzgolden86/PivotFlow/internal/model"
)

func TestL04ProxyQualityRecordsFirstTryRecoveryAndLatency(t *testing.T) {
	primary := newTestHTTPServer(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusUnauthorized)
		_, _ = io.WriteString(w, `{"error":{"message":"invalid key"}}`)
	}))
	fallback := newTestHTTPServer(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = io.WriteString(w, `{"choices":[{"message":{"role":"assistant","content":"ok"}}]}`)
	}))
	env := setupProxyTestEnv(t, []testChannel{
		{name: "first", models: "gpt-quality", priority: 100},
		{name: "second", models: "gpt-quality", priority: 90},
	}, map[int]string{0: primary.URL, 1: fallback.URL})

	response := doProxyRequest(t, env.engine, "/v1/chat/completions", map[string]any{
		"model": "gpt-quality", "messages": []any{map[string]any{"role": "user", "content": "hello"}},
	}, nil)
	if response.Code != http.StatusOK {
		t.Fatalf("status=%d body=%s", response.Code, response.Body.String())
	}
	trace := awaitRequestTrace(t, env, response.Header().Get(requestIDHeader))
	if trace.QualityVersion != 1 || trace.FirstUpstreamOutcome != "error" || trace.Upstream401Count != 1 ||
		trace.Upstream429Count != 0 || trace.UpstreamTimeoutCount != 0 {
		t.Fatalf("quality scalar evidence=%+v", trace)
	}
	if trace.UpstreamTTFBSeconds <= 0 || trace.ClientTTFTSeconds <= 0 {
		t.Fatalf("latency evidence ttfb=%v ttft=%v", trace.UpstreamTTFBSeconds, trace.ClientTTFTSeconds)
	}

	quality, err := env.store.GetRequestTraceQuality(context.Background(), time.Now().Add(-time.Hour), time.Now().Add(time.Minute),
		&model.RequestTraceFilter{Model: "gpt-quality", ClientProtocol: "openai"})
	if err != nil {
		t.Fatalf("read proxy quality: %v", err)
	}
	if quality.Requests != 1 || quality.FirstAttemptSuccesses != 0 || quality.FirstAttemptFailures != 1 ||
		quality.RecoveredRequests != 1 || quality.FinalSuccesses != 1 || quality.Upstream401 != 1 {
		t.Fatalf("proxy quality aggregation=%+v", quality)
	}
	if quality.Latency.SuccessDuration.Samples != 1 || quality.Latency.UpstreamTTFB.Samples != 1 ||
		quality.Latency.ClientTTFT.Samples != 1 {
		t.Fatalf("proxy latency samples=%+v", quality.Latency)
	}
}

func TestL04ProxyQualityDirectSuccessDoesNotCountAsRecovered(t *testing.T) {
	upstream := newTestHTTPServer(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = io.WriteString(w, `{"choices":[{"message":{"role":"assistant","content":"ok"}}]}`)
	}))
	env := setupProxyTestEnv(t, []testChannel{{name: "direct", models: "gpt-direct"}}, map[int]string{0: upstream.URL})
	response := doProxyRequest(t, env.engine, "/v1/chat/completions", map[string]any{
		"model": "gpt-direct", "messages": []any{map[string]any{"role": "user", "content": "hello"}},
	}, nil)
	trace := awaitRequestTrace(t, env, response.Header().Get(requestIDHeader))
	quality, err := env.store.GetRequestTraceQuality(context.Background(), time.Now().Add(-time.Hour), time.Now().Add(time.Minute),
		&model.RequestTraceFilter{Model: "gpt-direct", ClientProtocol: "openai"})
	if err != nil {
		t.Fatal(err)
	}
	if trace.FirstUpstreamOutcome != "success" || quality.FirstAttemptSuccesses != 1 ||
		quality.FirstAttemptFailures != 0 || quality.RecoveredRequests != 0 ||
		quality.Upstream401 != 0 || quality.Upstream429 != 0 || quality.UpstreamTimeouts != 0 {
		t.Fatalf("direct success trace=%+v quality=%+v", trace, quality)
	}
}

func TestL04QualityCountersSurviveTimelineTruncationAndTimeoutClassification(t *testing.T) {
	trace := newRequestTrace(time.Now().Add(-time.Second), 7, "http")
	cfg := &model.Config{ID: 9, Name: "bounded"}
	for attempt := 1; attempt <= 130; attempt++ {
		trace.begin(cfg, 0, "https://upstream.example", "gpt-quality", "openai")
		ctx := trace.attemptContext(context.Background())
		markTraceUpstream(ctx, "http")
		status := http.StatusServiceUnavailable
		switch attempt {
		case 1:
			status = http.StatusTooManyRequests
		case 129:
			status = http.StatusUnauthorized
		case 130:
			status = http.StatusOK
			markTraceFirstByte(ctx)
		}
		markTraceHTTPStatus(ctx, status)
		trace.finishAttempt(&proxyResult{status: status, succeeded: status == http.StatusOK}, cooldown.Decision{}, nil, nil)
	}
	result := trace.snapshot(http.StatusOK, false)
	if !result.Truncated || len(result.Attempts) != 128 || result.UpstreamAttemptCount != 130 {
		t.Fatalf("timeline truncation=%+v", result)
	}
	if result.FirstUpstreamOutcome != "error" || result.Upstream401Count != 1 || result.Upstream429Count != 1 ||
		result.UpstreamTimeoutCount != 0 || result.UpstreamSuccessCount != 1 {
		t.Fatalf("quality counters were lost after truncation: %+v", result)
	}

	timeout := newRequestTrace(time.Now(), 7, "http")
	timeout.begin(cfg, 0, "https://upstream.example", "gpt-quality", "openai")
	timeoutCtx := timeout.attemptContext(context.Background())
	markTraceUpstream(timeoutCtx, "http")
	timeout.finishAttempt(&proxyResult{status: 598}, cooldown.Decision{}, nil, nil)
	timeoutResult := timeout.snapshot(598, false)
	if timeoutResult.UpstreamTimeoutCount != 1 || timeoutResult.FirstUpstreamOutcome != "error" {
		t.Fatalf("timeout classification=%+v", timeoutResult)
	}

	local429 := newRequestTrace(time.Now(), 7, "http")
	local429.skipped(cfg, 0, "https://upstream.example", "channel_concurrency_limit", http.StatusTooManyRequests)
	localResult := local429.snapshot(http.StatusServiceUnavailable, false)
	if localResult.FirstUpstreamOutcome != "none" || localResult.Upstream429Count != 0 {
		t.Fatalf("local 429 was counted as an upstream attempt: %+v", localResult)
	}

	ttfb := newRequestTrace(time.Now(), 7, "http")
	ttfb.begin(cfg, 0, "https://upstream.example", "gpt-quality", "openai")
	firstCtx := ttfb.attemptContext(context.Background())
	markTraceUpstream(firstCtx, "http")
	markTraceFirstByte(firstCtx)
	ttfb.finishAttempt(&proxyResult{status: http.StatusOK, succeeded: true}, cooldown.Decision{}, nil, nil)
	ttfb.begin(cfg, 0, "https://upstream.example", "gpt-quality", "openai")
	secondCtx := ttfb.attemptContext(context.Background())
	markTraceUpstream(secondCtx, "http")
	ttfb.finishAttempt(&proxyResult{status: http.StatusOK, succeeded: true}, cooldown.Decision{}, nil, nil)
	if result := ttfb.snapshot(http.StatusOK, false); result.UpstreamTTFBSeconds != 0 {
		t.Fatalf("stale TTFB from an earlier success survived: %+v", result)
	}
}

func TestL04RequestQualityAPIForcesTokenScopeAndReturnsCoverage(t *testing.T) {
	store := &requestTraceAPIStore{quality: &model.RequestTraceQuality{
		Requests: 2, KnownRequests: 1, UnknownRequests: 1,
		FirstAttemptSuccesses: 1, FinalSuccesses: 1,
		Latency: model.RequestTraceLatency{SampleLimit: 2000},
		Groups: []model.RequestTraceQualityGroup{{
			Model: "gpt-quality", ClientProtocol: "openai", Requests: 2,
		}},
		GroupLimit: 12,
	}}
	server := &Server{store: store}
	context, recorder := newTestContext(t, newRequest(
		http.MethodGet,
		"/admin/request-traces/quality?auth_token_id={{SECRET_n3z7j9y3}}&model=gpt-quality&client_protocol=openai&upstream_failures=1",
		nil,
	))
	setRequestTraceAPITokenIdentity(context, 42)
	server.HandleRequestTraceQuality(context)
	if recorder.Code != http.StatusOK {
		t.Fatalf("status=%d body=%s", recorder.Code, recorder.Body.String())
	}
	var response struct {
		Success bool                      `json:"success"`
		Data    model.RequestTraceQuality `json:"data"`
	}
	if err := json.Unmarshal(recorder.Body.Bytes(), &response); err != nil {
		t.Fatalf("decode quality response: %v", err)
	}
	if !response.Success || response.Data.Requests != 2 || response.Data.UnknownRequests != 1 ||
		len(response.Data.Groups) != 1 || response.Data.Groups[0].Model != "gpt-quality" {
		t.Fatalf("quality response=%+v", response)
	}
	store.mu.Lock()
	filter := cloneRequestTraceAPIFilter(store.qualityFilter)
	store.mu.Unlock()
	if filter == nil || filter.AuthTokenID == nil || *filter.AuthTokenID != 42 ||
		filter.Model != "gpt-quality" || filter.ClientProtocol != "openai" || !filter.UpstreamFailuresOnly {
		t.Fatalf("quality filter=%+v, want forced token and exact scope", filter)
	}
}
