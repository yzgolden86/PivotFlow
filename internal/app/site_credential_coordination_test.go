package app

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"strconv"
	"sync/atomic"
	"testing"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/yzgolden86/PivotFlow/internal/model"
	"github.com/yzgolden86/PivotFlow/internal/site/provider"
	"github.com/yzgolden86/PivotFlow/internal/storage"
)

type lifecycleRefreshAdapter struct {
	projectionTestAdapter
	refresh func(context.Context, provider.AccountRequest) (provider.Credentials, error)
}

func (a lifecycleRefreshAdapter) RefreshCredentials(ctx context.Context, req provider.AccountRequest) (provider.Credentials, error) {
	return a.refresh(ctx, req)
}

type lifecycleCAS interface {
	CompareAndSwapSiteAccountCredential(context.Context, int64, string, string, string, string) (bool, error)
}

type lifecycleFailingCredentialStore struct {
	storage.Store
	failures atomic.Int32
	constant bool
}

func (s *lifecycleFailingCredentialStore) fail() bool {
	return s.constant || s.failures.Add(-1) >= 0
}

func (s *lifecycleFailingCredentialStore) UpdateSiteAccountCredential(ctx context.Context, id int64, kind, ciphertext, keyVersion string) error {
	if s.fail() {
		return errors.New("synthetic credential storage unavailable")
	}
	return s.Store.UpdateSiteAccountCredential(ctx, id, kind, ciphertext, keyVersion)
}

func (s *lifecycleFailingCredentialStore) CompareAndSwapSiteAccountCredential(ctx context.Context, id int64, previous, kind, ciphertext, keyVersion string) (bool, error) {
	if s.fail() {
		return false, errors.New("synthetic credential storage unavailable")
	}
	return s.Store.(lifecycleCAS).CompareAndSwapSiteAccountCredential(ctx, id, previous, kind, ciphertext, keyVersion)
}

func lifecycleOpaqueProbe() *credentialLifecycleProbe {
	return &credentialLifecycleProbe{
		oldAccess: "synthetic-access-before", newAccess: "synthetic-access-after",
		oldRefresh: "synthetic-refresh-before", newRefresh: "synthetic-refresh-after",
	}
}

func TestCredentialLifecycleRejectsStalePersistence(t *testing.T) {
	ctx := context.Background()
	p := lifecycleOpaqueProbe()
	s, _, old := credentialLifecycleFixture(t, ctx, p, 0)
	stale := *old
	next := provider.Credentials{AccessToken: p.newAccess, RefreshToken: p.newRefresh, UserID: 7}
	if err := s.persistCredentials(ctx, old, next); err != nil {
		t.Fatal("could not save the first generation")
	}
	if err := s.persistCredentials(ctx, &stale, provider.Credentials{AccessToken: p.oldAccess, RefreshToken: p.oldRefresh}); err == nil {
		t.Fatal("stale credential writer overwrote the newer generation")
	}
	stored, err := s.store.GetSiteAccount(ctx, old.ID)
	if err != nil || stored.CredentialCiphertext != old.CredentialCiphertext {
		t.Fatal("new generation was not preserved")
	}
}

func TestCredentialLifecycleRefreshPersistsAfterCancellationAndTransientFailure(t *testing.T) {
	for _, cancelCaller := range []bool{false, true} {
		name := "transient-storage"
		if cancelCaller {
			name = "cancelled-after-exchange"
		}
		t.Run(name, func(t *testing.T) {
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			p := lifecycleOpaqueProbe()
			s, site, account := credentialLifecycleFixture(t, context.Background(), p, 0)
			failedStore := &lifecycleFailingCredentialStore{Store: s.store}
			failedStore.failures.Store(1)
			s.store = failedStore
			var calls atomic.Int32
			adapter := lifecycleRefreshAdapter{refresh: func(context.Context, provider.AccountRequest) (provider.Credentials, error) {
				calls.Add(1)
				if cancelCaller {
					cancel()
				}
				return provider.Credentials{AccessToken: p.newAccess, RefreshToken: p.newRefresh, UserID: 7}, nil
			}}
			before, err := s.credentials(account)
			if err != nil {
				t.Fatal("could not read synthetic credential")
			}
			if _, err := s.refreshExpiredCredentials(ctx, account, site, adapter, before); err != nil {
				t.Fatal("returned rotation was lost on cancellation or transient persistence failure")
			}
			stored, err := s.store.GetSiteAccount(context.Background(), account.ID)
			if err != nil {
				t.Fatal("could not inspect synthetic credential")
			}
			saved, err := s.credentials(stored)
			if err != nil || saved.RefreshToken != p.newRefresh || calls.Load() != 1 {
				t.Fatal("rotation was replayed or not persisted")
			}
		})
	}
}

