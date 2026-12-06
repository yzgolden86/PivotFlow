package app

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strconv"
	"sync/atomic"
	"testing"
	"time"

	"github.com/yzgolden86/PivotFlow/internal/model"
	"github.com/yzgolden86/PivotFlow/internal/site/provider"
)

func TestCredentialLifecycleOnlyHTTP429AllowsExchangeReplay(t *testing.T) {
	for _, status := range []int{http.StatusTooManyRequests, http.StatusServiceUnavailable} {
		t.Run(strconv.Itoa(status), func(t *testing.T) {
			ctx := context.Background()
			p := lifecycleOpaqueProbe()
			s, site, account := credentialLifecycleFixture(t, ctx, p, 0)
			var calls atomic.Int32
			upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				calls.Add(1)
				if r.Method != http.MethodPost || r.URL.Path != "/api/v1/auth/refresh" {
					t.Error("unexpected synthetic upstream request")
				}
				w.Header().Set("Content-Type", "application/json")
				w.WriteHeader(status)
				_, _ = w.Write([]byte(`{"code":1,"message":"synthetic unavailable"}`))
			}))
			defer upstream.Close()
			site.BaseURL = upstream.URL
			adapter := provider.NewSub2API(provider.ClientFactory{AllowPrivate: true})
			before, _ := s.credentials(account)
			if _, err := s.refreshExpiredCredentials(ctx, account, site, adapter, before); provider.ErrorCode(err) != provider.CodeRateLimited || provider.ErrorStatusCode(err) != status {
				t.Fatal("actual HTTP refresh failure was not preserved")
			}
			exchange, err := s.store.GetSiteCredentialExchange(ctx, account.ID, refreshTokenGeneration(before))
			if err != nil || exchange == nil {
				t.Fatal("exchange outcome was not durable")
			}
			wantStatus, wantCalls := "unknown", int32(1)
			if status == http.StatusTooManyRequests {
				wantStatus, wantCalls = "rejected", 2
				if exchange.RetryAfter < exchange.AttemptedAt+(5*time.Minute).Milliseconds() {
					t.Error("explicit HTTP 429 did not retain its minimum cooldown")
				}
			}
			if exchange.Status != wantStatus {
				t.Errorf("HTTP %d exchange status=%s; want %s", status, exchange.Status, wantStatus)
			}
			// Advance only an already-rejected row's deadline, without sleeping or
			// changing its outcome. A wrongly rejected 503 must expose a replay.
			if exchange.Status == "rejected" {
				exchange.RetryAfter = time.Now().Add(-time.Minute).UnixMilli()
				if err := s.store.SaveSiteCredentialExchangeOutcome(ctx, exchange); err != nil {
					t.Fatal("could not advance synthetic rejection cooldown")
				}
			}
			restarted := &siteControlService{store: s.store, cipher: s.cipher, registry: s.registry, baseCtx: ctx}
			if _, err := restarted.refreshExpiredCredentials(ctx, account, site, adapter, before); err == nil || calls.Load() != wantCalls {
				t.Fatalf("HTTP %d restart exchange count=%d; want %d and a failure", status, calls.Load(), wantCalls)
			}
		})
	}
}

func TestCredentialLifecycleRestartRecoversDifferentEditorCandidate(t *testing.T) {
	ctx := context.Background()
	p := lifecycleOpaqueProbe()
	s, site, account := credentialLifecycleFixture(t, ctx, p, 0)
	primary := s.store
	prior := account.CredentialCiphertext
	s.store = &lifecycleFailingCredentialStore{Store: primary, constant: true}
	// The editor's candidate differs from the stored pair, not just its expiry.
	candidate := provider.Credentials{AccessToken: "synthetic-candidate-access", RefreshToken: "synthetic-candidate-refresh", ExpiresAt: time.Now().Add(time.Minute).UnixMilli(), UserID: 7}
	var calls atomic.Int32
	adapter := lifecycleRefreshAdapter{refresh: func(_ context.Context, req provider.AccountRequest) (provider.Credentials, error) {
		calls.Add(1)
		if req.Credentials.RefreshToken != candidate.RefreshToken {
			t.Error("editor did not exchange its candidate generation")
		}
		return provider.Credentials{AccessToken: p.newAccess, RefreshToken: p.newRefresh, UserID: 7}, nil
	}}
	leaseCtx, release, err := s.acquireCredentialLease(ctx, account.ID)
	if err != nil {
		t.Fatal("could not acquire synthetic editor lease")
	}
	_, exchangeErr := s.exchangeCredentialPair(leaseCtx, account, site, adapter, candidate)
	release()
	if exchangeErr == nil || calls.Load() != 1 {
		t.Fatal("expected bounded CAS failure after exactly one candidate exchange")
	}
	stored, _ := primary.GetSiteAccount(ctx, account.ID)
	if stored.CredentialCiphertext != prior {
		t.Fatal("CAS-failure fixture did not retain the prior generation")
	}
	restarted := &siteControlService{store: primary, cipher: s.cipher, registry: s.registry, baseCtx: ctx}
	leaseCtx, release, err = restarted.acquireCredentialLease(ctx, account.ID)
	if err != nil {
		t.Fatal("could not acquire synthetic recovery lease")
	}
	defer release()
	if err := restarted.reloadCredentialAccount(leaseCtx, stored); err != nil {
		t.Fatal("restart could not recover the encrypted candidate outcome")
	}
	recovered, err := restarted.credentials(stored)
	if err != nil || recovered.RefreshToken != p.newRefresh || stored.CredentialCiphertext == prior || calls.Load() != 1 {
		t.Fatal("different editor candidate was not recovered without another exchange")
	}
}

