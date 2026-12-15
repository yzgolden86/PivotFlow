package app

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/yzgolden86/PivotFlow/internal/model"
	"github.com/yzgolden86/PivotFlow/internal/site/credential"
	"github.com/yzgolden86/PivotFlow/internal/site/provider"
	"github.com/yzgolden86/PivotFlow/internal/storage"
)

type l01CapabilityResponse struct {
	Success bool `json:"success"`
	Data    struct {
		AccountID    int64  `json:"account_id"`
		SiteID       int64  `json:"site_id"`
		ProviderID   string `json:"provider_id"`
		Generated    int64  `json:"generated_at"`
		Activation   string `json:"activation"`
		Capabilities struct {
			Models          l01CapabilityFact `json:"models"`
			Balance         l01CapabilityFact `json:"balance"`
			Announcements   l01CapabilityFact `json:"announcements"`
			ServerCheckin   l01CapabilityFact `json:"server_checkin"`
			BrowserCheckin  l01CapabilityFact `json:"browser_checkin"`
			CredentialRenew l01CapabilityFact `json:"credential_refresh"`
		} `json:"capabilities"`
		Credential struct {
			State       string `json:"state"`
			ExpiryState string `json:"expiry_state"`
			ExpiresAt   int64  `json:"expires_at"`
		} `json:"credential"`
		Recovery struct {
			Action     string `json:"action"`
			ErrorCode  string `json:"error_code"`
			RetryAfter int64  `json:"retry_after_at"`
		} `json:"recovery"`
	} `json:"data"`
}

type l01CapabilityFact struct {
	State      string `json:"state"`
	Source     string `json:"source"`
	ObservedAt int64  `json:"observed_at"`
}

type l01NetworkGuard struct {
	provider.SiteAdapter
	calls atomic.Int32
}

func (a *l01NetworkGuard) Detect(context.Context, string) (provider.DetectionResult, error) {
	a.calls.Add(1)
	return provider.DetectionResult{}, fmt.Errorf("unexpected provider network call")
}

func (a *l01NetworkGuard) RefreshAccount(context.Context, provider.RefreshAccountRequest) (provider.AccountSnapshot, error) {
	a.calls.Add(1)
	return provider.AccountSnapshot{}, fmt.Errorf("unexpected provider network call")
}

func (a *l01NetworkGuard) ListModels(context.Context, provider.AccountRequest) ([]provider.ModelSnapshot, error) {
	a.calls.Add(1)
	return nil, fmt.Errorf("unexpected provider network call")
}

func (a *l01NetworkGuard) Checkin(context.Context, provider.AccountRequest) (provider.CheckinResult, error) {
	a.calls.Add(1)
	return provider.CheckinResult{}, fmt.Errorf("unexpected provider network call")
}

func (a *l01NetworkGuard) ListAnnouncements(context.Context, provider.AccountRequest) ([]provider.Announcement, error) {
	a.calls.Add(1)
	return nil, fmt.Errorf("unexpected provider network call")
}

func (a *l01NetworkGuard) Capabilities() provider.ProviderCapabilities {
	return a.SiteAdapter.Capabilities()
}

type l01RefreshNetworkGuard struct{ *l01NetworkGuard }

func (a *l01RefreshNetworkGuard) RefreshCredentials(context.Context, provider.AccountRequest) (provider.Credentials, error) {
	a.calls.Add(1)
	return provider.Credentials{}, fmt.Errorf("unexpected provider network call")
}

type l01CapabilityFixture struct {
	server *Server
	router http.Handler
	cipher *credential.Cipher
	guards map[string]*l01NetworkGuard
	token  string
}

