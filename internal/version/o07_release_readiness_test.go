package version

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

func TestO07ReleaseChannelClassification(t *testing.T) {
	for _, tc := range []struct {
		tag     string
		channel ReleaseChannel
		stable  bool
	}{
		{tag: "v1.2.3", channel: ReleaseChannelStable, stable: true},
		{tag: "v1.2.3", channel: ReleaseChannelPreview, stable: true},
		{tag: "v1.3.0-beta.1", channel: ReleaseChannelPreview, stable: false},
		{tag: "v1.3.0-rc.1", channel: ReleaseChannelPreview, stable: false},
		{tag: "main", channel: ReleaseChannelPreview, stable: false},
		{tag: "v1.3.0-beta.1", channel: ReleaseChannelStable, stable: false},
	} {
		class := classifyRelease(tc.tag, tc.channel)
		if class.Stable != tc.stable || class.Channel != tc.channel {
			t.Fatalf("classifyRelease(%q,%s)=%+v, want stable=%v channel=%s", tc.tag, tc.channel, class, tc.stable, tc.channel)
		}
		if tc.stable && class.Kind != "stable" {
			t.Fatalf("stable release kind=%q", class.Kind)
		}
		if !tc.stable && class.Kind == "stable" {
			t.Fatalf("prerelease classified stable: %+v", class)
		}
	}
}

func TestO07StableDiscoveryRejectsNonStableRedirects(t *testing.T) {
	for _, tag := range []string{"v1.2.0-beta.1", "v1.2.0-rc.1", "main", "v01.2.3"} {
		t.Run(tag, func(t *testing.T) {
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.URL.Path == "/latest" {
					http.Redirect(w, r, "/releases/tag/"+tag, http.StatusFound)
					return
				}
				_, _ = fmt.Fprint(w, "release")
			}))
			defer server.Close()
			for _, follow := range []bool{true, false} {
				client := server.Client()
				if !follow {
					client.CheckRedirect = func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }
				}
				_, err := resolveLatestRelease(context.Background(), client, []ReleaseSource{{Name: "test", LatestURL: server.URL + "/latest"}}, ReleaseChannelStable)
				if err == nil {
					t.Errorf("stable discovery accepted %q (follow=%v)", tag, follow)
				}
			}
		})
	}
}

func o07ReadyFixture() UpgradeReadiness {
	return UpgradeReadiness{
		CurrentVersion: "v1.0.0", TargetVersion: "v1.1.0", Channel: ReleaseChannelStable,
		ReleaseClass:     ReleaseClass{Channel: ReleaseChannelStable, Kind: "stable", Stable: true},
		Artifact:         ArtifactIdentity{Name: "pivotflow-linux-amd64", SHA256: strings.Repeat("a", 64), Verified: true, SourceName: "test"},
		SchemaCompatible: true, BackupGeneration: "backup-1", BackupReadOnly: true,
		GOOS: "linux", GOARCH: "amd64",
	}
}

func o07ReadinessEvidence(channel ReleaseChannel, binaries map[string][]byte) func(context.Context, string) (UpgradeReadiness, error) {
	return func(_ context.Context, target string) (UpgradeReadiness, error) {
		ready := o07ReadyFixture()
		ready.CurrentVersion = Version
		ready.TargetVersion = target
		ready.Channel = channel
		ready.ReleaseClass.Channel = channel
		if strings.Contains(target, "-beta.") {
			ready.ReleaseClass.Kind, ready.ReleaseClass.Stable = "pre_release", false
		}
		sum := sha256.Sum256(binaries[target])
		ready.Artifact.SHA256 = hex.EncodeToString(sum[:])
		return ready, nil
	}
}

func TestO07ReadinessRejectsForgedReleaseClass(t *testing.T) {
	for _, target := range []string{"v1.2.0-beta.1", "v1.2.0-rc.1", "main", "v01.2.3"} {
		t.Run(target, func(t *testing.T) {
			ready := o07ReadyFixture()
			ready.TargetVersion = target
			if err := ready.Validate(); err == nil {
				t.Fatalf("forged stable classification accepted target %q", target)
			}
		})
	}
	ready := o07ReadyFixture()
	ready.Channel = "nightly"
	ready.ReleaseClass.Channel = "nightly"
	if err := ready.Validate(); err == nil {
		t.Fatal("unknown channel accepted")
	}
}

