package app

import (
	"context"
	"errors"
	"net/http"
	"strings"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/yzgolden86/PivotFlow/internal/model"
	"github.com/yzgolden86/PivotFlow/internal/site/credential"
	"github.com/yzgolden86/PivotFlow/internal/site/provider"
)

type accountCapabilityFact struct {
	State      string `json:"state"`
	Source     string `json:"source"`
	ObservedAt int64  `json:"observed_at,omitempty"`
}

type accountCapabilitySet struct {
	Models            accountCapabilityFact `json:"models"`
	Balance           accountCapabilityFact `json:"balance"`
	Announcements     accountCapabilityFact `json:"announcements"`
	ServerCheckin     accountCapabilityFact `json:"server_checkin"`
	BrowserCheckin    accountCapabilityFact `json:"browser_checkin"`
	CredentialRefresh accountCapabilityFact `json:"credential_refresh"`
}

type accountCredentialSnapshot struct {
	State       string `json:"state"`
	ExpiryState string `json:"expiry_state"`
	ExpiresAt   int64  `json:"expires_at,omitempty"`
}

type accountRecoverySnapshot struct {
	Action       string `json:"action"`
	ErrorCode    string `json:"error_code,omitempty"`
	RetryAfterAt int64  `json:"retry_after_at,omitempty"`
}

type accountCapabilitySnapshot struct {
	AccountID    int64                     `json:"account_id"`
	SiteID       int64                     `json:"site_id"`
	ProviderID   string                    `json:"provider_id"`
	GeneratedAt  int64                     `json:"generated_at"`
	Activation   string                    `json:"activation"`
	Capabilities accountCapabilitySet      `json:"capabilities"`
	Credential   accountCredentialSnapshot `json:"credential"`
	Recovery     accountRecoverySnapshot   `json:"recovery"`
	NativeAsset  *accountNativeAsset       `json:"native_asset,omitempty"`
	CheckinReset *accountCheckinReset      `json:"checkin_reset,omitempty"`
}

func unknownAccountCapability() accountCapabilityFact {
	return accountCapabilityFact{State: "unknown", Source: "unknown"}
}