func TestCredentialLifecycleIndependentServicesReuseNewGeneration(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	p := lifecycleOpaqueProbe()
	s, site, account := credentialLifecycleFixture(t, ctx, p, 0)
	other := &siteControlService{store: s.store, cipher: s.cipher, registry: s.registry, baseCtx: ctx}
	copyAccount := *account
	before, err := s.credentials(account)
	if err != nil {
		t.Fatal("could not read synthetic credential")
	}
	adapter, err := s.adapter(site)
	if err != nil {
		t.Fatal("could not choose synthetic provider")
	}
	results := make(chan error, 2)
	for _, item := range []struct {
		s *siteControlService
		a *model.SiteAccount
	}{{s, account}, {other, &copyAccount}} {
		go func(service *siteControlService, target *model.SiteAccount) {
			_, err := service.refreshExpiredCredentials(ctx, target, site, adapter, before)
			results <- err
		}(item.s, item.a)
	}
	for range 2 {
		select {
		case err := <-results:
			if err != nil {
				t.Fatal("independent service replayed the consumed refresh token")
			}
		case <-ctx.Done():
			t.Fatal("credential lease exceeded its test bound")
		}
	}
	if p.refreshCalls.Load() != 1 || p.accepted.Load() != 1 {
		t.Fatal("concurrent refresh consumed more than one generation")
	}
}

func TestCredentialLifecycleAnnouncementPreservesPreparationFailure(t *testing.T) {
	for _, code := range []string{provider.CodeExpired, provider.CodeRateLimited} {
		t.Run(code, func(t *testing.T) {
			ctx := context.Background()
			p := lifecycleOpaqueProbe()
			s, site, _ := credentialLifecycleFixture(t, ctx, p, time.Now().Add(-time.Minute).UnixMilli())
			adapter := lifecycleAnnouncementAdapter{Sub2API: provider.NewSub2API(provider.ClientFactory{AllowPrivate: true}), code: code}
			s.registry = provider.NewRegistry(adapter)
			if err := s.refreshAnnouncements(ctx, site.ID); provider.ErrorCode(err) != code {
				t.Fatal("announcement preparation failure was hidden as unsupported")
			}
		})
	}
}

type lifecycleAnnouncementAdapter struct {
	*provider.Sub2API
	code string
}

func (a lifecycleAnnouncementAdapter) RefreshCredentials(context.Context, provider.AccountRequest) (provider.Credentials, error) {
	return provider.Credentials{}, &provider.Error{Code: a.code, StatusCode: http.StatusUnauthorized}
}

func TestCredentialLifecycleResolverRecoversExpiredWithoutUserID(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	p := lifecycleOpaqueProbe()
	p.rejectOld = true
	s, site, account := credentialLifecycleFixture(t, ctx, p, 0)
	sealed, err := s.cipher.Seal(provider.Credentials{AccessToken: p.oldAccess, RefreshToken: p.oldRefresh})
	if err != nil {
		t.Fatal("could not prepare synthetic credentials")
	}
	if err := s.store.UpdateSiteAccountCredential(ctx, account.ID, account.CredentialType, sealed, s.cipher.Version()); err != nil {
		t.Fatal("could not save fixture")
	}
	adapter, err := s.adapter(site)
	if err != nil {
		t.Fatal("could not choose synthetic provider")
	}
	creds, err := s.operationCredentials(ctx, account, site, adapter)
	if err != nil || creds.AccessToken != p.newAccess || creds.UserID != 7 || p.accepted.Load() != 1 {
		t.Fatal("credential identity resolution did not recover an explicit expired response")
	}
}

func TestCredentialLifecyclePendingRotationRetriesOnlyStorage(t *testing.T) {
	ctx := context.Background()
	p := lifecycleOpaqueProbe()
	s, site, account := credentialLifecycleFixture(t, ctx, p, 0)
	failing := &lifecycleFailingCredentialStore{Store: s.store, constant: true}
	s.store = failing
	var calls atomic.Int32
	adapter := lifecycleRefreshAdapter{refresh: func(context.Context, provider.AccountRequest) (provider.Credentials, error) {
		calls.Add(1)
		return provider.Credentials{AccessToken: p.newAccess, RefreshToken: p.newRefresh, UserID: 7}, nil
	}}
	before, _ := s.credentials(account)
	if _, err := s.refreshExpiredCredentials(ctx, account, site, adapter, before); err == nil {
		t.Fatal("permanent persistence failure was hidden")
	}
	failing.constant = false
	creds, err := s.refreshExpiredCredentials(ctx, account, site, adapter, before)
	if err != nil || creds.RefreshToken != p.newRefresh || calls.Load() != 1 {
		t.Fatal("pending rotation was lost or refresh exchange was replayed")
	}
}

