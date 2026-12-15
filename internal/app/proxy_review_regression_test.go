package app

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/tidwall/gjson"
	"github.com/yzgolden86/PivotFlow/internal/cooldown"
	"github.com/yzgolden86/PivotFlow/internal/model"
	"github.com/yzgolden86/PivotFlow/internal/protocol"
	"github.com/yzgolden86/PivotFlow/internal/util"
)

func TestProxyFixF08ModelPolicyCreditIsolation(t *testing.T) {
	srv := newInMemoryServer(t)
	channels := []*model.Config{l05Channel(1, "one", 10, 1, "model-a", "model-b"), l05Channel(2, "two", 10, 1, "model-a", "model-b")}
	srv.modelRoutePolicies.replace([]model.ModelRoutePolicy{
		{Model: "model-a", Mode: model.ModelRoutePolicyModeEnabled, Preset: model.ModelRoutePolicyPresetManual, Weights: []model.ModelRoutePolicyWeight{{ChannelID: 1, Multiplier: 20}}},
		{Model: "model-b", Mode: model.ModelRoutePolicyModeEnabled, Preset: model.ModelRoutePolicyPresetManual, Weights: []model.ModelRoutePolicyWeight{{ChannelID: 2, Multiplier: 20}}},
	})
	viewA := l05SelectionView(t, channels, nil, nil)
	viewA.requestModel, viewA.routePolicies = "model-a", srv.modelRoutePolicies.snapshot()
	viewB := l05SelectionView(t, channels, nil, nil)
	viewB.requestModel, viewB.routePolicies = "model-b", srv.modelRoutePolicies.snapshot()
	countsA, countsB := map[int64]int{}, map[int64]int{}
	for range 210 {
		countsA[srv.orderRouteSelection(viewA, "model-a", "")[0].ID]++
		countsB[srv.orderRouteSelection(viewB, "model-b", "")[0].ID]++
	}
	if countsA[1] != 200 || countsA[2] != 10 || countsB[2] != 200 || countsB[1] != 10 {
		t.Fatalf("models must independently retain 20:1 distribution: A=%v B=%v", countsA, countsB)
	}
}

func TestProxyFixF08AliasesRetainOnePolicySequence(t *testing.T) {
	srv := newInMemoryServer(t)
	channels := []*model.Config{l05Channel(1, "one", 10, 1, "model-a"), l05Channel(2, "two", 10, 1, "model-a")}
	srv.modelRoutePolicies.replace([]model.ModelRoutePolicy{{Model: "model-a", Mode: model.ModelRoutePolicyModeEnabled, Preset: model.ModelRoutePolicyPresetManual, Weights: []model.ModelRoutePolicyWeight{{ChannelID: 1, Multiplier: 20}}}})
	view := l05SelectionView(t, channels, nil, []model.ModelAliasGroup{{Canonical: "model-a", Aliases: []string{"alias-a"}, Enabled: true}})
	view.requestModel, view.routePolicies = "model-a", srv.modelRoutePolicies.snapshot()
	counts := map[int64]int{}
	for turn := range 21 {
		name := "model-a"
		if turn%2 == 1 {
			name = "alias-a"
		}
		counts[srv.orderRouteSelection(view, name, "")[0].ID]++
	}
	if counts[1] != 20 || counts[2] != 1 {
		t.Fatalf("aliases must consume one group sequence: %v", counts)
	}
}

func TestProxyFixF09PolicySamplesWithoutHealthSorting(t *testing.T) {
	srv := newInMemoryServerWithSettings(t, map[string]string{"health_score_update_interval": "1"})
	for range 25 {
		if err := srv.store.AddLog(context.Background(), &model.LogEntry{Time: model.JSONTime{Time: time.Now()}, ChannelID: 1, Model: "gpt-review", StatusCode: 200, LogSource: model.LogSourceProxy, FirstByteTime: 0.1}); err != nil {
			t.Fatal(err)
		}
	}
	for _, preset := range []string{model.ModelRoutePolicyPresetReliability, model.ModelRoutePolicyPresetLatency} {
		srv.modelRoutePolicies.replace([]model.ModelRoutePolicy{{Model: "gpt-review", Mode: model.ModelRoutePolicyModeEnabled, Preset: preset}})
		deadline := time.Now().Add(3 * time.Second)
		for {
			view := srv.loadRouteSelectionSnapshot(context.Background(), "gpt-review")
			view.channels, view.poolMode = []*model.Config{l05Channel(1, "one", 10, 1, "gpt-review")}, "exact"
			evaluation := srv.evaluateModelRoutePolicy(view, "gpt-review")
			if view.healthConfig.Enabled {
				t.Fatal("sampling must not enable global health sorting")
			}
			if evaluation.Channels[1].HealthSampleCount == 25 && evaluation.Channels[1].TTFBSampleCount == 25 && evaluation.Multipliers[1] == 10 {
				break
			}
			if time.Now().After(deadline) {
				t.Fatalf("preset=%s must collect existing evidence: %+v", preset, evaluation.Channels[1])
			}
			time.Sleep(10 * time.Millisecond)
		}
	}
}

