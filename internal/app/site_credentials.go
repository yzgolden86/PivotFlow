package app

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"net/http"
	"time"

	"github.com/yzgolden86/PivotFlow/internal/model"
	"github.com/yzgolden86/PivotFlow/internal/site/provider"
)

type siteCredentialLeaseContextKey struct{}
type siteCredentialReadOnlyContextKey struct{}
type siteCredentialSaveContextKey struct{}
type siteCredentialExchangeContextKey struct{}

var errSiteCredentialConflict = errors.New("credential_conflict")

type pendingSiteCredential struct {
	previous, ciphertext, kind, keyVersion string
	exchange                               *model.SiteCredentialExchange
}

func siteCredentialGeneration(account *model.SiteAccount) string {
	sum := sha256.Sum256([]byte(account.CredentialCiphertext))
	return hex.EncodeToString(sum[:])
}

// This lease is independent of task kind and process-local site gates. Every
// management credential exchange/writer uses the same durable account key.
func (s *siteControlService) acquireCredentialLease(ctx context.Context, accountID int64) (context.Context, func(), error) {
	if held, ok := ctx.Value(siteCredentialLeaseContextKey{}).(int64); ok && held == accountID {
		return ctx, func() {}, nil
	}
	waitCtx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	key, owner := fmt.Sprintf("site:account:%d:credential", accountID), newSiteTaskID()
	for {
		now := time.Now()
		ok, err := s.store.AcquireSiteTaskLease(waitCtx, key, owner, now.UnixMilli(), now.Add(siteTaskLeaseDuration).UnixMilli())
		if err != nil {
			return nil, nil, err
		}
		if ok {
			leaseCtx, stop := s.leaseContext(context.WithValue(ctx, siteCredentialLeaseContextKey{}, accountID), key, owner)
			return leaseCtx, func() {
				stop()
				releaseCtx, releaseCancel := context.WithTimeout(context.WithoutCancel(ctx), 3*time.Second)
				defer releaseCancel()
				_ = s.store.ReleaseSiteTaskLease(releaseCtx, key, owner)
			}, nil
		}
		select {
		case <-waitCtx.Done():
			return nil, nil, waitCtx.Err()
		case <-time.After(20 * time.Millisecond):
		}
	}
}

// Saving a returned single-use rotation is separate from request cancellation.
// Retry only the same encrypted CAS, never the upstream refresh exchange.
func (s *siteControlService) saveCredentialGeneration(ctx context.Context, account *model.SiteAccount, pending pendingSiteCredential) error {
	saveCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 3*time.Second)
	defer cancel()
	var lastErr error
	for attempt := 0; attempt < 3; attempt++ {
		var written bool
		var err error
		if pending.exchange != nil {
			err = s.store.SaveSiteCredentialExchangeOutcome(saveCtx, pending.exchange)
		}
		if err == nil {
			written, err = s.store.CompareAndSwapSiteAccountCredential(saveCtx, account.ID, pending.previous, pending.kind, pending.ciphertext, pending.keyVersion)
		}
		if err == nil && !written {
			latest, readErr := s.store.GetSiteAccount(saveCtx, account.ID)
			if readErr != nil {
				err = readErr // Inconclusive: retain the pair and retry only storage.
			} else if latest.CredentialCiphertext == pending.ciphertext {
				written = true // A prior attempt committed but lost its acknowledgment.
			} else {
				s.pendingCredentials.Delete(account.ID)
				return errSiteCredentialConflict
			}
		}
		if err == nil && written {
			account.CredentialCiphertext, account.CredentialType, account.CredentialKeyVersion = pending.ciphertext, pending.kind, pending.keyVersion
			s.pendingCredentials.Delete(account.ID)
			return nil
		}
		lastErr = err
		if attempt < 2 {
			select {
			case <-saveCtx.Done():
				return saveCtx.Err()
			case <-time.After(time.Duration(attempt+1) * 50 * time.Millisecond):
			}
		}
	}
	return lastErr
}