func TestCredentialLifecycleStaleVerifiedGenerationRejected(t *testing.T) {
	ctx := context.Background()
	p := lifecycleOpaqueProbe()
	s, site, account := credentialLifecycleFixture(t, ctx, p, 0)
	previousGeneration := siteCredentialGeneration(account)
	before, _ := s.credentials(account)
	adapter, _ := s.adapter(site)
	if _, err := s.refreshExpiredCredentials(ctx, account, site, adapter, before); err != nil {
		t.Fatal("could not renew fixture")
	}
	router := gin.New()
	router.PATCH("/admin/site-accounts/:id", s.handleSiteAccountByID)
	for _, generation := range []string{previousGeneration, ""} {
		response := httptest.NewRecorder()
		router.ServeHTTP(response, newJSONRequest(t, http.MethodPatch, "/admin/site-accounts/"+strconv.FormatInt(account.ID, 10), map[string]any{
			"credential_generation": generation,
			"credential":            map[string]any{"access_token": p.oldAccess, "refresh_token": p.oldRefresh},
		}))
		if response.Code != http.StatusConflict {
			t.Fatalf("unversioned or stale editor was accepted: status=%d", response.Code)
		}
	}
	if p.refreshCalls.Load() != 1 {
		t.Fatal("stale form consumed another refresh token")
	}
}

type lifecycleAmbiguousAckStore struct {
	storage.Store
	readErr error
}

func (s *lifecycleAmbiguousAckStore) CompareAndSwapSiteAccountCredential(ctx context.Context, id int64, previous, kind, ciphertext, keyVersion string) (bool, error) {
	_, err := s.Store.CompareAndSwapSiteAccountCredential(ctx, id, previous, kind, ciphertext, keyVersion)
	return false, err // Simulate a successful write with an ambiguous acknowledgment.
}

func (s *lifecycleAmbiguousAckStore) GetSiteAccount(ctx context.Context, id int64) (*model.SiteAccount, error) {
	if s.readErr != nil {
		return nil, s.readErr
	}
	return s.Store.GetSiteAccount(ctx, id)
}

func TestCredentialLifecycleAmbiguousAckReadFailureRetainsPending(t *testing.T) {
	ctx := context.Background()
	p := lifecycleOpaqueProbe()
	s, _, account := credentialLifecycleFixture(t, ctx, p, 0)
	readErr := errors.New("synthetic acknowledgment read unavailable")
	ambiguous := &lifecycleAmbiguousAckStore{Store: s.store, readErr: readErr}
	s.store = ambiguous
	if err := s.persistCredentials(ctx, account, provider.Credentials{AccessToken: p.newAccess, RefreshToken: p.newRefresh}); !errors.Is(err, readErr) {
		t.Fatal("inconclusive acknowledgment read did not retain the actual storage error")
	}
	if _, retained := s.pendingCredentials.Load(account.ID); !retained {
		t.Fatal("inconclusive acknowledgment discarded the pending replacement")
	}
	ambiguous.readErr = nil
	if err := s.reloadCredentialAccount(ctx, account); err != nil {
		t.Fatal("could not acknowledge the already committed replacement")
	}
	creds, _ := s.credentials(account)
	if creds.RefreshToken != p.newRefresh {
		t.Fatal("replacement pair was lost")
	}
	if _, retained := s.pendingCredentials.Load(account.ID); retained {
		t.Fatal("acknowledged replacement still pending")
	}
}

func TestCredentialLifecycleExplicitRoutingKeyPreserved(t *testing.T) {
	p := lifecycleOpaqueProbe()
	s, site, account := credentialLifecycleFixture(t, context.Background(), p, 0)
	explicit := provider.Credentials{APIKey: "synthetic-explicit-routing-key"}
	creds, err := s.ensureRoutingKey(context.Background(), account, site, projectionTestAdapter{}, explicit)
	if err != nil || creds.APIKey != explicit.APIKey {
		t.Fatal("explicit routing key was replaced by the stored management credential")
	}
}