func newL01CapabilityFixture(t *testing.T) *l01CapabilityFixture {
	t.Helper()
	server := newInMemoryServer(t)
	cipher, err := credential.New([]byte(strings.Repeat("L", 32)), "l01-capabilities-test")
	if err != nil {
		t.Fatal(err)
	}
	server.siteControl.cipher = cipher

	base := []provider.SiteAdapter{
		provider.NewNewAPI(provider.ClientFactory{}),
		provider.NewAnyRouter(provider.ClientFactory{}),
		provider.NewVeloera(provider.ClientFactory{}),
		provider.NewSub2API(provider.ClientFactory{}),
		provider.NewOpenAICompatible(provider.ClientFactory{}),
	}
	guards := make(map[string]*l01NetworkGuard, len(base))
	wrapped := make([]provider.SiteAdapter, 0, len(base))
	for _, adapter := range base {
		guard := &l01NetworkGuard{SiteAdapter: adapter}
		guards[adapter.ID()] = guard
		if adapter.ID() == model.SitePlatformSub2API {
			wrapped = append(wrapped, &l01RefreshNetworkGuard{l01NetworkGuard: guard})
		} else {
			wrapped = append(wrapped, guard)
		}
	}
	server.siteControl.registry = provider.NewRegistry(wrapped...)

	token := "l01-admin-session"
	hash := model.HashToken(token)
	server.authService.tokensMux.Lock()
	server.authService.adminGeneration = "l01-admin-generation"
	server.authService.validTokens[hash] = model.WebSession{
		TokenHash: hash, Role: model.WebRoleAdmin, AdminGeneration: "l01-admin-generation", ExpiresAt: time.Now().Add(time.Hour),
	}
	server.authService.tokensMux.Unlock()
	router := gin.New()
	server.SetupRoutes(router)
	return &l01CapabilityFixture{server: server, router: router, cipher: cipher, guards: guards, token: token}
}

func (f *l01CapabilityFixture) createAccount(t *testing.T, platform, credentialType string, credentials provider.Credentials, enabled, siteEnabled bool, checkinMethod string, lastError string) (*model.Site, *model.SiteAccount) {
	t.Helper()
	ctx := context.Background()
	site, err := f.server.store.CreateSite(ctx, &model.Site{
		Name: fmt.Sprintf("L01 test site %s %s", platform, newSiteTaskID()), Platform: platform, BaseURL: "https://private-url-marker.invalid", Enabled: siteEnabled,
		Timezone: "Asia/Shanghai", TagsJSON: "[]", CheckinMethod: checkinMethod, CheckinMethodCheckedAt: 1797000000000,
	})
	if err != nil {
		t.Fatal(err)
	}
	sealed, err := f.cipher.Seal(credentials)
	if err != nil {
		t.Fatal(err)
	}
	lastRefreshStatus := "unknown"
	if lastError != "" {
		lastRefreshStatus = "failed"
	}
	account, err := f.server.store.CreateSiteAccount(ctx, &model.SiteAccount{
		SiteID: site.ID, Label: "private-account-label", CredentialType: credentialType,
		CredentialCiphertext: sealed, CredentialKeyVersion: f.cipher.Version(), CredentialConfigured: true,
		Enabled: enabled, Status: model.SiteAccountStatusHealthy, LastRefreshStatus: lastRefreshStatus, LastError: lastError,
	})
	if err != nil {
		t.Fatal(err)
	}
	return site, account
}

func (f *l01CapabilityFixture) get(t *testing.T, accountID int64) (*httptest.ResponseRecorder, l01CapabilityResponse) {
	t.Helper()
	req := httptest.NewRequest(http.MethodGet, fmt.Sprintf("/admin/site-accounts/%d/capabilities", accountID), nil)
	req.Header.Set("Authorization", "Bearer "+f.token)
	response := httptest.NewRecorder()
	f.router.ServeHTTP(response, req)
	var body l01CapabilityResponse
	if response.Code == http.StatusOK {
		mustUnmarshalJSON(t, response.Body.Bytes(), &body)
	}
	return response, body
}

