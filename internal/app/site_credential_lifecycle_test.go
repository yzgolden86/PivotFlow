package app

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/yzgolden86/PivotFlow/internal/model"
	"github.com/yzgolden86/PivotFlow/internal/site/credential"
	"github.com/yzgolden86/PivotFlow/internal/site/provider"
)

// Expected behavior for single-use management credential rotation.
// All credentials, identity, balance, HTTP responses, and storage are synthetic.
type credentialLifecycleProbe struct {
	oldAccess, newAccess, oldRefresh, newRefresh string
	rejectOld                                    bool
	rejectNew                                    bool
	oldProfileStatus                             int
	keyStatus                                    int
	consumed                                     atomic.Bool
	refreshCalls, accepted, rejected             atomic.Int32
	oldReads, newReads, keyReads, unexpected     atomic.Int32
}

func credentialLifecycleJWT(t *testing.T, expiry time.Time) string {
	t.Helper()
	claims, err := json.Marshal(map[string]any{"sub": "7", "exp": expiry.Unix()})
	if err != nil {
		t.Fatal("could not encode synthetic JWT")
	}
	return "e30." + base64.RawURLEncoding.EncodeToString(claims) + ".synthetic"
}

func (p *credentialLifecycleProbe) serve(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Type", "application/json")
	switch {
	case r.Method == http.MethodPost && r.URL.Path == "/api/v1/auth/refresh":
		p.refreshCalls.Add(1)
		var body struct {
			RefreshToken string `json:"refresh_token"`
		}
		if json.NewDecoder(http.MaxBytesReader(w, r.Body, 4096)).Decode(&body) != nil || body.RefreshToken != p.oldRefresh {
			p.unexpected.Add(1)
			w.WriteHeader(http.StatusBadRequest)
			_, _ = w.Write([]byte(`{"code":1,"message":"invalid synthetic request"}`))
			return
		}
		if !p.consumed.CompareAndSwap(false, true) {
			p.rejected.Add(1)
			w.WriteHeader(http.StatusUnauthorized)
			_, _ = w.Write([]byte(`{"code":"UNAUTHORIZED","message":"synthetic refresh already consumed"}`))
			return
		}
		p.accepted.Add(1)
		_ = json.NewEncoder(w).Encode(map[string]any{"code": 0, "data": map[string]any{
			"access_token": p.newAccess, "refresh_token": p.newRefresh, "expires_in": 3600,
		}})
	case r.Method == http.MethodGet && r.URL.Path == "/api/v1/auth/me":
		switch r.Header.Get("Authorization") {
		case "Bearer " + p.oldAccess:
			p.oldReads.Add(1)
			if p.oldProfileStatus != 0 {
				w.WriteHeader(p.oldProfileStatus)
				_, _ = w.Write([]byte(`{"code":1,"message":"synthetic rejection"}`))
				return
			}
			if p.rejectOld {
				w.WriteHeader(http.StatusUnauthorized)
				_, _ = w.Write([]byte(`{"code":"UNAUTHORIZED","message":"token expired"}`))
				return
			}
		case "Bearer " + p.newAccess:
			p.newReads.Add(1)
			if p.rejectNew {
				w.WriteHeader(http.StatusUnauthorized)
				_, _ = w.Write([]byte(`{"code":"UNAUTHORIZED","message":"token expired"}`))
				return
			}
		default:
			p.unexpected.Add(1)
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		_, _ = w.Write([]byte(`{"code":0,"data":{"id":7,"username":"synthetic-audit","balance":12.5}}`))
	case r.Method == http.MethodGet && r.URL.Path == "/api/v1/keys":
		p.keyReads.Add(1)
		if r.Header.Get("Authorization") != "Bearer "+p.newAccess {
			p.unexpected.Add(1)
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		if p.keyStatus != 0 {
			w.WriteHeader(p.keyStatus)
			_, _ = w.Write([]byte(`{"code":403,"message":"forbidden"}`))
			return
		}
		_, _ = w.Write([]byte(`{"code":0,"data":{"items":[{"id":1,"name":"synthetic","key":"synthetic-routing-key","status":"active"}]}}`))
	default:
		p.unexpected.Add(1)
		http.NotFound(w, r)
	}
}

func credentialLifecycleFixture(t *testing.T, ctx context.Context, probe *credentialLifecycleProbe, expiry int64) (*siteControlService, *model.Site, *model.SiteAccount) {
	t.Helper()
	upstream := httptest.NewServer(http.HandlerFunc(probe.serve))
	t.Cleanup(upstream.Close)
	_, store, cleanup := setupAdminTestServer(t)
	t.Cleanup(cleanup)
	cipher, err := credential.New(bytes.Repeat([]byte{0x53}, 32), "sub2api-audit-only")
	if err != nil {
		t.Fatal("could not construct synthetic cipher")
	}
	budget := provider.NewRequestBudget()
	service := &siteControlService{
		store: store, cipher: cipher, baseCtx: ctx, wg: &sync.WaitGroup{}, requestBudget: budget,
		registry: provider.NewRegistry(provider.NewSub2API(provider.ClientFactory{AllowPrivate: true, Budget: budget})),
	}
	configureSiteOutcomeJournalForTest(t, service)
	t.Cleanup(func() { service.stopTasks(); service.wg.Wait() })
	site, err := store.CreateSite(ctx, &model.Site{
		Name: "synthetic-sub2api-audit", Platform: model.SitePlatformSub2API,
		BaseURL: upstream.URL, Enabled: true, Timezone: "Asia/Shanghai", TagsJSON: "[]",
	})
	if err != nil {
		t.Fatal("could not create synthetic site")
	}
	sealed, err := cipher.Seal(provider.Credentials{
		AccessToken: probe.oldAccess, RefreshToken: probe.oldRefresh, ExpiresAt: expiry, UserID: 7,
	})
	if err != nil {
		t.Fatal("could not seal synthetic credentials")
	}
	account, err := store.CreateSiteAccount(ctx, &model.SiteAccount{
		SiteID: site.ID, Label: "synthetic-account", CredentialType: model.CredentialTypeAccessToken,
		CredentialCiphertext: sealed, CredentialKeyVersion: cipher.Version(), Enabled: true,
		AutoRefresh: false, AutoCheckin: false, Status: model.SiteAccountStatusHealthy,
		BalanceCurrency: "USD", LastRefreshStatus: "unknown", LastCheckinStatus: "unknown",
	})
	if err != nil {
		t.Fatal("could not create synthetic account")
	}
	return service, site, account
}

func TestCredentialLifecycleVerifyIsReadOnly(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	expiry := time.Now().Add(time.Minute)
	probe := &credentialLifecycleProbe{
		oldAccess: credentialLifecycleJWT(t, expiry), newAccess: credentialLifecycleJWT(t, time.Now().Add(time.Hour)),
		oldRefresh: "synthetic-refresh-before", newRefresh: "synthetic-refresh-after",
	}
	service, _, account := credentialLifecycleFixture(t, ctx, probe, expiry.UnixMilli())
	router := gin.New()
	router.POST("/admin/site-accounts/:id/credential/verify", service.handleSiteAccountCredentialVerify)
	router.PATCH("/admin/site-accounts/:id", service.handleSiteAccountByID)
	path := "/admin/site-accounts/" + strconv.FormatInt(account.ID, 10)
	// Refresh token omitted deliberately: verify inherits the saved token.
	payload := map[string]any{"credential_type": model.CredentialTypeAccessToken, "credential": map[string]any{
		"access_token": probe.oldAccess, "expires_at": expiry.UnixMilli(),
	}}
	verified := httptest.NewRecorder()
	router.ServeHTTP(verified, newJSONRequest(t, http.MethodPost, path+"/credential/verify", payload).WithContext(ctx))
	if verified.Code != http.StatusOK || probe.refreshCalls.Load() != 0 || probe.oldReads.Load() != 2 || probe.keyReads.Load() != 0 {
		t.Fatalf("unexpected verify result: status=%d refresh_requests=%d accepted=%d new_profile_reads=%d key_reads=%d", verified.Code, probe.refreshCalls.Load(), probe.accepted.Load(), probe.newReads.Load(), probe.keyReads.Load())
	}
	stored, err := service.store.GetSiteAccount(ctx, account.ID)
	if err != nil {
		t.Fatal("could not inspect synthetic account")
	}
	creds, err := service.credentials(stored)
	if err != nil || stored.CredentialCiphertext != account.CredentialCiphertext || creds.AccessToken != probe.oldAccess || creds.RefreshToken != probe.oldRefresh || creds.ExpiresAt != expiry.UnixMilli() {
		t.Fatal("verify did not leave the exact original synthetic credentials stored")
	}
	for _, material := range []string{probe.oldAccess, probe.newAccess, probe.oldRefresh, probe.newRefresh} {
		if strings.Contains(verified.Body.String(), material) {
			t.Fatal("verify response unexpectedly exposed synthetic credential material")
		}
	}
	// The unchanged editor form can be saved; only save may rotate and persist.
	var verification struct {
		Data struct {
			Generation string `json:"credential_generation"`
		} `json:"data"`
	}
	if json.Unmarshal(verified.Body.Bytes(), &verification) != nil || verification.Data.Generation == "" {
		t.Fatal("verify did not return a credential generation")
	}
	payload["credential_generation"] = verification.Data.Generation
	saved := httptest.NewRecorder()
	router.ServeHTTP(saved, newJSONRequest(t, http.MethodPatch, path, payload).WithContext(ctx))
	if saved.Code != http.StatusOK || probe.refreshCalls.Load() != 1 || probe.accepted.Load() != 1 || probe.rejected.Load() != 0 {
		t.Fatalf("save failed or replayed refresh: status=%d refresh_requests=%d", saved.Code, probe.refreshCalls.Load())
	}
	afterSave, err := service.store.GetSiteAccount(ctx, account.ID)
	if err != nil {
		t.Fatal("could not read saved synthetic account")
	}
	rotated, err := service.credentials(afterSave)
	if err != nil || rotated.AccessToken != probe.newAccess || rotated.RefreshToken != probe.newRefresh || probe.unexpected.Load() != 0 {
		t.Fatal("save did not retain the synthetic replacement pair")
	}
}

func TestCredentialLifecycleSaveSucceedsWhenKeyListIsForbidden(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	expiry := time.Now().Add(time.Minute)
	probe := &credentialLifecycleProbe{
		oldAccess: credentialLifecycleJWT(t, expiry), newAccess: credentialLifecycleJWT(t, time.Now().Add(time.Hour)),
		oldRefresh: "synthetic-refresh-before", newRefresh: "synthetic-refresh-after",
		keyStatus: http.StatusForbidden,
	}
	service, _, account := credentialLifecycleFixture(t, ctx, probe, expiry.UnixMilli())
	router := gin.New()
	router.POST("/admin/site-accounts/:id/credential/verify", service.handleSiteAccountCredentialVerify)
	router.PATCH("/admin/site-accounts/:id", service.handleSiteAccountByID)
	path := "/admin/site-accounts/" + strconv.FormatInt(account.ID, 10)
	payload := map[string]any{"credential_type": model.CredentialTypeAccessToken, "credential": map[string]any{
		"access_token": probe.oldAccess, "expires_at": expiry.UnixMilli(),
	}}
	verified := httptest.NewRecorder()
	router.ServeHTTP(verified, newJSONRequest(t, http.MethodPost, path+"/credential/verify", payload).WithContext(ctx))
	if verified.Code != http.StatusOK || probe.keyReads.Load() != 0 {
		t.Fatalf("verify should remain read-only: status=%d key_reads=%d", verified.Code, probe.keyReads.Load())
	}
	var verification struct {
		Data struct {
			Generation string `json:"credential_generation"`
		} `json:"data"`
	}
	if json.Unmarshal(verified.Body.Bytes(), &verification) != nil || verification.Data.Generation == "" {
		t.Fatal("verify did not return a credential generation")
	}
	payload["credential_generation"] = verification.Data.Generation
	saved := httptest.NewRecorder()
	router.ServeHTTP(saved, newJSONRequest(t, http.MethodPatch, path, payload).WithContext(ctx))
	if saved.Code != http.StatusOK || probe.refreshCalls.Load() != 1 || probe.keyReads.Load() != 1 {
		t.Fatalf("verified credential could not be saved with forbidden key list: status=%d refresh_requests=%d key_reads=%d", saved.Code, probe.refreshCalls.Load(), probe.keyReads.Load())
	}
	stored, err := service.store.GetSiteAccount(ctx, account.ID)
	if err != nil {
		t.Fatal("could not inspect saved synthetic account")
	}
	creds, err := service.credentials(stored)
	if err != nil || creds.AccessToken != probe.newAccess || creds.RefreshToken != probe.newRefresh {
		t.Fatal("save did not retain the verified replacement pair")
	}
	for _, material := range []string{probe.oldAccess, probe.newAccess, probe.oldRefresh, probe.newRefresh} {
		if strings.Contains(saved.Body.String(), material) {
			t.Fatal("save response unexpectedly exposed synthetic credential material")
		}
	}
}

func TestCredentialLifecycleHourlyRecoversExpired(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	probe := &credentialLifecycleProbe{
		oldAccess: "synthetic-opaque-access-before", newAccess: credentialLifecycleJWT(t, time.Now().Add(time.Hour)),
		oldRefresh: "synthetic-refresh-before", newRefresh: "synthetic-refresh-after", rejectOld: true,
	}
	service, site, account := credentialLifecycleFixture(t, ctx, probe, 0)
	if service.balanceSampleInterval() != 60 {
		t.Fatal("fixture is not using the default hourly interval")
	}
	now := time.Now().In(dailyBalanceLocation())
	scheduled, due := intervalBalanceWindow(now, now.Hour()*60+now.Minute(), 60)
	if !due {
		t.Fatal("could not choose a current synthetic hourly slot")
	}
	service.runBalanceObservation(ctx, site, account, scheduled, 60)
	rows, err := service.store.ListSiteAccountBalanceSamples(ctx, "", "")
	if err != nil || len(rows) != 1 {
		t.Fatal("hourly observation did not persist exactly one synthetic sample")
	}
	if rows[0].SiteAccountID != account.ID || rows[0].ScheduledAt != scheduled.UnixMilli() || rows[0].Status != "success" || rows[0].ErrorCode != "" || rows[0].Balance == nil {
		t.Fatal("hourly observation failed to recover the expired credential")
	}
	if probe.oldReads.Load() != 1 || probe.refreshCalls.Load() != 1 || !probe.consumed.Load() {
		t.Fatalf("unexpected hourly requests: old_profile_reads=%d refresh_requests=%d consumed=%t", probe.oldReads.Load(), probe.refreshCalls.Load(), probe.consumed.Load())
	}
	stored, err := service.store.GetSiteAccount(ctx, account.ID)
	if err != nil || stored.CredentialCiphertext == account.CredentialCiphertext {
		t.Fatal("hourly recovery failed to save synthetic credentials")
	}
	// Positive control: ordinary balance refresh recovers with this same valid token.
	run, _, err := service.submitAccountTask(ctx, stored, "refresh", false, false)
	if err != nil {
		t.Fatal("could not submit synthetic ordinary-refresh control")
	}
	select {
	case <-run.done:
	case <-ctx.Done():
		t.Fatal("synthetic ordinary-refresh control exceeded its bound")
	}
	task, err := service.store.GetSiteTask(ctx, run.id)
	if err != nil || task.Status != model.SiteTaskStatusSuccess {
		t.Fatal("ordinary-refresh positive control did not succeed")
	}
	stored, err = service.store.GetSiteAccount(ctx, account.ID)
	if err != nil {
		t.Fatal("could not inspect positive-control synthetic account")
	}
	creds, err := service.credentials(stored)
	if err != nil || creds.AccessToken != probe.newAccess || creds.RefreshToken != probe.newRefresh || stored.Balance == nil || *stored.Balance != 12.5 {
		t.Fatal("positive control did not persist the rotated pair and refreshed balance")
	}
	if probe.oldReads.Load() != 1 || probe.newReads.Load() != 2 || probe.refreshCalls.Load() != 1 || probe.accepted.Load() != 1 || probe.unexpected.Load() != 0 {
		t.Fatal("positive control used unexpected synthetic requests")
	}
	t.Log("hourly recovery and ordinary refresh retained the single rotated pair")
}

func TestCredentialLifecycleHourlyRecoveryBoundsAndRateLimit(t *testing.T) {
	for _, item := range []struct {
		name                          string
		due, rejectNew                bool
		status                        int
		wantRefresh, wantOld, wantNew int32
		wantStatus, wantCode          string
	}{
		{name: "known-expiry", due: true, wantRefresh: 1, wantNew: 1, wantStatus: "success"},
		{name: "retry-also-expired", rejectNew: true, wantRefresh: 1, wantOld: 1, wantNew: 1, wantStatus: "failed", wantCode: provider.CodeExpired},
		{name: "rate-limited", status: 429, wantOld: 1, wantStatus: "failed", wantCode: provider.CodeRateLimited},
	} {
		t.Run(item.name, func(t *testing.T) {
			ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
			defer cancel()
			p := lifecycleOpaqueProbe()
			p.rejectOld = true
			p.rejectNew = item.rejectNew
			p.oldProfileStatus = item.status
			expiry := int64(0)
			if item.due {
				expiry = time.Now().Add(-time.Minute).UnixMilli()
			}
			s, site, account := credentialLifecycleFixture(t, ctx, p, expiry)
			now := time.Now().In(dailyBalanceLocation())
			scheduled, _ := intervalBalanceWindow(now, now.Hour()*60+now.Minute(), 60)
			s.runBalanceObservation(ctx, site, account, scheduled, 60)
			rows, err := s.store.ListSiteAccountBalanceSamples(ctx, "", "")
			if err != nil || len(rows) != 1 || rows[0].Status != item.wantStatus || rows[0].ErrorCode != item.wantCode {
				t.Fatal("unexpected hourly recovery outcome")
			}
			if p.refreshCalls.Load() != item.wantRefresh || p.oldReads.Load() != item.wantOld || p.newReads.Load() != item.wantNew {
				t.Fatalf("recovery exceeded expected requests: refresh=%d old=%d new=%d", p.refreshCalls.Load(), p.oldReads.Load(), p.newReads.Load())
			}
		})
	}
}
