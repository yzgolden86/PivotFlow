package app

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"sync/atomic"
	"testing"
	"time"

	"github.com/yzgolden86/PivotFlow/internal/model"
	"github.com/yzgolden86/PivotFlow/internal/protocol"
)

func l08RequestCacheTestCache() *requestCache {
	return newRequestCache(requestCacheConfig{
		Enabled: true, TTLSeconds: 60, MaxEntries: 8, MaxBytes: 1 << 20, MaxEntryBytes: 1 << 20,
	})
}

func l08RequestCacheTestChannel() *model.Config {
	return &model.Config{
		ID: 7, Name: "l08-savings", Enabled: true,
		URLs: model.ChannelURLs{{URL: "https://synthetic.invalid"}},
	}
}

func TestL08RequestCacheSavingsUseMeasuredFillCostAndLatency(t *testing.T) {
	cache := l08RequestCacheTestCache()
	channel := l08RequestCacheTestChannel()
	now := time.Now()
	ticket := cache.openTicket([32]byte{1}, "use", "")
	defer cache.closeTicket(ticket)
	if !cache.put(ticket, channel, "application/json", []byte(`{"ok":true}`), now,
		requestCacheFillObservation{
			Duration: 50 * time.Millisecond,
			Cost: &requestCostSnapshot{
				cost: 0.00035, multiplier: 1, source: costSourceLocal, status: model.CostStatusEstimated,
			},
		}) {
		t.Fatal("fixture was not stored")
	}

	first, _ := cache.lookup(ticket, []*model.Config{channel}, now)
	if first == nil {
		t.Fatal("stored fixture was not reusable")
	}
	cache.deliveredHit(first, 10*time.Millisecond)
	second, _ := cache.lookup(ticket, []*model.Config{channel}, now)
	if second == nil {
		t.Fatal("second lookup failed")
	}
	// The second hit takes longer than the measured fill, so it must not add
	// a fabricated latency saving. Its cost saving is still real per hit.
	cache.deliveredHit(second, 60*time.Millisecond)

	stats := cache.stats(now)
	if stats.Hits != 2 || stats.SavedLatencyMs != 40 || stats.SavingsLatencyHits != 1 || stats.SavingsLatencyUnknownHits != 1 {
		t.Fatalf("latency savings=%+v", stats)
	}
	if stats.SavedCostMicroUSD != 700 || stats.SavingsCostHits != 2 || stats.SavingsCostUnknownHits != 0 {
		t.Fatalf("cost savings=%+v", stats)
	}
}

func TestL08RequestCacheSavingsDoNotInventUnknownCostOrNonPositiveLatency(t *testing.T) {
	for _, status := range []string{model.CostStatusUnpricedModel, model.CostStatusUsageMissing, model.CostStatusPartialEstimate, model.CostStatusInvalid} {
		t.Run(status, func(t *testing.T) {
			cache := l08RequestCacheTestCache()
			channel := l08RequestCacheTestChannel()
			now := time.Now()
			ticket := cache.openTicket([32]byte{2}, "use", "")
			defer cache.closeTicket(ticket)
			if !cache.put(ticket, channel, "application/json", []byte(`{"ok":true}`), now,
				requestCacheFillObservation{
					Duration: 10 * time.Millisecond,
					Cost:     &requestCostSnapshot{cost: 0.5, multiplier: 1, source: costSourceLocal, status: status},
				}) {
				t.Fatal("fixture was not stored")
			}
			hit, _ := cache.lookup(ticket, []*model.Config{channel}, now)
			if hit == nil {
				t.Fatal("stored fixture was not reusable")
			}
			cache.deliveredHit(hit, 20*time.Millisecond)
			stats := cache.stats(now)
			if stats.SavedCostMicroUSD != 0 || stats.SavingsCostHits != 0 || stats.SavingsCostUnknownHits != 1 {
				t.Fatalf("unknown cost became a positive saving: %+v", stats)
			}
			if stats.SavedLatencyMs != 0 || stats.SavingsLatencyHits != 0 || stats.SavingsLatencyUnknownHits != 1 {
				t.Fatalf("non-positive latency became a positive saving: %+v", stats)
			}
		})
	}
}