func TestL01CapabilitiesAreDerivedFromFiveAdaptersWithoutNetworkCalls(t *testing.T) {
	fixture := newL01CapabilityFixture(t)
	tests := []struct {
		platform, credentialType string
		credentials              provider.Credentials
		wantBalance              string
		wantAnnouncements        string
		wantServerCheckin        string
		wantBrowserCheckin       string
		wantRefresh              string
	}{
		{platform: model.SitePlatformNewAPIFamily, credentialType: model.CredentialTypeAccessToken, credentials: provider.Credentials{AccessToken: "private-access-token"}, wantBalance: "supported", wantAnnouncements: "supported", wantServerCheckin: "supported", wantBrowserCheckin: "unsupported", wantRefresh: "unsupported"},
		{platform: model.SitePlatformAnyRouter, credentialType: model.CredentialTypeAccessToken, credentials: provider.Credentials{AccessToken: "private-access-token"}, wantBalance: "supported", wantAnnouncements: "supported", wantServerCheckin: "supported", wantBrowserCheckin: "requires_browser", wantRefresh: "unsupported"},
		{platform: model.SitePlatformVeloera, credentialType: model.CredentialTypeAccessToken, credentials: provider.Credentials{AccessToken: "private-access-token"}, wantBalance: "supported", wantAnnouncements: "supported", wantServerCheckin: "supported", wantBrowserCheckin: "unsupported", wantRefresh: "unsupported"},
		{platform: model.SitePlatformSub2API, credentialType: model.CredentialTypeAccessToken, credentials: provider.Credentials{AccessToken: "private-access-token", RefreshToken: "private-refresh-token"}, wantBalance: "supported", wantAnnouncements: "supported", wantServerCheckin: "unsupported", wantBrowserCheckin: "unsupported", wantRefresh: "supported"},
		{platform: model.SitePlatformOpenAICompatible, credentialType: model.CredentialTypeAPIKey, credentials: provider.Credentials{APIKey: "private-model-key"}, wantBalance: "unsupported", wantAnnouncements: "unsupported", wantServerCheckin: "unsupported", wantBrowserCheckin: "unsupported", wantRefresh: "unsupported"},
	}
	for _, tt := range tests {
		t.Run(tt.platform, func(t *testing.T) {
			_, account := fixture.createAccount(t, tt.platform, tt.credentialType, tt.credentials, true, true, provider.CheckinMethodAvailable, "")
			before, err := fixture.server.store.GetSiteAccount(context.Background(), account.ID)
			if err != nil {
				t.Fatal(err)
			}
			response, body := fixture.get(t, account.ID)
			if response.Code != http.StatusOK || !body.Success {
				t.Fatalf("GET capabilities status=%d body=%s", response.Code, response.Body.String())
			}
			got := body.Data.Capabilities
			if body.Data.AccountID != account.ID || body.Data.SiteID != account.SiteID || body.Data.ProviderID != tt.platform || body.Data.Generated <= 0 {
				t.Fatalf("snapshot identity/time mismatch: %+v", body.Data)
			}
			if body.Data.Activation != "enabled" || got.Models.State != "supported" || got.Models.Source != "adapter_declaration" {
				t.Fatalf("model/activation declaration mismatch: %+v", body.Data)
			}
			if got.Balance.State != tt.wantBalance || got.Announcements.State != tt.wantAnnouncements || got.ServerCheckin.State != tt.wantServerCheckin || got.BrowserCheckin.State != tt.wantBrowserCheckin || got.CredentialRenew.State != tt.wantRefresh {
				t.Fatalf("capability states for %s: balance=%s announcements=%s server=%s browser=%s refresh=%s", tt.platform, got.Balance.State, got.Announcements.State, got.ServerCheckin.State, got.BrowserCheckin.State, got.CredentialRenew.State)
			}
			if tt.platform == model.SitePlatformSub2API && got.CredentialRenew.Source != "local_credential" {
				t.Fatalf("refresh source=%q, want local_credential", got.CredentialRenew.Source)
			}
			after, err := fixture.server.store.GetSiteAccount(context.Background(), account.ID)
			if err != nil || after.CredentialCiphertext != before.CredentialCiphertext || after.LastRefreshAt != before.LastRefreshAt || after.LastError != before.LastError {
				t.Fatalf("read changed persisted account state: before=%+v after=%+v err=%v", before, after, err)
			}
			for id, guard := range fixture.guards {
				if calls := guard.calls.Load(); calls != 0 {
					t.Fatalf("provider %s performed %d network calls during snapshot", id, calls)
				}
			}
			for _, secret := range []string{"private-access-token", "private-refresh-token", "private-model-key", "private-url-marker", "private-account-label", before.CredentialCiphertext} {
				if strings.Contains(response.Body.String(), secret) {
					t.Fatalf("snapshot leaked private value %q", secret)
				}
			}
		})
	}
}

func TestL01APIKeyAndAuthenticationRejectionDoNotImplyManagementOrExpiry(t *testing.T) {
	fixture := newL01CapabilityFixture(t)
	_, account := fixture.createAccount(t, model.SitePlatformNewAPIFamily, model.CredentialTypeAPIKey, provider.Credentials{APIKey: "private-api-key"}, false, false, provider.CheckinMethodAvailable, provider.CodeExpired)
	response, body := fixture.get(t, account.ID)
	if response.Code != http.StatusOK {
		t.Fatalf("GET capabilities status=%d body=%s", response.Code, response.Body.String())
	}
	if body.Data.Activation != "account_disabled" || body.Data.Credential.State != "configured" || body.Data.Credential.ExpiryState != "unknown" {
		t.Fatalf("disabled account or expiry was inferred incorrectly: %+v", body.Data)
	}
	got := body.Data.Capabilities
	if got.Models.State != "supported" || got.Balance.State != "unsupported" || got.Announcements.State != "unsupported" || got.ServerCheckin.State != "unsupported" || got.CredentialRenew.State != "unsupported" {
		t.Fatalf("model API key was granted management capabilities: %+v", got)
	}
	if body.Data.Recovery.Action != "replace_credentials" || body.Data.Recovery.ErrorCode != provider.CodeExpired {
		t.Fatalf("401/403 recovery must not claim natural expiry: %+v", body.Data.Recovery)
	}
}

