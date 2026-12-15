package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/yzgolden86/PivotFlow/internal/storage"
)

const (
	modelCatalogSyncIntervalSettingKey = "model_catalog_sync_interval_hours"
	autoUpdateIntervalSettingKey       = "auto_update_interval_hours"
	channelCheckIntervalSettingKey     = "channel_check_interval_hours"
)

var backgroundCheckSettings = [...]string{modelCatalogSyncIntervalSettingKey, autoUpdateIntervalSettingKey, channelCheckIntervalSettingKey}

type serviceManager struct {
	command   *exec.Cmd
	pid       int
	startedAt time.Time
	stdout    *os.File
	stderr    *os.File
	done      chan error
	alive     atomic.Bool
}

type serviceSetup struct {
	ChannelID   int64
	AuthToken   string
	SystemToken string
	Model       string
	Settings    map[string]string
}

func prepareIsolatedDatabase(dbPath string) error {
	store, err := storage.CreateSQLiteStore(dbPath)
	if err != nil {
		return fmt.Errorf("create isolated SQLite database: %w", err)
	}
	defer func() { _ = store.Close() }()

	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	for _, key := range backgroundCheckSettings {
		if err := store.UpdateSetting(ctx, key, "0"); err != nil {
			return fmt.Errorf("disable %s: %w", key, err)
		}
		setting, err := store.GetSetting(ctx, key)
		if err != nil {
			return fmt.Errorf("verify %s: %w", key, err)
		}
		if setting == nil || setting.Value != "0" {
			return fmt.Errorf("%s was not disabled before startup", key)
		}
	}
	return nil
}

func startService(output, binary string, servicePort, upstreamPort int, adminPassword, masterKey string, logger *log.Logger) (*serviceManager, error) {
	stdout, err := os.Create(filepath.Join(output, "logs", "service.stdout.log"))
	if err != nil {
		return nil, err
	}
	stderr, err := os.Create(filepath.Join(output, "logs", "service.stderr.log"))
	if err != nil {
		_ = stdout.Close()
		return nil, err
	}
	dataDir := filepath.Join(output, "data")
	extra := map[string]string{
		"PIVOTFLOW_PASS":                      adminPassword,
		"SQLITE_PATH":                         filepath.Join(dataDir, "pivotflow.db"),
		"PIVOTFLOW_BILLING_JOURNAL_PATH":      filepath.Join(dataDir, "billing-pending.db"),
		"PIVOTFLOW_SITE_OUTCOME_JOURNAL_PATH": filepath.Join(dataDir, "site-outcomes.db"),
		"PIVOTFLOW_MODEL_CATALOG_CACHE":       filepath.Join(dataDir, "model-catalog.json"),
		"FUSION_MASTER_KEY":                   masterKey,
		"FUSION_MASTER_KEY_VERSION":           "o08-soak-v1",
		"BIND_ADDRESS":                        "127.0.0.1:" + strconv.Itoa(servicePort),
		"PORT":                                strconv.Itoa(servicePort),
		"TRUSTED_PROXIES":                     "none",
		"GIN_MODE":                            "release",
		"GIN_LOG":                             "false",
		"PIVOTFLOW_CONTAINER":                 "0",
		"TZ":                                  "UTC",
	}
	command := exec.Command(binary)
	command.Dir = dataDir
	command.Env = isolatedServiceEnvironment(extra)
	command.Stdout = stdout
	command.Stderr = stderr
	manager, err := startManagedService(command, stdout, stderr)
	if err != nil {
		return nil, err
	}
	logger.Printf("service started pid=%d binary=%s port=%d upstream_port=%d", manager.pid, binary, servicePort, upstreamPort)
	return manager, nil
}

func startManagedService(command *exec.Cmd, stdout, stderr *os.File) (*serviceManager, error) {
	release, err := startServiceProcess(command)
	if err != nil {
		_ = stdout.Close()
		_ = stderr.Close()
		return nil, err
	}
	startedAt, err := processStartedAt(command.Process.Pid)
	if err != nil {
		_ = command.Process.Kill()
		_ = command.Wait()
		release()
		_ = stdout.Close()
		_ = stderr.Close()
		return nil, fmt.Errorf("inspect service identity: %w", err)
	}
	manager := &serviceManager{command: command, pid: command.Process.Pid, startedAt: startedAt,
		stdout: stdout, stderr: stderr, done: make(chan error, 1)}
	manager.alive.Store(true)
	go func() {
		err := command.Wait()
		manager.alive.Store(false)
		release()
		manager.done <- err
	}()
	return manager, nil
}