func TestProxyFixF10CostUsesFinalRedirect(t *testing.T) {
	util.RestoreEmbeddedModelCatalog()
	t.Cleanup(util.RestoreEmbeddedModelCatalog)
	if err := util.InstallModelCatalog(&util.ModelCatalogSnapshot{Version: util.ModelCatalogSchemaVersion, FetchedAt: time.Now().UTC(), Models: []util.ModelCatalogEntry{
		{ID: "review-public", Provider: "openai", Pricing: util.ModelPricing{InputPrice: 1, OutputPrice: 1}},
		{ID: "review-expensive", Provider: "openai", Pricing: util.ModelPricing{InputPrice: 100, OutputPrice: 100}},
		{ID: "review-cheap", Provider: "openai", Pricing: util.ModelPricing{InputPrice: 1, OutputPrice: 1}},
	}}, "review-fix"); err != nil {
		t.Fatal(err)
	}
	srv := newInMemoryServer(t)
	expensive, cheap := l05Channel(1, "expensive", 10, 1), l05Channel(2, "cheap", 10, 1)
	expensive.ModelEntries = []model.ModelEntry{{Model: "review-public", RedirectModel: "review-expensive"}}
	cheap.ModelEntries = []model.ModelEntry{{Model: "review-public", RedirectModel: "review-cheap"}}
	policy := l05NormalizedPolicy(t, model.ModelRoutePolicy{Model: "review-public", Mode: model.ModelRoutePolicyModeEnabled, Preset: model.ModelRoutePolicyPresetCost})
	view := l05SelectionView(t, []*model.Config{expensive, cheap}, &policy, nil)
	view.requestModel = "review-public"
	evaluation := srv.evaluateModelRoutePolicy(view, "review-public")
	if evaluation.Channels[1].ReferenceModel != "review-expensive" || evaluation.Channels[1].WeightMultiplier != 1 || evaluation.Channels[2].ReferenceModel != "review-cheap" || evaluation.Channels[2].WeightMultiplier != 10 {
		t.Fatalf("final models must determine 100:1 price preference: %+v", evaluation.Channels)
	}
}

func TestProxyFixF10AmbiguousProtocolModelHasUnknownCost(t *testing.T) {
	channel := l05Channel(1, "ambiguous", 10, 1, "gpt-4o")
	channel.CustomRequestRules = &model.CustomRequestRules{Body: []model.CustomBodyRule{{Action: model.RuleActionOverride, Path: "model", Value: json.RawMessage(`"gpt-4o-mini"`)}}}
	view := l05SelectionView(t, []*model.Config{channel}, nil, nil)
	view.requestModel = "gpt-4o"
	if name, cost, known := routePolicyReferenceCost(view, channel); known {
		t.Fatalf("Gemini URL and JSON body model differ; cost must be unknown: model=%s cost=%v", name, cost)
	}
}

