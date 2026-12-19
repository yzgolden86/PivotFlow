package app

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/yzgolden86/PivotFlow/internal/model"
	"github.com/yzgolden86/PivotFlow/internal/site/credential"
	"github.com/yzgolden86/PivotFlow/internal/site/provider"

	"github.com/gin-gonic/gin"
)

type projectionTestAdapter struct{}

func (projectionTestAdapter) ID() string { return model.SitePlatformNewAPIFamily }
func (projectionTestAdapter) Capabilities() provider.ProviderCapabilities {
	return provider.ProviderCapabilities{Models: true}
}
func (projectionTestAdapter) Detect(context.Context, string) (provider.DetectionResult, error) {
	return provider.DetectionResult{Matched: true, ProviderID: model.SitePlatformNewAPIFamily}, nil
}
func (projectionTestAdapter) RefreshAccount(context.Context, provider.RefreshAccountRequest) (provider.AccountSnapshot, error) {
	return provider.AccountSnapshot{}, nil
}
func (projectionTestAdapter) ListModels(context.Context, provider.AccountRequest) ([]provider.ModelSnapshot, error) {
	return []provider.ModelSnapshot{{Model: "gpt-5", RouteType: "openai", Source: "test"}}, nil
}
func (projectionTestAdapter) Checkin(context.Context, provider.AccountRequest) (provider.CheckinResult, error) {
	return provider.CheckinResult{Status: provider.CheckinUnsupported}, nil
}
func (projectionTestAdapter) ListAnnouncements(context.Context, provider.AccountRequest) ([]provider.Announcement, error) {
	return nil, nil
}

type managementProjectionTestAdapter struct{ projectionTestAdapter }

func (managementProjectionTestAdapter) ListModels(_ context.Context, req provider.AccountRequest) ([]provider.ModelSnapshot, error) {
	if req.Credentials.AccessToken == "" {
		return nil, &provider.Error{Code: provider.CodeUnsupported, Message: "management credential is required"}
	}
	return []provider.ModelSnapshot{{Model: "gpt-5", RouteType: "openai", Source: "test"}}, nil
}

func TestCreateAPIKeyAccountFallsBackToOpenAICompatibleProvider(t *testing.T) {
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/v1/models" {
			http.NotFound(w, r)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		if r.Header.Get("Authorization") == "" {
			w.WriteHeader(http.StatusUnauthorized)
			_, _ = w.Write([]byte(`{"error":{"message":"api key required"}}`))
			return
		}
		_, _ = w.Write([]byte(`{"data":[{"id":"gpt-fallback"}]}`))
	}))
	defer upstream.Close()

	srv := newInMemoryServer(t)
	cipher, err := credential.New([]byte("0123456789abcdef0123456789abcdef"), "openai-fallback-test")
	if err != nil {
		t.Fatal(err)
	}
	srv.siteControl.cipher = cipher
	srv.siteControl.registry = provider.NewRegistry(
		provider.NewNewAPI(provider.ClientFactory{AllowPrivate: true}),
		provider.NewOpenAICompatible(provider.ClientFactory{AllowPrivate: true}),
	)
	ctx := context.Background()
	site, err := srv.store.CreateSite(ctx, &model.Site{Name: "Fallback", Platform: model.SitePlatformUnknown, BaseURL: upstream.URL, Enabled: true, Timezone: "Asia/Shanghai", TagsJSON: "[]"})
	if err != nil {
		t.Fatal(err)
	}
	account, err := srv.siteControl.createAccount(ctx, site.ID, accountCreateRequest{
		Label: "api-key", CredentialType: model.CredentialTypeAPIKey,
		Credential: provider.Credentials{APIKey: "sk-fallback"},
	})
	if err != nil {
		t.Fatal(err)
	}
	updatedSite, err := srv.store.GetSite(ctx, site.ID)
	if err != nil || updatedSite.Platform != model.SitePlatformOpenAICompatible {
		t.Fatalf("site=%+v err=%v", updatedSite, err)
	}
	adapter, err := srv.siteControl.adapter(updatedSite)
	if err != nil {
		t.Fatal(err)
	}
	credentials, err := srv.siteControl.credentials(account)
	if err != nil {
		t.Fatal(err)
	}
	if err := srv.siteControl.refreshModels(ctx, account, updatedSite, adapter, credentials); err != nil {
		t.Fatal(err)
	}
	models, err := srv.store.ListSiteAccountModels(ctx, model.SiteModelFilter{SiteAccountID: account.ID, Limit: 10})
	if err != nil || len(models) != 1 || models[0].Model != "gpt-fallback" {
		t.Fatalf("models=%+v err=%v", models, err)
	}
}

func (managementProjectionTestAdapter) ListRoutingKeys(context.Context, provider.AccountRequest) ([]provider.RoutingKeySnapshot, error) {
	return []provider.RoutingKeySnapshot{{Key: "sk-projected-management", Enabled: true}}, nil
}

type multiKeyProjectionTestAdapter struct {
	projectionTestAdapter
	keys        []provider.RoutingKeySnapshot
	modelsByKey map[string][]string
	errorsByKey map[string]error
}

type groupFallbackProjectionTestAdapter struct {
	multiKeyProjectionTestAdapter
	modelsByGroup map[string][]string
}

type sub2ProjectionTestAdapter struct{ multiKeyProjectionTestAdapter }

func (*sub2ProjectionTestAdapter) ID() string { return model.SitePlatformSub2API }

func (a *groupFallbackProjectionTestAdapter) ListModelsForRoutingKey(_ context.Context, req provider.AccountRequest, key provider.RoutingKeySnapshot) ([]provider.ModelSnapshot, error) {
	if req.Credentials.AccessToken == "" {
		return nil, &provider.Error{Code: provider.CodeUnsupported, Message: "management credential is required"}
	}
	models := a.modelsByGroup[key.Group]
	out := make([]provider.ModelSnapshot, 0, len(models))
	for _, name := range models {
		out = append(out, provider.ModelSnapshot{Model: name, RouteType: "openai_chat", Source: "routing_group_models"})
	}
	return out, nil
}

func (a *multiKeyProjectionTestAdapter) ListRoutingKeys(context.Context, provider.AccountRequest) ([]provider.RoutingKeySnapshot, error) {
	return append([]provider.RoutingKeySnapshot(nil), a.keys...), nil
}

func (a *multiKeyProjectionTestAdapter) ListModels(ctx context.Context, req provider.AccountRequest) ([]provider.ModelSnapshot, error) {
	if err := a.errorsByKey[req.Credentials.APIKey]; err != nil {
		return nil, err
	}
	if a.modelsByKey == nil {
		return a.projectionTestAdapter.ListModels(ctx, req)
	}
	models := a.modelsByKey[req.Credentials.APIKey]
	out := make([]provider.ModelSnapshot, 0, len(models))
	for _, name := range models {
		out = append(out, provider.ModelSnapshot{Model: name, RouteType: "openai_chat", Source: "routing_key_models"})
	}
	return out, nil
}

type cookieLoginAdapter struct{}

func (cookieLoginAdapter) ID() string { return model.SitePlatformNewAPIFamily }
func (cookieLoginAdapter) Capabilities() provider.ProviderCapabilities {
	return provider.ProviderCapabilities{ServerCheckin: true, Balance: true, Models: true}
}
func (cookieLoginAdapter) Detect(context.Context, string) (provider.DetectionResult, error) {
	return provider.DetectionResult{Matched: true, ProviderID: model.SitePlatformNewAPIFamily}, nil
}
func (cookieLoginAdapter) Login(context.Context, provider.LoginRequest) (provider.Credentials, error) {
	return provider.Credentials{Cookie: "session=login-cookie", UserID: 42}, nil
}
func (cookieLoginAdapter) RefreshAccount(context.Context, provider.RefreshAccountRequest) (provider.AccountSnapshot, error) {
	return provider.AccountSnapshot{}, nil
}
func (cookieLoginAdapter) ListModels(context.Context, provider.AccountRequest) ([]provider.ModelSnapshot, error) {
	return nil, nil
}
func (cookieLoginAdapter) Checkin(context.Context, provider.AccountRequest) (provider.CheckinResult, error) {
	return provider.CheckinResult{Status: provider.CheckinSuccess}, nil
}
func (cookieLoginAdapter) ListAnnouncements(context.Context, provider.AccountRequest) ([]provider.Announcement, error) {
	return nil, nil
}

type anyRouterCredentialAdapter struct{ cookieLoginAdapter }

func (anyRouterCredentialAdapter) ID() string { return model.SitePlatformAnyRouter }
func (anyRouterCredentialAdapter) ResolveManagementCredentials(_ context.Context, req provider.AccountRequest) (provider.Credentials, error) {
	return req.Credentials, nil
}

type credentialVerifyAdapter struct{}

func (credentialVerifyAdapter) ID() string { return model.SitePlatformNewAPIFamily }
func (credentialVerifyAdapter) Capabilities() provider.ProviderCapabilities {
	return provider.ProviderCapabilities{Balance: true, Models: true}
}
func (credentialVerifyAdapter) Detect(context.Context, string) (provider.DetectionResult, error) {
	return provider.DetectionResult{Matched: true, ProviderID: model.SitePlatformNewAPIFamily}, nil
}
func (credentialVerifyAdapter) RefreshAccount(_ context.Context, req provider.RefreshAccountRequest) (provider.AccountSnapshot, error) {
	if req.Credentials.AccessToken == "bad-token" {
		return provider.AccountSnapshot{}, &provider.Error{Code: provider.CodeExpired, StatusCode: http.StatusOK, Message: "invalid access token"}
	}
	balance := 12.5
	return provider.AccountSnapshot{Username: "verified-user", Balance: &balance, Currency: "CNY"}, nil
}
func (credentialVerifyAdapter) ListModels(context.Context, provider.AccountRequest) ([]provider.ModelSnapshot, error) {
	return []provider.ModelSnapshot{{Model: "gpt-5", RouteType: "openai", Source: "test"}}, nil
}
func (credentialVerifyAdapter) Checkin(context.Context, provider.AccountRequest) (provider.CheckinResult, error) {
	return provider.CheckinResult{Status: provider.CheckinUnsupported}, nil
}
func (credentialVerifyAdapter) ListAnnouncements(context.Context, provider.AccountRequest) ([]provider.Announcement, error) {
	return nil, nil
}

type rejectingCredentialAdapter struct{ credentialVerifyAdapter }

func (rejectingCredentialAdapter) ResolveManagementCredentials(context.Context, provider.AccountRequest) (provider.Credentials, error) {
	return provider.Credentials{}, &provider.Error{Code: provider.CodeExpired, StatusCode: http.StatusOK, Message: "Unauthorized, invalid access token"}
}

type balanceCheckinAdapter struct{ refreshCalls int }

