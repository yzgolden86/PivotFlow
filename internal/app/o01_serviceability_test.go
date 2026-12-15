package app

import (
	"context"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/yzgolden86/PivotFlow/internal/model"
)

func contextWithTimeoutForTest(t *testing.T) (context.Context, context.CancelFunc) {
	t.Helper()
	return context.WithTimeout(context.Background(), 3*time.Second)
}

func nowMillisForTest() int64 { return time.Now().UnixMilli() }

func setupServiceabilityTestRouter(server *Server) *gin.Engine {
	router := gin.New()
	server.SetupRoutes(router)
	return router
}

func TestO01LivenessAndReadinessHaveDistinctContracts(t *testing.T) {
	server := newInMemoryServer(t)
	router := setupServiceabilityTestRouter(server)

	live := serveHTTP(t, router, newRequest(http.MethodGet, "/health/live", nil))
	if live.Code != http.StatusOK {
		t.Fatalf("liveness status = %d, want 200: %s", live.Code, live.Body.String())
	}
	ready := serveHTTP(t, router, newRequest(http.MethodGet, "/health/ready", nil))
	if ready.Code != http.StatusOK {
		t.Fatalf("readiness status = %d, want 200: %s", ready.Code, ready.Body.String())
	}
	if body := ready.Body.String(); !containsAll(body, `"status":"ok"`, `"admission":"ready"`) {
		t.Fatalf("readiness body lacks an explicit admission state: %s", body)
	}
}

func TestO01ReadinessFailsWhileBillingAdmissionIsBlocked(t *testing.T) {
	server := newInMemoryServer(t)
	if err := server.EnableDurableBilling(t.TempDir() + "/journal.db"); err != nil {
		t.Fatalf("EnableDurableBilling: %v", err)
	}
	server.billing.mu.Lock()
	server.billing.blocked = true
	server.billing.mu.Unlock()

	router := setupServiceabilityTestRouter(server)
	ready := serveHTTP(t, router, newRequest(http.MethodGet, "/health/ready", nil))
	if ready.Code != http.StatusServiceUnavailable {
		t.Fatalf("blocked readiness status = %d, want 503: %s", ready.Code, ready.Body.String())
	}
	if body := ready.Body.String(); !containsAll(body, `"admission":"blocked"`, `"billing"`) {
		t.Fatalf("blocked readiness lacks a bounded cause: %s", body)
	}
	live := serveHTTP(t, router, newRequest(http.MethodGet, "/health/live", nil))
	if live.Code != http.StatusOK {
		t.Fatalf("liveness must not depend on admission: status = %d", live.Code)
	}

	server.billing.mu.Lock()
	server.billing.blocked = false
	server.billing.mu.Unlock()
	recovered := serveHTTP(t, router, newRequest(http.MethodGet, "/health/ready", nil))
	if recovered.Code != http.StatusOK {
		t.Fatalf("recovered readiness status = %d, want 200: %s", recovered.Code, recovered.Body.String())
	}
}

func TestO01SystemMetricsTokenIsReadOnlyAndScopeBound(t *testing.T) {
	server := newInMemoryServer(t)
	router := setupServiceabilityTestRouter(server)

	unauthorized := serveHTTP(t, router, newRequest(http.MethodGet, "/system-api/runtime-metrics", nil))
	if unauthorized.Code != http.StatusUnauthorized {
		t.Fatalf("missing token status = %d, want 401", unauthorized.Code)
	}

	plain := "pf_sys_o01_metrics_token"
	ctx, cancel := contextWithTimeoutForTest(t)
	defer cancel()
	token := &model.SystemAccessToken{Token: model.HashSystemAccessToken(plain), TokenHint: model.MaskSystemAccessToken(plain),
		Description: "o01-metrics", Scopes: []string{model.SystemAccessScopeMetricsRead}, CreatedAt: nowMillisForTest(), IsActive: true}
	if err := server.store.CreateSystemAccessToken(ctx, token); err != nil {
		t.Fatalf("CreateSystemAccessToken: %v", err)
	}

	request := newRequest(http.MethodGet, "/system-api/runtime-metrics", nil)
	request.Header.Set("Authorization", "Bearer "+plain)
	metrics := serveHTTP(t, router, request)
	if metrics.Code != http.StatusOK {
		t.Fatalf("system metrics status = %d, want 200: %s", metrics.Code, metrics.Body.String())
	}
	body := metrics.Body.String()
	if !containsAll(body, `"started_at"`, `"observed_at"`, `"billing"`, `"health"`) {
		t.Fatalf("system runtime metrics are missing operational fields: %s", body)
	}
	if containsAny(body, `"token"`, `"password"`, `"credential"`, `"authorization"`) {
		t.Fatalf("system runtime metrics leaked secret-shaped fields: %s", body)
	}

	write := serveHTTP(t, router, newRequest(http.MethodPost, "/system-api/runtime-metrics", nil))
	if write.Code == http.StatusOK {
		t.Fatal("system metrics route accepted a mutation")
	}
}

func containsAll(value string, parts ...string) bool {
	for _, part := range parts {
		if !strings.Contains(value, part) {
			return false
		}
	}
	return true
}

func containsAny(value string, parts ...string) bool {
	for _, part := range parts {
		if strings.Contains(value, part) {
			return true
		}
	}
	return false
}
