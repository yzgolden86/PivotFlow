package app

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"sync"
	"time"

	"github.com/yzgolden86/PivotFlow/internal/antigravityauth"
	"github.com/yzgolden86/PivotFlow/internal/model"
	"github.com/yzgolden86/PivotFlow/internal/storage"

	"golang.org/x/sync/singleflight"
)

type antigravityCredentialManager struct {
	mu               sync.RWMutex
	entries          map[int64]*antigravityauth.Credential
	refreshes        singleflight.Group
	recovery         *channelCredentialRecovery
	service          *antigravityauth.Service
	store            storage.Store
	clientFor        func(*model.Config) *http.Client
	invalidateConfig func(int64)
	now              func() time.Time
}

func newAntigravityCredentialManager(
	service *antigravityauth.Service,
	store storage.Store,
	clientFor func(*model.Config) *http.Client,
	invalidate func(int64),
) *antigravityCredentialManager {
	return &antigravityCredentialManager{
		entries: make(map[int64]*antigravityauth.Credential), service: service,
		store: store, clientFor: clientFor, invalidateConfig: invalidate, now: time.Now,
		recovery: &channelCredentialRecovery{store: store},
	}
}

func (m *antigravityCredentialManager) credential(ctx context.Context, cfg *model.Config, forceRefresh bool) (*antigravityauth.Credential, error) {
	return m.resolveCredential(ctx, cfg, forceRefresh, false, true)
}

func (m *antigravityCredentialManager) credentialWithMetadata(ctx context.Context, cfg *model.Config) (*antigravityauth.Credential, error) {
	return m.resolveCredential(ctx, cfg, false, true, true)
}

func (m *antigravityCredentialManager) recoverCredential(ctx context.Context, cfg *model.Config) (*antigravityauth.Credential, error) {
	return m.resolveCredential(ctx, cfg, false, false, false)
}

func (m *antigravityCredentialManager) resolveCredential(
	ctx context.Context,
	cfg *model.Config,
	forceRefresh bool,
	refreshMetadata bool,
	allowExchange bool,
) (*antigravityauth.Credential, error) {
	if m == nil || m.service == nil || m.store == nil || cfg == nil || !cfg.UsesAntigravityOAuth() {
		return nil, errors.New("credential manager: Antigravity is unavailable")
	}
	value, err, _ := m.refreshes.Do(fmt.Sprintf("channel:%d", cfg.ID), func() (any, error) {
		current, record, err := m.recovery.resolve(ctx, cfg.ID, model.AuthTypeAntigravityOAuth, forceRefresh, allowExchange, func(payload string) (bool, error) {
			value, err := antigravityauth.ParseCredential([]byte(payload))
			if err != nil {
				return false, err
			}
			return value.NeedsRefresh(m.now(), antigravityauth.CredentialRefreshLead)
		}, func(refreshCtx context.Context, payload string) (string, error) {
			value, err := antigravityauth.ParseCredential([]byte(payload))
			if err != nil {
				return "", err
			}
			service := *m.service
			if m.clientFor != nil {
				service.Client = m.clientFor(cfg)
			}
			refreshed, err := service.Refresh(refreshCtx, value.RefreshToken)
			if err != nil {
				return "", err
			}
			merged, err := value.MergeRefresh(refreshed)
			if err != nil {
				return "", err
			}
			return merged.JSON()
		})
		if err != nil {
			return nil, err
		}
		value, err := antigravityauth.ParseCredential([]byte(current.OAuthCredential))
		if err != nil {
			return nil, err
		}
		m.mu.Lock()
		m.entries[cfg.ID] = cloneAntigravityCredential(value)
		m.mu.Unlock()
		if m.invalidateConfig != nil {
			m.invalidateConfig(cfg.ID)
		}
		if record != nil || refreshMetadata || value.ProjectID == "" || value.Email == "" {
			service := *m.service
			if m.clientFor != nil {
				service.Client = m.clientFor(cfg)
			}
			metadataCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 25*time.Second)
			completed, metadataErr := service.CompleteCredentialMetadata(metadataCtx, value)
			cancel()
			if metadataErr != nil {
				return nil, channelCredentialFailure("metadata_pending")
			}
			payload, encodeErr := completed.JSON()
			if encodeErr != nil {
				return nil, channelCredentialFailure("metadata_pending")
			}
			if payload != current.OAuthCredential {
				saveCtx, stop := context.WithTimeout(context.WithoutCancel(ctx), 3*time.Second)
				changed, saveErr := m.store.CompareAndSwapOAuthCredential(saveCtx, cfg.ID, model.AuthTypeAntigravityOAuth, current.OAuthCredential, payload)
				stop()
				if saveErr != nil || !changed {
					latest, readErr := m.recovery.read(context.WithoutCancel(ctx), cfg.ID)
					if readErr != nil || latest.OAuthCredential != payload {
						return nil, channelCredentialFailure("metadata_pending")
					}
				}
			}
			value = completed
			m.mu.Lock()
			m.entries[cfg.ID] = cloneAntigravityCredential(value)
			m.mu.Unlock()
			if m.invalidateConfig != nil {
				m.invalidateConfig(cfg.ID)
			}
			if err = m.recovery.finish(ctx, record); err != nil {
				return nil, err
			}
		}
		return cloneAntigravityCredential(value), nil
	})
	if err != nil {
		return nil, err
	}
	return value.(*antigravityauth.Credential), nil
}

func (m *antigravityCredentialManager) invalidate(channelID int64) {
	if m == nil {
		return
	}
	m.mu.Lock()
	delete(m.entries, channelID)
	m.mu.Unlock()
}

func cloneAntigravityCredential(credential *antigravityauth.Credential) *antigravityauth.Credential {
	if credential == nil {
		return nil
	}
	clone := *credential
	if credential.PaidTier != nil {
		paidTier := *credential.PaidTier
		clone.PaidTier = &paidTier
	}
	return &clone
}
