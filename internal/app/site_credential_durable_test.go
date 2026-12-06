package app

import (
	"context"
	"errors"
	"sync/atomic"
	"testing"
	"time"

	"github.com/yzgolden86/PivotFlow/internal/model"
	"github.com/yzgolden86/PivotFlow/internal/site/provider"
	"github.com/yzgolden86/PivotFlow/internal/storage"
)

func TestCredentialLifecycleRestartRecoversDurablePendingPair(t *testing.T) {
	ctx := context.Background()
	p := lifecycleOpaqueProbe()
	s, site, account := credentialLifecycleFixture(t, ctx, p, 0)
	primary := s.store
	s.store = &lifecycleFailingCredentialStore{Store: primary, constant: true}
	before, _ := s.credentials(account)
	adapter, _ := s.adapter(site)
	if _, err := s.refreshExpiredCredentials(ctx, account, site, adapter, before); err == nil {
		t.Fatal("expected synthetic credential CAS failure")
	}
	// New service has no process-local pending map, just the durable primary.
	restarted := &siteControlService{store: primary, cipher: s.cipher, registry: s.registry, baseCtx: ctx}
	stored, _ := primary.GetSiteAccount(ctx, account.ID)
	next, err := restarted.refreshExpiredCredentials(ctx, stored, site, adapter, before)
	if err != nil || next.RefreshToken != p.newRefresh || p.refreshCalls.Load() != 1 {
		t.Fatal("restart lost the pending pair or replayed its consumed generation")
	}
}

func TestCredentialLifecycleUnknownExchangeNeverReplaysAfterRestart(t *testing.T) {
	ctx := context.Background()
	p := lifecycleOpaqueProbe()
	s, site, account := credentialLifecycleFixture(t, ctx, p, 0)
	var calls atomic.Int32
	adapter := lifecycleRefreshAdapter{refresh: func(context.Context, provider.AccountRequest) (provider.Credentials, error) {
		calls.Add(1)
		return provider.Credentials{}, &provider.Error{Code: provider.CodeTimeout, Message: "synthetic response lost after upstream consumption"}
	}}
	before, _ := s.credentials(account)
	if _, err := s.refreshExpiredCredentials(ctx, account, site, adapter, before); provider.ErrorCode(err) != provider.CodeTimeout {
		t.Fatal("actual first exchange timeout was hidden")
	}
	restarted := &siteControlService{store: s.store, cipher: s.cipher, registry: s.registry, baseCtx: ctx}
	if _, err := restarted.refreshExpiredCredentials(ctx, account, site, adapter, before); err == nil || calls.Load() != 1 {
		t.Fatal("unknown single-use outcome was blindly replayed after restart")
	}
}

func TestCredentialLifecycleFailedPreparationRecordsRealBackoff(t *testing.T) {
	ctx := context.Background()
	p := lifecycleOpaqueProbe()
	s, site, account := credentialLifecycleFixture(t, ctx, p, time.Now().Add(-time.Minute).UnixMilli())
	account.AutoRefresh = true
	account.LastRefreshAt = time.Now().Add(-7 * time.Hour).UnixMilli()
	if _, err := s.store.UpdateSiteAccount(ctx, account.ID, account); err != nil {
		t.Fatal("could not prepare scheduler fixture")
	}
	var calls atomic.Int32
	adapter := lifecycleRefreshAdapter{refresh: func(context.Context, provider.AccountRequest) (provider.Credentials, error) {
		calls.Add(1)
		return provider.Credentials{}, &provider.Error{Code: provider.CodeRateLimited}
	}}
	s.registry = provider.NewRegistry(adapter)
	site.Platform = model.SitePlatformNewAPIFamily
	if _, err := s.store.UpdateSite(ctx, site.ID, site); err != nil {
		t.Fatal("could not prepare synthetic adapter")
	}
	s.refreshAccountScheduled(ctx, &model.SiteTask{ID: "synthetic-preparation-backoff"}, account.ID, false)
	latest, err := s.store.GetSiteAccount(ctx, account.ID)
	if err != nil || latest.LastRefreshAt <= account.LastRefreshAt || latest.LastRefreshStatus != "failed" || latest.LastError != provider.CodeRateLimited {
		t.Fatal("actual preparation failure did not persist attempt metadata")
	}
	if s.scheduledCredentialRefreshDue(site, latest, time.Now().Add(time.Minute)) {
		t.Fatal("actual preparation failure caused a minute retry storm")
	}
	if !s.scheduledCredentialRefreshDue(site, latest, time.Now().Add(6*time.Minute)) || calls.Load() != 1 {
		t.Fatal("failed attempt did not become eligible after backoff")
	}
}