func (a *balanceCheckinAdapter) ID() string { return model.SitePlatformNewAPIFamily }
func (a *balanceCheckinAdapter) Capabilities() provider.ProviderCapabilities {
	return provider.ProviderCapabilities{ServerCheckin: true, Balance: true, CredentialTypes: []string{model.CredentialTypeAPIKey}}
}
func (a *balanceCheckinAdapter) Detect(context.Context, string) (provider.DetectionResult, error) {
	return provider.DetectionResult{Matched: true, ProviderID: model.SitePlatformNewAPIFamily}, nil
}
func (a *balanceCheckinAdapter) RefreshAccount(context.Context, provider.RefreshAccountRequest) (provider.AccountSnapshot, error) {
	a.refreshCalls++
	balance := 10.0
	if a.refreshCalls > 1 {
		balance = 12.5
	}
	return provider.AccountSnapshot{Username: "balance-user", Balance: &balance, Currency: "CNY", Status: model.SiteAccountStatusHealthy}, nil
}
func (a *balanceCheckinAdapter) ListModels(context.Context, provider.AccountRequest) ([]provider.ModelSnapshot, error) {
	return nil, nil
}
func (a *balanceCheckinAdapter) Checkin(context.Context, provider.AccountRequest) (provider.CheckinResult, error) {
	return provider.CheckinResult{Status: provider.CheckinSuccess, Message: "签到成功"}, nil
}
func (a *balanceCheckinAdapter) ListAnnouncements(context.Context, provider.AccountRequest) ([]provider.Announcement, error) {
	return nil, nil
}

// balanceFreshnessAdapter keeps refresh results independent of check-in outcomes.
// An error may accompany a partial snapshot; callers must not mark that as fresh.
type balanceFreshnessAdapter struct {
	projectionTestAdapter
	preSnapshot, postSnapshot provider.AccountSnapshot
	preErr, postErr           error
	checkinStatus             string
	checkinErr                error
	refreshCalls              int
}

func (a *balanceFreshnessAdapter) RefreshAccount(context.Context, provider.RefreshAccountRequest) (provider.AccountSnapshot, error) {
	a.refreshCalls++
	if a.refreshCalls == 1 {
		return a.preSnapshot, a.preErr
	}
	return a.postSnapshot, a.postErr
}

func (a *balanceFreshnessAdapter) Checkin(context.Context, provider.AccountRequest) (provider.CheckinResult, error) {
	return provider.CheckinResult{Status: a.checkinStatus}, a.checkinErr
}

type browserCheckinStatusAdapter struct {
	projectionTestAdapter
	checkedToday bool
	statusErr    error
	statusCalls  int
}

func (a *browserCheckinStatusAdapter) RefreshAccount(context.Context, provider.RefreshAccountRequest) (provider.AccountSnapshot, error) {
	return provider.AccountSnapshot{}, nil
}

func (a *browserCheckinStatusAdapter) Checkin(context.Context, provider.AccountRequest) (provider.CheckinResult, error) {
	return provider.CheckinResult{Status: provider.CheckinBrowserRequired}, &provider.Error{Code: provider.CodeBrowserRequired, Message: "browser verification is required"}
}

func (a *browserCheckinStatusAdapter) CheckedInToday(context.Context, provider.AccountRequest) (bool, error) {
	a.statusCalls++
	return a.checkedToday, a.statusErr
}

func TestBrowserRequiredCheckinReconcilesUpstreamStatus(t *testing.T) {
	tests := []struct {
		name         string
		checkedToday bool
		statusErr    error
		wantStatus   string
	}{
		{name: "already checked in browser", checkedToday: true, wantStatus: provider.CheckinAlreadyChecked},
		{name: "still pending in browser", checkedToday: false, wantStatus: provider.CheckinBrowserRequired},
		{name: "status endpoint unavailable", statusErr: &provider.Error{Code: provider.CodeTimeout}, wantStatus: provider.CheckinBrowserRequired},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			adapter := &browserCheckinStatusAdapter{checkedToday: tt.checkedToday, statusErr: tt.statusErr}
			service, _, account := newSiteRefreshTestService(t, adapter)
			ctx := context.Background()
			task := &model.SiteTask{ID: newSiteTaskID(), Kind: "checkin", Status: model.SiteTaskStatusRunning, SiteID: account.SiteID, SiteAccountID: account.ID, ProgressJSON: "{}"}
			if err := service.store.CreateSiteTask(ctx, task); err != nil {
				t.Fatal(err)
			}
			service.checkinWithTrigger(ctx, task, account.ID, "manual", "manual:"+task.ID)
			updated, err := service.store.GetSiteAccount(ctx, account.ID)
			if err != nil {
				t.Fatal(err)
			}
			if updated.LastCheckinStatus != tt.wantStatus {
				t.Fatalf("check-in status=%q, want %q", updated.LastCheckinStatus, tt.wantStatus)
			}
			if adapter.statusCalls != 1 {
				t.Fatalf("status calls=%d, want 1", adapter.statusCalls)
			}
		})
	}
}

func TestCheckinBalanceFreshness(t *testing.T) {
	fresh, zero, post := 12.5, 0.0, 15.0
	unavailable := &provider.Error{Code: provider.CodeExpired, Message: "test refresh unavailable"}
	tests := []struct {
		name            string
		initialBalance  *float64
		status          string
		checkinErr      error
		preBalance      *float64
		preErr          error
		postBalance     *float64
		postErr         error
		wantBalance     float64
		wantFresh       bool
		wantPostRefresh bool
	}{
		{name: "already checked", status: provider.CheckinAlreadyChecked, preBalance: &fresh, wantBalance: fresh, wantFresh: true},
		{name: "browser required", status: provider.CheckinBrowserRequired, checkinErr: &provider.Error{Code: provider.CodeBrowserRequired}, preBalance: &fresh, wantBalance: fresh, wantFresh: true},
		{name: "checkin failed", status: provider.CheckinFailed, checkinErr: unavailable, preBalance: &fresh, wantBalance: fresh, wantFresh: true},
		{name: "unsupported", status: provider.CheckinUnsupported, checkinErr: &provider.Error{Code: provider.CodeUnsupported}, preBalance: &fresh, wantBalance: fresh, wantFresh: true},
		{name: "zero balance", status: provider.CheckinAlreadyChecked, preBalance: &zero, wantBalance: zero, wantFresh: true},
		{name: "unchanged balance is still fresh", status: provider.CheckinAlreadyChecked, preBalance: &fresh, wantBalance: fresh, wantFresh: true},
		{name: "no balance returned", status: provider.CheckinAlreadyChecked, wantBalance: fresh},
		{name: "failed refresh with partial data", status: provider.CheckinAlreadyChecked, preBalance: &zero, preErr: unavailable, wantBalance: fresh},
		{name: "success but post refresh fails", status: provider.CheckinSuccess, preBalance: &zero, postBalance: &post, postErr: unavailable, wantBalance: zero, wantFresh: true},
		{name: "success but post balance missing", status: provider.CheckinSuccess, preBalance: &zero, wantBalance: zero, wantFresh: true},
		{name: "successful post refresh", status: provider.CheckinSuccess, preBalance: &zero, postBalance: &post, wantBalance: post, wantFresh: true, wantPostRefresh: true},
		{name: "only post refresh succeeds", status: provider.CheckinSuccess, preErr: unavailable, postBalance: &post, wantBalance: post, wantFresh: true, wantPostRefresh: true},
		{name: "both refreshes fail", status: provider.CheckinSuccess, preErr: unavailable, postErr: unavailable, wantBalance: fresh},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			adapter := &balanceFreshnessAdapter{
				preSnapshot:  provider.AccountSnapshot{Balance: tt.preBalance, Currency: " USD "},
				postSnapshot: provider.AccountSnapshot{Balance: tt.postBalance, Currency: " EUR "},
				preErr:       tt.preErr, postErr: tt.postErr, checkinStatus: tt.status, checkinErr: tt.checkinErr,
			}
			service, site, account := newSiteRefreshTestService(t, adapter)
			ctx := context.Background()
			oldTimestamp := time.Now().Add(-48 * time.Hour).UnixMilli()
			oldBalance := fresh
			if tt.name == "already checked" {
				oldBalance = 5
			}
			account.Balance, account.BalanceUpdatedAt = &oldBalance, oldTimestamp
			account.LastRefreshAt, account.LastCheckinAt = oldTimestamp, oldTimestamp
			if _, err := service.store.UpdateSiteAccount(ctx, account.ID, account); err != nil {
				t.Fatal(err)
			}
			task := &model.SiteTask{ID: newSiteTaskID(), Kind: "checkin", Status: model.SiteTaskStatusRunning, SiteID: site.ID, SiteAccountID: account.ID, ProgressJSON: "{}"}
			if err := service.store.CreateSiteTask(ctx, task); err != nil {
				t.Fatal(err)
			}
			startedAt := time.Now().UnixMilli()
			service.checkinWithTrigger(ctx, task, account.ID, "manual", "manual:"+task.ID)
			finishedAt := time.Now().UnixMilli()
			updated, err := service.store.GetSiteAccount(ctx, account.ID)
			if err != nil {
				t.Fatal(err)
			}
			if updated.Balance == nil || *updated.Balance != tt.wantBalance {
				t.Fatalf("balance=%v, want %v", updated.Balance, tt.wantBalance)
			}
			if tt.wantFresh {
				if updated.BalanceUpdatedAt < startedAt || updated.BalanceUpdatedAt > finishedAt {
					t.Errorf("balance timestamp=%d, want within refresh window [%d, %d]", updated.BalanceUpdatedAt, startedAt, finishedAt)
				}
			} else if updated.BalanceUpdatedAt != oldTimestamp {
				t.Errorf("missing/failed balance refresh changed timestamp from %d to %d", oldTimestamp, updated.BalanceUpdatedAt)
			}
			wantCurrency := "CNY"
			if tt.wantPostRefresh {
				wantCurrency = "EUR"
				if updated.LastRefreshAt != updated.BalanceUpdatedAt || updated.LastRefreshStatus != "success" {
					t.Error("post-checkin balance and successful refresh timestamps must agree")
				}
			} else {
				if tt.wantFresh {
					wantCurrency = "USD"
				}
				if updated.LastRefreshAt != oldTimestamp || updated.LastRefreshStatus != account.LastRefreshStatus {
					t.Error("best-effort balance refresh must not overwrite the scheduled sync state")
				}
			}
			if updated.BalanceCurrency != wantCurrency {
				t.Errorf("currency=%q, want %q", updated.BalanceCurrency, wantCurrency)
			}
			if updated.LastCheckinStatus != tt.status {
				t.Errorf("check-in status=%q, want %q", updated.LastCheckinStatus, tt.status)
			}
			if tt.status != provider.CheckinSuccess && tt.status != provider.CheckinAlreadyChecked && updated.LastCheckinAt != oldTimestamp {
				t.Error("balance refresh must not fabricate a successful check-in timestamp")
			}
			attempts, err := service.store.ListCheckinAttempts(ctx, account.ID, 10)
			if err != nil || len(attempts) != 1 {
				t.Fatalf("attempts=%v, err=%v", attempts, err)
			}
			attempt := attempts[0]
			wantBefore := oldBalance
			if tt.preErr == nil && tt.preBalance != nil {
				wantBefore = *tt.preBalance
			}
			if attempt.BalanceBefore == nil || *attempt.BalanceBefore != wantBefore {
				t.Errorf("balance before=%v, want %v", attempt.BalanceBefore, wantBefore)
			}
			if tt.wantPostRefresh {
				if attempt.BalanceAfter == nil || *attempt.BalanceAfter != tt.wantBalance || attempt.BalanceDelta != nil {
					t.Errorf("cross-currency observation must preserve balance without fabricating reward delta: %+v", attempt)
				}
			} else if attempt.BalanceAfter != nil || attempt.BalanceDelta != nil {
				t.Error("no successful post refresh: do not fabricate balance after or reward delta")
			}
			wantCalls := 1
			if tt.status == provider.CheckinSuccess {
				wantCalls = 2
			}
			if adapter.refreshCalls != wantCalls {
				t.Errorf("refresh calls=%d, want %d", adapter.refreshCalls, wantCalls)
			}
		})
	}
}