// Keep ordinary six-hour model refreshes, but bring AutoRefresh forward for a
// known access-token expiry. Even a short-lived token or failed renewal waits
// five minutes after an attempt; the minute scheduler must not spin on it.
func (s *siteControlService) scheduledCredentialRefreshDue(site *model.Site, account *model.SiteAccount, now time.Time) bool {
	if !account.AutoRefresh {
		return false
	}
	if account.LastRefreshAt > 0 && now.UnixMilli()-account.LastRefreshAt < (5*time.Minute).Milliseconds() {
		return false
	}
	if siteRefreshDue(account, now) {
		return true
	}
	if account.CredentialType != model.CredentialTypeAccessToken || now.UnixMilli()-account.LastRefreshAt < (5*time.Minute).Milliseconds() {
		return false
	}
	adapter, err := s.adapter(site)
	if err != nil {
		return false
	}
	if _, ok := adapter.(provider.CredentialRefresher); !ok {
		return false
	}
	creds, err := s.credentials(account)
	return err == nil && creds.RefreshDue(now, credentialRefreshLead)
}

func (s *siteControlService) flushPendingCredential(ctx context.Context, account *model.SiteAccount) error {
	if value, ok := s.pendingCredentials.Load(account.ID); ok {
		return s.saveCredentialGeneration(ctx, account, value.(pendingSiteCredential))
	}
	return nil
}

func (s *siteControlService) reloadCredentialAccount(ctx context.Context, account *model.SiteAccount) error {
	if err := s.flushPendingCredential(ctx, account); err != nil {
		return err
	}
	latest, err := s.store.GetSiteAccount(ctx, account.ID)
	if err != nil {
		return err
	}
	exchanges, err := s.store.ListUnresolvedSiteCredentialExchanges(ctx, account.ID, latest.CredentialCiphertext)
	if err != nil {
		return err
	}
	var recoverable *model.SiteCredentialExchange
	for _, exchange := range exchanges {
		if exchange.Status == "pending" && latest.CredentialCiphertext != exchange.PendingCiphertext {
			if recoverable != nil {
				// Do not choose between conflicting historical editor candidates.
				return credentialExchangeUnknown()
			}
			recoverable = exchange
		}
	}
	if recoverable != nil {
		pending := pendingSiteCredential{previous: recoverable.PreviousCiphertext, ciphertext: recoverable.PendingCiphertext, kind: recoverable.CredentialType, keyVersion: recoverable.KeyVersion, exchange: recoverable}
		if err := s.saveCredentialGeneration(ctx, latest, pending); err != nil {
			return err
		}
	}
	account.CredentialCiphertext, account.CredentialType, account.CredentialKeyVersion = latest.CredentialCiphertext, latest.CredentialType, latest.CredentialKeyVersion
	return nil
}

func refreshTokenGeneration(creds provider.Credentials) string {
	sum := sha256.Sum256([]byte(creds.RefreshToken))
	return hex.EncodeToString(sum[:])
}

func credentialExchangeUnknown() error {
	return &provider.Error{Code: provider.CodeExpired, Message: "credential refresh outcome is unknown; replace credentials from a new upstream session"}
}

// Import owners call this under the same account lease, before their final
// transactional fingerprint check. Never overwrite a recoverable pending pair.
func (s *siteControlService) prepareCredentialReplacement(ctx context.Context, accountID int64) error {
	account, err := s.store.GetSiteAccount(ctx, accountID)
	if err != nil {
		return err
	}
	if err := s.reloadCredentialAccount(ctx, account); err != nil {
		return err
	}
	exchanges, err := s.store.ListUnresolvedSiteCredentialExchanges(ctx, accountID, account.CredentialCiphertext)
	if err != nil {
		return err
	}
	for _, exchange := range exchanges {
		if exchange.Status == "started" || exchange.Status == "unknown" {
			return credentialExchangeUnknown()
		}
	}
	creds, err := s.credentials(account)
	if err != nil || creds.RefreshToken == "" {
		return err
	}
	exchange, err := s.store.GetSiteCredentialExchange(ctx, accountID, refreshTokenGeneration(creds))
	if err != nil {
		return err
	}
	if exchange != nil && (exchange.Status == "started" || exchange.Status == "unknown") {
		return credentialExchangeUnknown()
	}
	return nil
}

