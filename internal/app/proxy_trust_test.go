package app

import (
	"net/http"
	"testing"

	"github.com/yzgolden86/PivotFlow/internal/util"
)

func TestUntrustedForwardedHeaderCannotChangeLoginRateIdentity(t *testing.T) {
	server, _, cleanup := setupAdminTestServer(t)
	defer cleanup()
	limiter := util.NewLoginRateLimiter()
	t.Cleanup(limiter.Stop)
	authService := NewAuthService("wrong-password", limiter, server.store)
	t.Cleanup(authService.Close)

	router := newTrustedProxyTestRouter(authService, nil)
	body := `{"mode":"admin","password":"wrong"}`
	for index := 0; index < 5; index++ {
		req := newJSONRequestBytes(http.MethodPost, "/login", []byte(body))
		req.RemoteAddr = "203.0.113.10:5000"
		req.Header.Set("X-Forwarded-For", "198.51.100.77")
		req.Header.Set("X-Real-IP", "198.51.100.77")
		response := performTrustedProxyRequest(router, req)
		if response.Code != http.StatusUnauthorized {
			t.Fatalf("failure %d status=%d, want 401", index+1, response.Code)
		}
	}

	req := newJSONRequestBytes(http.MethodPost, "/login", []byte(body))
	req.RemoteAddr = "203.0.113.11:5001"
	req.Header.Set("X-Forwarded-For", "198.51.100.77")
	response := performTrustedProxyRequest(router, req)
	if response.Code != http.StatusUnauthorized {
		t.Fatalf("identity followed forwarded header; sixth failure status=%d, want 401", response.Code)
	}
}

func TestTrustedForwardedHeaderKeepsRealClientIdentity(t *testing.T) {
	router := newTrustedProxyTestRouter(nil, []string{"127.0.0.1/32"})
	request := newRequest(http.MethodGet, "/client-ip", nil)
	request.RemoteAddr = "127.0.0.1:5000"
	request.Header.Set("X-Forwarded-For", "198.51.100.77")
	response := performTrustedProxyRequest(router, request)
	if response.Code != http.StatusOK || response.Body.String() != "198.51.100.77" {
		t.Fatalf("client IP=%q status=%d, want forwarded client", response.Body.String(), response.Code)
	}
}