func TestCredentialLifecycleNewManualCredentialSupersedesUnknownCandidate(t *testing.T) {
	ctx := context.Background()
	p := lifecycleOpaqueProbe()
	s, site, account := credentialLifecycleFixture(t, ctx, p, 0)
	prior := account.CredentialCiphertext
	var calls atomic.Int32
	adapter := lifecycleRefreshAdapter{refresh: func(context.Context, provider.AccountRequest) (provider.Credentials, error) {
		calls.Add(1)
		return provider.Credentials{}, &provider.Error{Code: provider.CodeTimeout, Message: "synthetic lost candidate response"}
	}}
	leaseCtx, release, err := s.acquireCredentialLease(ctx, account.ID)
	if err != nil {
		t.Fatal("could not acquire synthetic editor lease")
	}
	defer release()
	if _, err := s.exchangeCredentialPair(leaseCtx, account, site, adapter, provider.Credentials{RefreshToken: "synthetic-unknown-candidate"}); err == nil {
		t.Fatal("expected an unknown candidate exchange")
	}
	if err := s.prepareCredentialReplacement(leaseCtx, account.ID); err == nil {
		t.Error("import preflight ignored the different unknown editor candidate")
	}
	if err := s.reloadCredentialAccount(leaseCtx, account); err != nil {
		t.Fatal("unknown candidate prevented explicit manual repair")
	}
	fresh := provider.Credentials{AccessToken: p.newAccess, RefreshToken: "synthetic-fresh-manual-refresh", ExpiresAt: time.Now().Add(time.Hour).UnixMilli(), UserID: 7}
	prepareCtx := context.WithValue(leaseCtx, siteCredentialSaveContextKey{}, account)
	_, prepared, err := s.prepareAccountCredential(prepareCtx, site, model.CredentialTypeAccessToken, fresh)
	if err != nil || s.persistCredentials(leaseCtx, account, prepared) != nil {
		t.Fatal("fresh validated manual credentials could not repair unknown outcome")
	}
	if account.CredentialCiphertext == prior || calls.Load() != 1 {
		t.Fatal("manual repair did not install a new generation without replay")
	}
	if err := s.prepareCredentialReplacement(leaseCtx, account.ID); err != nil {
		t.Fatal("historical unknown candidate blocked the intentionally newer credential")
	}
}

func TestCredentialLifecyclePendingCandidateCannotSupersedeInstalledCredential(t *testing.T) {
	ctx := context.Background()
	p := lifecycleOpaqueProbe()
	s, _, account := credentialLifecycleFixture(t, ctx, p, 0)
	pendingCiphertext, err := s.cipher.Seal(provider.Credentials{AccessToken: "synthetic-candidate-access", RefreshToken: "synthetic-candidate-refresh-after"})
	if err != nil {
		t.Fatal("could not seal synthetic pending candidate")
	}
	exchange := &model.SiteCredentialExchange{AccountID: account.ID, Generation: "synthetic-other-refresh-hash", AttemptID: "synthetic-candidate-owner", PreviousCiphertext: account.CredentialCiphertext, CredentialType: account.CredentialType, KeyVersion: account.CredentialKeyVersion, AttemptedAt: time.Now().UnixMilli()}
	if claimed, err := s.store.ClaimSiteCredentialExchange(ctx, exchange); err != nil || !claimed {
		t.Fatal("could not claim synthetic candidate")
	}
	exchange.Status, exchange.PendingCiphertext = "pending", pendingCiphertext
	if err := s.store.SaveSiteCredentialExchangeOutcome(ctx, exchange); err != nil {
		t.Fatal("could not persist synthetic pending candidate")
	}
	newer, err := s.cipher.Seal(provider.Credentials{AccessToken: p.newAccess, RefreshToken: "synthetic-intentionally-newer-refresh", UserID: 7})
	if err != nil {
		t.Fatal("could not seal intentionally newer credentials")
	}
	if written, err := s.store.CompareAndSwapSiteAccountCredential(ctx, account.ID, account.CredentialCiphertext, account.CredentialType, newer, account.CredentialKeyVersion); err != nil || !written {
		t.Fatal("could not install intentionally newer credentials")
	}
	restarted := &siteControlService{store: s.store, cipher: s.cipher, registry: s.registry, baseCtx: ctx}
	leaseCtx, release, err := restarted.acquireCredentialLease(ctx, account.ID)
	if err != nil {
		t.Fatal("could not acquire synthetic recovery lease")
	}
	defer release()
	if err := restarted.reloadCredentialAccount(leaseCtx, account); err != nil || account.CredentialCiphertext != newer {
		t.Fatal("historical pending candidate superseded the intentionally newer credential")
	}
	if err := restarted.prepareCredentialReplacement(leaseCtx, account.ID); err != nil {
		t.Fatal("historical pending candidate blocked the intentionally newer credential")
	}
}