// A successful durable claim is required before the one-shot HTTP exchange.
// On lost responses the started/unknown row blocks all later owners/restarts.
func (s *siteControlService) exchangeCredentialPair(ctx context.Context, account *model.SiteAccount, site *model.Site, adapter provider.SiteAdapter, creds provider.Credentials) (provider.Credentials, error) {
	refresher, ok := adapter.(provider.CredentialRefresher)
	if !ok || creds.RefreshToken == "" {
		return provider.Credentials{}, &provider.Error{Code: provider.CodeExpired, Message: "credential refresh is unavailable"}
	}
	exchange := &model.SiteCredentialExchange{AccountID: account.ID, Generation: refreshTokenGeneration(creds), AttemptID: newSiteTaskID(), PreviousCiphertext: account.CredentialCiphertext, CredentialType: account.CredentialType, KeyVersion: s.cipher.Version(), AttemptedAt: time.Now().UnixMilli()}
	claimed, err := s.store.ClaimSiteCredentialExchange(ctx, exchange)
	if err != nil {
		return provider.Credentials{}, err // An unacknowledged claim never sends HTTP.
	}
	if !claimed {
		previous, err := s.store.GetSiteCredentialExchange(ctx, account.ID, exchange.Generation)
		if err != nil {
			return provider.Credentials{}, err
		}
		if previous != nil && previous.Status == "rejected" {
			return provider.Credentials{}, &provider.Error{Code: previous.ErrorCode, RetryAfter: time.UnixMilli(previous.RetryAfter), Message: "credential refresh is cooling down"}
		}
		return provider.Credentials{}, credentialExchangeUnknown()
	}
	refreshCtx, cancel := context.WithTimeout(ctx, 25*time.Second)
	defer cancel()
	refreshed, err := refresher.RefreshCredentials(refreshCtx, provider.AccountRequest{BaseURL: site.BaseURL, ProxyURL: siteProxyURL(site), Credentials: creds})
	if err != nil {
		exchange.Status, exchange.ErrorCode = "unknown", provider.ErrorCode(err)
		// 429 is an explicit rejection before an exchange, unlike a timeout,
		// cancellation, malformed response or 5xx whose outcome is uncertain.
		if provider.ErrorCode(err) == provider.CodeRateLimited && provider.ErrorStatusCode(err) == http.StatusTooManyRequests {
			exchange.Status = "rejected"
			exchange.RetryAfter = time.Now().Add(5 * time.Minute).UnixMilli()
			var upstreamErr *provider.Error
			if errors.As(err, &upstreamErr) && upstreamErr.RetryAfter.UnixMilli() > exchange.RetryAfter {
				exchange.RetryAfter = upstreamErr.RetryAfter.UnixMilli()
			}
		}
		saveCtx, stop := context.WithTimeout(context.WithoutCancel(ctx), 3*time.Second)
		defer stop()
		// Even if this write fails, the durable started claim still blocks replay.
		_ = s.store.SaveSiteCredentialExchangeOutcome(saveCtx, exchange)
		return provider.Credentials{}, err
	}
	persistCtx := context.WithValue(context.WithoutCancel(ctx), siteCredentialExchangeContextKey{}, exchange)
	if err := s.persistCredentials(persistCtx, account, refreshed); err != nil {
		return provider.Credentials{}, err
	}
	return refreshed, nil
}

// All callers are read-only upstream operations, so an explicit expired result
// permits one renewal followed by one retry. No timeout/429 triggers a refresh.
func siteReadWithCredentialRecovery[T any](ctx context.Context, s *siteControlService, account *model.SiteAccount, site *model.Site, adapter provider.SiteAdapter, creds provider.Credentials, call func(context.Context, provider.Credentials) (T, error)) (T, error) {
	result, err := call(ctx, creds)
	if provider.ErrorCode(err) != provider.CodeExpired {
		return result, err
	}
	refreshed, err := s.refreshExpiredCredentials(ctx, account, site, adapter, creds)
	if err != nil {
		var zero T
		return zero, err
	}
	return call(ctx, refreshed)
}