func TestL01UnsupportedCredentialTypeDoesNotInheritModelCapability(t *testing.T) {
	fixture := newL01CapabilityFixture(t)
	_, account := fixture.createAccount(t, model.SitePlatformSub2API, model.CredentialTypeCookie, provider.Credentials{Cookie: "private-session-cookie"}, true, true, "", "")
	response, body := fixture.get(t, account.ID)
	if response.Code != http.StatusOK {
		t.Fatalf("GET capabilities status=%d body=%s", response.Code, response.Body.String())
	}
	if body.Data.Credential.State != "configured" || body.Data.Capabilities.Models.State != "unsupported" || body.Data.Capabilities.Models.Source != "credential_type" {
		t.Fatalf("unsupported credential inherited an adapter capability: %+v", body.Data)
	}
}

func TestL01UnknownCredentialExchangeIsReadOnlyAndNeverRecommendsReplay(t *testing.T) {
	fixture := newL01CapabilityFixture(t)
	credentials := provider.Credentials{AccessToken: "private-access-token", RefreshToken: "private-refresh-token"}
	_, account := fixture.createAccount(t, model.SitePlatformSub2API, model.CredentialTypeAccessToken, credentials, true, true, "", "private upstream message")
	exchange := &model.SiteCredentialExchange{
		AccountID: account.ID, Generation: refreshTokenGeneration(credentials), AttemptID: "private-attempt-id",
		PreviousCiphertext: account.CredentialCiphertext, CredentialType: account.CredentialType,
		KeyVersion: account.CredentialKeyVersion, AttemptedAt: time.Now().UnixMilli(),
	}
	claimed, err := fixture.server.store.ClaimSiteCredentialExchange(context.Background(), exchange)
	if err != nil || !claimed {
		t.Fatalf("claim exchange: claimed=%v err=%v", claimed, err)
	}
	exchange.Status, exchange.ErrorCode = "unknown", provider.CodeTimeout
	if err := fixture.server.store.SaveSiteCredentialExchangeOutcome(context.Background(), exchange); err != nil {
		t.Fatal(err)
	}
	response, body := fixture.get(t, account.ID)
	if response.Code != http.StatusOK {
		t.Fatalf("GET capabilities status=%d body=%s", response.Code, response.Body.String())
	}
	if body.Data.Recovery.Action != "exchange_unknown" {
		t.Fatalf("unknown exchange action=%q, want exchange_unknown", body.Data.Recovery.Action)
	}
	for _, secret := range []string{"private-access-token", "private-refresh-token", "private-attempt-id", exchange.Generation, "private upstream message", account.CredentialCiphertext} {
		if strings.Contains(response.Body.String(), secret) {
			t.Fatalf("recovery response leaked private value %q", secret)
		}
	}
	stored, err := fixture.server.store.GetSiteCredentialExchange(context.Background(), account.ID, exchange.Generation)
	if err != nil || stored == nil || stored.Status != "unknown" || stored.AttemptID != exchange.AttemptID {
		t.Fatalf("read changed exchange state: %+v err=%v", stored, err)
	}
	for id, guard := range fixture.guards {
		if calls := guard.calls.Load(); calls != 0 {
			t.Fatalf("provider %s performed %d network calls during recovery read", id, calls)
		}
	}
}