func TestCreateAnyRouterCookieAccountStoresEncryptedUserContext(t *testing.T) {
	srv := newInMemoryServer(t)
	cipher, err := credential.New([]byte("0123456789abcdef0123456789abcdef"), "provider-account-test")
	if err != nil {
		t.Fatal(err)
	}
	srv.siteControl.cipher = cipher
	srv.siteControl.registry = provider.NewRegistry(anyRouterCredentialAdapter{})
	site, err := srv.store.CreateSite(context.Background(), &model.Site{Name: "AnyRouter", Platform: model.SitePlatformAnyRouter, BaseURL: "https://api.example.com", Enabled: true, Timezone: "Asia/Shanghai", TagsJSON: "[]"})
	if err != nil {
		t.Fatal(err)
	}
	account, err := srv.siteControl.createAccount(context.Background(), site.ID, accountCreateRequest{
		Label: "main", CredentialType: model.CredentialTypeCookie,
		Credential: provider.Credentials{Cookie: "session=secret", UserID: 42},
	})
	if err != nil || account.CredentialType != model.CredentialTypeCookie {
		t.Fatalf("account=%+v err=%v", account, err)
	}
	decrypted, err := srv.siteControl.credentials(account)
	if err != nil || decrypted.Cookie != "session=secret" || decrypted.UserID != 42 {
		t.Fatalf("decrypted=%+v err=%v", decrypted, err)
	}
}

func TestProjectedRoutingProtocolsPreservesExplicitAndDefaultsToAutomatic(t *testing.T) {
	tests := []struct {
		name      string
		protocols []string
		want      []string
	}{
		{name: "explicit protocol", protocols: []string{"anthropic"}, want: []string{"anthropic"}},
		{name: "explicit multiple", protocols: []string{"codex", "openai"}, want: []string{"codex", "openai"}},
		{name: "unset", protocols: nil},
		{name: "blank", protocols: []string{" ", ""}},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := projectedRoutingProtocols(tt.protocols)
			if !slices.Equal(got, tt.want) {
				t.Fatalf("protocols=%v, want %v", got, tt.want)
			}
		})
	}
}

