package provider

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestCheckSiteReachabilityAcceptsHTTPErrorResponses(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusServiceUnavailable)
	}))
	defer server.Close()

	err := (ClientFactory{AllowPrivate: true}).CheckSiteReachability(context.Background(), server.URL, DirectProxyURL)
	if err != nil {
		t.Fatalf("HTTP response should prove reachability, got %v", err)
	}
}

func TestCheckSiteReachabilityUsesConfiguredProxy(t *testing.T) {
	requests := make(chan string, 1)
	proxy := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		requests <- r.URL.Host
		w.WriteHeader(http.StatusForbidden)
	}))
	defer proxy.Close()

	err := (ClientFactory{}).CheckSiteReachability(context.Background(), "http://site.invalid", proxy.URL)
	if err != nil {
		t.Fatalf("proxied HTTP response should prove reachability, got %v", err)
	}
	if host := <-requests; host != "site.invalid" {
		t.Fatalf("proxy request host=%q, want site.invalid", host)
	}
}

func TestRegistryDetectionUsesConfiguredProxy(t *testing.T) {
	requests := make(chan string, 1)
	proxy := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		requests <- r.URL.Path
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"success":true,"data":{"system_name":"Managed upstream"}}`))
	}))
	defer proxy.Close()

	registry := NewRegistry(NewNewAPI(ClientFactory{}))
	result, err := registry.DetectWithProxy(context.Background(), "http://site.invalid", proxy.URL)
	if err != nil || !result.Matched || result.ProviderID != "new-api-family" {
		t.Fatalf("result=%+v err=%v", result, err)
	}
	if path := <-requests; path != "/api/status" {
		t.Fatalf("proxy request path=%q, want /api/status", path)
	}
}

func TestCheckSiteReachabilityReportsUnresponsiveSite(t *testing.T) {
	server := httptest.NewServer(http.NotFoundHandler())
	baseURL := server.URL
	server.Close()

	err := (ClientFactory{AllowPrivate: true}).CheckSiteReachability(context.Background(), baseURL, DirectProxyURL)
	if ErrorCode(err) != CodeSiteUnreachable {
		t.Fatalf("error code=%q error=%v, want %q", ErrorCode(err), err, CodeSiteUnreachable)
	}
}