func TestO07ArtifactRejectsMalformedIdentity(t *testing.T) {
	for _, checksum := range []string{"abc123", strings.Repeat("g", 64), strings.Repeat("a", 63), strings.Repeat("a", 65)} {
		t.Run(checksum, func(t *testing.T) {
			identity := o07ReadyFixture().Artifact
			identity.SHA256 = checksum
			if err := identity.Validate(); err == nil {
				t.Fatal("malformed SHA256 accepted")
			}
		})
	}
	for _, name := range []string{"other-linux-amd64", "pivotflow-windows-amd64", "../pivotflow-linux-amd64", "pivotflow-linux-amd64.exe"} {
		t.Run(name, func(t *testing.T) {
			identity := o07ReadyFixture().Artifact
			identity.Name = name
			if err := identity.Validate(); err == nil {
				t.Fatalf("unexpected artifact name accepted: %s", name)
			}
		})
	}
}

func TestO07ReadinessBindsArtifactToExpectedPlatform(t *testing.T) {
	ready := o07ReadyFixture()
	ready.GOARCH = "arm64"
	if err := ready.Validate(); err == nil {
		t.Fatal("amd64 artifact accepted for arm64 target")
	}
	ready.Artifact.Name = "pivotflow-linux-arm64"
	if err := ready.Validate(); err != nil {
		t.Fatalf("matching arm64 artifact blocked: %v", err)
	}
}

func TestO07ApplyUpdatesRequiresReadiness(t *testing.T) {
	original := Version
	Version = "v1.0.0"
	t.Cleanup(func() { Version = original })
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/latest":
			http.Redirect(w, r, "/releases/tag/v1.1.0", http.StatusFound)
		case "/releases/tag/v1.1.0":
			_, _ = fmt.Fprint(w, "release")
		case "/download/v1.1.0/checksums.txt":
			_, _ = fmt.Fprint(w, "11507a0e2f5e69d5dfa40a62a1bd7b6ee57e6bcd85c67c9b8431b36fff21c437  pivotflow-linux-amd64\n")
		case "/download/v1.1.0/pivotflow-linux-amd64":
			_, _ = fmt.Fprint(w, "new")
		default:
			http.NotFound(w, r)
		}
	}))
	defer server.Close()
	executable := filepath.Join(t.TempDir(), "pivotflow")
	if err := os.WriteFile(executable, []byte("old"), 0o755); err != nil {
		t.Fatal(err)
	}
	manager, err := NewUpdateManager(UpdateManagerOptions{
		Interval: time.Hour, ApplyUpdates: true, GOOS: "linux", GOARCH: "amd64", ExecutablePath: executable,
		ReleaseSources: []ReleaseSource{{Name: "test", LatestURL: server.URL + "/latest", DownloadBaseURL: server.URL + "/download"}},
		Client:         server.Client(), ActiveRequests: func() int { return 1 }, Restart: func() { t.Error("blocked update restarted") },
	})
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	defer func() { cancel(); manager.wg.Wait() }()
	for _, tc := range []struct {
		name   string
		mutate func(*UpgradeReadiness)
	}{
		{name: "missing evidence"},
		{name: "schema incompatible", mutate: func(ready *UpgradeReadiness) { ready.SchemaCompatible = false }},
		{name: "wrong version", mutate: func(ready *UpgradeReadiness) { ready.TargetVersion = "v1.2.0" }},
		{name: "wrong current version", mutate: func(ready *UpgradeReadiness) { ready.CurrentVersion = "v0.9.0" }},
		{name: "wrong checksum", mutate: func(ready *UpgradeReadiness) { ready.Artifact.SHA256 = strings.Repeat("b", 64) }},
		{name: "wrong platform", mutate: func(ready *UpgradeReadiness) { ready.GOARCH = "arm64"; ready.Artifact.Name = "pivotflow-linux-arm64" }},
		{name: "unknown platform", mutate: func(ready *UpgradeReadiness) { ready.GOOS = "windows" }},
		{name: "wrong channel", mutate: func(ready *UpgradeReadiness) { ready.Channel = ReleaseChannelPreview }},
		{name: "wrong artifact", mutate: func(ready *UpgradeReadiness) { ready.Artifact.Name = "other-linux-amd64" }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			manager.upgradeReadiness = nil
			if tc.mutate != nil {
				manager.upgradeReadiness = func(_ context.Context, _ string) (UpgradeReadiness, error) {
					ready := o07ReadyFixture()
					ready.Artifact.SHA256 = "11507a0e2f5e69d5dfa40a62a1bd7b6ee57e6bcd85c67c9b8431b36fff21c437"
					tc.mutate(&ready)
					return ready, nil
				}
			}
			if err := manager.updateOnce(ctx); err == nil {
				t.Error("ApplyUpdates bypassed missing or invalid readiness evidence")
			}
			contents, err := os.ReadFile(executable)
			if err != nil || string(contents) != "old" || manager.State().PendingRestart {
				t.Fatalf("blocked update changed executable or restart state: %q, %v, %+v", contents, err, manager.State())
			}
		})
	}
}