func TestModelRefreshAPIKeyProjectionNegotiatesResponsesBeforeChat(t *testing.T) {
	var responsesCalls, chatCalls atomic.Int32
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/v1/responses":
			responsesCalls.Add(1)
			if r.Header.Get("Authorization") != "Bearer sk-freegg" {
				t.Errorf("authorization=%q", r.Header.Get("Authorization"))
			}
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{"id":"resp-freegg","object":"response","status":"completed","model":"gpt-5","output":[{"type":"message","role":"assistant","content":[{"type":"output_text","text":"responses ok"}]}],"usage":{"input_tokens":3,"output_tokens":2,"total_tokens":5}}`))
		case "/v1/chat/completions":
			chatCalls.Add(1)
			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(http.StatusGone)
			_, _ = w.Write([]byte(`{"error":{"message":"This endpoint has been retired. FreeGG now exclusively serves the OpenAI Responses API (POST /v1/responses)."}}`))
		default:
			http.NotFound(w, r)
		}
	}))
	defer upstream.Close()

	srv := newInMemoryServer(t)
	srv.client = upstream.Client()
	cipher, err := credential.New([]byte("0123456789abcdef0123456789abcdef"), "freegg-projection-test")
	if err != nil {
		t.Fatal(err)
	}
	srv.siteControl.cipher = cipher
	srv.siteControl.registry = provider.NewRegistry(projectionTestAdapter{})
	ctx := context.Background()
	site, err := srv.store.CreateSite(ctx, &model.Site{Name: "FreeGG", Platform: model.SitePlatformNewAPIFamily, BaseURL: upstream.URL, Enabled: true, Timezone: "Asia/Shanghai", TagsJSON: "[]"})
	if err != nil {
		t.Fatal(err)
	}
	account, err := srv.siteControl.createAccount(ctx, site.ID, accountCreateRequest{
		Label: "main", CredentialType: model.CredentialTypeAPIKey,
		Credential: provider.Credentials{APIKey: "sk-freegg"},
	})
	if err != nil {
		t.Fatal(err)
	}
	task := &model.SiteTask{ID: newSiteTaskID(), Kind: "model_refresh", Status: model.SiteTaskStatusRunning}
	srv.siteControl.refreshAccount(ctx, task, account.ID, true)
	if task.Status != model.SiteTaskStatusSuccess {
		t.Fatalf("task=%+v", task)
	}
	bindings, err := srv.store.ListSiteChannelBindings(ctx)
	if err != nil || len(bindings) != 1 {
		t.Fatalf("bindings=%+v err=%v", bindings, err)
	}
	channel, err := srv.store.GetConfig(ctx, bindings[0].ChannelID)
	if err != nil {
		t.Fatal(err)
	}
	if !channel.URLs[0].UsesAutomaticProtocolDetection() {
		t.Fatalf("projected protocols=%v, want automatic negotiation", channel.URLs[0].Protocols)
	}

	injectAPIToken(srv.authService, "test-api-key", 0, 1)
	gin.SetMode(gin.TestMode)
	engine := gin.New()
	srv.SetupRoutes(engine)
	response := doProxyRequest(t, engine, "/v1/chat/completions", map[string]any{
		"model":    "gpt-5",
		"messages": []map[string]string{{"role": "user", "content": "hello"}},
	}, nil)
	if response.Code != http.StatusOK {
		t.Fatalf("status=%d body=%s", response.Code, response.Body.String())
	}
	if responsesCalls.Load() != 1 || chatCalls.Load() != 0 {
		t.Fatalf("responses calls=%d chat calls=%d, want 1/0", responsesCalls.Load(), chatCalls.Load())
	}
}

func TestModelRefreshUpdatesLegacyOpenAIProjectionToAutomaticProtocols(t *testing.T) {
	srv := newInMemoryServer(t)
	cipher, err := credential.New([]byte("0123456789abcdef0123456789abcdef"), "projection-protocol-upgrade-test")
	if err != nil {
		t.Fatal(err)
	}
	srv.siteControl.cipher = cipher
	srv.siteControl.registry = provider.NewRegistry(projectionTestAdapter{})
	ctx := context.Background()
	site, err := srv.store.CreateSite(ctx, &model.Site{Name: "FreeGG", Platform: model.SitePlatformNewAPIFamily, BaseURL: "https://freegg.example", Enabled: true, Timezone: "Asia/Shanghai", TagsJSON: "[]"})
	if err != nil {
		t.Fatal(err)
	}
	account, err := srv.siteControl.createAccount(ctx, site.ID, accountCreateRequest{
		Label: "main", CredentialType: model.CredentialTypeAPIKey,
		Credential: provider.Credentials{APIKey: "sk-freegg"},
	})
	if err != nil {
		t.Fatal(err)
	}
	legacy, err := srv.store.UpsertSiteProjection(ctx, model.SiteProjectionInput{
		SiteAccountID: account.ID,
		ProjectionKey: "key:account",
		Name:          "FreeGG / main",
		BaseURL:       site.BaseURL,
		Protocols:     []string{"openai"},
		Models:        []string{"gpt-5"},
		APIKey:        "sk-freegg",
		Enabled:       true,
	})
	if err != nil || legacy == nil || legacy.Channel == nil {
		t.Fatalf("legacy projection=%+v err=%v", legacy, err)
	}

	task := &model.SiteTask{ID: newSiteTaskID(), Kind: "model_refresh", Status: model.SiteTaskStatusRunning}
	srv.siteControl.refreshAccount(ctx, task, account.ID, true)
	if task.Status != model.SiteTaskStatusSuccess {
		t.Fatalf("task=%+v", task)
	}
	channel, err := srv.store.GetConfig(ctx, legacy.Channel.ID)
	if err != nil {
		t.Fatal(err)
	}
	if !channel.URLs[0].UsesAutomaticProtocolDetection() {
		t.Fatalf("updated protocols=%v, want automatic negotiation", channel.URLs[0].Protocols)
	}
}

func TestCreateSub2APILegacyCookieInputStoresValidatedAccessToken(t *testing.T) {
	var identityCalls, keyDiscoveryCalls, unexpectedCalls, nonGETCalls atomic.Int32
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		if r.Header.Get("Authorization") != "Bearer sub2-jwt" {
			t.Error("legacy cookie was not normalized into the expected bearer authorization")
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		if r.Method != http.MethodGet {
			nonGETCalls.Add(1)
			w.WriteHeader(http.StatusMethodNotAllowed)
			return
		}
		switch r.URL.Path {
		case "/api/v1/auth/me":
			identityCalls.Add(1)
			_, _ = w.Write([]byte(`{"code":"0","message":"ok","data":{"id":17,"username":"sub-user","balance":"8.5"}}`))
		case "/api/v1/keys":
			keyDiscoveryCalls.Add(1)
			_, _ = w.Write([]byte(`{"code":"0","message":"ok","data":{"records":[{"apiKey":"sk-sub2","enabled":true}]}}`))
		default:
			unexpectedCalls.Add(1)
			http.NotFound(w, r)
		}
	}))
	defer upstream.Close()

	srv := newInMemoryServer(t)
	cipher, err := credential.New([]byte("0123456789abcdef0123456789abcdef"), "sub2-cookie-normalization-test")
	if err != nil {
		t.Fatal(err)
	}
	srv.siteControl.cipher = cipher
	srv.siteControl.registry = provider.NewRegistry(provider.NewSub2API(provider.ClientFactory{AllowPrivate: true}))
	ctx := context.Background()
	site, err := srv.store.CreateSite(ctx, &model.Site{Name: "Sub2", Platform: model.SitePlatformSub2API, BaseURL: upstream.URL, Enabled: true, Timezone: "Asia/Shanghai", TagsJSON: "[]"})
	if err != nil {
		t.Fatal(err)
	}
	account, err := srv.siteControl.createAccount(ctx, site.ID, accountCreateRequest{
		Label: "main", CredentialType: model.CredentialTypeCookie,
		Credential: provider.Credentials{Cookie: "Bearer sub2-jwt"},
	})
	if err != nil {
		t.Fatal(err)
	}
	if account.CredentialType != model.CredentialTypeAccessToken || account.AutoCheckin {
		t.Fatal("legacy cookie account must use access-token credentials without auto-checkin")
	}
	stored, err := srv.siteControl.credentials(account)
	if err != nil || stored.AccessToken != "sub2-jwt" || stored.Cookie != "" || stored.UserID != 17 || stored.APIKey != "" {
		t.Fatal("stored credentials must retain the validated normalized access token and identity without a discovered API key")
	}
	if identityCalls.Load() != 1 || keyDiscoveryCalls.Load() != 0 || unexpectedCalls.Load() != 0 || nonGETCalls.Load() != 0 {
		t.Fatalf("creation requests: identity=%d key_discovery=%d unexpected=%d non_get=%d; want 1, 0, 0, 0", identityCalls.Load(), keyDiscoveryCalls.Load(), unexpectedCalls.Load(), nonGETCalls.Load())
	}
}

func TestPreserveCredentialRefreshClearsPreviousManualExpiry(t *testing.T) {
	srv := newInMemoryServer(t)
	cipher, err := credential.New([]byte("0123456789abcdef0123456789abcdef"), "sub2-expiry-clear-test")
	if err != nil {
		t.Fatal(err)
	}
	srv.siteControl.cipher = cipher
	sealed, err := cipher.Seal(provider.Credentials{
		AccessToken:  "access-old",
		RefreshToken: "refresh-old",
		ExpiresAt:    time.Now().Add(48 * time.Hour).UnixMilli(),
	})
	if err != nil {
		t.Fatal(err)
	}
	account := &model.SiteAccount{CredentialCiphertext: sealed, CredentialKeyVersion: cipher.Version()}
	next := &provider.Credentials{AccessToken: "access-new"}

	srv.siteControl.preserveCredentialRefresh(account, next)

	if next.RefreshToken != "refresh-old" {
		t.Fatalf("refresh token=%q, want existing refresh token", next.RefreshToken)
	}
	if next.ExpiresAt != 0 {
		t.Fatalf("expires_at=%d, want 0 so the old manual value is not reused", next.ExpiresAt)
	}
}

func TestSub2APIOpaqueExpiredTokenRefreshesReactively(t *testing.T) {
	var refreshCalls int
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch r.URL.Path {
		case "/api/v1/auth/me":
			if r.Header.Get("Authorization") != "Bearer access-new" {
				w.WriteHeader(http.StatusUnauthorized)
				_, _ = w.Write([]byte(`{"code":"UNAUTHORIZED","message":"token expired"}`))
				return
			}
			_, _ = w.Write([]byte(`{"code":0,"data":{"id":7,"username":"renewed","balance":19.5}}`))
		case "/api/v1/auth/refresh":
			refreshCalls++
			if r.Header.Get("Authorization") != "Bearer access-old" {
				t.Errorf("refresh authorization=%q", r.Header.Get("Authorization"))
			}
			var body map[string]string
			if err := json.NewDecoder(r.Body).Decode(&body); err != nil || body["refresh_token"] != "refresh-old" {
				t.Errorf("refresh body=%v err=%v", body, err)
			}
			_, _ = w.Write([]byte(`{"code":0,"data":{"access_token":"access-new","refresh_token":"refresh-new","expires_in":3600}}`))
		default:
			http.NotFound(w, r)
		}
	}))
	defer upstream.Close()

	srv := newInMemoryServer(t)
	cipher, err := credential.New([]byte("0123456789abcdef0123456789abcdef"), "sub2-reactive-refresh-test")
	if err != nil {
		t.Fatal(err)
	}
	srv.siteControl.cipher = cipher
	srv.siteControl.registry = provider.NewRegistry(provider.NewSub2API(provider.ClientFactory{AllowPrivate: true}))
	ctx := context.Background()
	site, err := srv.store.CreateSite(ctx, &model.Site{Name: "Sub2 refresh", Platform: model.SitePlatformSub2API, BaseURL: upstream.URL, Enabled: true, Timezone: "Asia/Shanghai", TagsJSON: "[]"})
	if err != nil {
		t.Fatal(err)
	}
	sealed, err := cipher.Seal(provider.Credentials{AccessToken: "access-old", RefreshToken: "refresh-old", UserID: 7})
	if err != nil {
		t.Fatal(err)
	}
	account, err := srv.store.CreateSiteAccount(ctx, &model.SiteAccount{
		SiteID: site.ID, Label: "main", CredentialType: model.CredentialTypeAccessToken,
		CredentialCiphertext: sealed, CredentialKeyVersion: cipher.Version(), Enabled: true,
		Status: model.SiteAccountStatusHealthy, BalanceCurrency: "USD", LastRefreshStatus: "unknown", LastCheckinStatus: "unknown",
	})
	if err != nil {
		t.Fatal(err)
	}
	task := &model.SiteTask{ID: newSiteTaskID(), Kind: "refresh", Status: model.SiteTaskStatusRunning, SiteID: site.ID, SiteAccountID: account.ID, ProgressJSON: "{}"}
	if err := srv.store.CreateSiteTask(ctx, task); err != nil {
		t.Fatal(err)
	}
	srv.siteControl.refreshAccount(ctx, task, account.ID, false)
	if task.Status != model.SiteTaskStatusSuccess || refreshCalls != 1 {
		t.Fatalf("task=%+v refreshCalls=%d", task, refreshCalls)
	}
	updated, err := srv.store.GetSiteAccount(ctx, account.ID)
	if err != nil || updated.Balance == nil || *updated.Balance != 19.5 {
		t.Fatalf("account=%+v err=%v", updated, err)
	}
	stored, err := srv.siteControl.credentials(updated)
	if err != nil || stored.AccessToken != "access-new" || stored.RefreshToken != "refresh-new" || stored.ExpiresAt <= time.Now().UnixMilli() {
		t.Fatalf("credentials=%+v err=%v", stored, err)
	}
}

func TestCheckinPersistsBalanceIncrease(t *testing.T) {
	srv := newInMemoryServer(t)
	cipher, err := credential.New([]byte("0123456789abcdef0123456789abcdef"), "checkin-balance-test")
	if err != nil {
		t.Fatal(err)
	}
	adapter := &balanceCheckinAdapter{}
	srv.siteControl.cipher = cipher
	srv.siteControl.registry = provider.NewRegistry(adapter)
	ctx := context.Background()
	site, err := srv.store.CreateSite(ctx, &model.Site{Name: "Balance", Platform: model.SitePlatformNewAPIFamily, BaseURL: "https://balance.example.com", Enabled: true, Timezone: "Asia/Shanghai", TagsJSON: "[]"})
	if err != nil {
		t.Fatal(err)
	}
	sealed, err := cipher.Seal(provider.Credentials{APIKey: "sk-balance"})
	if err != nil {
		t.Fatal(err)
	}
	account, err := srv.store.CreateSiteAccount(ctx, &model.SiteAccount{SiteID: site.ID, Label: "main", CredentialType: model.CredentialTypeAPIKey, CredentialCiphertext: sealed, CredentialKeyVersion: cipher.Version(), Enabled: true, Status: model.SiteAccountStatusHealthy, BalanceCurrency: "CNY", LastRefreshStatus: "unknown", LastCheckinStatus: "unknown"})
	if err != nil {
		t.Fatal(err)
	}
	task := &model.SiteTask{ID: "st_checkin_balance", Kind: "checkin", Status: model.SiteTaskStatusRunning, SiteID: site.ID, SiteAccountID: account.ID, ProgressJSON: "{}"}
	if err := srv.store.CreateSiteTask(ctx, task); err != nil {
		t.Fatal(err)
	}
	srv.siteControl.checkinWithTrigger(ctx, task, account.ID, "manual", "manual:test")

	attempts, err := srv.store.ListCheckinAttempts(ctx, account.ID, 10)
	if err != nil || len(attempts) != 1 {
		t.Fatalf("attempts=%+v err=%v", attempts, err)
	}
	attempt := attempts[0]
	if attempt.Status != provider.CheckinSuccess || attempt.BalanceBefore == nil || *attempt.BalanceBefore != 10 || attempt.BalanceAfter == nil || *attempt.BalanceAfter != 12.5 || attempt.BalanceDelta == nil || *attempt.BalanceDelta != 2.5 || attempt.RewardText != "+2.50 CNY" {
		t.Fatalf("attempt=%+v", attempt)
	}
	updated, err := srv.store.GetSiteAccount(ctx, account.ID)
	if err != nil || updated.Balance == nil || *updated.Balance != 12.5 || updated.LastCheckinStatus != provider.CheckinSuccess {
		t.Fatalf("account=%+v err=%v", updated, err)
	}
	snapshots, err := srv.store.ListSiteAccountBalanceSnapshots(ctx, "", "")
	if err != nil || len(snapshots) != 1 {
		t.Fatalf("balance snapshots=%+v err=%v", snapshots, err)
	}
	if snapshots[0].SiteAccountID != account.ID || snapshots[0].Balance != 12.5 || snapshots[0].Currency != "CNY" {
		t.Fatalf("balance snapshot=%+v", snapshots[0])
	}
	storedTask, err := srv.store.GetSiteTask(ctx, task.ID)
	if err != nil || storedTask.Status != model.SiteTaskStatusSuccess {
		t.Fatalf("task=%+v err=%v", storedTask, err)
	}
}

func TestHandleSitesCreatesFirstAPIKeyAccountInSameRequest(t *testing.T) {
	srv := newInMemoryServer(t)
	cipher, err := credential.New([]byte("0123456789abcdef0123456789abcdef"), "site-create-test")
	if err != nil {
		t.Fatal(err)
	}
	srv.siteControl.cipher = cipher
	request := newJSONRequest(t, http.MethodPost, "/admin/sites", map[string]any{
		"name": "Primary", "base_url": "https://primary.example.com", "platform": model.SitePlatformNewAPIFamily, "timezone": "Asia/Shanghai",
		"account": map[string]any{
			"label": "main", "credential_type": model.CredentialTypeAPIKey,
			"credential": map[string]any{"api_key": "sk-first-account"},
			"enabled":    true, "auto_checkin": true, "auto_refresh": true,
		},
	})
	c, recorder := newTestContext(t, request)
	srv.siteControl.handleSites(c)
	if recorder.Code != http.StatusCreated {
		t.Fatalf("status=%d body=%s", recorder.Code, recorder.Body.String())
	}
	sites, err := srv.store.ListSites(context.Background(), model.SiteListFilter{})
	if err != nil || len(sites) != 1 {
		t.Fatalf("sites=%+v err=%v", sites, err)
	}
	accounts, err := srv.store.ListSiteAccounts(context.Background(), sites[0].ID, false)
	if err != nil || len(accounts) != 1 {
		t.Fatalf("accounts=%+v err=%v", accounts, err)
	}
	if accounts[0].Label != "main" || accounts[0].CredentialType != model.CredentialTypeAPIKey {
		t.Fatalf("unexpected account: %+v", accounts[0])
	}
	if accounts[0].AutoCheckin || accounts[0].AutoRefresh || strings.Contains(accounts[0].CredentialCiphertext, "sk-first-account") {
		t.Fatalf("API key account was not normalized and encrypted: %+v", accounts[0])
	}
}

func TestModelRefreshAutomaticallyCreatesProjectedChannel(t *testing.T) {
	srv := newInMemoryServer(t)
	cipher, err := credential.New([]byte("0123456789abcdef0123456789abcdef"), "projection-test")
	if err != nil {
		t.Fatal(err)
	}
	srv.siteControl.cipher = cipher
	srv.siteControl.registry = provider.NewRegistry(projectionTestAdapter{})
	ctx := context.Background()
	site, err := srv.store.CreateSite(ctx, &model.Site{Name: "Primary", Platform: model.SitePlatformNewAPIFamily, BaseURL: "https://primary.example.com", Enabled: true, Timezone: "Asia/Shanghai", TagsJSON: "[]"})
	if err != nil {
		t.Fatal(err)
	}
	account, err := srv.siteControl.createAccount(ctx, site.ID, accountCreateRequest{Label: "main", CredentialType: model.CredentialTypeAPIKey, Credential: provider.Credentials{APIKey: "sk-projected"}})
	if err != nil {
		t.Fatal(err)
	}
	task := &model.SiteTask{ID: "st_projection", Kind: "model_refresh", Status: model.SiteTaskStatusRunning}
	srv.siteControl.refreshAccount(ctx, task, account.ID, true)
	if task.Status != model.SiteTaskStatusSuccess {
		t.Fatalf("task=%+v", task)
	}
	bindings, err := srv.store.ListSiteChannelBindings(ctx)
	if err != nil || len(bindings) != 1 || bindings[0].SiteAccountID != account.ID || bindings[0].ChannelID == 0 {
		t.Fatalf("bindings=%+v err=%v", bindings, err)
	}
	channel, err := srv.store.GetConfig(ctx, bindings[0].ChannelID)
	if err != nil || channel.Name != "Primary / main" || len(channel.ModelEntries) != 1 || channel.ModelEntries[0].Model != "gpt-5" {
		t.Fatalf("channel=%+v err=%v", channel, err)
	}
	keys, err := srv.store.GetAPIKeys(ctx, channel.ID)
	if err != nil || len(keys) != 1 || keys[0].APIKey != "sk-projected" {
		t.Fatalf("keys=%+v err=%v", keys, err)
	}
	request := newJSONRequest(t, http.MethodGet, "/admin/site-channel-bindings", nil)
	c, recorder := newTestContext(t, request)
	srv.siteControl.handleSiteChannelBindings(c)
	if recorder.Code != http.StatusOK || !strings.Contains(recorder.Body.String(), fmt.Sprintf(`"site_account_id":%d`, account.ID)) || !strings.Contains(recorder.Body.String(), fmt.Sprintf(`"channel_id":%d`, channel.ID)) {
		t.Fatalf("status=%d body=%s", recorder.Code, recorder.Body.String())
	}
}

func TestModelRefreshInvalidatesRoutingCacheAndProxiesImmediately(t *testing.T) {
	var upstreamCalls int
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/v1/models":
			if r.Header.Get("Authorization") != "Bearer sk-projected-live" {
				w.WriteHeader(http.StatusUnauthorized)
				_, _ = w.Write([]byte(`{"error":{"message":"invalid key"}}`))
				return
			}
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{"data":[{"id":"gpt-live"}]}`))
		case "/v1/chat/completions":
			upstreamCalls++
			if r.Header.Get("Authorization") != "Bearer sk-projected-live" {
				t.Errorf("authorization=%q", r.Header.Get("Authorization"))
			}
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{"id":"chat-live","object":"chat.completion","model":"gpt-live","choices":[{"index":0,"message":{"role":"assistant","content":"ok"},"finish_reason":"stop"}],"usage":{"prompt_tokens":11,"completion_tokens":3,"total_tokens":14}}`))
		default:
			http.NotFound(w, r)
		}
	}))
	defer upstream.Close()

	srv := newInMemoryServer(t)
	srv.client = upstream.Client()
	cipher, err := credential.New([]byte("0123456789abcdef0123456789abcdef"), "projection-live-test")
	if err != nil {
		t.Fatal(err)
	}
	srv.siteControl.cipher = cipher
	srv.siteControl.registry = provider.NewRegistry(provider.NewOpenAICompatible(provider.ClientFactory{AllowPrivate: true}))
	ctx := context.Background()

	// Warm the empty channel snapshot first. Without explicit invalidation, a
	// newly projected channel remains invisible to the router until cache TTL.
	if channels, getErr := srv.getEnabledChannelsSnapshotByModel(ctx, "gpt-live"); getErr != nil || len(channels) != 0 {
		t.Fatalf("warm channels=%+v err=%v", channels, getErr)
	}

	site, err := srv.store.CreateSite(ctx, &model.Site{Name: "Live", Platform: model.SitePlatformOpenAICompatible, BaseURL: upstream.URL + "/v1", Enabled: true, Timezone: "Asia/Shanghai", TagsJSON: "[]"})
	if err != nil {
		t.Fatal(err)
	}
	account, err := srv.siteControl.createAccount(ctx, site.ID, accountCreateRequest{Label: "main", CredentialType: model.CredentialTypeAPIKey, Credential: provider.Credentials{APIKey: "sk-projected-live"}})
	if err != nil {
		t.Fatal(err)
	}
	task := &model.SiteTask{ID: newSiteTaskID(), Kind: "model_refresh", Status: model.SiteTaskStatusRunning}
	srv.siteControl.refreshAccount(ctx, task, account.ID, true)
	if task.Status != model.SiteTaskStatusSuccess {
		t.Fatalf("task=%+v", task)
	}

	injectAPIToken(srv.authService, "test-api-key", 0, 1)
	gin.SetMode(gin.TestMode)
	engine := gin.New()
	srv.SetupRoutes(engine)
	response := doProxyRequest(t, engine, "/v1/chat/completions", map[string]any{
		"model":    "gpt-live",
		"messages": []map[string]string{{"role": "user", "content": "hello"}},
	}, nil)
	if response.Code != http.StatusOK {
		t.Fatalf("status=%d body=%s", response.Code, response.Body.String())
	}
	if upstreamCalls != 1 {
		t.Fatalf("upstream calls=%d, want 1", upstreamCalls)
	}

	entry := waitForProxyLog(t, &proxyTestEnv{server: srv, store: srv.store, engine: engine}, "gpt-live")
	if entry.InputTokens != 11 || entry.OutputTokens != 3 {
		t.Fatalf("tokens=%d/%d, want 11/3", entry.InputTokens, entry.OutputTokens)
	}
}

func TestModelRefreshDoesNotRepeatManagementModelProbeWithRoutingKey(t *testing.T) {
	srv := newInMemoryServer(t)
	cipher, err := credential.New([]byte("0123456789abcdef0123456789abcdef"), "projection-management-test")
	if err != nil {
		t.Fatal(err)
	}
	srv.siteControl.cipher = cipher
	srv.siteControl.registry = provider.NewRegistry(managementProjectionTestAdapter{})
	ctx := context.Background()
	site, err := srv.store.CreateSite(ctx, &model.Site{Name: "Management", Platform: model.SitePlatformNewAPIFamily, BaseURL: "https://management.example.com", Enabled: true, Timezone: "Asia/Shanghai", TagsJSON: "[]"})
	if err != nil {
		t.Fatal(err)
	}
	account, err := srv.siteControl.createAccount(ctx, site.ID, accountCreateRequest{Label: "main", CredentialType: model.CredentialTypeAccessToken, Credential: provider.Credentials{AccessToken: "system-token", UserID: 42}})
	if err != nil {
		t.Fatal(err)
	}
	task := &model.SiteTask{ID: "st_management_projection", Kind: "model_refresh", Status: model.SiteTaskStatusRunning}
	srv.siteControl.refreshAccount(ctx, task, account.ID, true)
	if task.Status != model.SiteTaskStatusSuccess {
		t.Fatalf("task=%+v", task)
	}
	bindings, err := srv.store.ListSiteChannelBindings(ctx)
	if err != nil || len(bindings) != 1 || bindings[0].ChannelID == 0 {
		t.Fatalf("bindings=%+v err=%v", bindings, err)
	}
}

func TestModelRefreshProjectsEachRoutingKeyAndDeactivatesRemovedKeys(t *testing.T) {
	srv := newInMemoryServer(t)
	cipher, err := credential.New([]byte("0123456789abcdef0123456789abcdef"), "multi-key-projection-test")
	if err != nil {
		t.Fatal(err)
	}
	srv.siteControl.cipher = cipher
	adapter := &multiKeyProjectionTestAdapter{keys: []provider.RoutingKeySnapshot{
		{ID: "alpha", Name: "Alpha key", Group: "team-a", Models: []string{"gpt-5"}, Key: "sk-alpha", Enabled: true},
		{ID: "beta", Name: "Beta key", Group: "team-b", Models: []string{"claude-3"}, Key: "sk-beta", Enabled: true},
	}}
	srv.siteControl.registry = provider.NewRegistry(adapter)
	ctx := context.Background()
	site, err := srv.store.CreateSite(ctx, &model.Site{Name: "Multi", Platform: model.SitePlatformNewAPIFamily, BaseURL: "https://multi.example.com", Enabled: true, Timezone: "Asia/Shanghai", TagsJSON: "[]"})
	if err != nil {
		t.Fatal(err)
	}
	account, err := srv.siteControl.createAccount(ctx, site.ID, accountCreateRequest{Label: "admin", CredentialType: model.CredentialTypeAccessToken, Credential: provider.Credentials{AccessToken: "system-token", UserID: 7}})
	if err != nil {
		t.Fatal(err)
	}
	refresh := func() *model.SiteTask {
		task := &model.SiteTask{ID: newSiteTaskID(), Kind: "model_refresh", Status: model.SiteTaskStatusRunning}
		srv.siteControl.refreshAccount(ctx, task, account.ID, true)
		return task
	}
	if task := refresh(); task.Status != model.SiteTaskStatusSuccess {
		t.Fatalf("first refresh task=%+v", task)
	}
	bindings, err := srv.store.ListSiteChannelBindings(ctx)
	if err != nil || len(bindings) != 2 {
		t.Fatalf("bindings=%+v err=%v, want two key projections", bindings, err)
	}
	seenKeys := map[string]bool{}
	expectedModels := map[string]string{"sk-alpha": "gpt-5", "sk-beta": "claude-3"}
	for _, binding := range bindings {
		if binding.ChannelID == 0 || !strings.HasPrefix(binding.ProjectionKey, "key:") {
			t.Fatalf("unexpected binding=%+v", binding)
		}
		channel, getErr := srv.store.GetConfig(ctx, binding.ChannelID)
		if getErr != nil {
			t.Fatal(getErr)
		}
		keys, keyErr := srv.store.GetAPIKeys(ctx, channel.ID)
		if keyErr != nil || len(keys) != 1 {
			t.Fatalf("channel=%+v keys=%+v err=%v", channel, keys, keyErr)
		}
		seenKeys[keys[0].APIKey] = true
		if len(channel.ModelEntries) != 1 || channel.ModelEntries[0].Model != expectedModels[keys[0].APIKey] {
			t.Fatalf("channel %q models=%+v", channel.Name, channel.ModelEntries)
		}
	}
	if !seenKeys["sk-alpha"] || !seenKeys["sk-beta"] {
		t.Fatalf("projected keys=%v", seenKeys)
	}
	if task := refresh(); task.Status != model.SiteTaskStatusSuccess {
		t.Fatalf("second refresh task=%+v", task)
	}
	bindingsAgain, err := srv.store.ListSiteChannelBindings(ctx)
	if err != nil || len(bindingsAgain) != 2 {
		t.Fatalf("second sync bindings=%+v err=%v", bindingsAgain, err)
	}
	var alphaChannelID int64
	for _, binding := range bindingsAgain {
		if binding.ProjectionKey == "key:alpha" {
			alphaChannelID = binding.ChannelID
		}
	}
	if alphaChannelID == 0 {
		t.Fatal("alpha projection channel was not recorded")
	}

	adapter.keys[0].Name = "Alpha renamed"
	adapter.keys[0].Group = "team-a-renamed"
	adapter.keys[0].Models = []string{"gpt-5.1"}
	adapter.keys[0].Key = "sk-alpha-updated"
	if task := refresh(); task.Status != model.SiteTaskStatusSuccess {
		t.Fatalf("update refresh task=%+v", task)
	}
	updatedAlpha, err := srv.store.GetConfig(ctx, alphaChannelID)
	if err != nil {
		t.Fatal(err)
	}
	if updatedAlpha.Name != "Multi / admin / team-a-renamed / Alpha renamed" {
		t.Fatalf("updated alpha name=%q", updatedAlpha.Name)
	}
	if len(updatedAlpha.ModelEntries) != 1 || updatedAlpha.ModelEntries[0].Model != "gpt-5.1" {
		t.Fatalf("updated alpha models=%+v", updatedAlpha.ModelEntries)
	}
	updatedAlphaKeys, err := srv.store.GetAPIKeys(ctx, alphaChannelID)
	if err != nil || len(updatedAlphaKeys) != 1 || updatedAlphaKeys[0].APIKey != "sk-alpha-updated" {
		t.Fatalf("updated alpha keys=%+v err=%v", updatedAlphaKeys, err)
	}

	adapter.keys = adapter.keys[:1]
	if task := refresh(); task.Status != model.SiteTaskStatusSuccess {
		t.Fatalf("removal refresh task=%+v", task)
	}
	bindingsAfterRemoval, err := srv.store.ListSiteChannelBindings(ctx)
	if err != nil || len(bindingsAfterRemoval) != 2 {
		t.Fatalf("after removal bindings=%+v err=%v, want active and historical projections", bindingsAfterRemoval, err)
	}
	var removedChannelID int64
	for _, binding := range bindings {
		if binding.ProjectionKey == "key:beta" {
			removedChannelID = binding.ChannelID
		}
	}
	if removedChannelID == 0 {
		t.Fatal("removed key channel was not recorded")
	}
	if channel, getErr := srv.store.GetConfig(ctx, removedChannelID); getErr != nil || channel.Enabled {
		t.Fatalf("removed key channel=%+v err=%v, want retained disabled", channel, getErr)
	}

	adapter.keys = nil
	if task := refresh(); task.Status != model.SiteTaskStatusSuccess {
		t.Fatalf("empty upstream refresh task=%+v", task)
	}
	bindingsAfterEmpty, err := srv.store.ListSiteChannelBindings(ctx)
	if err != nil || len(bindingsAfterEmpty) != 2 {
		t.Fatalf("after empty upstream bindings=%+v err=%v, want historical projections", bindingsAfterEmpty, err)
	}
	for _, binding := range bindingsAfterEmpty {
		channel, getErr := srv.store.GetConfig(ctx, binding.ChannelID)
		if getErr != nil || channel.Enabled || binding.Status != "inactive" {
			t.Fatalf("removed channel=%+v binding=%+v err=%v", channel, binding, getErr)
		}
	}
}

func TestModelRefreshDiscoversModelsWithEachRoutingKey(t *testing.T) {
	srv := newInMemoryServer(t)
	cipher, err := credential.New([]byte("0123456789abcdef0123456789abcdef"), "per-key-model-test")
	if err != nil {
		t.Fatal(err)
	}
	srv.siteControl.cipher = cipher
	adapter := &multiKeyProjectionTestAdapter{
		keys: []provider.RoutingKeySnapshot{
			{ID: "free", Name: "Free", Group: "free", Protocols: []string{"anthropic"}, Key: "sk-free", Models: []string{"shared-management-model"}, Enabled: true},
			{ID: "pro", Name: "Pro", Group: "pro", Key: "sk-pro", Models: []string{"shared-management-model"}, Enabled: true},
		},
		modelsByKey: map[string][]string{
			"sk-free": {"gpt-free"},
			"sk-pro":  {"gpt-pro", "claude-pro"},
		},
	}
	srv.siteControl.registry = provider.NewRegistry(adapter)
	ctx := context.Background()
	site, err := srv.store.CreateSite(ctx, &model.Site{Name: "Grouped", Platform: model.SitePlatformNewAPIFamily, BaseURL: "https://grouped.example.com/v1", Enabled: true, Timezone: "Asia/Shanghai", TagsJSON: "[]"})
	if err != nil {
		t.Fatal(err)
	}
	account, err := srv.siteControl.createAccount(ctx, site.ID, accountCreateRequest{Label: "admin", CredentialType: model.CredentialTypeAccessToken, Credential: provider.Credentials{AccessToken: "system-token", UserID: 7}})
	if err != nil {
		t.Fatal(err)
	}
	task := &model.SiteTask{ID: newSiteTaskID(), Kind: "model_refresh", Status: model.SiteTaskStatusRunning}
	srv.siteControl.refreshAccount(ctx, task, account.ID, true)
	if task.Status != model.SiteTaskStatusSuccess {
		t.Fatalf("task=%+v", task)
	}
	bindings, err := srv.store.ListSiteChannelBindings(ctx)
	if err != nil || len(bindings) != 2 {
		t.Fatalf("bindings=%+v err=%v", bindings, err)
	}
	want := map[string][]string{"sk-free": {"gpt-free"}, "sk-pro": {"claude-pro", "gpt-pro"}}
	for _, binding := range bindings {
		channel, getErr := srv.store.GetConfig(ctx, binding.ChannelID)
		if getErr != nil {
			t.Fatal(getErr)
		}
		keys, keyErr := srv.store.GetAPIKeys(ctx, channel.ID)
		if keyErr != nil || len(keys) != 1 {
			t.Fatalf("keys=%+v err=%v", keys, keyErr)
		}
		if channel.URLs[0].RuntimeURL() != "https://grouped.example.com" {
			t.Fatalf("routing url=%q", channel.URLs[0].RuntimeURL())
		}
		if keys[0].APIKey == "sk-free" && !slices.Equal(channel.URLs[0].Protocols, []string{"anthropic"}) {
			t.Fatalf("routing protocols=%v", channel.URLs[0].Protocols)
		}
		got := make([]string, 0, len(channel.ModelEntries))
		for _, entry := range channel.ModelEntries {
			got = append(got, entry.Model)
		}
		slices.Sort(got)
		if !slices.Equal(got, want[keys[0].APIKey]) {
			t.Fatalf("key=%s models=%v want=%v", keys[0].APIKey, got, want[keys[0].APIKey])
		}
	}
}

func TestModelRefreshUsesTokenRestrictionsWhenModelEndpointIsUnscopedAndTracksChanges(t *testing.T) {
	srv := newInMemoryServer(t)
	cipher, err := credential.New([]byte("0123456789abcdef0123456789abcdef"), "unscoped-model-endpoint-test")
	if err != nil {
		t.Fatal(err)
	}
	srv.siteControl.cipher = cipher
	allModels := []string{"gpt-free", "gpt-pro", "claude-pro", "extra-1", "extra-2", "extra-3", "extra-4", "extra-5"}
	adapter := &multiKeyProjectionTestAdapter{
		keys: []provider.RoutingKeySnapshot{
			{ID: "free", Name: "Free key", Group: "free", Models: []string{"gpt-free"}, Key: "sk-free", Enabled: true},
			{ID: "pro", Name: "Pro key", Group: "pro", Models: []string{"gpt-pro", "claude-pro"}, Key: "sk-pro", Enabled: true},
		},
		modelsByKey: map[string][]string{"sk-free": allModels, "sk-pro": allModels},
	}
	srv.siteControl.registry = provider.NewRegistry(adapter)
	ctx := context.Background()
	site, err := srv.store.CreateSite(ctx, &model.Site{Name: "Grouped", Platform: model.SitePlatformNewAPIFamily, BaseURL: "https://grouped.example.com", Enabled: true, Timezone: "Asia/Shanghai", TagsJSON: "[]"})
	if err != nil {
		t.Fatal(err)
	}
	account, err := srv.siteControl.createAccount(ctx, site.ID, accountCreateRequest{Label: "admin", CredentialType: model.CredentialTypeAccessToken, Credential: provider.Credentials{AccessToken: "system-token", UserID: 7}})
	if err != nil {
		t.Fatal(err)
	}
	sync := func() *model.SiteTask {
		task := &model.SiteTask{ID: newSiteTaskID(), Kind: "model_refresh", Status: model.SiteTaskStatusRunning}
		srv.siteControl.refreshAccount(ctx, task, account.ID, true)
		return task
	}
	if task := sync(); task.Status != model.SiteTaskStatusSuccess {
		t.Fatalf("first sync=%+v", task)
	}
	assertProjectedModelsByKey(t, ctx, srv, map[string][]string{"sk-free": {"gpt-free"}, "sk-pro": {"claude-pro", "gpt-pro"}})

	adapter.keys[0].Group = "starter"
	adapter.keys[0].Models = []string{"gpt-free-v2"}
	adapter.modelsByKey["sk-free"] = allModels
	if task := sync(); task.Status != model.SiteTaskStatusSuccess {
		t.Fatalf("second sync=%+v", task)
	}
	assertProjectedModelsByKey(t, ctx, srv, map[string][]string{"sk-free": {"gpt-free-v2"}, "sk-pro": {"claude-pro", "gpt-pro"}})
}

func TestModelRefreshContinuesAfterOneRoutingKeyModelFailure(t *testing.T) {
	srv := newInMemoryServer(t)
	cipher, err := credential.New([]byte("0123456789abcdef0123456789abcdef"), "partial-key-sync-test")
	if err != nil {
		t.Fatal(err)
	}
	srv.siteControl.cipher = cipher
	adapter := &multiKeyProjectionTestAdapter{
		keys: []provider.RoutingKeySnapshot{
			{ID: "good", Name: "Good", Group: "good", Key: "sk-good", Enabled: true},
			{ID: "bad", Name: "Bad", Group: "bad", Key: "sk-bad", Enabled: true},
		},
		modelsByKey: map[string][]string{"sk-good": {"gpt-good"}},
		errorsByKey: map[string]error{"sk-bad": &provider.Error{Code: provider.CodeExpired, Message: "provider credential was rejected"}},
	}
	srv.siteControl.registry = provider.NewRegistry(adapter)
	ctx := context.Background()
	site, err := srv.store.CreateSite(ctx, &model.Site{Name: "Partial", Platform: model.SitePlatformNewAPIFamily, BaseURL: "https://partial.example.com", Enabled: true, Timezone: "Asia/Shanghai", TagsJSON: "[]"})
	if err != nil {
		t.Fatal(err)
	}
	account, err := srv.siteControl.createAccount(ctx, site.ID, accountCreateRequest{Label: "admin", CredentialType: model.CredentialTypeAccessToken, Credential: provider.Credentials{AccessToken: "system-token", UserID: 7}})
	if err != nil {
		t.Fatal(err)
	}
	task := &model.SiteTask{ID: newSiteTaskID(), Kind: "model_refresh", Status: model.SiteTaskStatusRunning}
	srv.siteControl.refreshAccount(ctx, task, account.ID, true)
	if task.Status != model.SiteTaskStatusPartial || !strings.Contains(task.Error, "bad") {
		t.Fatalf("task=%+v", task)
	}
	if strings.Contains(task.Error, "expired") || !strings.Contains(task.Error, provider.CodeRequestFailed) {
		t.Fatalf("routing-key rejection was misclassified as management credential expiry: %+v", task)
	}
	assertProjectedModelsByKey(t, ctx, srv, map[string][]string{"sk-good": {"gpt-good"}})
}

func TestModelRefreshFallsBackToManagementModelsForEachRoutingGroup(t *testing.T) {
	srv := newInMemoryServer(t)
	cipher, err := credential.New([]byte("0123456789abcdef0123456789abcdef"), "group-fallback-sync-test")
	if err != nil {
		t.Fatal(err)
	}
	srv.siteControl.cipher = cipher
	endpointErr := &provider.Error{Code: provider.CodeUnsupported, Message: "model endpoint unavailable for this credential"}
	adapter := &groupFallbackProjectionTestAdapter{
		multiKeyProjectionTestAdapter: multiKeyProjectionTestAdapter{
			keys: []provider.RoutingKeySnapshot{
				{ID: "coding", Name: "Coding", Group: "coding", Key: "sk-coding", Enabled: true},
				{ID: "general", Name: "General", Group: "default", Key: "sk-general", Enabled: true},
			},
			errorsByKey: map[string]error{"sk-coding": endpointErr, "sk-general": endpointErr},
		},
		modelsByGroup: map[string][]string{
			"coding":  {"claude-sonnet-4-5", "gpt-5-codex"},
			"default": {"gpt-4.1"},
		},
	}
	srv.siteControl.registry = provider.NewRegistry(adapter)
	ctx := context.Background()
	site, err := srv.store.CreateSite(ctx, &model.Site{Name: "Grouped fallback", Platform: model.SitePlatformNewAPIFamily, BaseURL: "https://group-fallback.example.com", Enabled: true, Timezone: "Asia/Shanghai", TagsJSON: "[]"})
	if err != nil {
		t.Fatal(err)
	}
	account, err := srv.siteControl.createAccount(ctx, site.ID, accountCreateRequest{Label: "admin", CredentialType: model.CredentialTypeAccessToken, Credential: provider.Credentials{AccessToken: "system-token", UserID: 42}})
	if err != nil {
		t.Fatal(err)
	}
	task := &model.SiteTask{ID: newSiteTaskID(), Kind: "model_refresh", Status: model.SiteTaskStatusRunning}
	srv.siteControl.refreshAccount(ctx, task, account.ID, true)
	if task.Status != model.SiteTaskStatusSuccess {
		t.Fatalf("task=%+v", task)
	}
	assertProjectedModelsByKey(t, ctx, srv, map[string][]string{
		"sk-coding":  {"claude-sonnet-4-5", "gpt-5-codex"},
		"sk-general": {"gpt-4.1"},
	})
}

func TestModelRefreshPrefersManagementGroupModelsOverSharedKeyEndpoint(t *testing.T) {
	srv := newInMemoryServer(t)
	cipher, err := credential.New([]byte("0123456789abcdef0123456789abcdef"), "group-scope-sync-test")
	if err != nil {
		t.Fatal(err)
	}
	srv.siteControl.cipher = cipher
	shared := []string{"gpt-coding", "claude-coding", "gpt-general", "extra-1", "extra-2"}
	adapter := &groupFallbackProjectionTestAdapter{
		multiKeyProjectionTestAdapter: multiKeyProjectionTestAdapter{
			keys: []provider.RoutingKeySnapshot{
				{ID: "coding", Group: "coding", Key: "sk-coding", Enabled: true},
				{ID: "general", Group: "default", Key: "sk-general", Enabled: true},
			},
			modelsByKey: map[string][]string{"sk-coding": shared, "sk-general": shared},
		},
		modelsByGroup: map[string][]string{
			"coding":  {"claude-coding", "gpt-coding"},
			"default": {"gpt-general"},
		},
	}
	srv.siteControl.registry = provider.NewRegistry(adapter)
	ctx := context.Background()
	site, err := srv.store.CreateSite(ctx, &model.Site{Name: "Scoped fallback", Platform: model.SitePlatformNewAPIFamily, BaseURL: "https://group-scope.example.com", Enabled: true, Timezone: "Asia/Shanghai", TagsJSON: "[]"})
	if err != nil {
		t.Fatal(err)
	}
	account, err := srv.siteControl.createAccount(ctx, site.ID, accountCreateRequest{Label: "admin", CredentialType: model.CredentialTypeAccessToken, Credential: provider.Credentials{AccessToken: "system-token", UserID: 42}})
	if err != nil {
		t.Fatal(err)
	}
	task := &model.SiteTask{ID: newSiteTaskID(), Kind: "model_refresh", Status: model.SiteTaskStatusRunning}
	srv.siteControl.refreshAccount(ctx, task, account.ID, true)
	if task.Status != model.SiteTaskStatusSuccess {
		t.Fatalf("task=%+v", task)
	}
	assertProjectedModelsByKey(t, ctx, srv, map[string][]string{
		"sk-coding":  {"claude-coding", "gpt-coding"},
		"sk-general": {"gpt-general"},
	})
}

func TestModelRefreshPrefersManagementGroupModelsWhenTokenSnapshotsAreAlsoUnscoped(t *testing.T) {
	srv := newInMemoryServer(t)
	cipher, err := credential.New([]byte("0123456789abcdef0123456789abcdef"), "group-snapshot-scope-sync-test")
	if err != nil {
		t.Fatal(err)
	}
	srv.siteControl.cipher = cipher
	shared := []string{"gpt-coding", "claude-coding", "gpt-general", "extra-1", "extra-2"}
	adapter := &groupFallbackProjectionTestAdapter{
		multiKeyProjectionTestAdapter: multiKeyProjectionTestAdapter{
			keys: []provider.RoutingKeySnapshot{
				{ID: "coding", Group: "coding", Models: shared, Key: "sk-coding", Enabled: true},
				{ID: "general", Group: "default", Models: shared, Key: "sk-general", Enabled: true},
			},
			modelsByKey: map[string][]string{"sk-coding": shared, "sk-general": shared},
		},
		modelsByGroup: map[string][]string{
			"coding":  {"claude-coding", "gpt-coding"},
			"default": {"gpt-general"},
		},
	}
	srv.siteControl.registry = provider.NewRegistry(adapter)
	ctx := context.Background()
	site, err := srv.store.CreateSite(ctx, &model.Site{Name: "Scoped snapshots", Platform: model.SitePlatformNewAPIFamily, BaseURL: "https://group-snapshot.example.com", Enabled: true, Timezone: "Asia/Shanghai", TagsJSON: "[]"})
	if err != nil {
		t.Fatal(err)
	}
	account, err := srv.siteControl.createAccount(ctx, site.ID, accountCreateRequest{Label: "admin", CredentialType: model.CredentialTypeAccessToken, Credential: provider.Credentials{AccessToken: "system-token", UserID: 42}})
	if err != nil {
		t.Fatal(err)
	}
	task := &model.SiteTask{ID: newSiteTaskID(), Kind: "model_refresh", Status: model.SiteTaskStatusRunning}
	srv.siteControl.refreshAccount(ctx, task, account.ID, true)
	if task.Status != model.SiteTaskStatusSuccess {
		t.Fatalf("task=%+v", task)
	}
	assertProjectedModelsByKey(t, ctx, srv, map[string][]string{
		"sk-coding":  {"claude-coding", "gpt-coding"},
		"sk-general": {"gpt-general"},
	})
}

func TestSub2APIModelRefreshKeepsTokenGroupModelsWhenKeyEndpointsAreShared(t *testing.T) {
	srv := newInMemoryServer(t)
	cipher, err := credential.New([]byte("0123456789abcdef0123456789abcdef"), "sub2-group-scope-sync-test")
	if err != nil {
		t.Fatal(err)
	}
	srv.siteControl.cipher = cipher
	shared := []string{"gpt-5-codex", "claude-code", "gpt-image-1"}
	adapter := &sub2ProjectionTestAdapter{multiKeyProjectionTestAdapter{
		keys: []provider.RoutingKeySnapshot{
			{ID: "11", Group: "Coding", Models: []string{"gpt-5-codex", "claude-code"}, Key: "sk-sub2-coding", Enabled: true},
			{ID: "12", Group: "Image", Models: []string{"gpt-image-1"}, Key: "sk-sub2-image", Enabled: true},
		},
		modelsByKey: map[string][]string{"sk-sub2-coding": shared, "sk-sub2-image": shared},
	}}
	srv.siteControl.registry = provider.NewRegistry(adapter)
	ctx := context.Background()
	site, err := srv.store.CreateSite(ctx, &model.Site{Name: "Sub2 scoped", Platform: model.SitePlatformSub2API, BaseURL: "https://sub2-scope.example.com", Enabled: true, Timezone: "Asia/Shanghai", TagsJSON: "[]"})
	if err != nil {
		t.Fatal(err)
	}
	account, err := srv.siteControl.createAccount(ctx, site.ID, accountCreateRequest{Label: "admin", CredentialType: model.CredentialTypeAccessToken, Credential: provider.Credentials{AccessToken: "sub2-jwt"}})
	if err != nil {
		t.Fatal(err)
	}
	task := &model.SiteTask{ID: newSiteTaskID(), Kind: "model_refresh", Status: model.SiteTaskStatusRunning}
	srv.siteControl.refreshAccount(ctx, task, account.ID, true)
	if task.Status != model.SiteTaskStatusSuccess {
		t.Fatalf("task=%+v", task)
	}
	assertProjectedModelsByKey(t, ctx, srv, map[string][]string{
		"sk-sub2-coding": {"claude-code", "gpt-5-codex"},
		"sk-sub2-image":  {"gpt-image-1"},
	})
}

func assertProjectedModelsByKey(t *testing.T, ctx context.Context, srv *Server, want map[string][]string) {
	t.Helper()
	bindings, err := srv.store.ListSiteChannelBindings(ctx)
	if err != nil {
		t.Fatal(err)
	}
	got := make(map[string][]string)
	for _, binding := range bindings {
		if binding.Status != "active" || binding.ChannelID == 0 {
			continue
		}
		channel, getErr := srv.store.GetConfig(ctx, binding.ChannelID)
		if getErr != nil {
			t.Fatal(getErr)
		}
		keys, keyErr := srv.store.GetAPIKeys(ctx, channel.ID)
		if keyErr != nil || len(keys) != 1 {
			t.Fatalf("channel=%d keys=%+v err=%v", channel.ID, keys, keyErr)
		}
		models := make([]string, 0, len(channel.ModelEntries))
		for _, entry := range channel.ModelEntries {
			models = append(models, entry.Model)
		}
		slices.Sort(models)
		got[keys[0].APIKey] = models
	}
	if len(got) != len(want) {
		t.Fatalf("projected=%v want=%v", got, want)
	}
	for key, expected := range want {
		slices.Sort(expected)
		if !slices.Equal(got[key], expected) {
			t.Fatalf("key=%s models=%v want=%v", key, got[key], expected)
		}
	}
}

func TestPasswordLoginWithCookieSessionCreatesCookieAccount(t *testing.T) {
	srv := newInMemoryServer(t)
	cipher, err := credential.New([]byte("0123456789abcdef0123456789abcdef"), "cookie-login-test")
	if err != nil {
		t.Fatal(err)
	}
	srv.siteControl.cipher = cipher
	srv.siteControl.registry = provider.NewRegistry(cookieLoginAdapter{})
	ctx := context.Background()
	site, err := srv.store.CreateSite(ctx, &model.Site{Name: "Cookie Site", Platform: model.SitePlatformNewAPIFamily, BaseURL: "https://cookie.example.com", Enabled: true, Timezone: "Asia/Shanghai", TagsJSON: "[]"})
	if err != nil {
		t.Fatal(err)
	}
	account, err := srv.siteControl.createAccount(ctx, site.ID, accountCreateRequest{Label: "login", CredentialType: model.CredentialTypeUsernamePassword, Credential: provider.Credentials{Username: "u", Password: "p"}})
	if err != nil {
		t.Fatal(err)
	}
	if account.CredentialType != model.CredentialTypeCookie {
		t.Fatalf("credential type=%q, want cookie", account.CredentialType)
	}
	credentials, err := srv.siteControl.credentials(account)
	if err != nil || credentials.Cookie != "session=login-cookie" || credentials.UserID != 42 {
		t.Fatalf("credentials=%+v err=%v", credentials, err)
	}
}

func TestHandleSiteAccountPatchReplacesCredentialAndClearsExpiredState(t *testing.T) {
	srv := newInMemoryServer(t)
	cipher, err := credential.New([]byte("0123456789abcdef0123456789abcdef"), "credential-patch-test")
	if err != nil {
		t.Fatal(err)
	}
	srv.siteControl.cipher = cipher
	srv.siteControl.registry = provider.NewRegistry(anyRouterCredentialAdapter{})
	ctx := context.Background()
	site, err := srv.store.CreateSite(ctx, &model.Site{Name: "AnyRouter Patch", Platform: model.SitePlatformAnyRouter, BaseURL: "https://patch.example.com", Enabled: true, Timezone: "Asia/Shanghai", TagsJSON: "[]"})
	if err != nil {
		t.Fatal(err)
	}
	sealed, err := cipher.Seal(provider.Credentials{Cookie: "session=old", UserID: 1})
	if err != nil {
		t.Fatal(err)
	}
	account, err := srv.store.CreateSiteAccount(ctx, &model.SiteAccount{SiteID: site.ID, Label: "main", CredentialType: model.CredentialTypeCookie, CredentialCiphertext: sealed, CredentialKeyVersion: cipher.Version(), Enabled: true, AutoCheckin: true, AutoRefresh: true, Status: model.SiteAccountStatusExpired, LastRefreshStatus: "failed", LastCheckinStatus: "failed", LastError: provider.CodeExpired, ConsecutiveFailures: 3})
	if err != nil {
		t.Fatal(err)
	}
	request := newJSONRequest(t, http.MethodPatch, "/admin/site-accounts/1", map[string]any{
		"credential_type": model.CredentialTypeAccessToken,
		"credential":      map[string]any{"access_token": "system-token-new", "user_id": 42},
	})
	c, recorder := newTestContext(t, request)
	c.Params = append(c.Params, gin.Param{Key: "id", Value: fmt.Sprint(account.ID)})
	srv.siteControl.handleSiteAccountByID(c)
	if recorder.Code != http.StatusOK {
		t.Fatalf("status=%d body=%s", recorder.Code, recorder.Body.String())
	}
	updated, err := srv.store.GetSiteAccount(ctx, account.ID)
	if err != nil || updated.Status != model.SiteAccountStatusUnknown || updated.LastError != "" || updated.ConsecutiveFailures != 0 || updated.CredentialType != model.CredentialTypeAccessToken {
		t.Fatalf("updated=%+v err=%v", updated, err)
	}
	credentials, err := srv.siteControl.credentials(updated)
	if err != nil || credentials.AccessToken != "system-token-new" || credentials.UserID != 42 {
		t.Fatalf("credentials=%+v err=%v", credentials, err)
	}
}

func TestHandleSiteAccountCredentialVerifyDoesNotPersistAndReturnsDetails(t *testing.T) {
	srv := newInMemoryServer(t)
	cipher, err := credential.New([]byte("0123456789abcdef0123456789abcdef"), "credential-verify-test")
	if err != nil {
		t.Fatal(err)
	}
	srv.siteControl.cipher = cipher
	srv.siteControl.registry = provider.NewRegistry(credentialVerifyAdapter{})
	ctx := context.Background()
	site, err := srv.store.CreateSite(ctx, &model.Site{Name: "Verify Site", Platform: model.SitePlatformNewAPIFamily, BaseURL: "https://verify.example.com", Enabled: true, Timezone: "Asia/Shanghai", TagsJSON: "[]"})
	if err != nil {
		t.Fatal(err)
	}
	account, err := srv.siteControl.createAccount(ctx, site.ID, accountCreateRequest{Label: "main", CredentialType: model.CredentialTypeAPIKey, Credential: provider.Credentials{APIKey: "sk-original"}})
	if err != nil {
		t.Fatal(err)
	}
	originalCiphertext := account.CredentialCiphertext

	request := newJSONRequest(t, http.MethodPost, "/admin/site-accounts/1/credential/verify", map[string]any{
		"credential_type": model.CredentialTypeAccessToken,
		"credential":      map[string]any{"access_token": "new-system-token", "user_id": 42},
	})
	c, recorder := newTestContext(t, request)
	c.Params = append(c.Params, gin.Param{Key: "id", Value: fmt.Sprint(account.ID)})
	srv.siteControl.handleSiteAccountCredentialVerify(c)
	if recorder.Code != http.StatusOK || !strings.Contains(recorder.Body.String(), `"username":"verified-user"`) || !strings.Contains(recorder.Body.String(), `"balance":12.5`) {
		t.Fatalf("status=%d body=%s", recorder.Code, recorder.Body.String())
	}
	after, err := srv.store.GetSiteAccount(ctx, account.ID)
	if err != nil || after.CredentialType != model.CredentialTypeAPIKey || after.CredentialCiphertext != originalCiphertext {
		t.Fatalf("verification mutated account: %+v err=%v", after, err)
	}

	failing := newJSONRequest(t, http.MethodPost, "/admin/site-accounts/1/credential/verify", map[string]any{
		"credential_type": model.CredentialTypeAccessToken,
		"credential":      map[string]any{"access_token": "bad-token", "user_id": 42},
	})
	c, recorder = newTestContext(t, failing)
	c.Params = append(c.Params, gin.Param{Key: "id", Value: fmt.Sprint(account.ID)})
	srv.siteControl.handleSiteAccountCredentialVerify(c)
	if recorder.Code != http.StatusBadRequest || !strings.Contains(recorder.Body.String(), `"error":"expired"`) || !strings.Contains(recorder.Body.String(), `"message":"invalid access token"`) {
		t.Fatalf("status=%d body=%s", recorder.Code, recorder.Body.String())
	}
}

func TestHandleSitesKeepsProviderErrorWhenFirstAccountFails(t *testing.T) {
	srv := newInMemoryServer(t)
	cipher, err := credential.New([]byte("0123456789abcdef0123456789abcdef"), "site-create-error-test")
	if err != nil {
		t.Fatal(err)
	}
	srv.siteControl.cipher = cipher
	srv.siteControl.registry = provider.NewRegistry(rejectingCredentialAdapter{})
	request := newJSONRequest(t, http.MethodPost, "/admin/sites", map[string]any{
		"name": "Rejected Site", "base_url": "https://rejected.example.com", "platform": model.SitePlatformNewAPIFamily, "timezone": "Asia/Shanghai",
		"account": map[string]any{
			"label": "main", "credential_type": model.CredentialTypeAccessToken,
			"credential": map[string]any{"access_token": "bad-token", "user_id": 42},
		},
	})
	c, recorder := newTestContext(t, request)
	srv.siteControl.handleSites(c)
	if recorder.Code != http.StatusBadRequest || !strings.Contains(recorder.Body.String(), `"error":"expired"`) || !strings.Contains(recorder.Body.String(), `"message":"Unauthorized, invalid access token"`) {
		t.Fatalf("status=%d body=%s", recorder.Code, recorder.Body.String())
	}
	sites, err := srv.store.ListSites(context.Background(), model.SiteListFilter{})
	if err != nil || len(sites) != 0 {
		t.Fatalf("failed site creation was not rolled back: sites=%+v err=%v", sites, err)
	}
}