func TestL08RequestCacheSavingsDoNotRoundSubMillisecondOrSubMicroUSDPositiveValues(t *testing.T) {
	cache := l08RequestCacheTestCache()
	channel := l08RequestCacheTestChannel()
	now := time.Now()
	ticket := cache.openTicket([32]byte{3}, "use", "")
	defer cache.closeTicket(ticket)
	if !cache.put(ticket, channel, "application/json", []byte(`{"ok":true}`), now,
		requestCacheFillObservation{
			Duration: 900 * time.Microsecond,
			Cost: &requestCostSnapshot{
				cost: 0.0000004, multiplier: 1, source: costSourceLocal, status: model.CostStatusEstimated,
			},
		}) {
		t.Fatal("fixture was not stored")
	}
	hit, _ := cache.lookup(ticket, []*model.Config{channel}, now)
	if hit == nil {
		t.Fatal("stored fixture was not reusable")
	}
	cache.deliveredHit(hit, 100*time.Microsecond)

	stats := cache.stats(now)
	if stats.SavedLatencyMs != 0 || stats.SavingsLatencyHits != 0 || stats.SavingsLatencyUnknownHits != 1 {
		t.Fatalf("sub-millisecond latency was rounded into a known saving: %+v", stats)
	}
	if stats.SavedCostMicroUSD != 0 || stats.SavingsCostHits != 0 || stats.SavingsCostUnknownHits != 1 {
		t.Fatalf("sub-micro-USD cost was rounded into a known saving: %+v", stats)
	}
}

func TestL08RequestCacheSavingsRequireActualZeroPriceEvidence(t *testing.T) {
	for _, tc := range []struct {
		status string
		want   bool
	}{
		{status: model.CostStatusZeroPrice, want: true},
		{status: model.CostStatusLocalFree, want: true},
		{status: model.CostStatusEstimated, want: false},
	} {
		t.Run(tc.status, func(t *testing.T) {
			if micro, ok := requestCacheCostMicroUSD(&requestCostSnapshot{
				cost: 0, multiplier: 1, source: costSourceLocal, status: tc.status,
			}); ok != tc.want || micro != 0 {
				t.Fatalf("zero-cost evidence=(%d,%v), want (0,%v)", micro, ok, tc.want)
			}
		})
	}
}

func TestL08RequestCacheFillDurationUsesWholeRequestObservation(t *testing.T) {
	trace := newRequestTrace(time.Now().Add(-80*time.Millisecond), 1, "http")
	if elapsed := requestCacheFillDuration(trace); elapsed < 50*time.Millisecond {
		t.Fatalf("fill duration ignored the request-level start: %v", elapsed)
	}
	if elapsed := requestCacheFillDuration(nil); elapsed != 0 {
		t.Fatalf("missing trace fabricated a fill duration: %v", elapsed)
	}
}

func TestL08RequestCacheEligibilityCountsAdmissionDecisions(t *testing.T) {
	cache := l08RequestCacheTestCache()
	server := &Server{requestCache: cache}
	body := []byte(`{"model":"gpt-4o","temperature":0,"messages":[{"role":"user","content":"repeat"}]}`)
	request := httptest.NewRequest(http.MethodPost, "/v1/chat/completions", nil)
	request.Header.Set("Content-Type", "application/json")
	request.Header.Set(requestCacheHeader, "use")
	ticket, reason := server.beginRequestCache(request, incomingRequest{body: body}, "token-hash", 1, protocol.OpenAI)
	if ticket == nil || reason != "" {
		t.Fatalf("eligible request did not enter the cache: ticket=%v reason=%q", ticket, reason)
	}
	cache.closeTicket(ticket)

	bypass := httptest.NewRequest(http.MethodPost, "/v1/chat/completions", nil)
	bypass.Header.Set("Content-Type", "application/json")
	if ticket, reason := server.beginRequestCache(bypass, incomingRequest{body: body}, "token-hash", 1, protocol.OpenAI); ticket != nil || reason != "not_opted_in" {
		t.Fatalf("bypass was counted as eligible: ticket=%v reason=%q", ticket, reason)
	}

	stats := cache.stats(time.Now())
	if stats.Requests != 2 || stats.Eligible != 0 {
		t.Fatalf("eligibility was counted before route confirmation: %+v", stats)
	}
	cache.markEligible()
	stats = cache.stats(time.Now())
	if stats.Requests != 2 || stats.Eligible != 1 {
		t.Fatalf("confirmed eligibility counters=%+v", stats)
	}
}