func TestL01PendingCredentialIsReportedWithoutFlushing(t *testing.T) {
	fixture := newL01CapabilityFixture(t)
	_, account := fixture.createAccount(t, model.SitePlatformSub2API, model.CredentialTypeAccessToken, provider.Credentials{AccessToken: "private-access-token"}, true, true, "", "")
	fixture.server.siteControl.pendingCredentials.Store(account.ID, pendingSiteCredential{
		previous: account.CredentialCiphertext, ciphertext: "private-pending-ciphertext", kind: account.CredentialType,
		keyVersion: fixture.cipher.Version(),
		exchange:   &model.SiteCredentialExchange{AccountID: account.ID, Generation: "private-generation", AttemptID: "private-attempt-id", Status: "pending"},
	})
	response, body := fixture.get(t, account.ID)
	if response.Code != http.StatusOK || body.Data.Recovery.Action != "save_pending" {
		t.Fatalf("pending action/status=%q/%d body=%s", body.Data.Recovery.Action, response.Code, response.Body.String())
	}
	stored, err := fixture.server.store.GetSiteAccount(context.Background(), account.ID)
	if err != nil || stored.CredentialCiphertext != account.CredentialCiphertext {
		t.Fatalf("read flushed pending credential: stored=%+v err=%v", stored, err)
	}
	if _, pending := fixture.server.siteControl.pendingCredentials.Load(account.ID); !pending {
		t.Fatal("read consumed pending in-memory recovery state")
	}
	for _, secret := range []string{"private-access-token", "private-pending-ciphertext", "private-generation", "private-attempt-id", account.CredentialCiphertext} {
		if strings.Contains(response.Body.String(), secret) {
			t.Fatalf("pending response leaked private value %q", secret)
		}
	}
}

func TestL01PersistedPendingCredentialIsReportedWithoutFlushing(t *testing.T) {
	fixture := newL01CapabilityFixture(t)
	credentials := provider.Credentials{AccessToken: "private-access-token", RefreshToken: "private-refresh-token"}
	_, account := fixture.createAccount(t, model.SitePlatformSub2API, model.CredentialTypeAccessToken, credentials, true, true, "", "")
	exchange := &model.SiteCredentialExchange{
		AccountID: account.ID, Generation: refreshTokenGeneration(credentials), AttemptID: "private-pending-attempt",
		PreviousCiphertext: account.CredentialCiphertext, PendingCiphertext: "private-pending-ciphertext",
		CredentialType: account.CredentialType, KeyVersion: account.CredentialKeyVersion, AttemptedAt: time.Now().UnixMilli(),
	}
	claimed, err := fixture.server.store.ClaimSiteCredentialExchange(context.Background(), exchange)
	if err != nil || !claimed {
		t.Fatalf("claim exchange: claimed=%v err=%v", claimed, err)
	}
	exchange.Status = "pending"
	if err := fixture.server.store.SaveSiteCredentialExchangeOutcome(context.Background(), exchange); err != nil {
		t.Fatal(err)
	}
	response, body := fixture.get(t, account.ID)
	if response.Code != http.StatusOK || body.Data.Recovery.Action != "save_pending" {
		t.Fatalf("pending action/status=%q/%d body=%s", body.Data.Recovery.Action, response.Code, response.Body.String())
	}
	stored, err := fixture.server.store.GetSiteCredentialExchange(context.Background(), account.ID, exchange.Generation)
	if err != nil || stored == nil || stored.Status != "pending" || stored.PendingCiphertext != exchange.PendingCiphertext {
		t.Fatalf("read modified persisted pending exchange: %+v err=%v", stored, err)
	}
	for _, secret := range []string{"private-access-token", "private-refresh-token", "private-pending-attempt", "private-pending-ciphertext", exchange.Generation} {
		if strings.Contains(response.Body.String(), secret) {
			t.Fatalf("pending response leaked private value %q", secret)
		}
	}
}

func TestL01RateLimitPreservesDurableRetryTime(t *testing.T) {
	fixture := newL01CapabilityFixture(t)
	credentials := provider.Credentials{AccessToken: "private-access-token", RefreshToken: "private-refresh-token"}
	_, account := fixture.createAccount(t, model.SitePlatformSub2API, model.CredentialTypeAccessToken, credentials, true, true, "", "")
	retryAfter := time.Now().Add(4 * time.Minute).UnixMilli()
	exchange := &model.SiteCredentialExchange{
		AccountID: account.ID, Generation: refreshTokenGeneration(credentials), AttemptID: "private-rate-limit-attempt",
		PreviousCiphertext: account.CredentialCiphertext, CredentialType: account.CredentialType,
		KeyVersion: account.CredentialKeyVersion, AttemptedAt: time.Now().UnixMilli(), RetryAfter: retryAfter,
	}
	claimed, err := fixture.server.store.ClaimSiteCredentialExchange(context.Background(), exchange)
	if err != nil || !claimed {
		t.Fatalf("claim exchange: claimed=%v err=%v", claimed, err)
	}
	exchange.Status, exchange.ErrorCode = "rejected", provider.CodeRateLimited
	if err := fixture.server.store.SaveSiteCredentialExchangeOutcome(context.Background(), exchange); err != nil {
		t.Fatal(err)
	}
	response, body := fixture.get(t, account.ID)
	if response.Code != http.StatusOK || body.Data.Recovery.Action != "rate_limited" || body.Data.Recovery.ErrorCode != provider.CodeRateLimited || body.Data.Recovery.RetryAfter != retryAfter {
		t.Fatalf("rate-limit recovery=%+v status=%d body=%s", body.Data.Recovery, response.Code, response.Body.String())
	}
	stored, err := fixture.server.store.GetSiteCredentialExchange(context.Background(), account.ID, exchange.Generation)
	if err != nil || stored == nil || stored.Status != "rejected" || stored.RetryAfter != retryAfter {
		t.Fatalf("read changed durable rate limit: %+v err=%v", stored, err)
	}
}

