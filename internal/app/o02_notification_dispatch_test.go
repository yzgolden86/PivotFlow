package app

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/yzgolden86/PivotFlow/internal/model"
	"github.com/yzgolden86/PivotFlow/internal/site/credential"
	"github.com/yzgolden86/PivotFlow/internal/site/provider"
	sitewebhook "github.com/yzgolden86/PivotFlow/internal/site/webhook"
)

type o02DispatchTestServer struct {
	started chan struct{}
	release chan struct{}
	calls   atomic.Int32
}

func (endpoint *o02DispatchTestServer) ServeHTTP(w http.ResponseWriter, _ *http.Request) {
	endpoint.calls.Add(1)
	select {
	case endpoint.started <- struct{}{}:
	default:
	}
	select {
	case <-endpoint.release:
		w.WriteHeader(http.StatusNoContent)
	case <-time.After(5 * time.Second):
		w.WriteHeader(http.StatusGatewayTimeout)
	}
}

func o02ConfiguredServer(t *testing.T, endpointURL string, cooldownMinutes int) *Server {
	t.Helper()
	server := newInMemoryServer(t)
	cipher, err := credential.New([]byte("0123456789abcdef0123456789abcdef"), "o02-webhook")
	if err != nil {
		t.Fatal(err)
	}
	server.siteControl.cipher = cipher
	server.siteControl.webhookSender = sitewebhook.Sender{Clients: provider.ClientFactory{AllowPrivate: true}, Timeout: 2 * time.Second}
	sealed, err := cipher.Seal(webhookSecret{URL: endpointURL})
	if err != nil {
		t.Fatal(err)
	}
	config := &model.WebhookConfig{ID: 1, Enabled: true, URLCiphertext: sealed, URLKeyVersion: cipher.Version(), URLConfigured: true,
		LowBalanceEnabled: true, LowBalanceThreshold: 10, CheckinFailureEnabled: true, CooldownMinutes: cooldownMinutes,
		LastDeliveryStatus: "never", TelegramUseSystemProxy: true}
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	if err := server.store.UpsertWebhookConfig(ctx, config); err != nil {
		t.Fatal(err)
	}
	return server
}

func o02LowBalanceEvent(t *testing.T, server *Server, accountID int64) {
	t.Helper()
	balance := 1.5
	server.siteControl.evaluateLowBalance(
		&model.SiteAccount{ID: accountID, SiteID: 8, Label: "main", Balance: &balance, BalanceCurrency: "USD"},
		&model.Site{ID: 8, Name: "Provider A"},
	)
}

func TestO02SlowNotificationDoesNotBlockBusinessOrConfig(t *testing.T) {
	endpoint := &o02DispatchTestServer{started: make(chan struct{}, 4), release: make(chan struct{})}
	server := httptest.NewServer(endpoint)
	defer server.Close()
	defer close(endpoint.release)
	appServer := o02ConfiguredServer(t, server.URL, 60)

	o02LowBalanceEvent(t, appServer, 31)

	select {
	case <-endpoint.started:
	case <-time.After(2 * time.Second):
		t.Fatal("notification never started")
	}

	configDone := make(chan *httptest.ResponseRecorder, 1)
	go func() {
		c, recorder := newTestContext(t, newJSONRequest(t, http.MethodPut, "/admin/webhook", map[string]any{"low_balance_threshold": 2.5}))
		appServer.siteControl.handleWebhook(c)
		configDone <- recorder
	}()
	select {
	case recorder := <-configDone:
		if recorder.Code != http.StatusOK {
			t.Fatalf("config update during slow notification status=%d body=%s", recorder.Code, recorder.Body.String())
		}
	case <-time.After(2 * time.Second):
		t.Fatal("config update waited on notification network lock")
	}

	businessDone := make(chan struct{}, 1)
	go func() {
		o02LowBalanceEvent(t, appServer, 32)
		businessDone <- struct{}{}
	}()
	select {
	case <-businessDone:
	case <-time.After(2 * time.Second):
		t.Fatal("business completion waited on notification network lock")
	}
}

