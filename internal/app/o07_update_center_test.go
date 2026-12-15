package app

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"
	"time"

	"github.com/yzgolden86/PivotFlow/internal/version"
)

func TestO07PublicVersionExposesConservativeReleaseIdentity(t *testing.T) {
	origVersion := version.Version
	t.Cleanup(func() { version.Version = origVersion })
	version.Version = "main"

	server := &Server{configService: newStubConfigService(map[string]string{"auto_update_channel": "stable"})}
	c, w := newTestContext(t, newRequest(http.MethodGet, "/public/version", nil))
	server.HandlePublicVersion(c)
	if w.Code != http.StatusOK {
		t.Fatalf("status=%d, body=%s", w.Code, w.Body.String())
	}

	var resp struct {
		Data struct {
			Version      string                   `json:"version"`
			ReleaseClass version.ReleaseClass     `json:"release_class"`
			Artifact     version.ArtifactIdentity `json:"artifact"`
			Readiness    struct {
				Ready   bool     `json:"ready"`
				Reasons []string `json:"reasons"`
			} `json:"upgrade_readiness"`
		} `json:"data"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &resp); err != nil {
		t.Fatalf("unmarshal response: %v", err)
	}
	if resp.Data.Version != "main" || resp.Data.ReleaseClass.Stable || resp.Data.ReleaseClass.Kind != "unclassified" {
		t.Fatalf("release identity = %+v", resp.Data)
	}
	if resp.Data.Artifact.Verified || resp.Data.Artifact.SignatureVerified || resp.Data.Artifact.SignerIdentity != "" {
		t.Fatalf("artifact claims verification without evidence: %+v", resp.Data.Artifact)
	}
	if resp.Data.Readiness.Ready || len(resp.Data.Readiness.Reasons) == 0 {
		t.Fatalf("readiness must remain blocked without upgrade evidence: %+v", resp.Data.Readiness)
	}
}

func TestO07PublicAndAdminShareTargetIdentityAndFailure(t *testing.T) {
	original := version.Version
	version.Version = "v1.0.0"
	t.Cleanup(func() { version.Version = original })
	var failing atomic.Bool
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if failing.Load() {
			http.Error(w, "offline", http.StatusServiceUnavailable)
			return
		}
		_, _ = w.Write([]byte(`[{"tag_name":"v1.2.0-rc.1","html_url":"https://example.test/releases/tag/v1.2.0-rc.1","draft":false,"prerelease":true,"published_at":"2026-12-11T00:00:00Z"}]`))
	}))
	defer upstream.Close()
	manager, err := version.NewUpdateManager(version.UpdateManagerOptions{
		Interval: time.Hour, Channel: version.ReleaseChannelPreview, Client: upstream.Client(),
		ReleaseSources: []version.ReleaseSource{{Name: "test", ReleasesURL: upstream.URL}},
	})
	if err != nil {
		t.Fatal(err)
	}
	server := &Server{updateManager: manager, configService: newStubConfigService(map[string]string{"auto_update_channel": "stable"})}
	readPayload := func(admin bool) map[string]any {
		t.Helper()
		c, response := newTestContext(t, newRequest(http.MethodGet, "/public/version", nil))
		if admin {
			server.HandleCheckForUpdates(c)
		} else {
			server.HandlePublicVersion(c)
		}
		var body struct {
			Data map[string]any `json:"data"`
		}
		if err := json.Unmarshal(response.Body.Bytes(), &body); err != nil {
			t.Fatal(err)
		}
		return body.Data
	}
	admin := readPayload(true)
	public := readPayload(false)
	for _, payload := range []map[string]any{admin, public} {
		class := payload["release_class"].(map[string]any)
		if class["kind"] != "pre_release" || class["channel"] != "preview" || payload["latest_version"] != "v1.2.0-rc.1" {
			t.Errorf("target identity must agree across endpoints: %+v", payload)
		}
	}
	successTimestamp := manager.State().LastCheck
	failing.Store(true)
	if err := manager.CheckNow(context.Background()); err == nil {
		t.Fatal("expected upstream failure")
	}
	for _, payload := range []map[string]any{readPayload(false), readPayload(true)} {
		if payload["error"] == nil || payload["error"] == "" || payload["last_error"] == nil || payload["last_error"] == "" {
			t.Errorf("failed snapshot must expose error publicly and to admin: %+v", payload)
		}
		if payload["has_update"] != false || payload["latest_version"] != "v1.2.0-rc.1" {
			t.Errorf("failed snapshot must preserve known target without claiming a fresh update: %+v", payload)
		}
	}
	if !manager.State().LastCheck.Equal(successTimestamp) {
		t.Error("failed checks overwrote successful timestamp")
	}
}

func TestO07CheckForUpdatesReportsUnknownUpgradeChecksWithoutDownloading(t *testing.T) {
	origVersion := version.Version
	t.Cleanup(func() { version.Version = origVersion })
	version.Version = "v1.0.0"

	assetRequests := make(chan struct{}, 1)
	releaseServer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/releases/latest":
			http.Redirect(w, r, "/releases/tag/v1.1.0-beta.1", http.StatusFound)
		case "/releases/tag/v1.1.0-beta.1":
			_, _ = w.Write([]byte("<html></html>"))
		case "/releases/download/v1.1.0-beta.1/checksums.txt",
			"/releases/download/v1.1.0-beta.1/pivotflow-linux-amd64":
			assetRequests <- struct{}{}
			http.Error(w, "check-only endpoint must not download artifacts", http.StatusBadRequest)
		default:
			http.NotFound(w, r)
		}
	}))
	t.Cleanup(releaseServer.Close)

	manager, err := version.NewUpdateManager(version.UpdateManagerOptions{
		Interval:     time.Hour,
		Channel:      version.ReleaseChannelStable,
		ApplyUpdates: false,
		Client:       releaseServer.Client(),
		ReleaseSources: []version.ReleaseSource{{
			Name:            "test",
			LatestURL:       releaseServer.URL + "/releases/latest",
			ReleasesURL:     releaseServer.URL + "/releases",
			DownloadBaseURL: releaseServer.URL + "/releases/download",
		}},
	})
	if err != nil {
		t.Fatalf("NewUpdateManager: %v", err)
	}

	server := &Server{
		configService: newStubConfigService(map[string]string{"auto_update_channel": "stable"}),
		updateManager: manager,
	}
	c, w := newTestContext(t, newRequest(http.MethodPost, "/admin/version/check", nil))
	server.HandleCheckForUpdates(c)
	if w.Code != http.StatusOK {
		t.Fatalf("status=%d, body=%s", w.Code, w.Body.String())
	}
	select {
	case <-assetRequests:
		t.Fatal("check-only endpoint requested release artifact or checksum")
	default:
	}

	var resp struct {
		Data struct {
			Version       string                   `json:"version"`
			LatestVersion string                   `json:"latest_version"`
			ReleaseClass  version.ReleaseClass     `json:"release_class"`
			Artifact      version.ArtifactIdentity `json:"artifact"`
			Readiness     struct {
				Ready   bool     `json:"ready"`
				Reasons []string `json:"reasons"`
			} `json:"upgrade_readiness"`
			Message string `json:"message"`
		} `json:"data"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &resp); err != nil {
		t.Fatalf("unmarshal response: %v", err)
	}
	if resp.Data.LatestVersion != "" || !resp.Data.ReleaseClass.Stable || resp.Data.ReleaseClass.Kind != "stable" || resp.Data.Message != "上游版本检查失败" {
		t.Fatalf("release classification = %+v", resp.Data)
	}
	if resp.Data.Artifact.Verified || resp.Data.Artifact.SignatureVerified || resp.Data.Artifact.SignerIdentity != "" {
		t.Fatalf("artifact claims verification without evidence: %+v", resp.Data.Artifact)
	}
	if resp.Data.Readiness.Ready || len(resp.Data.Readiness.Reasons) == 0 {
		t.Fatalf("readiness must remain unknown/blocked: %+v", resp.Data.Readiness)
	}
	if resp.Data.Message == "" {
		t.Fatal("response must explain check-only result")
	}
}