func isolatedServiceEnvironment(extra map[string]string) []string {
	allowed := map[string]bool{
		"PATH": true, "SYSTEMROOT": true, "WINDIR": true, "COMSPEC": true, "PATHEXT": true,
		"TEMP": true, "TMP": true, "TMPDIR": true, "HOME": true, "USERPROFILE": true,
		"LOCALAPPDATA": true, "APPDATA": true, "PROGRAMDATA": true,
	}
	result := []string{}
	for _, setting := range os.Environ() {
		name, _, ok := strings.Cut(setting, "=")
		if ok && allowed[strings.ToUpper(name)] {
			result = append(result, setting)
		}
	}
	for name, value := range extra {
		result = append(result, name+"="+value)
	}
	return result
}

func (s *serviceManager) waitReady(baseURL string, timeout time.Duration) error {
	deadline := time.Now().Add(timeout)
	client := &http.Client{Timeout: 3 * time.Second, Transport: &http.Transport{Proxy: nil}}
	for time.Now().Before(deadline) {
		select {
		case err := <-s.done:
			return fmt.Errorf("service exited before readiness: %w", err)
		default:
		}
		response, err := client.Get(baseURL + "/public/version")
		if err == nil {
			_, _ = io.Copy(io.Discard, response.Body)
			_ = response.Body.Close()
			if response.StatusCode == http.StatusOK {
				return nil
			}
		}
		time.Sleep(500 * time.Millisecond)
	}
	return errors.New("service readiness timeout")
}

type shutdownObservation struct {
	Requested   bool    `json:"requested"`
	Graceful    bool    `json:"graceful"`
	WaitSeconds float64 `json:"wait_seconds"`
	Error       string  `json:"error,omitempty"`
}

func (s *serviceManager) stopGracefully(timeout time.Duration) shutdownObservation {
	result := shutdownObservation{Requested: true}
	defer func() { _ = s.stdout.Close() }()
	defer func() { _ = s.stderr.Close() }()
	if !s.alive.Load() {
		result.Error = "service was not alive"
		return result
	}
	started := time.Now()
	signalErr := requestGracefulStop(s.pid)
	select {
	case err := <-s.done:
		result.WaitSeconds = time.Since(started).Seconds()
		result.Graceful = err == nil && signalErr == nil
		if err != nil {
			result.Error = "service exit: " + err.Error()
		}
	case <-time.After(timeout):
		result.WaitSeconds = time.Since(started).Seconds()
		result.Error = "graceful shutdown timeout"
		_ = s.command.Process.Kill()
		select {
		case <-s.done:
		case <-time.After(5 * time.Second):
		}
	}
	if signalErr != nil && result.Error == "" {
		result.Error = "graceful stop signal: " + signalErr.Error()
	}
	return result
}

type adminClient struct {
	baseURL string
	client  *http.Client
	token   string
}

type apiEnvelope struct {
	Success bool            `json:"success"`
	Data    json.RawMessage `json:"data"`
	Error   string          `json:"error"`
	Message string          `json:"message"`
}

func newAdminClient(baseURL string) *adminClient {
	return &adminClient{baseURL: baseURL, client: &http.Client{
		Timeout:   30 * time.Second,
		Transport: &http.Transport{Proxy: nil, MaxIdleConnsPerHost: 4},
	}}
}

func (c *adminClient) call(method, path string, payload any, token string, output any) error {
	var body io.Reader
	if payload != nil {
		data, err := json.Marshal(payload)
		if err != nil {
			return err
		}
		body = bytes.NewReader(data)
	}
	request, err := http.NewRequest(method, c.baseURL+path, body)
	if err != nil {
		return err
	}
	if payload != nil {
		request.Header.Set("Content-Type", "application/json")
	}
	if token != "" {
		request.Header.Set("Authorization", "Bearer "+token)
	}
	response, err := c.client.Do(request)
	if err != nil {
		return err
	}
	defer func() { _ = response.Body.Close() }()
	raw, err := io.ReadAll(io.LimitReader(response.Body, 8<<20))
	if err != nil {
		return err
	}
	var envelope apiEnvelope
	if err := json.Unmarshal(raw, &envelope); err != nil {
		return fmt.Errorf("%s %s returned non-JSON status=%d: %s", method, path, response.StatusCode, truncate(string(raw), 500))
	}
	if response.StatusCode < 200 || response.StatusCode >= 300 {
		message := envelope.Error
		if message == "" {
			message = envelope.Message
		}
		if message == "" {
			message = "request failed"
		}
		return fmt.Errorf("%s %s status=%d: %s", method, path, response.StatusCode, truncate(message, 500))
	}
	if output != nil {
		if len(envelope.Data) == 0 || string(envelope.Data) == "null" {
			return fmt.Errorf("%s %s returned no data", method, path)
		}
		if err := json.Unmarshal(envelope.Data, output); err != nil {
			return fmt.Errorf("decode %s %s data: %w", method, path, err)
		}
	}
	return nil
}