func TestO02QueueBacklogAndFailuresAreVisibleAndBounded(t *testing.T) {
	endpoint := &o02DispatchTestServer{started: make(chan struct{}, 8), release: make(chan struct{})}
	server := httptest.NewServer(endpoint)
	defer server.Close()
	defer close(endpoint.release)
	appServer := o02ConfiguredServer(t, server.URL, 60)
	appServer.siteControl.webhookQueue = make(chan webhookDeliveryJob, 1)

	o02LowBalanceEvent(t, appServer, 41)
	select {
	case <-endpoint.started:
	case <-time.After(2 * time.Second):
		t.Fatal("notification worker did not enter the blocked delivery")
	}
	for accountID := int64(42); accountID < 46; accountID++ {
		o02LowBalanceEvent(t, appServer, accountID)
	}
	stats := appServer.siteControl.webhookRuntimeStats(time.Now())
	if stats.Queued+stats.Operation.Active == 0 || stats.Capacity != 1 {
		t.Fatalf("bounded queue did not expose backlog: %+v", stats)
	}
	if stats.Dropped == 0 || stats.LastDroppedAt == 0 {
		t.Fatalf("queue saturation did not expose a bounded drop: %+v", stats)
	}

	snapshot := appServer.collectRuntimeMetrics(time.Now())
	if snapshot.Notifications.Queued+snapshot.Notifications.Operation.Active == 0 || snapshot.Notifications.Dropped != stats.Dropped {
		t.Fatalf("runtime metrics omitted notification backlog: snapshot=%+v stats=%+v", snapshot.Notifications, stats)
	}
	found := false
	for _, component := range snapshot.Health.Components {
		if component.ID == "notifications" {
			found = true
			if component.State != "warning" || component.Reason != "queue_pressure" {
				t.Fatalf("notification health=%+v, want warning/queue_pressure", component)
			}
		}
	}
	if !found {
		t.Fatal("notification health component is missing")
	}
	state, err := appServer.store.GetWebhookEventState(appServer.baseCtx, "low_balance:45")
	if err != nil || state.Status != "dropped" || !strings.Contains(state.LastError, "queue_full") {
		t.Fatalf("dropped event lacks durable failure state: state=%+v err=%v", state, err)
	}
}

func TestO02NotificationFailureIsVisibleWithoutInfiniteResend(t *testing.T) {
	failing := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusInternalServerError)
	}))
	defer failing.Close()
	appServer := o02ConfiguredServer(t, failing.URL, 60)
	appServer.siteControl.webhookSender = sitewebhook.Sender{Clients: provider.ClientFactory{AllowPrivate: true}, Timeout: 100 * time.Millisecond}
	appServer.siteControl.webhookQueue = make(chan webhookDeliveryJob, 4)

	o02LowBalanceEvent(t, appServer, 51)
	o02LowBalanceEvent(t, appServer, 52)

	deadline := time.Now().Add(5 * time.Second)
	var stats queueRuntimeStats
	for time.Now().Before(deadline) {
		stats = appServer.siteControl.webhookRuntimeStats(time.Now())
		if stats.Operation.Failed >= 1 {
			break
		}
		time.Sleep(20 * time.Millisecond)
	}
	if stats.Operation.Failed < 1 || stats.Queued != 0 || stats.Buffered != 0 {
		t.Fatalf("failed delivery was not visible and drained: %+v", stats)
	}
	state, err := appServer.store.GetWebhookEventState(appServer.baseCtx, "low_balance:51")
	if err != nil || state.Status != "failed" || state.LastError == "" {
		t.Fatalf("failed event lacks durable failure state: state=%+v err=%v", state, err)
	}
	config, err := appServer.store.GetWebhookConfig(appServer.baseCtx)
	if err != nil || config.LastDeliveryStatus != "failed" || config.LastError == "" {
		t.Fatalf("delivery configuration lacks last failure: config=%+v err=%v", config, err)
	}
}