func TestL01ElapsedRateLimitAllowsRefreshWithoutErasingEvidence(t *testing.T) {
	fixture := newL01CapabilityFixture(t)
	credentials := provider.Credentials{AccessToken: "private-access-token", RefreshToken: "private-refresh-token"}
	_, account := fixture.createAccount(t, model.SitePlatformSub2API, model.CredentialTypeAccessToken, credentials, true, true, "", "")
	retryAfter := time.Now().Add(-time.Minute).UnixMilli()
	exchange := &model.SiteCredentialExchange{
		AccountID: account.ID, Generation: refreshTokenGeneration(credentials), AttemptID: "private-rate-limit-attempt",
		PreviousCiphertext: account.CredentialCiphertext, CredentialType: account.CredentialType,
		KeyVersion: account.CredentialKeyVersion, AttemptedAt: time.Now().Add(-5 * time.Minute).UnixMilli(), RetryAfter: retryAfter,
	}
	claimed, err := fixture.server.store.ClaimSiteCredentialExchange(context.Background(), exchange)
	if err != nil || !claimed {
		t.Fatalf("claim exchange: claimed=%v err=%v", claimed, err)
	}
	exchange.Status, exchange.ErrorCode = "rejected", provider.CodeRateLimited
	if err := fixture.server.store.SaveSiteCredentialExchangeOutcome(context.Background(), exchange); err != nil {
		t.Fatal(err)
	}
	response, body := fixture.get(t, account.ID)
	if response.Code != http.StatusOK || body.Data.Recovery.Action != "refresh_available" || body.Data.Recovery.RetryAfter != retryAfter {
		t.Fatalf("elapsed cooldown recovery=%+v status=%d body=%s", body.Data.Recovery, response.Code, response.Body.String())
	}
}

func TestL01TokenGenerationProtectionSurvivesCredentialResealing(t *testing.T) {
	cases := []struct {
		name, status, wantAction string
		retryOffset              time.Duration
		usePending               bool
	}{
		{name: "started", status: "started", wantAction: "exchange_unknown"},
		{name: "unknown", status: "unknown", wantAction: "exchange_unknown"},
		{name: "cooling_down", status: "rejected", retryOffset: time.Hour, wantAction: "rate_limited"},
		{name: "cooldown_elapsed", status: "rejected", retryOffset: -time.Minute, wantAction: "refresh_available"},
		{name: "superseded_pending", status: "pending", wantAction: "exchange_unknown"},
		{name: "already_saved_pending", status: "pending", usePending: true, wantAction: "exchange_unknown"},
	}
	for _, testCase := range cases {
		t.Run(testCase.name, func(t *testing.T) {
			fixture := newL01CapabilityFixture(t)
			ctx := context.Background()
			credentials := provider.Credentials{AccessToken: "private-access-token", RefreshToken: "private-refresh-token", ExpiresAt: time.Now().Add(-time.Hour).UnixMilli()}
			_, account := fixture.createAccount(t, model.SitePlatformSub2API, model.CredentialTypeAccessToken, credentials, true, true, "", "")
			pending, err := fixture.cipher.Seal(credentials)
			if err != nil {
				t.Fatal(err)
			}
			exchange := &model.SiteCredentialExchange{
				AccountID: account.ID, Generation: refreshTokenGeneration(credentials), AttemptID: "private-resealed-attempt",
				PreviousCiphertext: account.CredentialCiphertext, PendingCiphertext: pending,
				CredentialType: account.CredentialType, KeyVersion: account.CredentialKeyVersion, AttemptedAt: time.Now().Add(-2 * time.Hour).UnixMilli(),
			}
			claimed, err := fixture.server.store.ClaimSiteCredentialExchange(ctx, exchange)
			if err != nil || !claimed {
				t.Fatalf("claim exchange: claimed=%v err=%v", claimed, err)
			}
			if testCase.status != "started" {
				exchange.Status = testCase.status
				if testCase.status == "rejected" {
					exchange.ErrorCode, exchange.RetryAfter = provider.CodeRateLimited, time.Now().Add(testCase.retryOffset).UnixMilli()
				}
				if err := fixture.server.store.SaveSiteCredentialExchangeOutcome(ctx, exchange); err != nil {
					t.Fatal(err)
				}
			}
			resealed, err := fixture.cipher.Seal(credentials)
			if err != nil {
				t.Fatal(err)
			}
			if testCase.usePending {
				resealed = pending
			}
			if resealed == account.CredentialCiphertext {
				t.Fatal("fixture must use different ciphertext for the same refresh token")
			}
			if err := fixture.server.store.UpdateSiteAccountCredential(ctx, account.ID, account.CredentialType, resealed, fixture.cipher.Version()); err != nil {
				t.Fatal(err)
			}
			response, body := fixture.get(t, account.ID)
			if response.Code != http.StatusOK || body.Data.Recovery.Action != testCase.wantAction || body.Data.Recovery.RetryAfter != exchange.RetryAfter {
				t.Fatalf("same-token reseal lost durable protection: status=%d recovery=%+v, want action=%s retry=%d", response.Code, body.Data.Recovery, testCase.wantAction, exchange.RetryAfter)
			}
			stored, err := fixture.server.store.GetSiteAccount(ctx, account.ID)
			if err != nil || stored.CredentialCiphertext != resealed {
				t.Fatalf("snapshot changed current credentials: err=%v", err)
			}
			for providerID, guard := range fixture.guards {
				if guard.calls.Load() != 0 {
					t.Fatalf("snapshot contacted provider %s", providerID)
				}
			}
		})
	}
}