func TestProxyFixF11ResponsesPreservesGenerationLimits(t *testing.T) {
	for _, fixture := range []struct {
		name     string
		mode     string
		declared string
	}{
		{name: "automatic", mode: model.ProtocolTransformModeAuto},
		{name: "native", mode: model.ProtocolTransformModeUpstream},
		{name: "explicit-chat", mode: model.ProtocolTransformModeAuto, declared: "openai"},
		{name: "explicit-responses", mode: model.ProtocolTransformModeAuto, declared: "codex"},
	} {
		t.Run(fixture.name, func(t *testing.T) {
			var received []byte
			var receivedPath string
			upstream := newTestHTTPServer(t, http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
				receivedPath = request.URL.Path
				received, _ = io.ReadAll(request.Body)
				writer.Header().Set("Content-Type", "application/json")
				if receivedPath == "/v1/responses" {
					_, _ = io.WriteString(writer, `{"id":"review","object":"response","status":"completed","model":"gpt-review","output":[{"type":"message","role":"assistant","content":[{"type":"output_text","text":"ok"}]}],"usage":{"input_tokens":1,"output_tokens":1}}`)
					return
				}
				_, _ = io.WriteString(writer, requestCacheOpenAIReply)
			}))
			env := setupProxyTestEnv(t, []testChannel{{name: "limits", models: "gpt-review", protocolTransformMode: fixture.mode}}, map[int]string{0: upstream.URL})
			if fixture.declared != "" {
				channel, err := env.store.GetConfig(context.Background(), 1)
				if err != nil {
					t.Fatal(err)
				}
				channel.URLs[0].Protocols = []string{fixture.declared}
				if _, err := env.store.UpdateConfig(context.Background(), channel.ID, channel); err != nil {
					t.Fatal(err)
				}
				env.server.InvalidateChannelListCache()
			}
			response := doProxyRequest(t, env.engine, "/v1/chat/completions", map[string]any{"model": "gpt-review", "temperature": 0, "top_p": 0.5, "max_completion_tokens": 16, "messages": []map[string]string{{"role": "user", "content": "hello"}}}, nil)
			if response.Code != 200 {
				t.Fatalf("response=%d %s", response.Code, response.Body.String())
			}
			limitField, wantPath := "max_completion_tokens", "/v1/chat/completions"
			if fixture.mode == model.ProtocolTransformModeAuto && fixture.declared != "openai" {
				limitField, wantPath = "max_output_tokens", "/v1/responses"
			}
			if receivedPath != wantPath || !gjson.GetBytes(received, "temperature").Exists() || gjson.GetBytes(received, "temperature").Float() != 0 || gjson.GetBytes(received, "top_p").Float() != 0.5 || gjson.GetBytes(received, limitField).Int() != 16 {
				t.Fatalf("generation constraints must survive fixture=%s path=%s body=%s", fixture.name, receivedPath, received)
			}
		})
	}
}

func TestProxyFixF11UnrepresentableOptionsUseChatWithoutLearning(t *testing.T) {
	var paths []string
	var received []byte
	upstream := newTestHTTPServer(t, http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
		paths = append(paths, request.URL.Path)
		received, _ = io.ReadAll(request.Body)
		writer.Header().Set("Content-Type", "application/json")
		if request.URL.Path == "/v1/responses" {
			_, _ = io.WriteString(writer, `{"id":"review","object":"response","status":"completed","model":"gpt-review","output":[],"usage":{"input_tokens":1,"output_tokens":1}}`)
			return
		}
		_, _ = io.WriteString(writer, requestCacheOpenAIReply)
	}))
	env := setupProxyTestEnv(t, []testChannel{{name: "options", models: "gpt-review", protocolTransformMode: model.ProtocolTransformModeAuto}}, map[int]string{0: upstream.URL})
	for _, option := range []map[string]any{{"stop": []string{"END"}}, {"seed": 17}, {"n": 2}, {"frequency_penalty": 0.5}, {"logit_bias": map[string]int{"42": -100}}, {"vendor_constraint": true}} {
		body := map[string]any{"model": "gpt-review", "messages": []map[string]string{{"role": "user", "content": "hello"}}}
		for key, value := range option {
			body[key] = value
		}
		response := doProxyRequest(t, env.engine, "/v1/chat/completions", body, nil)
		if response.Code != 200 || paths[len(paths)-1] != "/v1/chat/completions" {
			t.Fatalf("unsupported option=%v must use native Chat: paths=%v status=%d", option, paths, response.Code)
		}
		for key := range option {
			if !gjson.GetBytes(received, key).Exists() {
				t.Fatalf("native compatibility lost %s: %s", key, received)
			}
		}
		if _, known := env.server.protocolCapabilities.get(protocolCapabilityKey{channelID: 1, baseURL: upstream.URL, clientProtocol: protocol.OpenAI, requestFamily: protocol.RequestFamilyChatCompletions}); known {
			t.Fatal("request-specific compatibility must not teach URL capability")
		}
	}
}

