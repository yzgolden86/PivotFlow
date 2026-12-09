package app

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"strings"
	"sync"
	"time"

	"github.com/yzgolden86/PivotFlow/internal/codexauth"
	"github.com/yzgolden86/PivotFlow/internal/model"
	"github.com/yzgolden86/PivotFlow/internal/storage"
	"github.com/yzgolden86/PivotFlow/internal/util"

	"golang.org/x/sync/singleflight"
)

const (
	codexCredentialRefreshLead = 5 * time.Minute
	codexUserAgent             = "codex-tui/0.146.0 (Mac OS 26.5.0; arm64) iTerm.app/3.6.10 (codex-tui; 0.146.0)"
)

var codexHTTPForwardHeaders = []string{
	"X-Codex-Beta-Features",
	"Version",
	"X-Codex-Turn-Metadata",
	"X-Client-Request-Id",
	"User-Agent",
	"Session_id",
	"Session-Id",
	"Originator",
}

type codexCredentialManager struct {
	mu               sync.RWMutex
	entries          map[int64]*codexauth.Credential
	refreshes        singleflight.Group
	recovery         *channelCredentialRecovery
	service          *codexauth.Service
	store            storage.Store
	clientFor        func(*model.Config) *http.Client
	invalidateConfig func(int64)
	now              func() time.Time
}

func newCodexCredentialManager(
	service *codexauth.Service,
	store storage.Store,
	clientFor func(*model.Config) *http.Client,
	invalidate func(int64),
) *codexCredentialManager {
	return &codexCredentialManager{
		entries: make(map[int64]*codexauth.Credential), service: service,
		store: store, clientFor: clientFor, invalidateConfig: invalidate, now: time.Now,
		recovery: &channelCredentialRecovery{store: store},
	}
}

func (m *codexCredentialManager) credential(ctx context.Context, cfg *model.Config, forceRefresh bool) (*codexauth.Credential, error) {
	return m.resolveCredential(ctx, cfg, forceRefresh, true)
}

func (m *codexCredentialManager) recoverCredential(ctx context.Context, cfg *model.Config) (*codexauth.Credential, error) {
	return m.resolveCredential(ctx, cfg, false, false)
}

func (m *codexCredentialManager) resolveCredential(ctx context.Context, cfg *model.Config, forceRefresh, allowExchange bool) (*codexauth.Credential, error) {
	if m == nil || m.service == nil || m.store == nil || cfg == nil || !cfg.UsesCodexOAuth() {
		return nil, errors.New("codex credential manager is unavailable")
	}
	value, err, _ := m.refreshes.Do(fmt.Sprintf("channel:%d", cfg.ID), func() (any, error) {
		current, record, err := m.recovery.resolve(ctx, cfg.ID, model.AuthTypeCodexOAuth, forceRefresh, allowExchange, func(payload string) (bool, error) {
			value, err := codexauth.ParseCredential([]byte(payload))
			if err != nil {
				return false, err
			}
			return value.NeedsRefresh(m.now(), codexCredentialRefreshLead)
		}, func(refreshCtx context.Context, payload string) (string, error) {
			value, err := codexauth.ParseCredential([]byte(payload))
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
		value, err := codexauth.ParseCredential([]byte(current.OAuthCredential))
		if err != nil {
			return nil, err
		}
		// Publish the acknowledged credential before attempting ancillary writes.
		m.mu.Lock()
		m.entries[cfg.ID] = cloneCodexCredential(value)
		m.mu.Unlock()
		if m.invalidateConfig != nil {
			m.invalidateConfig(cfg.ID)
		}
		if record != nil {
			previous, err := codexauth.ParseCredential([]byte(record.PreviousCredential))
			if err != nil {
				return nil, channelCredentialFailure("metadata_pending")
			}
			models := reconcileRefreshedCodexModelEntries(current.ModelEntries, previous.PlanType, value.PlanType)
			scheduled := current.ScheduledCheckModel
			if !codexOAuthModelAllowed(scheduled, value.PlanType) {
				scheduled = ""
			}
			if !modelEntriesEqual(current.ModelEntries, models) || scheduled != current.ScheduledCheckModel {
				saveCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 3*time.Second)
				changed, updateErr := m.store.CompareAndSwapOAuthModels(saveCtx, current, models, scheduled)
				cancel()
				if updateErr != nil || !changed {
					return nil, channelCredentialFailure("metadata_pending")
				}
				if m.invalidateConfig != nil {
					m.invalidateConfig(cfg.ID)
				}
			}
			if err = m.recovery.finish(ctx, record); err != nil {
				return nil, err
			}
		}
		return cloneCodexCredential(value), nil
	})
	if err != nil {
		return nil, err
	}
	return value.(*codexauth.Credential), nil
}

// Only an untouched complete default catalogue follows a plan's new defaults.
// Any custom selection, disabled entry or redirect remains the user's intent,
// including when all selected models become unavailable after a downgrade.
func reconcileRefreshedCodexModelEntries(entries []model.ModelEntry, previousPlan, nextPlan string) []model.ModelEntry {
	defaults := codexOAuthModelEntries(previousPlan)
	defaultSet := make(map[model.ModelEntry]bool, len(defaults))
	for _, entry := range defaults {
		defaultSet[entry] = true
	}
	followsDefaults := len(entries) == len(defaults)
	for _, entry := range entries {
		if !defaultSet[entry] {
			followsDefaults = false
			break
		}
	}
	if followsDefaults || hasWildcardCodexModel(entries) {
		return reconcileCodexOAuthModelEntries(entries, previousPlan, nextPlan)
	}
	return filterCodexOAuthModelEntries(entries, nextPlan)
}

func (m *codexCredentialManager) invalidate(channelID int64) {
	if m == nil {
		return
	}
	m.mu.Lock()
	delete(m.entries, channelID)
	m.mu.Unlock()
}

func cloneCodexCredential(credential *codexauth.Credential) *codexauth.Credential {
	if credential == nil {
		return nil
	}
	clone := *credential
	return &clone
}

func copyCodexHTTPHeaders(dst, src http.Header) {
	if dst == nil {
		return
	}
	for _, name := range codexHTTPForwardHeaders {
		if value := strings.TrimSpace(src.Get(name)); value != "" {
			dst.Set(name, value)
		}
	}
}

func injectCodexHeaders(req *http.Request, cfg *model.Config, apiKey string, streaming bool) {
	if req == nil || cfg == nil {
		return
	}
	token := apiKey
	if cfg.UsesCodexOAuth() {
		token = cfg.CodexAccessToken
	}
	req.Header.Del("X-Api-Key")
	req.Header.Del("x-goog-api-key")
	req.Header.Set("Authorization", "Bearer "+token)
	req.Header.Set("Content-Type", "application/json")
	if streaming {
		req.Header.Set("Accept", "text/event-stream")
	} else {
		req.Header.Set("Accept", "application/json")
	}
	req.Header.Set("Connection", "Keep-Alive")
	req.Header.Set("User-Agent", codexUserAgent)
	req.Header.Set("Originator", "codex-tui")
	if cfg.UsesCodexOAuth() && req.Header.Get("Session_id") == "" && req.Header.Get("Session-Id") == "" {
		req.Header.Set("Session_id", util.NewUUIDv4())
	}
	if cfg.UsesCodexOAuth() && cfg.CodexAccountID != "" {
		req.Header.Set("ChatGPT-Account-ID", cfg.CodexAccountID)
	} else {
		req.Header.Del("ChatGPT-Account-ID")
	}
}