func TestL01CheckinRequiresObservedAvailabilityAndReportsBrowserChallenges(t *testing.T) {
	fixture := newL01CapabilityFixture(t)
	for _, tt := range []struct {
		name, method, wantServer, wantBrowser, wantSource string
	}{
		{name: "unobserved", method: "", wantServer: "unknown", wantBrowser: "unsupported", wantSource: "unknown"},
		{name: "turnstile", method: provider.CheckinMethodTurnstile, wantServer: "requires_browser", wantBrowser: "requires_browser", wantSource: "site_observation"},
		{name: "disabled", method: provider.CheckinMethodDisabled, wantServer: "unsupported", wantBrowser: "unsupported", wantSource: "site_observation"},
		{name: "missing endpoint", method: provider.CheckinMethodUnavailable, wantServer: "unsupported", wantBrowser: "unsupported", wantSource: "site_observation"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			_, account := fixture.createAccount(t, model.SitePlatformNewAPIFamily, model.CredentialTypeAccessToken, provider.Credentials{AccessToken: "private-access-token"}, true, true, tt.method, "")
			response, body := fixture.get(t, account.ID)
			if response.Code != http.StatusOK {
				t.Fatalf("GET capabilities status=%d body=%s", response.Code, response.Body.String())
			}
			serverCheckin := body.Data.Capabilities.ServerCheckin
			browserCheckin := body.Data.Capabilities.BrowserCheckin
			if serverCheckin.State != tt.wantServer || browserCheckin.State != tt.wantBrowser {
				t.Fatalf("checkin states server=%+v browser=%+v", serverCheckin, browserCheckin)
			}
			if serverCheckin.Source != tt.wantSource {
				t.Fatalf("server checkin source=%q want %q", serverCheckin.Source, tt.wantSource)
			}
			if tt.method != "" && serverCheckin.ObservedAt != 1797000000000 {
				t.Fatalf("observed_at=%d, want persisted observation timestamp", serverCheckin.ObservedAt)
			}
		})
	}
}

func TestL01ExplicitlyDisabledCheckinOverridesBrowserAssistance(t *testing.T) {
	fixture := newL01CapabilityFixture(t)
	for _, method := range []string{provider.CheckinMethodDisabled, provider.CheckinMethodUnavailable} {
		_, account := fixture.createAccount(t, model.SitePlatformAnyRouter, model.CredentialTypeAccessToken, provider.Credentials{AccessToken: "private-access-token"}, true, true, method, "")
		response, body := fixture.get(t, account.ID)
		if response.Code != http.StatusOK {
			t.Fatalf("GET capabilities status=%d body=%s", response.Code, response.Body.String())
		}
		browser := body.Data.Capabilities.BrowserCheckin
		if browser.State != "unsupported" || browser.Source != "site_observation" || browser.ObservedAt != 1797000000000 {
			t.Fatalf("explicit %s observation did not disable browser check-in: %+v", method, browser)
		}
	}
}

