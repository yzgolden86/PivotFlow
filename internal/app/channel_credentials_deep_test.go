package app

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"sync/atomic"
	"testing"

	"github.com/yzgolden86/PivotFlow/internal/antigravityauth"
	"github.com/yzgolden86/PivotFlow/internal/codexauth"
	"github.com/yzgolden86/PivotFlow/internal/model"
)

func TestR06AntigravityMetadataRecoveryAfterActualReopenDoesNotRefresh(t *testing.T) {
	path := filepath.Join(t.TempDir(), "ag-reopen.db")
	st := r06Store(t, path)
	cfg := r06Channel(t, st, "antigravity")
	var refreshCalls atomic.Int32
	var failMetadata atomic.Bool
	failMetadata.Store(true)
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/token" {
			r06SingleReply(w, r, refreshCalls.Add(1))
			return
		}
		if failMetadata.Load() {
			w.WriteHeader(503)
			return
		}
		_, _ = w.Write([]byte(`{"paidTier":{"id":"synthetic-paid-tier","name":"Synthetic"}}`))
	}))
	defer upstream.Close()
	svc := antigravityauth.NewService(upstream.Client())
	svc.TokenURL = upstream.URL + "/token"
	svc.DailyAPIBaseURL = upstream.URL
	svc.APIBaseURL = upstream.URL
	svc.UserInfoURL = upstream.URL
	svc.ClientID = "synthetic"
	svc.ClientSecret = "synthetic"
	manager := newAntigravityCredentialManager(svc, st, nil, nil)
	if _, err := manager.credential(context.Background(), cfg, false); err == nil {
		t.Fatal("metadata fault not visible")
	}
	if err := st.Close(); err != nil {
		t.Fatal(err)
	}
	reopened := r06Store(t, path)
	failMetadata.Store(false)
	next := newAntigravityCredentialManager(svc, reopened, nil, nil)
	got, err := next.recoverCredential(context.Background(), cfg)
	if err != nil || got == nil || got.PaidTier == nil || got.PaidTier.ID != "synthetic-paid-tier" {
		t.Fatalf("metadata did not recover after reopen:%v", err)
	}
	if refreshCalls.Load() != 1 {
		t.Fatal("metadata restart recovery replayed refresh")
	}
	saved, _ := reopened.GetOAuthConfig(context.Background(), cfg.ID)
	value, err := antigravityauth.ParseCredential([]byte(saved.OAuthCredential))
	if err != nil || value.PaidTier == nil || value.PaidTier.ID != "synthetic-paid-tier" {
		t.Fatal("metadata result not persisted")
	}
}

func TestR06LateMetadataCannotOverwriteManualAntigravityReplacement(t *testing.T) {
	st := r06Store(t, filepath.Join(t.TempDir(), "ag-replacement.db"))
	cfg := r06Channel(t, st, "antigravity")
	manual, err := antigravityauth.ParseCredential([]byte(cfg.OAuthCredential))
	if err != nil {
		t.Fatal(err)
	}
	manual.AccessToken = "synthetic-manual-ag-access"
	manual.RefreshToken = "synthetic-manual-ag-refresh"
	payload, err := manual.JSON()
	if err != nil {
		t.Fatal(err)
	}
	var calls atomic.Int32
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/token" {
			r06SingleReply(w, r, calls.Add(1))
			return
		}
		if err := st.UpdateOAuthCredential(context.Background(), cfg.ID, payload); err != nil {
			t.Error(err)
		}
		_, _ = w.Write([]byte(`{"paidTier":{"id":"synthetic-old-account"}}`))
	}))
	defer upstream.Close()
	svc := antigravityauth.NewService(upstream.Client())
	svc.TokenURL = upstream.URL + "/token"
	svc.DailyAPIBaseURL = upstream.URL
	svc.ClientID = "synthetic"
	svc.ClientSecret = "synthetic"
	manager := newAntigravityCredentialManager(svc, st, nil, nil)
	if _, err := manager.credential(context.Background(), cfg, false); err == nil {
		t.Fatal("late metadata replacement reported old account success")
	}
	got, err := st.GetOAuthConfig(context.Background(), cfg.ID)
	if err != nil || got.OAuthCredential != payload {
		t.Fatal("late old metadata overwrote manual credentials")
	}
	if calls.Load() != 1 {
		t.Fatal("unexpected replay")
	}
}

func TestR06SlowPlanRefreshKeepsManualDisabledProxyAndSchedulingFields(t *testing.T) {
	st := r06Store(t, filepath.Join(t.TempDir(), "manual-other-fields.db"))
	cfg := r06Channel(t, st, "codex")
	freeID := codexTestIDTokenForPlan(t, "r06@example.invalid", "r06-account", "free")
	manager, calls := r06Codex(t, st, cfg, func(w http.ResponseWriter, _ *http.Request, _ int32) {
		manual, err := st.GetOAuthConfig(context.Background(), cfg.ID)
		if err != nil {
			t.Error(err)
			return
		}
		manual.Enabled = false
		manual.ProxyURL = "http://127.0.0.1:9123"
		manual.Priority = 42
		manual.ScheduledCheckEnabled = false
		manual.ModelEntries = []model.ModelEntry{codexOAuthModelEntries("free")[0]}
		if _, err := st.UpdateConfig(context.Background(), cfg.ID, manual); err != nil {
			t.Error(err)
			return
		}
		_, _ = fmt.Fprintf(w, `{"access_token":"synthetic-fields-access","refresh_token":"synthetic-fields-refresh","expires_in":3600,"id_token":%q}`, freeID)
	})
	if _, err := manager.credential(context.Background(), cfg, false); err != nil {
		t.Fatal(err)
	}
	saved, err := st.GetOAuthConfig(context.Background(), cfg.ID)
	if err != nil || saved.Enabled || saved.ProxyURL != "http://127.0.0.1:9123" || saved.Priority != 42 || saved.ScheduledCheckEnabled || len(saved.ModelEntries) != 1 {
		t.Fatal("slow refresh overwrote manual configuration intent")
	}
	parsed, err := codexauth.ParseCredential([]byte(saved.OAuthCredential))
	if err != nil || parsed.PlanType != "free" || calls.Load() != 1 {
		t.Fatal("credential lifecycle failed")
	}
}