func TestCredentialLifecycleCreateDoesNotConsumeBeforeDurableAccount(t *testing.T) {
	ctx := context.Background()
	p := lifecycleOpaqueProbe()
	s, site, _ := credentialLifecycleFixture(t, ctx, p, 0)
	p.rejectNew = true // If creation rotates, validation will fail afterwards.
	creds := provider.Credentials{AccessToken: p.oldAccess, RefreshToken: p.oldRefresh, ExpiresAt: time.Now().Add(time.Minute).UnixMilli()}
	created, err := s.createAccount(ctx, site.ID, accountCreateRequest{Label: "synthetic-create", CredentialType: model.CredentialTypeAccessToken, Credential: creds})
	if err != nil || created == nil || p.refreshCalls.Load() != 0 || p.keyReads.Load() != 0 {
		t.Fatal("creation consumed a rotation before an encrypted account existed")
	}
	stored, _ := s.credentials(created)
	if stored.RefreshToken != p.oldRefresh {
		t.Fatal("creation did not preserve the original usable pair")
	}
	// An expired initial session must fail read-only; the form can be corrected
	// without having consumed its refresh token.
	p.rejectOld = true
	_, err = s.createAccount(ctx, site.ID, accountCreateRequest{Label: "synthetic-expired-create", CredentialType: model.CredentialTypeAccessToken, Credential: creds})
	if err == nil || p.refreshCalls.Load() != 0 {
		t.Fatal("expired creation silently consumed its refresh token")
	}
}

type lifecycleOutcomeFailStore struct {
	storage.Store
	claimAckLost bool
}

func (s *lifecycleOutcomeFailStore) SaveSiteCredentialExchangeOutcome(context.Context, *model.SiteCredentialExchange) error {
	return errors.New("synthetic durable outcome unavailable")
}

func (s *lifecycleOutcomeFailStore) ClaimSiteCredentialExchange(ctx context.Context, v *model.SiteCredentialExchange) (bool, error) {
	claimed, err := s.Store.ClaimSiteCredentialExchange(ctx, v)
	if s.claimAckLost && err == nil && claimed {
		return false, errors.New("synthetic durable claim acknowledgment lost")
	}
	return claimed, err
}

func TestCredentialLifecycleOutcomeStorageFailureBlocksOtherServiceReplay(t *testing.T) {
	ctx := context.Background()
	p := lifecycleOpaqueProbe()
	s, site, account := credentialLifecycleFixture(t, ctx, p, 0)
	primary := s.store
	s.store = &lifecycleOutcomeFailStore{Store: primary}
	before, _ := s.credentials(account)
	adapter, _ := s.adapter(site)
	if _, err := s.refreshExpiredCredentials(ctx, account, site, adapter, before); err == nil || p.refreshCalls.Load() != 1 {
		t.Fatal("expected bounded durable-outcome persistence failure")
	}
	other := &siteControlService{store: primary, cipher: s.cipher, registry: s.registry, baseCtx: ctx}
	if _, err := other.refreshExpiredCredentials(ctx, account, site, adapter, before); err == nil || p.refreshCalls.Load() != 1 {
		t.Fatal("another service replayed a generation with an unavailable pending outcome")
	}
	// The original live service still has the encrypted pair. Restoring storage
	// recovers it without another exchange; a restart instead stays blocked.
	s.store = primary
	if next, err := s.refreshExpiredCredentials(ctx, account, site, adapter, before); err != nil || next.RefreshToken != p.newRefresh || p.refreshCalls.Load() != 1 {
		t.Fatal("live pending pair failed to recover after outcome storage recovered")
	}
}

func TestCredentialLifecycleClaimAckFailureNeverSendsExchange(t *testing.T) {
	ctx := context.Background()
	p := lifecycleOpaqueProbe()
	s, site, account := credentialLifecycleFixture(t, ctx, p, 0)
	primary := s.store
	s.store = &lifecycleOutcomeFailStore{Store: primary, claimAckLost: true}
	before, _ := s.credentials(account)
	adapter, _ := s.adapter(site)
	if _, err := s.refreshExpiredCredentials(ctx, account, site, adapter, before); err == nil || p.refreshCalls.Load() != 0 {
		t.Fatal("unacknowledged durable claim sent an exchange")
	}
	other := &siteControlService{store: primary, cipher: s.cipher, registry: s.registry, baseCtx: ctx}
	if _, err := other.refreshExpiredCredentials(ctx, account, site, adapter, before); err == nil || p.refreshCalls.Load() != 0 {
		t.Fatal("unacknowledged claim became replayable after restart")
	}
}

func TestCredentialLifecycleDirectWriterCannotReplacePendingPair(t *testing.T) {
	ctx := context.Background()
	p := lifecycleOpaqueProbe()
	s, site, account := credentialLifecycleFixture(t, ctx, p, 0)
	primary := s.store
	s.store = &lifecycleOutcomeFailStore{Store: primary}
	before, _ := s.credentials(account)
	adapter, _ := s.adapter(site)
	if _, err := s.refreshExpiredCredentials(ctx, account, site, adapter, before); err == nil {
		t.Fatal("expected synthetic pending-outcome storage error")
	}
	s.store = primary
	// A stale writer must flush the retained rotation, not replace its map entry
	// with an old plaintext pair while the primary still has the prior row.
	if err := s.persistCredentials(ctx, account, before); err == nil {
		t.Fatal("stale direct writer replaced the recoverable pending pair")
	}
	stored, _ := primary.GetSiteAccount(ctx, account.ID)
	saved, _ := s.credentials(stored)
	if saved.RefreshToken != p.newRefresh || p.refreshCalls.Load() != 1 {
		t.Fatal("pending pair was lost to a stale direct writer")
	}
}