type l01ExchangeReadFailureStore struct{ storage.Store }

func (s *l01ExchangeReadFailureStore) ListUnresolvedSiteCredentialExchanges(context.Context, int64, string) ([]*model.SiteCredentialExchange, error) {
	return nil, errors.New("private database error")
}

func (s *l01ExchangeReadFailureStore) GetSiteCredentialExchange(context.Context, int64, string) (*model.SiteCredentialExchange, error) {
	return nil, errors.New("private database error")
}

func TestL01ExchangeReadFailureFailsClosedWithoutLeakingStorageError(t *testing.T) {
	fixture := newL01CapabilityFixture(t)
	_, account := fixture.createAccount(t, model.SitePlatformSub2API, model.CredentialTypeAccessToken, provider.Credentials{AccessToken: "private-access-token", RefreshToken: "private-refresh-token"}, true, true, "", "")
	fixture.server.siteControl.store = &l01ExchangeReadFailureStore{Store: fixture.server.store}
	response, body := fixture.get(t, account.ID)
	if response.Code != http.StatusOK || body.Data.Recovery.Action != "unknown" || body.Data.Recovery.ErrorCode != "" {
		t.Fatalf("storage read failure did not fail closed: status=%d recovery=%+v body=%s", response.Code, body.Data.Recovery, response.Body.String())
	}
	if strings.Contains(response.Body.String(), "private database error") {
		t.Fatal("storage error text leaked in account capability response")
	}
}

func TestL01CredentialLockAndDecryptFailureRemainDistinct(t *testing.T) {
	fixture := newL01CapabilityFixture(t)
	_, account := fixture.createAccount(t, model.SitePlatformNewAPIFamily, model.CredentialTypeAccessToken, provider.Credentials{AccessToken: "private-access-token"}, true, true, "", "")
	fixture.server.siteControl.cipher = nil
	response, locked := fixture.get(t, account.ID)
	if response.Code != http.StatusOK || locked.Data.Credential.State != "locked" || locked.Data.Recovery.Action != "unknown" {
		t.Fatalf("locked credential status=%d snapshot=%+v", response.Code, locked.Data)
	}

	fixture.server.siteControl.cipher = fixture.cipher
	if err := fixture.server.store.UpdateSiteAccountCredential(context.Background(), account.ID, account.CredentialType, "invalid-ciphertext", fixture.cipher.Version()); err != nil {
		t.Fatal(err)
	}
	response, unreadable := fixture.get(t, account.ID)
	if response.Code != http.StatusOK || unreadable.Data.Credential.State != "unreadable" || unreadable.Data.Recovery.Action != "unknown" {
		t.Fatalf("unreadable credential status=%d snapshot=%+v", response.Code, unreadable.Data)
	}
}

func TestL01CapabilityRouteRequiresAdminAndReturnsNotFound(t *testing.T) {
	fixture := newL01CapabilityFixture(t)
	_, adminAccount := fixture.createAccount(t, model.SitePlatformNewAPIFamily, model.CredentialTypeAccessToken, provider.Credentials{AccessToken: "private-access-token"}, true, true, "", "")
	apiToken := "l01-readonly-api-token-session"
	apiHash := model.HashToken(apiToken)
	fixture.server.authService.tokensMux.Lock()
	fixture.server.authService.validTokens[apiHash] = model.WebSession{TokenHash: apiHash, Role: model.WebRoleAPIToken, AuthTokenID: 987, ExpiresAt: time.Now().Add(time.Hour)}
	fixture.server.authService.tokensMux.Unlock()
	injectAPIToken(fixture.server.authService, "l01-backing-token", 0, 987)

	request := func(token string, accountID int64) *httptest.ResponseRecorder {
		req := httptest.NewRequest(http.MethodGet, fmt.Sprintf("/admin/site-accounts/%d/capabilities", accountID), nil)
		req.Header.Set("Authorization", "Bearer "+token)
		response := httptest.NewRecorder()
		fixture.router.ServeHTTP(response, req)
		return response
	}
	if response := request(apiToken, adminAccount.ID); response.Code != http.StatusForbidden {
		t.Fatalf("API-token session status=%d, want 403: %s", response.Code, response.Body.String())
	}
	if response := request(fixture.token, adminAccount.ID+99999); response.Code != http.StatusNotFound {
		t.Fatalf("unknown account status=%d, want 404: %s", response.Code, response.Body.String())
	}
}
