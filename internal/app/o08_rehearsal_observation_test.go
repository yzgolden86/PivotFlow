//go:build o08rehearsal

package app

import (
	"encoding/json"
	"net/http/httptest"
	"testing"
	"time"
)

func TestO08ObserveRealNotificationQueue(t *testing.T) {
	endpoint := &o02DispatchTestServer{started: make(chan struct{}, 8), release: make(chan struct{})}
	upstream := httptest.NewServer(endpoint)
	defer upstream.Close()
	defer close(endpoint.release)
	server := o02ConfiguredServer(t, upstream.URL, 60)
	server.siteControl.webhookQueue = make(chan webhookDeliveryJob, 1)
	o02LowBalanceEvent(t, server, 81)
	select {
	case <-endpoint.started:
	case <-time.After(3 * time.Second):
		t.Fatal("real notification worker did not start")
	}
	for accountID := int64(82); accountID <= 86; accountID++ {
		o02LowBalanceEvent(t, server, accountID)
	}
	stats := server.collectRuntimeMetrics(time.Now()).Notifications
	if stats.Capacity != 1 || stats.Queued != 1 || stats.Operation.Active != 1 || stats.Dropped == 0 {
		t.Fatalf("real service notification pressure was not observed: %+v", stats)
	}
	payload, err := json.Marshal(map[string]any{
		"name": "service_queue", "status": "measured", "scope": "isolated_app_component_snapshot",
		"source": "Server.collectRuntimeMetrics.notifications", "unit": "jobs", "observed_at": time.Now().UTC(),
		"value": map[string]any{"queued": stats.Queued, "capacity": stats.Capacity, "active": stats.Operation.Active, "dropped": stats.Dropped},
	})
	if err != nil {
		t.Fatal(err)
	}
	t.Logf("O08_METRIC=%s", payload)
}
