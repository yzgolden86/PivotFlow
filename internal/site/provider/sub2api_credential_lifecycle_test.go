package provider

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strconv"
	"sync/atomic"
	"testing"
)

func TestSub2APICredentialLifecycleKeyDiscoveryPreservesErrors(t *testing.T) {
	for _, item := range []struct {
		status int
		code   string
	}{{401, CodeExpired}, {403, CodeRoutingKeyUnavailable}, {429, CodeRateLimited}, {500, CodeRequestFailed}, {503, CodeRateLimited}} {
		t.Run(strconv.Itoa(item.status), func(t *testing.T) {
			var calls atomic.Int32
			upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
				calls.Add(1)
				w.Header().Set("Content-Type", "application/json")
				w.WriteHeader(item.status)
				_, _ = w.Write([]byte(`{"code":"UNAUTHORIZED","message":"synthetic failure"}`))
			}))
			defer upstream.Close()
			_, err := NewSub2API(ClientFactory{AllowPrivate: true}).ListRoutingKeys(context.Background(), AccountRequest{
				BaseURL: upstream.URL, Credentials: Credentials{AccessToken: "synthetic"},
			})
			if ErrorCode(err) != item.code || ErrorStatusCode(err) != item.status || calls.Load() != 1 {
				t.Fatalf("discovery lost actual error or continued after it: code=%s status=%d calls=%d", ErrorCode(err), ErrorStatusCode(err), calls.Load())
			}
		})
	}
}