func (s *siteControlService) buildAccountCapabilities(ctx context.Context, account *model.SiteAccount, site *model.Site, now time.Time) accountCapabilitySnapshot {
	snapshot := accountCapabilitySnapshot{
		GeneratedAt: now.UnixMilli(),
		Activation:  "enabled",
		Capabilities: accountCapabilitySet{
			Models: unknownAccountCapability(), Balance: unknownAccountCapability(),
			Announcements: unknownAccountCapability(), ServerCheckin: unknownAccountCapability(),
			BrowserCheckin: unknownAccountCapability(), CredentialRefresh: unknownAccountCapability(),
		},
		Credential: accountCredentialSnapshot{State: "unknown", ExpiryState: "unknown"},
		Recovery:   accountRecoverySnapshot{Action: "unknown"},
	}
	if account == nil || site == nil {
		return snapshot
	}
	snapshot.AccountID, snapshot.SiteID = account.ID, site.ID
	asset := s.accountNativeAsset(ctx, account, now)
	reset := localAccountCheckinReset(account, site)
	snapshot.NativeAsset, snapshot.CheckinReset = &asset, &reset
	if !account.Enabled {
		snapshot.Activation = "account_disabled"
	} else if !site.Enabled {
		snapshot.Activation = "site_disabled"
	}

	adapter, err := s.adapter(site)
	if err != nil {
		return snapshot
	}
	snapshot.ProviderID = adapter.ID()
	declared := adapter.Capabilities()

	credentials, credentialErr := s.credentials(account)
	switch {
	case errors.Is(credentialErr, credential.ErrCredentialLocked):
		snapshot.Credential.State = "locked"
	case credentialErr != nil:
		snapshot.Credential.State = "unreadable"
	case !hasSiteCredential(account.CredentialType, credentials):
		snapshot.Credential.State = "missing"
	default:
		snapshot.Credential.State = "configured"
		snapshot.Credential.ExpiresAt = credentials.EffectiveExpiresAt()
		if snapshot.Credential.ExpiresAt > 0 {
			if snapshot.Credential.ExpiresAt <= now.UnixMilli() {
				snapshot.Credential.ExpiryState = "expired"
			} else {
				snapshot.Credential.ExpiryState = "valid"
			}
		}
	}

	if credentialErr != nil {
		return snapshot
	}
	if snapshot.Credential.State == "missing" {
		snapshot.Recovery = s.accountCredentialRecovery(ctx, account, credentials, adapter, now)
		if snapshot.Recovery.Action == "none" {
			snapshot.Recovery = accountRecoverySnapshot{Action: "replace_credentials"}
		}
		return snapshot
	}

	credentialTypeSupported := containsCredentialType(declared.CredentialTypes, account.CredentialType)
	if !credentialTypeSupported {
		snapshot.Capabilities = unsupportedAccountCapabilities("credential_type")
	} else {
		snapshot.Capabilities = accountCapabilitiesFromDeclaration(declared)
	}
	if account.CredentialType == model.CredentialTypeAPIKey {
		snapshot.Capabilities = unsupportedAccountCapabilities("credential_type")
		if declared.Models {
			snapshot.Capabilities.Models = accountCapabilityFact{State: "supported", Source: "adapter_declaration"}
		}
	} else {
		snapshot.Capabilities.ServerCheckin = siteServerCheckinCapability(declared.ServerCheckin, credentialTypeSupported, site)
		snapshot.Capabilities.BrowserCheckin = siteBrowserCheckinCapability(declared.BrowserAssisted, credentialTypeSupported, site)
	}

	recoveryState := s.accountCredentialRecovery(ctx, account, credentials, adapter, now)
	snapshot.Recovery = recoveryState
	if _, ok := adapter.(provider.CredentialRefresher); ok && credentialTypeSupported && account.CredentialType == model.CredentialTypeAccessToken {
		if strings.TrimSpace(credentials.RefreshToken) != "" {
			snapshot.Capabilities.CredentialRefresh = accountCapabilityFact{State: "supported", Source: "local_credential"}
		} else {
			snapshot.Capabilities.CredentialRefresh = accountCapabilityFact{State: "unsupported", Source: "local_credential"}
		}
	} else {
		source := "adapter_declaration"
		if account.CredentialType == model.CredentialTypeAPIKey || !credentialTypeSupported {
			source = "credential_type"
		}
		snapshot.Capabilities.CredentialRefresh = accountCapabilityFact{State: "unsupported", Source: source}
	}

	if snapshot.Credential.ExpiryState == "expired" && snapshot.Recovery.Action == "none" {
		if snapshot.Capabilities.CredentialRefresh.State == "supported" {
			snapshot.Recovery = accountRecoverySnapshot{Action: "refresh_available"}
		} else {
			snapshot.Recovery = accountRecoverySnapshot{Action: "replace_credentials"}
		}
	}
	return snapshot
}

func hasSiteCredential(credentialType string, credentials provider.Credentials) bool {
	switch credentialType {
	case model.CredentialTypeAPIKey:
		return strings.TrimSpace(credentials.APIKey) != ""
	case model.CredentialTypeAccessToken:
		return strings.TrimSpace(credentials.AccessToken) != ""
	case model.CredentialTypeCookie:
		return strings.TrimSpace(credentials.Cookie) != ""
	case model.CredentialTypeUsernamePassword:
		return strings.TrimSpace(credentials.Username) != "" && credentials.Password != ""
	default:
		return false
	}
}

func unsupportedAccountCapabilities(source string) accountCapabilitySet {
	fact := accountCapabilityFact{State: "unsupported", Source: source}
	return accountCapabilitySet{
		Models: fact, Balance: fact, Announcements: fact, ServerCheckin: fact,
		BrowserCheckin: fact, CredentialRefresh: fact,
	}
}

func accountCapabilitiesFromDeclaration(declared provider.ProviderCapabilities) accountCapabilitySet {
	capability := func(supported bool) accountCapabilityFact {
		state := "unsupported"
		if supported {
			state = "supported"
		}
		return accountCapabilityFact{State: state, Source: "adapter_declaration"}
	}
	return accountCapabilitySet{
		Models: capability(declared.Models), Balance: capability(declared.Balance),
		Announcements: capability(declared.Announcements), ServerCheckin: capability(declared.ServerCheckin),
		BrowserCheckin: capability(declared.BrowserAssisted), CredentialRefresh: capability(false),
	}
}