func TestProxyFixF11NamedMessagesUseNativeChat(t *testing.T) {
	var path string
	upstream := newTestHTTPServer(t, http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
		path = request.URL.Path
		writer.Header().Set("Content-Type", "application/json")
		if path == "/v1/responses" {
			_, _ = io.WriteString(writer, `{"id":"review","object":"response","status":"completed","model":"gpt-review","output":[],"usage":{"input_tokens":1,"output_tokens":1}}`)
			return
		}
		body, _ := io.ReadAll(request.Body)
		if gjson.GetBytes(body, "messages.0.name").String() != "participant-a" {
			t.Errorf("native message identity lost: %s", body)
		}
		_, _ = io.WriteString(writer, requestCacheOpenAIReply)
	}))
	env := setupProxyTestEnv(t, []testChannel{{name: "named", models: "gpt-review", protocolTransformMode: model.ProtocolTransformModeAuto}}, map[int]string{0: upstream.URL})
	response := doProxyRequest(t, env.engine, "/v1/chat/completions", map[string]any{"model": "gpt-review", "messages": []map[string]string{{"role": "user", "name": "participant-a", "content": "hello"}}}, nil)
	if response.Code != 200 || path != "/v1/chat/completions" {
		t.Fatalf("unrepresentable participant name must retain Chat: status=%d path=%s", response.Code, path)
	}
}

func TestProxyFixF11ResponsesOnlyRejectsUnrepresentableOptions(t *testing.T) {
	var calls int
	upstream := newTestHTTPServer(t, http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
		calls++
		writer.Header().Set("Content-Type", "application/json")
		_, _ = io.WriteString(writer, `{"id":"review","object":"response","status":"completed","model":"gpt-review","output":[],"usage":{"input_tokens":1,"output_tokens":1}}`)
	}))
	env := setupProxyTestEnv(t, []testChannel{{name: "responses-only", models: "gpt-review", protocolTransformMode: model.ProtocolTransformModeLocal, upstreamProtocol: "codex"}}, map[int]string{0: upstream.URL})
	response := doProxyRequest(t, env.engine, "/v1/chat/completions", map[string]any{"model": "gpt-review", "stop": []string{"END"}, "messages": []map[string]string{{"role": "user", "content": "hello"}}}, nil)
	if response.Code != http.StatusBadRequest || calls != 0 {
		t.Fatalf("explicit Responses cannot drop stop constraint: status=%d upstream_calls=%d", response.Code, calls)
	}
}

func TestProxyFixF11UnsupportedOptionsDoNotReachOtherTransforms(t *testing.T) {
	var paths []string
	upstream := newTestHTTPServer(t, http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
		paths = append(paths, request.URL.Path)
		writer.Header().Set("Content-Type", "application/json")
		if request.URL.Path == "/v1/chat/completions" {
			writer.WriteHeader(http.StatusNotFound)
			_, _ = io.WriteString(writer, `{"error":"endpoint not found"}`)
			return
		}
		_, _ = io.WriteString(writer, `{"id":"review","type":"message","role":"assistant","content":[{"type":"text","text":"wrong fallback"}],"stop_reason":"end_turn","usage":{"input_tokens":1,"output_tokens":1}}`)
	}))
	env := setupProxyTestEnv(t, []testChannel{{name: "compatibility-only", models: "gpt-review", protocolTransformMode: model.ProtocolTransformModeAuto}}, map[int]string{0: upstream.URL})
	response := doProxyRequest(t, env.engine, "/v1/chat/completions", map[string]any{"model": "gpt-review", "vendor_constraint": true, "messages": []map[string]string{{"role": "user", "content": "hello"}}}, nil)
	if response.Code >= 200 && response.Code < 300 || !slices.Equal(paths, []string{"/v1/chat/completions"}) {
		t.Fatalf("request constraint cannot be dropped by another transform: status=%d paths=%v", response.Code, paths)
	}
}

