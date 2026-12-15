package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"sync/atomic"
	"time"

	"github.com/yzgolden86/PivotFlow/internal/storage"
)

const (
	modelCatalogSyncSettingKey = "model_catalog_sync_interval_hours"
	channelCheckSettingKey     = "channel_check_interval_hours"
	autoUpdateSettingKey       = "auto_update_interval_hours"
)

type serviceManager struct {
	command   *exec.Cmd
	pid       int
	startedAt time.Time
	stdout    *os.File
	stderr    *os.File
	done      chan error
	alive     atomic.Bool
}

func prepareIsolatedDatabase(dbPath string) error {
	store, err := storage.CreateSQLiteStore(dbPath)
	if err != nil {
		return fmt.Errorf("create isolated SQLite database: %w", err)
	}
	defer func() { _ = store.Close() }()

	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	for _, setting := range []struct {
		key   string
		value string
	}{
		{modelCatalogSyncSettingKey, "0"},
		{channelCheckSettingKey, "0"},
		{autoUpdateSettingKey, "0"},
	} {
		if err := store.UpdateSetting(ctx, setting.key, setting.value); err != nil {
			return fmt.Errorf("disable %s: %w", setting.key, err)
		}
		value, err := store.GetSetting(ctx, setting.key)
		if err != nil {
			return fmt.Errorf("verify %s: %w", setting.key, err)
		}
		if value == nil || value.Value != setting.value {
			return fmt.Errorf("%s was not persisted as %s", setting.key, setting.value)
		}
	}
	return nil
}

func startService(root, output, binary string, servicePort int, adminPassword, masterKey string) (*serviceManager, error) {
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
		"FUSION_MASTER_KEY_VERSION":           "1",
		"BIND_ADDRESS":                        "127.0.0.1:" + strconv.Itoa(servicePort),
		"PORT":                                strconv.Itoa(servicePort),
		"TRUSTED_PROXIES":                     "none",
		"GIN_MODE":                            "release",
		"GIN_LOG":                             "false",
		"PIVOTFLOW_CONTAINER":                 "1",
		"TZ":                                  "UTC",
	}
	command := exec.Command(binary)
	command.Dir = root
	command.Env = isolatedServiceEnvironment(extra)
	command.Stdout = stdout
	command.Stderr = stderr
	startedAt := time.Now().UTC()
	if err := command.Start(); err != nil {
		_ = stdout.Close()
		_ = stderr.Close()
		return nil, err
	}
	manager := &serviceManager{
		command: command, pid: command.Process.Pid, startedAt: startedAt,
		stdout: stdout, stderr: stderr, done: make(chan error, 1),
	}
	manager.alive.Store(true)
	go func() {
		err := command.Wait()
		manager.alive.Store(false)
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
	result := make([]string, 0, len(extra)+16)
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

func (s *serviceManager) stop() error {
	if s == nil {
		return nil
	}
	if s.alive.Load() {
		_ = killProcessTree(s.pid)
		select {
		case <-s.done:
		case <-time.After(10 * time.Second):
		}
	}
	_ = s.stdout.Close()
	_ = s.stderr.Close()
	return nil
}

func killProcessTree(pid int) error {
	if pid <= 0 {
		return nil
	}
	command := exec.Command("taskkill", "/T", "/F", "/PID", strconv.Itoa(pid))
	command.Stdout = io.Discard
	command.Stderr = io.Discard
	err := command.Run()
	if err != nil {
		if process, findErr := os.FindProcess(pid); findErr == nil {
			_ = process.Kill()
		}
	}
	return err
}

type apiEnvelope struct {
	Success bool            `json:"success"`
	Data    json.RawMessage `json:"data"`
	Error   string          `json:"error"`
	Message string          `json:"message"`
}

type adminClient struct {
	baseURL string
	client  *http.Client
	token   string
}

func newAdminClient(baseURL string) *adminClient {
	return &adminClient{baseURL: baseURL, client: &http.Client{
		Timeout: 30 * time.Second,
		Transport: &http.Transport{
			Proxy: nil, MaxIdleConnsPerHost: 4,
		},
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
	if err := c.call(http.MethodPost, "/login", map[string]any{"mode": "admin", passwordField: adminPassword}, "", &data); err != nil {
		return err
	}
	if strings.TrimSpace(data.Token) == "" {
		return errors.New("login returned an empty session token")
	}
	c.token = data.Token
	return nil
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

func (c *adminClient) createChannel(name, upstreamURL, upstreamKey string, protocols []string, transformMode string, models []string) (int64, error) {
	return c.createChannelWithTransport(name, upstreamURL, upstreamKey, protocols, transformMode, models, false)
}

func (c *adminClient) createChannelWithTransport(name, upstreamURL, upstreamKey string, protocols []string, transformMode string, models []string, websockets bool) (int64, error) {
	modelEntries := make([]any, 0, len(models))
	for _, modelName := range models {
		modelEntries = append(modelEntries, map[string]any{"model": modelName})
	}
	payload := map[string]any{
		"name":                        name,
		"auth_type":                   "api_key",
		"api_keys":                    []any{map[string]any{"api_key": upstreamKey, "note": "local synthetic only"}},
		"key_strategy":                "sequential",
		"protocol_transform_mode":     transformMode,
		"websockets":                  websockets,
		"urls":                        []any{map[string]any{"url": upstreamURL, "protocols": protocols}},
		"priority":                    100,
		"rpm_limit":                   0,
		"max_concurrency":             1,
		"models":                      modelEntries,
		"enabled":                     true,
		"cost_multiplier":             1.0,
		"retry_other_keys_on_failure": false,
		"scheduled_check_enabled":     false,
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

func (c *adminClient) createToken(description string, models, protocols []string, channelIDs []int64) (string, error) {
	payload := map[string]any{
		"description":              description,
		"is_active":                true,
		"allowed_models":           models,
		"allowed_protocols":        protocols,
		"allowed_channel_ids":      channelIDs,
		"channel_restriction_mode": "allow",
		"max_concurrency":          2,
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

func truncate(value string, limit int) string {
	if len(value) <= limit {
		return value
	}
	return value[:limit] + "..."
}