func siteServerCheckinCapability(declared, credentialTypeSupported bool, site *model.Site) accountCapabilityFact {
	if !declared {
		return accountCapabilityFact{State: "unsupported", Source: "adapter_declaration"}
	}
	if !credentialTypeSupported {
		return accountCapabilityFact{State: "unsupported", Source: "credential_type"}
	}
	observedAt := site.CheckinMethodCheckedAt
	switch site.CheckinMethod {
	case provider.CheckinMethodAvailable:
		return accountCapabilityFact{State: "supported", Source: "site_observation", ObservedAt: observedAt}
	case provider.CheckinMethodDisabled, provider.CheckinMethodUnavailable:
		return accountCapabilityFact{State: "unsupported", Source: "site_observation", ObservedAt: observedAt}
	case provider.CheckinMethodTurnstile:
		return accountCapabilityFact{State: "requires_browser", Source: "site_observation", ObservedAt: observedAt}
	default:
		return unknownAccountCapability()
	}
}

func siteBrowserCheckinCapability(declared, credentialTypeSupported bool, site *model.Site) accountCapabilityFact {
	if !credentialTypeSupported {
		return accountCapabilityFact{State: "unsupported", Source: "credential_type"}
	}
	switch site.CheckinMethod {
	case provider.CheckinMethodDisabled, provider.CheckinMethodUnavailable:
		return accountCapabilityFact{State: "unsupported", Source: "site_observation", ObservedAt: site.CheckinMethodCheckedAt}
	case provider.CheckinMethodTurnstile:
		return accountCapabilityFact{State: "requires_browser", Source: "site_observation", ObservedAt: site.CheckinMethodCheckedAt}
	}
	if declared {
		return accountCapabilityFact{State: "requires_browser", Source: "adapter_declaration"}
	}
	return accountCapabilityFact{State: "unsupported", Source: "adapter_declaration"}
}

func (s *siteControlService) accountCredentialRecovery(ctx context.Context, account *model.SiteAccount, credentials provider.Credentials, adapter provider.SiteAdapter, now time.Time) accountRecoverySnapshot {
	if value, ok := s.pendingCredentials.Load(account.ID); ok {
		pending, valid := value.(pendingSiteCredential)
		if valid && pending.previous == account.CredentialCiphertext && pending.ciphertext != "" {
			return accountRecoverySnapshot{Action: "save_pending"}
		}
		return accountRecoverySnapshot{Action: "unknown"}
	}

	unresolved, err := s.store.ListUnresolvedSiteCredentialExchanges(ctx, account.ID, account.CredentialCiphertext)
	if err != nil {
		return accountRecoverySnapshot{Action: "unknown"}
	}
	pendingCount := 0
	unknownOutcome := false
	for _, exchange := range unresolved {
		if exchange == nil {
			unknownOutcome = true
			continue
		}
		switch exchange.Status {
		case "pending":
			pendingCount++
		case "started", "unknown":
			unknownOutcome = true
		default:
			unknownOutcome = true
		}
	}
	if pendingCount == 1 {
		return accountRecoverySnapshot{Action: "save_pending"}
	}
	if pendingCount > 1 || unknownOutcome {
		return accountRecoverySnapshot{Action: "exchange_unknown", ErrorCode: "exchange_unknown"}
	}

	if strings.TrimSpace(credentials.RefreshToken) != "" {
		exchange, err := s.store.GetSiteCredentialExchange(ctx, account.ID, refreshTokenGeneration(credentials))
		if err != nil {
			return accountRecoverySnapshot{Action: "unknown"}
		}
		if exchange != nil {
			switch exchange.Status {
			case "rejected":
				if exchange.ErrorCode != provider.CodeRateLimited {
					return accountRecoverySnapshot{Action: "unknown"}
				}
				if exchange.RetryAfter > now.UnixMilli() {
					return accountRecoverySnapshot{Action: "rate_limited", ErrorCode: provider.CodeRateLimited, RetryAfterAt: exchange.RetryAfter}
				}
				if _, ok := adapter.(provider.CredentialRefresher); ok && strings.TrimSpace(credentials.RefreshToken) != "" {
					return accountRecoverySnapshot{Action: "refresh_available", ErrorCode: provider.CodeRateLimited, RetryAfterAt: exchange.RetryAfter}
				}
				return accountRecoverySnapshot{Action: "replace_credentials", ErrorCode: provider.CodeRateLimited, RetryAfterAt: exchange.RetryAfter}
			case "started", "unknown":
				return accountRecoverySnapshot{Action: "exchange_unknown", ErrorCode: "exchange_unknown"}
			case "pending":
				if exchange.PreviousCiphertext == account.CredentialCiphertext && exchange.PendingCiphertext != "" && exchange.PendingCiphertext != account.CredentialCiphertext {
					return accountRecoverySnapshot{Action: "save_pending"}
				}
				return accountRecoverySnapshot{Action: "exchange_unknown", ErrorCode: "exchange_unknown"}
			}
		}
	}

	code := safeAccountCredentialErrorCode(account.LastError)
	if account.LastRefreshStatus == "failed" {
		switch code {
		case provider.CodeUserIDRequired:
			return accountRecoverySnapshot{Action: "user_id_required", ErrorCode: code}
		case provider.CodeRateLimited:
			return accountRecoverySnapshot{Action: "rate_limited", ErrorCode: code}
		case provider.CodeBrowserRequired:
			return accountRecoverySnapshot{Action: "browser_required", ErrorCode: code}
		case provider.CodeUnsupported:
			return accountRecoverySnapshot{Action: "unsupported", ErrorCode: code}
		case provider.CodeExpired:
			if _, ok := adapter.(provider.CredentialRefresher); ok && strings.TrimSpace(credentials.RefreshToken) != "" {
				return accountRecoverySnapshot{Action: "refresh_available", ErrorCode: code}
			}
			return accountRecoverySnapshot{Action: "replace_credentials", ErrorCode: code}
		case provider.CodeTimeout, provider.CodeInvalidResponse, provider.CodeRequestFailed:
			return accountRecoverySnapshot{Action: "unknown", ErrorCode: code}
		default:
			return accountRecoverySnapshot{Action: "unknown"}
		}
	}
	if account.CredentialType == model.CredentialTypeAccessToken && strings.TrimSpace(credentials.RefreshToken) != "" {
		if _, ok := adapter.(provider.CredentialRefresher); ok && credentials.RefreshDue(now, credentialRefreshLead) {
			return accountRecoverySnapshot{Action: "refresh_available"}
		}
	}
	return accountRecoverySnapshot{Action: "none"}
}