func TestProxyFixF11CachedTransformCannotDropConstraints(t *testing.T) {
	var path string
	upstream := newTestHTTPServer(t, http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
		path = request.URL.Path
		writer.Header().Set("Content-Type", "application/json")
		if path == "/v1/messages" {
			_, _ = io.WriteString(writer, `{"id":"review","type":"message","role":"assistant","content":[{"type":"text","text":"lost constraint"}],"stop_reason":"end_turn","usage":{"input_tokens":1,"output_tokens":1}}`)
			return
		}
		_, _ = io.WriteString(writer, requestCacheOpenAIReply)
	}))
	env := setupProxyTestEnv(t, []testChannel{{name: "cached", models: "gpt-review", protocolTransformMode: model.ProtocolTransformModeAuto}}, map[int]string{0: upstream.URL})
	env.server.protocolCapabilities.set(protocolCapabilityKey{channelID: 1, baseURL: upstream.URL, clientProtocol: protocol.OpenAI, requestFamily: protocol.RequestFamilyChatCompletions}, protocol.Anthropic)
	response := doProxyRequest(t, env.engine, "/v1/chat/completions", map[string]any{"model": "gpt-review", "seed": 17, "messages": []map[string]string{{"role": "user", "content": "hello"}}}, nil)
	if response.Code != 200 || path != "/v1/chat/completions" {
		t.Fatalf("cached protocol must not bypass request compatibility: status=%d path=%s", response.Code, path)
	}
}

func TestProxyFixF12DottedModelDoesNotPoisonCapability(t *testing.T) {
	message := []byte(`{"error":{"message":"Model gpt-4.1 does not support /v1/responses (unavailable for this model); please use /v1/chat/completions"}}`)
	var paths []string
	upstream := newTestHTTPServer(t, http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
		paths = append(paths, request.URL.Path)
		writer.Header().Set("Content-Type", "application/json")
		if request.URL.Path == "/v1/responses" {
			body, _ := io.ReadAll(request.Body)
			if gjson.GetBytes(body, "model").String() == "gpt-4o" {
				_, _ = io.WriteString(writer, `{"id":"supported","object":"response","status":"completed","model":"gpt-4o","output":[],"usage":{"input_tokens":1,"output_tokens":1}}`)
				return
			}
			writer.WriteHeader(http.StatusGone)
			_, _ = writer.Write(message)
			return
		}
		_, _ = io.WriteString(writer, requestCacheOpenAIReply)
	}))
	env := setupProxyTestEnv(t, []testChannel{{name: "dotted", models: "gpt-4.1,gpt-4o", protocolTransformMode: model.ProtocolTransformModeAuto}}, map[int]string{0: upstream.URL})
	for _, name := range []string{"gpt-4.1", "gpt-4o"} {
		response := doProxyRequest(t, env.engine, "/v1/chat/completions", map[string]any{"model": name, "messages": []map[string]string{{"role": "user", "content": "hello"}}}, nil)
		if response.Code != 200 {
			t.Fatalf("model=%s status=%d body=%s", name, response.Code, response.Body.String())
		}
	}
	if !slices.Equal(paths, []string{"/v1/responses", "/v1/chat/completions", "/v1/responses"}) {
		t.Fatalf("model-specific rejection must not affect another model: %v", paths)
	}
}

func TestProxyFixF18SSEErrorsDoNotCountAsHTTP429(t *testing.T) {
	primary := newTestHTTPServer(t, http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
		writer.Header().Set("Content-Type", "text/event-stream")
		_, _ = io.WriteString(writer, "event: error\ndata: {\"type\":\"error\",\"error\":{\"type\":\"rate_limit_error\",\"message\":\"too many requests\"}}\n\n")
	}))
	fallback := newTestHTTPServer(t, http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
		writer.Header().Set("Content-Type", "text/event-stream")
		_, _ = io.WriteString(writer, "data: {\"id\":\"review\",\"choices\":[{\"index\":0,\"delta\":{\"content\":\"ok\"},\"finish_reason\":null}]}\n\ndata: [DONE]\n\n")
	}))
	env := setupProxyTestEnv(t, []testChannel{{name: "primary", models: "gpt-review"}, {name: "fallback", models: "gpt-review"}}, map[int]string{0: primary.URL, 1: fallback.URL})
	response := doProxyRequest(t, env.engine, "/v1/chat/completions", map[string]any{"model": "gpt-review", "stream": true, "messages": []map[string]string{{"role": "user", "content": "hello"}}}, nil)
	trace := awaitRequestTrace(t, env, response.Header().Get(requestIDHeader))
	if response.Code != 200 || trace.Upstream429Count != 0 {
		t.Fatalf("HTTP 200 SSE error must not invent HTTP 429: status=%d trace=%+v", response.Code, trace)
	}
	if len(trace.Attempts) != 2 || trace.Attempts[0].HTTPStatusCode != 200 || trace.Attempts[0].StatusCode != 429 || trace.Attempts[1].HTTPStatusCode != 200 {
		t.Fatalf("persisted evidence must separate physical and semantic status: %+v", trace.Attempts)
	}
}