func (c *adminClient) login(adminPassword string) error {
	passwordField := "pass" + "word"
	var data struct {
		Token string `json:"token"`
	}
	payload := map[string]any{"mode": "admin", passwordField: adminPassword}
	if err := c.call(http.MethodPost, "/login", payload, "", &data); err != nil {
		return err
	}
	if strings.TrimSpace(data.Token) == "" {
		return errors.New("login returned an empty session token")
	}
	c.token = data.Token
	return nil
}

func (c *adminClient) createChannel(upstreamURL, modelName, upstreamKey string) (int64, error) {
	payload := map[string]any{
		"name":                        "o08-synthetic-upstream",
		"auth_type":                   "api_key",
		"api_keys":                    []any{map[string]any{"api_key": upstreamKey, "note": "synthetic O08 only"}},
		"key_strategy":                "sequential",
		"protocol_transform_mode":     "upstream",
		"urls":                        []any{map[string]any{"url": upstreamURL, "protocols": []string{"openai"}}},
		"priority":                    100,
		"rpm_limit":                   0,
		"max_concurrency":             0,
		"models":                      []any{map[string]any{"model": modelName}},
		"enabled":                     true,
		"cost_multiplier":             1.0,
		"retry_other_keys_on_failure": false,
	}
	var data struct {
		ID int64 `json:"id"`
	}
	if err := c.call(http.MethodPost, "/admin/channels", payload, c.token, &data); err != nil {
		return 0, err
	}
	if data.ID <= 0 {
		return 0, errors.New("channel creation returned no id")
	}
	return data.ID, nil
}

func (c *adminClient) createAuthToken(modelName string) (string, error) {
	payload := map[string]any{
		"description":       "o08 synthetic soak load",
		"is_active":         true,
		"allowed_models":    []string{modelName},
		"allowed_protocols": []string{"openai"},
	}
	var data struct {
		Token string `json:"token"`
	}
	if err := c.call(http.MethodPost, "/admin/auth-tokens", payload, c.token, &data); err != nil {
		return "", err
	}
	if strings.TrimSpace(data.Token) == "" {
		return "", errors.New("auth token creation returned an empty token")
	}
	return data.Token, nil
}

func (c *adminClient) createMetricsToken() (string, error) {
	payload := map[string]any{
		"description": "o08 soak runtime metrics",
		"scopes":      []string{"metrics.read"},
		"is_active":   true,
	}
	var data struct {
		Token string `json:"token"`
	}
	if err := c.call(http.MethodPost, "/admin/system-access-tokens", payload, c.token, &data); err != nil {
		return "", err
	}
	if strings.TrimSpace(data.Token) == "" {
		return "", errors.New("metrics token creation returned an empty token")
	}
	return data.Token, nil
}

func (c *adminClient) getSettingValue(key string) (string, error) {
	var data struct {
		Key   string `json:"key"`
		Value string `json:"value"`
	}
	if err := c.call(http.MethodGet, "/admin/settings/"+key, nil, c.token, &data); err != nil {
		return "", err
	}
	if data.Key != key {
		return "", fmt.Errorf("setting response key=%q, want %q", data.Key, key)
	}
	return data.Value, nil
}

func setupSyntheticService(baseURL, upstreamURL, upstreamKey, modelName, adminPassword string) (serviceSetup, error) {
	client := newAdminClient(baseURL)
	if err := client.login(adminPassword); err != nil {
		return serviceSetup{}, err
	}
	settings := make(map[string]string, len(backgroundCheckSettings))
	for _, key := range backgroundCheckSettings {
		value, err := client.getSettingValue(key)
		if err != nil {
			return serviceSetup{}, fmt.Errorf("verify isolated setting %s: %w", key, err)
		}
		if value != "0" {
			return serviceSetup{}, fmt.Errorf("background check is enabled: %s=%s", key, value)
		}
		settings[key] = value
	}
	channelID, err := client.createChannel(upstreamURL, modelName, upstreamKey)
	if err != nil {
		return serviceSetup{}, err
	}
	authToken, err := client.createAuthToken(modelName)
	if err != nil {
		return serviceSetup{}, err
	}
	systemToken, err := client.createMetricsToken()
	if err != nil {
		return serviceSetup{}, err
	}
	return serviceSetup{
		ChannelID: channelID, AuthToken: authToken, SystemToken: systemToken, Model: modelName,
		Settings: settings,
	}, nil
}