type lifecycleKeyFailureAdapter struct {
	projectionTestAdapter
	code string
}

func (a lifecycleKeyFailureAdapter) ListRoutingKeys(context.Context, provider.AccountRequest) ([]provider.RoutingKeySnapshot, error) {
	return nil, &provider.Error{Code: a.code}
}

func TestCredentialLifecyclePreparationPreservesKeyDiscoveryFailure(t *testing.T) {
	for _, code := range []string{provider.CodeExpired, provider.CodeRateLimited, provider.CodeRequestFailed} {
		t.Run(code, func(t *testing.T) {
			p := lifecycleOpaqueProbe()
			s, site, _ := credentialLifecycleFixture(t, context.Background(), p, 0)
			s.registry = provider.NewRegistry(lifecycleKeyFailureAdapter{code: code})
			site.Platform = model.SitePlatformNewAPIFamily
			_, _, err := s.prepareAccountCredential(context.Background(), site, model.CredentialTypeAccessToken, provider.Credentials{AccessToken: p.oldAccess, UserID: 7})
			if err == nil || provider.ErrorCode(err) != code {
				t.Fatal("credential preparation swallowed a real key-discovery failure")
			}
		})
	}
}

func TestCredentialLifecyclePreparationAllowsUnavailableKeyDiscovery(t *testing.T) {
	for _, code := range []string{provider.CodeUnsupported, provider.CodeRoutingKeyUnavailable} {
		t.Run(code, func(t *testing.T) {
			p := lifecycleOpaqueProbe()
			s, site, _ := credentialLifecycleFixture(t, context.Background(), p, 0)
			s.registry = provider.NewRegistry(lifecycleKeyFailureAdapter{code: code})
			site.Platform = model.SitePlatformNewAPIFamily
			credType, prepared, err := s.prepareAccountCredential(context.Background(), site, model.CredentialTypeAccessToken, provider.Credentials{AccessToken: p.oldAccess, UserID: 7})
			if err != nil || credType != model.CredentialTypeAccessToken || prepared.AccessToken != p.oldAccess {
				t.Fatal("credential preparation rejected a verified credential when routing key discovery was unavailable")
			}
		})
	}
}

func TestCredentialLifecycleExpiryScheduleHasBackoff(t *testing.T) {
	ctx := context.Background()
	p := lifecycleOpaqueProbe()
	now := time.Now()
	s, site, account := credentialLifecycleFixture(t, ctx, p, now.Add(time.Minute).UnixMilli())
	account.AutoRefresh = true
	account.LastRefreshAt = now.Add(-10 * time.Minute).UnixMilli()
	if !s.scheduledCredentialRefreshDue(site, account, now) {
		t.Fatal("known expiry did not bring AutoRefresh forward")
	}
	account.LastRefreshAt = now.Add(-time.Minute).UnixMilli()
	account.LastRefreshStatus = "failed"
	if s.scheduledCredentialRefreshDue(site, account, now) {
		t.Fatal("failed expiry attempt retried on the next minute tick")
	}
	account.LastRefreshAt = now.Add(-5 * time.Minute).UnixMilli()
	if !s.scheduledCredentialRefreshDue(site, account, now) {
		t.Fatal("failed expiry attempt never became eligible after backoff")
	}
	account.AutoRefresh = false
	if s.scheduledCredentialRefreshDue(site, account, now) {
		t.Fatal("expiry enabled an opted-out account")
	}
	account.AutoRefresh = true
	creds, _ := s.credentials(account)
	creds.RefreshToken = ""
	if err := s.persistCredentials(ctx, account, creds); err != nil {
		t.Fatal("could not prepare no-refresh fixture")
	}
	if s.scheduledCredentialRefreshDue(site, account, now) {
		t.Fatal("expiry without a refresh token triggered an early task")
	}
	creds.RefreshToken = p.oldRefresh
	creds.ExpiresAt = 0 // Opaque token, no known expiry: keep ordinary schedule.
	if err := s.persistCredentials(ctx, account, creds); err != nil {
		t.Fatal("could not prepare unknown-expiry fixture")
	}
	if s.scheduledCredentialRefreshDue(site, account, now) {
		t.Fatal("unknown expiry triggered an early task")
	}
	account.LastRefreshAt = now.Add(-7 * time.Hour).UnixMilli()
	if !s.scheduledCredentialRefreshDue(site, account, now) {
		t.Fatal("ordinary periodic refresh schedule was lost")
	}
}