func TestO07FailedCheckPreservesLastSuccessfulTimestamp(t *testing.T) {
	original := Version
	Version = "v1.0.0"
	t.Cleanup(func() { Version = original })
	var failing atomic.Bool
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if failing.Load() {
			http.Error(w, "offline", http.StatusServiceUnavailable)
			return
		}
		if r.URL.Path == "/latest" {
			http.Redirect(w, r, "/releases/tag/v1.1.0", http.StatusFound)
			return
		}
		_, _ = fmt.Fprint(w, "release")
	}))
	defer server.Close()
	manager, err := NewUpdateManager(UpdateManagerOptions{Interval: time.Hour, ReleaseSources: []ReleaseSource{{Name: "test", LatestURL: server.URL + "/latest"}}, Client: server.Client()})
	if err != nil {
		t.Fatal(err)
	}
	if err := manager.CheckNow(context.Background()); err != nil {
		t.Fatal(err)
	}
	success := manager.State()
	failing.Store(true)
	if err := manager.CheckNow(context.Background()); err == nil {
		t.Fatal("failed lookup reported success")
	}
	failed := manager.State()
	if !failed.LastCheck.Equal(success.LastCheck) || failed.LastError == "" || failed.LatestVersion != "v1.1.0" {
		t.Fatalf("failed lookup must retain last success and report error: before=%+v after=%+v", success, failed)
	}
	failing.Store(false)
	if err := manager.CheckNow(context.Background()); err != nil {
		t.Fatal(err)
	}
	if manager.State().LastError != "" {
		t.Fatal("successful recovery retained previous error")
	}
}

func TestO07ArtifactIdentityRequiresVerifiedChecksum(t *testing.T) {
	artifact := ReleaseArtifact{
		Name:       "pivotflow-linux-amd64",
		SHA256:     "0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef",
		Verified:   true,
		SourceName: "github.com",
	}
	if err := NewArtifactIdentity(artifact).Validate(); err != nil {
		t.Fatalf("verified artifact rejected: %v", err)
	}
	artifact.Verified = false
	if err := NewArtifactIdentity(artifact).Validate(); err == nil {
		t.Fatal("unverified artifact was accepted")
	}
	artifact.Verified = true
	artifact.SHA256 = ""
	if err := NewArtifactIdentity(artifact).Validate(); err == nil {
		t.Fatal("artifact without checksum identity was accepted")
	}
}

func TestO07UpgradeReadinessBlocksUnsafeArtifactsAndBackups(t *testing.T) {
	ready := UpgradeReadiness{
		CurrentVersion:      "v1.0.0",
		TargetVersion:       "v1.1.0",
		Channel:             ReleaseChannelStable,
		ReleaseClass:        ReleaseClass{Channel: ReleaseChannelStable, Kind: "stable", Stable: true},
		Artifact:            ArtifactIdentity{Name: "pivotflow-linux-amd64", SHA256: strings.Repeat("a", 64), Verified: true, SourceName: "github.com"},
		GOOS:                "linux",
		GOARCH:              "amd64",
		SchemaCompatible:    true,
		BackupGeneration:    "backup-2026-12-11",
		BackupReadOnly:      true,
		NewCallsSinceBackup: 0,
		CredentialsRotated:  false,
	}
	if err := ready.Validate(); err != nil {
		t.Fatalf("safe readiness blocked: %v", err)
	}
	ready.ReleaseClass.Stable = false
	if err := ready.Validate(); err == nil {
		t.Fatal("prerelease was accepted on stable channel")
	}
	ready.ReleaseClass.Stable = true
	ready.SchemaCompatible = false
	if err := ready.Validate(); err == nil {
		t.Fatal("schema-incompatible target was accepted")
	}
	ready.SchemaCompatible = true
	ready.BackupGeneration = ""
	if err := ready.Validate(); err == nil {
		t.Fatal("upgrade without backup generation was accepted")
	}
	ready.BackupGeneration = "backup-2026-12-11"
	ready.BackupReadOnly = false
	if err := ready.Validate(); err == nil {
		t.Fatal("writable backup generation was accepted for overwrite")
	}
	ready.BackupReadOnly = true
	ready.NewCallsSinceBackup = 2
	if err := ready.Validate(); err == nil {
		t.Fatal("upgrade after new calls was accepted without explicit repair")
	}
	ready.NewCallsSinceBackup = 0
	ready.CredentialsRotated = true
	if err := ready.Validate(); err == nil {
		t.Fatal("upgrade after credential rotation was accepted without explicit repair")
	}
}

func TestO07VerificationNeverClaimsSignature(t *testing.T) {
	identity := ArtifactIdentity{Name: "pivotflow-linux-amd64", SHA256: "abc123", Verified: true, SourceName: "github.com"}
	if identity.SignatureVerified || identity.SignerIdentity != "" {
		t.Fatalf("checksum verification was promoted to signature identity: %+v", identity)
	}
}