func TestProxyFixF18HTTPStatusRespectsExportProjection(t *testing.T) {
	trace := sensitiveRequestTraceForAPI()
	trace.Attempts[0].HTTPStatusCode = 200
	admin, err := json.Marshal(trace)
	if err != nil {
		t.Fatal(err)
	}
	if gjson.GetBytes(admin, "attempts.0.http_status_code").Int() != 200 {
		t.Fatalf("administrator detail must retain physical HTTP evidence: %s", admin)
	}
	for _, projection := range []any{
		projectRequestTraceSummary(trace, false),
		projectTokenRequestTrace(trace),
		requestTraceExportRowFor(trace, false),
		requestTraceExportRowFor(trace, true),
	} {
		payload, err := json.Marshal(projection)
		if err != nil {
			t.Fatal(err)
		}
		if strings.Contains(string(payload), "http_status_code") || strings.Contains(string(payload), "private-origin.example.com") {
			t.Fatalf("summary/token/export projection leaked attempt evidence: %s", payload)
		}
	}
}

func TestProxyFixF18HTTPStatusSurvivesReclassificationAndTruncation(t *testing.T) {
	trace := newRequestTrace(time.Now(), 1, "http")
	channel := &model.Config{ID: 1}
	for attempt := range 130 {
		trace.begin(channel, 0, "https://synthetic.invalid", "gpt-review", "openai")
		ctx := trace.attemptContext(context.Background())
		markTraceUpstream(ctx, "http")
		status := 200
		if attempt == 0 || attempt == 129 {
			status = 429
		}
		markTraceHTTPStatus(ctx, status)
		trace.finishAttempt(&proxyResult{status: 597}, cooldown.Decision{}, &fwResult{Status: 597, UpstreamStatus: status}, nil)
	}
	result := trace.snapshot(502, false)
	if !result.Truncated || result.Upstream429Count != 2 || result.Attempts[0].HTTPStatusCode != 429 || result.Attempts[1].HTTPStatusCode != 200 {
		t.Fatalf("real HTTP status must remain independent of semantic 597: %+v", result)
	}
}

func TestProxyFixF19CanceledCacheDeliveryExcludedFromHits(t *testing.T) {
	upstream := newTestHTTPServer(t, http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
		writer.Header().Set("Content-Type", "application/json")
		_, _ = io.WriteString(writer, requestCacheOpenAIReply)
	}))
	env := setupRequestCacheEnv(t, upstream.URL, true)
	createRequestCacheToken(t, env, "test-api-key", &model.AuthToken{Description: "fix-cache"})
	response := doProxyRequest(t, env.engine, "/v1/chat/completions", requestCacheTestBody(), map[string]string{requestCacheHeader: "use"})
	awaitRequestTrace(t, env, response.Header().Get(requestIDHeader))
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	request := newJSONRequest(t, "POST", "/v1/chat/completions", requestCacheTestBody()).WithContext(ctx)
	request.Header.Set("Authorization", "Bearer test-api-key")
	request.Header.Set(requestCacheHeader, "use")
	writer := cacheCancelingWriter{newRecorder(), cancel}
	env.engine.ServeHTTP(writer, request)
	awaitRequestTrace(t, env, writer.Header().Get(requestIDHeader))
	quality, err := env.store.GetRequestTraceQuality(context.Background(), time.Now().Add(-time.Minute), time.Now().Add(time.Minute), nil)
	if err != nil {
		t.Fatal(err)
	}
	stats := env.server.requestCache.stats(time.Now())
	if stats.Hits != 0 || quality.CacheHits != 0 || quality.FinalCanceled != 1 {
		t.Fatalf("only complete deliveries count: cache_hits=%d quality=%+v", stats.Hits, quality)
	}
	response = doProxyRequest(t, env.engine, "/v1/chat/completions", requestCacheTestBody(), map[string]string{requestCacheHeader: "use"})
	awaitRequestTrace(t, env, response.Header().Get(requestIDHeader))
	quality, err = env.store.GetRequestTraceQuality(context.Background(), time.Now().Add(-time.Minute), time.Now().Add(time.Minute), nil)
	if err != nil {
		t.Fatal(err)
	}
	if response.Code != 200 || quality.CacheHits != 1 || env.server.requestCache.stats(time.Now()).Hits != 1 {
		t.Fatalf("successful cache delivery must count once: response=%d quality=%+v", response.Code, quality)
	}
}