func TestCredentialLifecycleHeldDurableLeaseBlocksExchange(t *testing.T) {
	p := lifecycleOpaqueProbe()
	s, site, account := credentialLifecycleFixture(t, context.Background(), p, 0)
	now := time.Now()
	key := "site:account:" + strconv.FormatInt(account.ID, 10) + ":credential"
	held, err := s.store.AcquireSiteTaskLease(context.Background(), key, "synthetic-other-owner", now.UnixMilli(), now.Add(time.Minute).UnixMilli())
	if err != nil || !held {
		t.Fatal("could not hold synthetic durable lease")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 40*time.Millisecond)
	defer cancel()
	creds, _ := s.credentials(account)
	adapter, _ := s.adapter(site)
	if _, err := s.refreshExpiredCredentials(ctx, account, site, adapter, creds); err == nil || p.refreshCalls.Load() != 0 {
		t.Fatal("held durable lease allowed an exchange or ignored caller cancellation")
	}
}

func TestCredentialLifecycleRoutingKeyDiscoveryRecoversAndKeepsPair(t *testing.T) {
	ctx := context.Background()
	p := lifecycleOpaqueProbe()
	s, site, account := credentialLifecycleFixture(t, ctx, p, 0)
	creds, _ := s.credentials(account)
	adapter, _ := s.adapter(site)
	result, err := s.ensureRoutingKey(ctx, account, site, adapter, creds)
	stored, readErr := s.store.GetSiteAccount(ctx, account.ID)
	if err != nil || readErr != nil {
		t.Fatal("routing key discovery did not recover an explicit expired response")
	}
	saved, _ := s.credentials(stored)
	if result.APIKey == "" || saved.APIKey == "" || saved.RefreshToken != p.newRefresh || p.refreshCalls.Load() != 1 {
		t.Fatal("routing key save lost the new pair or replayed rotation")
	}
}

func TestCredentialLifecycleEditorRetainsRotationBeforeLaterValidationFailure(t *testing.T) {
	ctx := context.Background()
	p := lifecycleOpaqueProbe()
	s, site, account := credentialLifecycleFixture(t, ctx, p, 0)
	creds, _ := s.credentials(account)
	// Force candidate renewal, followed by a resolver rejection. Returned pair
	// must already be saved even though validation/HTTP request reports failure.
	creds.ExpiresAt = time.Now().Add(-time.Minute).UnixMilli()
	p.rejectNew = true
	prepareCtx := context.WithValue(ctx, siteCredentialSaveContextKey{}, account)
	_, _, err := s.prepareAccountCredential(prepareCtx, site, account.CredentialType, creds)
	stored, readErr := s.store.GetSiteAccount(ctx, account.ID)
	if err == nil || readErr != nil {
		t.Fatal("expected later validation rejection")
	}
	saved, _ := s.credentials(stored)
	if saved.RefreshToken != p.newRefresh || p.refreshCalls.Load() != 1 {
		t.Fatal("later validation failure discarded a consumed rotation")
	}
}

type lifecycleManagementModelsAdapter struct {
	*provider.Sub2API
	acceptedAccess string
}

func (a lifecycleManagementModelsAdapter) ListModels(_ context.Context, req provider.AccountRequest) ([]provider.ModelSnapshot, error) {
	if req.Credentials.APIKey != "" {
		return nil, &provider.Error{Code: provider.CodeUnsupported}
	}
	if req.Credentials.AccessToken != a.acceptedAccess {
		return nil, &provider.Error{Code: provider.CodeExpired}
	}
	return []provider.ModelSnapshot{{Model: "synthetic-model", RouteType: "openai"}}, nil
}

func TestCredentialLifecycleModelFallbackUsesDiscoveredGeneration(t *testing.T) {
	ctx := context.Background()
	p := lifecycleOpaqueProbe()
	s, site, account := credentialLifecycleFixture(t, ctx, p, 0)
	old, _ := s.credentials(account)
	adapter := lifecycleManagementModelsAdapter{Sub2API: provider.NewSub2API(provider.ClientFactory{AllowPrivate: true}), acceptedAccess: p.newAccess}
	keys, err := s.routingSnapshots(ctx, account, site, adapter, old)
	if err != nil {
		t.Fatal("could not discover keys with reactive renewal")
	}
	_, facts, err := s.routingModels(ctx, account, site, adapter, old, keys)
	if err != nil || len(facts) != 1 || p.refreshCalls.Load() != 1 {
		t.Fatal("model fallback used pre-discovery credentials or replayed refresh")
	}
}