func TestO07CheckForUpdatesKeepsPreviewClassificationDistinct(t *testing.T) {
	origVersion := version.Version
	t.Cleanup(func() { version.Version = origVersion })
	version.Version = "v1.0.0"

	releaseServer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`[{"tag_name":"v1.2.0-rc.1","html_url":"https://example.test/releases/tag/v1.2.0-rc.1","draft":false,"prerelease":true,"published_at":"2026-12-11T00:00:00Z"}]`))
	}))
	t.Cleanup(releaseServer.Close)

	manager, err := version.NewUpdateManager(version.UpdateManagerOptions{
		Interval:     time.Hour,
		Channel:      version.ReleaseChannelPreview,
		ApplyUpdates: false,
		Client:       releaseServer.Client(),
		ReleaseSources: []version.ReleaseSource{{
			Name:            "test",
			LatestURL:       releaseServer.URL + "/releases/latest",
			ReleasesURL:     releaseServer.URL + "/releases",
			DownloadBaseURL: releaseServer.URL + "/releases/download",
		}},
	})
	if err != nil {
		t.Fatalf("NewUpdateManager: %v", err)
	}

	server := &Server{
		configService: newStubConfigService(map[string]string{"auto_update_channel": "preview"}),
		updateManager: manager,
	}
	c, w := newTestContext(t, newRequest(http.MethodPost, "/admin/version/check", nil))
	server.HandleCheckForUpdates(c)

	var resp struct {
		Data struct {
			ReleaseClass version.ReleaseClass `json:"release_class"`
		} `json:"data"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &resp); err != nil {
		t.Fatalf("unmarshal response: %v", err)
	}
	if resp.Data.ReleaseClass.Stable || resp.Data.ReleaseClass.Kind != "pre_release" {
		t.Fatalf("preview classification = %+v", resp.Data.ReleaseClass)
	}
}
