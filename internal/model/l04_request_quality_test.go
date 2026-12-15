package model

import (
	"encoding/json"
	"testing"
)

func TestL04RequestQualityJSONContractUsesSnakeCaseAndExplicitUnknowns(t *testing.T) {
	latency := RequestTraceLatency{
		SampleLimit: 2000,
		SuccessDuration: RequestTracePercentiles{
			Samples: 2,
			P50:     floatPointer(1.2),
			P90:     floatPointer(2.3),
			P95:     floatPointer(2.4),
		},
		UpstreamTTFB: RequestTracePercentiles{Samples: 0},
		ClientTTFT:   RequestTracePercentiles{Samples: 0},
	}
	quality := RequestTraceQuality{
		Requests:               3,
		KnownRequests:          2,
		UnknownRequests:        1,
		FirstAttemptSuccesses:  1,
		FirstAttemptFailures:   1,
		FirstAttemptCanceled:   0,
		FirstAttemptNoUpstream: 0,
		RecoveredRequests:      1,
		FinalSuccesses:         2,
		FinalErrors:            1,
		FinalCanceled:          0,
		Upstream401:            1,
		Upstream429:            0,
		UpstreamTimeouts:       0,
		CacheHits:              0,
		NoUpstreamRequests:     0,
		Latency:                latency,
		Groups:                 []RequestTraceQualityGroup{{Model: "gpt-5", ClientProtocol: "openai", Requests: 3, Latency: latency}},
		GroupLimit:             12,
		GroupsTruncated:        false,
	}
	data, err := json.Marshal(quality)
	if err != nil {
		t.Fatalf("marshal quality: %v", err)
	}
	var got map[string]any
	if err := json.Unmarshal(data, &got); err != nil {
		t.Fatalf("unmarshal quality: %v", err)
	}
	for _, key := range []string{
		"requests", "known_requests", "unknown_requests",
		"first_attempt_successes", "first_attempt_failures", "first_attempt_canceled",
		"first_attempt_no_upstream", "recovered_requests", "final_successes",
		"final_errors", "final_canceled", "upstream_401", "upstream_429",
		"upstream_timeouts", "cache_hits", "no_upstream_requests", "latency",
		"groups", "group_limit", "groups_truncated",
	} {
		if _, ok := got[key]; !ok {
			t.Errorf("quality JSON missing %q: %s", key, data)
		}
	}
	latencyJSON, ok := got["latency"].(map[string]any)
	if !ok {
		t.Fatalf("latency JSON=%T, want object", got["latency"])
	}
	if latencyJSON["sample_limit"] != float64(2000) || latencyJSON["truncated"] != false {
		t.Fatalf("latency coverage JSON=%+v", latencyJSON)
	}
	ttfb, ok := latencyJSON["upstream_ttfb"].(map[string]any)
	if !ok || ttfb["samples"] != float64(0) || ttfb["p50"] != nil {
		t.Fatalf("zero-sample percentiles must stay null: %+v", latencyJSON["upstream_ttfb"])
	}
}

func floatPointer(value float64) *float64 {
	return &value
}