func TestL08RequestCacheRouteUnavailableIsObservedButNotEligible(t *testing.T) {
	var calls atomic.Int64
	upstream := newTestHTTPServer(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		calls.Add(1)
		w.Header().Set("Content-Type", "application/json")
		_, _ = io.WriteString(w, requestCacheOpenAIReply)
	}))
	env := setupRequestCacheEnv(t, upstream.URL, true)
	createRequestCacheToken(t, env, "test-api-key", &model.AuthToken{Description: "l08-route-owner"})
	body := requestCacheTestBody()
	body["model"] = "model-with-no-route"
	response := doProxyRequest(t, env.engine, "/v1/chat/completions", body, map[string]string{requestCacheHeader: "use"})
	if response.Code == http.StatusOK {
		t.Fatalf("route-unavailable fixture unexpectedly succeeded: %d %s", response.Code, response.Body.String())
	}
	if calls.Load() != 0 {
		t.Fatalf("route-unavailable fixture reached upstream %d times", calls.Load())
	}
	stats := env.server.requestCache.stats(time.Now())
	if stats.Requests < 1 || stats.Eligible != 0 || stats.Reasons["route_unavailable"] == 0 {
		t.Fatalf("route-unavailable request was counted as eligible: %+v", stats)
	}
}

func TestL08RequestCacheHTTPExposesSavingsWithoutDuplicatingBilling(t *testing.T) {
	var calls atomic.Int64
	billingDir := t.TempDir()
	upstream := newTestHTTPServer(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		calls.Add(1)
		time.Sleep(100 * time.Millisecond)
		w.Header().Set("Content-Type", "application/json")
		_, _ = io.WriteString(w, requestCacheOpenAIReply)
	}))
	env := setupRequestCacheEnv(t, upstream.URL, true)
	createRequestCacheToken(t, env, "test-api-key", &model.AuthToken{Description: "l08-owner"})
	if err := env.server.EnableDurableBilling(filepath.Join(billingDir, "l08-billing.db")); err != nil {
		t.Fatal(err)
	}
	headers := map[string]string{requestCacheHeader: "use"}
	first := doProxyRequest(t, env.engine, "/v1/chat/completions", requestCacheTestBody(), headers)
	second := doProxyRequest(t, env.engine, "/v1/chat/completions", requestCacheTestBody(), headers)
	if first.Code != http.StatusOK || second.Code != http.StatusOK || calls.Load() != 1 {
		t.Fatalf("unexpected cache flow: status=%d/%d calls=%d", first.Code, second.Code, calls.Load())
	}
	if first.Header().Get(requestCacheHeader) != "miss" || second.Header().Get(requestCacheHeader) != "hit" {
		t.Fatalf("cache headers=%q/%q", first.Header().Get(requestCacheHeader), second.Header().Get(requestCacheHeader))
	}

	stats := env.server.requestCache.stats(time.Now())
	if stats.Requests < 2 || stats.Eligible != 2 || stats.Hits != 1 || stats.Stored != 1 {
		t.Fatalf("admission/storage counters=%+v", stats)
	}
	if stats.SavedCostMicroUSD != 350 || stats.SavingsCostHits != 1 || stats.SavingsCostUnknownHits != 0 {
		t.Fatalf("cost savings did not use the measured fill snapshot: %+v", stats)
	}
	if stats.SavedLatencyMs <= 0 || stats.SavingsLatencyHits != 1 || stats.SavingsLatencyUnknownHits != 0 {
		t.Fatalf("latency savings did not use the measured fill duration: %+v", stats)
	}

	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	if err := env.server.billing.flush(ctx); err != nil {
		t.Fatal(err)
	}
	token, err := env.store.GetAuthTokenByValue(ctx, model.HashToken("test-api-key"))
	if err != nil {
		t.Fatal(err)
	}
	if token.SuccessCount != 2 || !floatEquals(token.TotalCostUSD, 0.00035) || token.PromptTokensTotal != 100 || token.CompletionTokensTotal != 10 {
		t.Fatalf("cache savings duplicated real billing: %+v", token)
	}
}