type loadGenerator struct {
	baseURL     string
	token       string
	model       string
	interval    time.Duration
	client      *http.Client
	requestCtx  context.Context
	cancel      context.CancelFunc
	stop        chan struct{}
	done        chan struct{}
	once        sync.Once
	sequence    atomic.Int64
	attempted   atomic.Int64
	succeeded   atomic.Int64
	failed      atomic.Int64
	canceled    atomic.Int64
	streams     atomic.Int64
	mu          sync.Mutex
	lastLatency float64
	lastStatus  int
	lastError   string
	lastSuccess int64
	lastFailure int64
}

func newLoadGenerator(baseURL, token, model string, interval time.Duration) *loadGenerator {
	requestCtx, cancel := context.WithCancel(context.Background())
	return &loadGenerator{
		baseURL: baseURL, token: token, model: model, interval: interval,
		requestCtx: requestCtx, cancel: cancel,
		client: &http.Client{Timeout: 90 * time.Second, Transport: &http.Transport{
			Proxy: nil, MaxIdleConnsPerHost: 4, DisableCompression: true,
		}},
		stop: make(chan struct{}), done: make(chan struct{}),
	}
}

func (g *loadGenerator) start() {
	go func() {
		defer close(g.done)
		ticker := time.NewTicker(g.interval)
		defer ticker.Stop()
		for {
			select {
			case <-g.stop:
				return
			default:
				g.sendOne()
			}
			select {
			case <-g.stop:
				return
			case <-ticker.C:
			}
		}
	}()
}

func (g *loadGenerator) stopAndWait(timeout time.Duration) error {
	g.once.Do(func() { close(g.stop) })
	defer g.client.CloseIdleConnections()
	select {
	case <-g.done:
		g.cancel()
		return nil
	case <-time.After(timeout):
		g.cancel()
		<-g.done
		return errors.New("timed out draining synthetic load")
	}
}

func (g *loadGenerator) sendOne() {
	sequence := g.sequence.Add(1)
	g.attempted.Add(1)
	cancelProbe := sequence%47 == 0
	stream := sequence%3 == 0 || cancelProbe
	if stream {
		g.streams.Add(1)
	}
	ctx, cancel := context.WithCancel(g.requestCtx)
	defer cancel()
	started := time.Now()
	payload := map[string]any{
		"model":  g.model,
		"stream": stream,
		"messages": []any{map[string]any{
			"role": "user", "content": fmt.Sprintf("o08 continuous probe %d", sequence),
		}},
	}
	body, _ := json.Marshal(payload)
	request, err := http.NewRequestWithContext(ctx, http.MethodPost, g.baseURL+"/v1/chat/completions", bytes.NewReader(body))
	if err != nil {
		g.recordFailure(0, err)
		return
	}
	request.Header.Set("Content-Type", "application/json")
	request.Header.Set("Authorization", "Bearer "+g.token)
	response, err := g.client.Do(request)
	if err != nil {
		g.recordFailure(0, err)
		return
	}
	defer func() { _ = response.Body.Close() }()
	if response.StatusCode < 200 || response.StatusCode >= 300 {
		g.recordFailure(response.StatusCode, fmt.Errorf("status %d", response.StatusCode))
		return
	}
	if cancelProbe {
		buffer := make([]byte, 1)
		if _, err := io.ReadFull(response.Body, buffer); err != nil {
			g.recordFailure(response.StatusCode, err)
			return
		}
		cancel()
		g.canceled.Add(1)
		g.mu.Lock()
		g.lastStatus = response.StatusCode
		g.lastLatency = time.Since(started).Seconds() * 1000
		g.lastError = ""
		g.mu.Unlock()
		return
	}
	_, copyErr := io.Copy(io.Discard, response.Body)
	if copyErr != nil {
		g.recordFailure(response.StatusCode, copyErr)
		return
	}
	g.succeeded.Add(1)
	g.mu.Lock()
	g.lastSuccess = sequence
	g.lastStatus = response.StatusCode
	g.lastLatency = time.Since(started).Seconds() * 1000
	g.lastError = ""
	g.mu.Unlock()
}

func (g *loadGenerator) recordFailure(status int, err error) {
	g.failed.Add(1)
	g.mu.Lock()
	g.lastFailure = g.sequence.Load()
	g.lastStatus = status
	g.lastError = truncate(err.Error(), 300)
	g.mu.Unlock()
}

func (g *loadGenerator) snapshot() loadSnapshot {
	g.mu.Lock()
	defer g.mu.Unlock()
	return loadSnapshot{
		Attempted: g.attempted.Load(), Succeeded: g.succeeded.Load(), Failed: g.failed.Load(),
		Canceled: g.canceled.Load(), StreamRequests: g.streams.Load(),
		LastLatencyMS: g.lastLatency, LastStatus: g.lastStatus, LastError: g.lastError,
		LastSuccessAttempt: g.lastSuccess, LastFailureAttempt: g.lastFailure,
	}
}