func safeAccountCredentialErrorCode(raw string) string {
	switch raw {
	case provider.CodeExpired, provider.CodeUnsupported, provider.CodeBrowserRequired,
		provider.CodeUserIDRequired, provider.CodeTimeout, provider.CodeRateLimited,
		provider.CodeInvalidResponse, provider.CodeRequestFailed:
		return raw
	default:
		return ""
	}
}

func (s *siteControlService) handleAccountCapabilities(c *gin.Context) {
	if isAPITokenWebRequest(c) {
		RespondErrorMsg(c, http.StatusForbidden, "账号能力仅限管理员读取")
		return
	}
	accountID, err := ParseInt64Param(c, "id")
	if err != nil || accountID <= 0 {
		RespondErrorMsg(c, http.StatusBadRequest, "账号 ID 无效")
		return
	}
	account, err := s.store.GetSiteAccount(c.Request.Context(), accountID)
	if err != nil {
		if err.Error() == "not found" {
			RespondErrorMsg(c, http.StatusNotFound, "站点账号不存在")
		} else {
			RespondErrorMsg(c, http.StatusInternalServerError, "读取站点账号失败")
		}
		return
	}
	if account.DeletedAt > 0 {
		RespondErrorMsg(c, http.StatusNotFound, "站点账号不存在")
		return
	}
	site, err := s.store.GetSite(c.Request.Context(), account.SiteID)
	if err != nil {
		if err.Error() == "not found" {
			RespondErrorMsg(c, http.StatusNotFound, "关联站点不存在")
		} else {
			RespondErrorMsg(c, http.StatusInternalServerError, "读取关联站点失败")
		}
		return
	}
	if site.DeletedAt > 0 {
		RespondErrorMsg(c, http.StatusNotFound, "关联站点不存在")
		return
	}
	RespondJSON(c, http.StatusOK, s.buildAccountCapabilities(c.Request.Context(), account, site, time.Now()))
}