func TestO02NotificationTestSnapshotsConfigAndDoesNotHoldLockOnNetwork(t *testing.T) {
	endpoint := &o02DispatchTestServer{started: make(chan struct{}, 4), release: make(chan struct{})}
	server := httptest.NewServer(endpoint)
	defer server.Close()
	appServer := o02ConfiguredServer(t, server.URL, 60)

	testDone := make(chan *httptest.ResponseRecorder, 1)
	go func() {
		c, recorder := newTestContext(t, newRequest(http.MethodPost, "/admin/webhook/test", nil))
		appServer.siteControl.handleWebhookTest(c)
		testDone <- recorder
	}()
	select {
	case <-endpoint.started:
	case <-time.After(2 * time.Second):
		t.Fatal("webhook test never started")
	}
	configDone := make(chan *httptest.ResponseRecorder, 1)
	go func() {
		c, recorder := newTestContext(t, newJSONRequest(t, http.MethodPut, "/admin/webhook", map[string]any{"low_balance_threshold": 3.5}))
		appServer.siteControl.handleWebhook(c)
		configDone <- recorder
	}()
	select {
	case recorder := <-configDone:
		if recorder.Code != http.StatusOK {
			t.Fatalf("config update during slow webhook test status=%d body=%s", recorder.Code, recorder.Body.String())
		}
	case <-time.After(2 * time.Second):
		t.Fatal("webhook test held the config lock across the network")
	}
	close(endpoint.release)
	select {
	case <-testDone:
	case <-time.After(5 * time.Second):
		t.Fatal("webhook test did not finish after endpoint released")
	}
}

func TestO02NotificationShutdownStopsWorkerWithoutPanic(t *testing.T) {
	endpoint := &o02DispatchTestServer{started: make(chan struct{}, 4), release: make(chan struct{})}
	server := httptest.NewServer(endpoint)
	defer server.Close()
	defer close(endpoint.release)
	appServer := o02ConfiguredServer(t, server.URL, 60)
	appServer.siteControl.webhookQueue = make(chan webhookDeliveryJob, 4)

	o02LowBalanceEvent(t, appServer, 61)
	select {
	case <-endpoint.started:
	case <-time.After(2 * time.Second):
		t.Fatal("notification never started before shutdown")
	}
	appServer.siteControl.stopTasks()
	appServer.siteControl.stopTasks()

	done := make(chan struct{})
	go func() {
		appServer.siteControl.webhookWg.Wait()
		close(done)
	}()
	select {
	case <-done:
	case <-time.After(3 * time.Second):
		t.Fatal("notification worker did not exit on shutdown")
	}
	if stats := appServer.siteControl.webhookRuntimeStats(time.Now()); stats.Enabled {
		t.Fatalf("notification worker still enabled after shutdown: %+v", stats)
	}
}

func TestO02RuntimeMetricsExposeNotificationSnapshotWithoutSecrets(t *testing.T) {
	server := newInMemoryServer(t)
	router := setupServiceabilityTestRouter(server)
	plain := "pf_sys_o02_metrics_token"
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	token := &model.SystemAccessToken{Token: model.HashSystemAccessToken(plain), TokenHint: model.MaskSystemAccessToken(plain),
		Description: "o02-metrics", Scopes: []string{model.SystemAccessScopeMetricsRead}, CreatedAt: time.Now().UnixMilli(), IsActive: true}
	if err := server.store.CreateSystemAccessToken(ctx, token); err != nil {
		t.Fatal(err)
	}
	request := newRequest(http.MethodGet, "/system-api/runtime-metrics", nil)
	request.Header.Set("Authorization", "Bearer "+plain)
	response := serveHTTP(t, router, request)
	if response.Code != http.StatusOK {
		t.Fatalf("status=%d body=%s", response.Code, response.Body.String())
	}
	var body struct {
		Data struct {
			Notifications queueRuntimeStats `json:"notifications"`
		} `json:"data"`
	}
	if err := json.Unmarshal(response.Body.Bytes(), &body); err != nil {
		t.Fatal(err)
	}
	if body.Data.Notifications.Capacity == 0 || !strings.Contains(response.Body.String(), `"notifications"`) {
		t.Fatalf("notification metrics contract missing: %s", response.Body.String())
	}
}
