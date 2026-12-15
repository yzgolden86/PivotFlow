package provider

import (
	"context"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"
	"time"
)

func TestL01ManagementFailuresKeepTheirHTTPClassification(t *testing.T) {
	cases := []struct {
		name, contentType, body, wantCode string
		status                            int
	}{
		{name: "unauthorized", status: http.StatusUnauthorized, body: `{"success":false,"message":"session revoked"}`, wantCode: CodeExpired},
		{name: "forbidden", status: http.StatusForbidden, body: `{"success":false,"message":"session revoked"}`, wantCode: CodeExpired},
		{name: "browser_challenge", status: http.StatusForbidden, contentType: "text/html", body: `<!doctype html><html><title>Cloudflare</title></html>`, wantCode: CodeBrowserRequired},
		{name: "missing_endpoint", status: http.StatusNotFound, body: `{"message":"endpoint absent"}`, wantCode: CodeUnsupported},
		{name: "rate_limited", status: http.StatusTooManyRequests, body: `{"message":"cool down"}`, wantCode: CodeRateLimited},
		{name: "invalid_json", status: http.StatusOK, body: `{"truncated":`, wantCode: CodeInvalidResponse},
	}
	for _, adapterName := range []string{"new_api", "anyrouter", "veloera", "sub2api"} {
		t.Run(adapterName, func(t *testing.T) {
			for _, testCase := range cases {
				t.Run(testCase.name, func(t *testing.T) {
					var calls, mutations atomic.Int32
					upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, request *http.Request) {
						calls.Add(1)
						if request.Method != http.MethodGet {
							mutations.Add(1)
						}
						contentType := testCase.contentType
						if contentType == "" {
							contentType = "application/json"
						}
						w.Header().Set("Content-Type", contentType)
						if testCase.status == http.StatusTooManyRequests {
							w.Header().Set("Retry-After", "120")
						}
						w.WriteHeader(testCase.status)
						_, _ = w.Write([]byte(testCase.body))
					}))
					t.Cleanup(upstream.Close)
					factory := ClientFactory{AllowPrivate: true}
					var adapter SiteAdapter
					switch adapterName {
					case "new_api":
						adapter = NewNewAPI(factory)
					case "anyrouter":
						adapter = NewAnyRouter(factory)
					case "veloera":
						adapter = NewVeloera(factory)
					case "sub2api":
						adapter = NewSub2API(factory)
					}
					started := time.Now()
					snapshot, err := adapter.RefreshAccount(context.Background(), AccountRequest{
						BaseURL: upstream.URL, Credentials: Credentials{AccessToken: "synthetic-access", RefreshToken: "synthetic-refresh", UserID: 7},
					})
					if err == nil || ErrorCode(err) != testCase.wantCode || snapshot.Balance != nil || snapshot.Status == "healthy" {
						t.Fatalf("failure classification: code=%q balance=%v status=%q err=%v, want %q", ErrorCode(err), snapshot.Balance, snapshot.Status, err, testCase.wantCode)
					}
					if mutations.Load() != 0 || calls.Load() < 1 || calls.Load() > 4 {
						t.Fatalf("read failure escaped request budget: reads=%d mutations=%d", calls.Load(), mutations.Load())
					}
					if testCase.name != "invalid_json" && ErrorStatusCode(err) != testCase.status {
						t.Fatalf("HTTP evidence lost: status=%d want=%d", ErrorStatusCode(err), testCase.status)
					}
					if testCase.status == http.StatusTooManyRequests {
						var retryAfter time.Time
						if providerError, ok := err.(*Error); ok {
							retryAfter = providerError.RetryAfter
						}
						if retryAfter.Before(started.Add(119*time.Second)) || retryAfter.After(time.Now().Add(121*time.Second)) || calls.Load() != 1 {
							t.Fatalf("rate limit lost cooldown or retried: retry=%v calls=%d", retryAfter, calls.Load())
						}
					}
				})
			}
		})
	}
}

func TestL01ModelKeyDoesNotAcquireManagementCapabilities(t *testing.T) {
	var calls atomic.Int32
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, request *http.Request) {
		calls.Add(1)
		if request.Method != http.MethodGet || request.URL.Path != "/v1/models" {
			t.Errorf("unexpected model-key request: %s %s", request.Method, request.URL.Path)
		}
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusUnauthorized)
		_, _ = w.Write([]byte(`{"error":{"message":"Invalid token"}}`))
	}))
	t.Cleanup(upstream.Close)
	adapter := NewOpenAICompatible(ClientFactory{AllowPrivate: true})
	request := AccountRequest{BaseURL: upstream.URL, Credentials: Credentials{APIKey: "synthetic-model-key"}}
	_, err := adapter.ListModels(context.Background(), request)
	if ErrorCode(err) != CodeExpired || ErrorStatusCode(err) != http.StatusUnauthorized || calls.Load() != 1 {
		t.Fatalf("model-key rejection: err=%v calls=%d", err, calls.Load())
	}
	snapshot, err := adapter.RefreshAccount(context.Background(), request)
	if ErrorCode(err) != CodeUnsupported || snapshot.Balance != nil || calls.Load() != 1 {
		t.Fatalf("model key attempted a management balance read: err=%v calls=%d", err, calls.Load())
	}
}
