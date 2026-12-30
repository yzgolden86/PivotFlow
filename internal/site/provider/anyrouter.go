package provider

import (
	"context"
	"net/http"
	"net/url"
	"strings"

	"github.com/yzgolden86/PivotFlow/internal/model"
)

// AnyRouter is a New API-family variant with a distinct check-in endpoint.
type AnyRouter struct{ family *NewAPI }

func NewAnyRouter(factory ClientFactory) *AnyRouter {
	return &AnyRouter{family: NewNewAPI(factory)}
}

func (p *AnyRouter) ID() string { return model.SitePlatformAnyRouter }

func (p *AnyRouter) Capabilities() ProviderCapabilities {
	return ProviderCapabilities{
		ServerCheckin: true, BrowserAssisted: true, Balance: true, Models: true, Announcements: true,
		CredentialTypes: []string{model.CredentialTypeUsernamePassword, model.CredentialTypeCookie, model.CredentialTypeAccessToken, model.CredentialTypeAPIKey},
	}
}

func (p *AnyRouter) Detect(ctx context.Context, baseURL string) (DetectionResult, error) {
	return p.DetectWithProxy(ctx, baseURL, "")
}

func (p *AnyRouter) DetectWithProxy(ctx context.Context, baseURL, proxyURL string) (DetectionResult, error) {
	parsed, _ := url.Parse(baseURL)
	host := strings.ToLower(parsed.Hostname())
	if strings.Contains(host, "anyrouter") || strings.Contains(host, "agentrouter") || strings.Contains(host, "air-outer") {
		return DetectionResult{Matched: true, ProviderID: p.ID(), SystemName: "AnyRouter", Capabilities: p.Capabilities()}, nil
	}
	var payload envelope
	if err := p.family.doJSON(ctx, AccountRequest{BaseURL: baseURL, ProxyURL: proxyURL}, http.MethodGet, "/api/status", nil, &payload); err != nil {
		return DetectionResult{}, err
	}
	name, _ := stringValue(payload.Data, "system_name")
	version, _ := stringValue(payload.Data, "version")
	compact := strings.NewReplacer(" ", "", "-", "", "_", "").Replace(strings.ToLower(name + " " + version))
	matched := strings.Contains(compact, "anyrouter") || strings.Contains(compact, "agentrouter")
	method := checkinMethodFromStatus(payload)
	return DetectionResult{Matched: matched, ProviderID: p.ID(), SystemName: name, Capabilities: p.Capabilities(), CheckinMethod: &method}, nil
}

// DiscoverCheckin delegates to the shared New API family implementation: the
// check-in capability is published on the same /api/status endpoint.
func (p *AnyRouter) DiscoverCheckin(ctx context.Context, req AccountRequest) (CheckinMethod, error) {
	return p.family.DiscoverCheckin(ctx, req)
}

func (p *AnyRouter) RefreshAccount(ctx context.Context, req RefreshAccountRequest) (AccountSnapshot, error) {
	snapshot, err := p.family.RefreshAccount(ctx, req)
	snapshot.NativeQuota = nil
	return snapshot, err
}

func (p *AnyRouter) Login(ctx context.Context, req LoginRequest) (Credentials, error) {
	return p.family.Login(ctx, req)
}

func (p *AnyRouter) ResolveManagementCredentials(ctx context.Context, req AccountRequest) (Credentials, error) {
	return p.family.ResolveManagementCredentials(ctx, req)
}

func (p *AnyRouter) ListRoutingKeys(ctx context.Context, req AccountRequest) ([]RoutingKeySnapshot, error) {
	return p.family.ListRoutingKeys(ctx, req)
}

func (p *AnyRouter) ListModels(ctx context.Context, req AccountRequest) ([]ModelSnapshot, error) {
	return p.family.ListModels(ctx, req)
}

func (p *AnyRouter) Checkin(ctx context.Context, req AccountRequest) (CheckinResult, error) {
	if strings.TrimSpace(req.Credentials.AccessToken) != "" {
		bearerReq := req
		bearerReq.Credentials.Cookie = ""
		var payload envelope
		err := p.family.doJSONWithHeaders(ctx, bearerReq, http.MethodPost, "/api/user/checkin", nil, map[string]string{"X-Requested-With": "XMLHttpRequest"}, &payload)
		if err == nil {
			result, resultErr := anyRouterCheckinPayload(payload)
			if resultErr == nil || !anyRouterShouldFallbackToCookie(result.Message, resultErr) {
				return result, resultErr
			}
		} else if !anyRouterShouldFallbackToCookie("", err) {
			return checkinErrorResult(err)
		}
	}

	cookieReq := req
	cookieReq.Credentials.AccessToken = ""
	if strings.TrimSpace(cookieReq.Credentials.Cookie) == "" {
		cookieReq.Credentials.Cookie = anyRouterSessionCookie(req.Credentials.AccessToken)
	}
	if cookieReq.Credentials.Cookie == "" || cookieReq.Credentials.UserID <= 0 {
		return CheckinResult{Status: CheckinUnsupported}, &Error{Code: CodeUnsupported, Message: "AnyRouter check-in requires an access token, or a session cookie with user ID"}
	}
	var payload envelope
	err := p.family.doJSONWithHeaders(ctx, cookieReq, http.MethodPost, "/api/user/sign_in", map[string]any{}, map[string]string{"X-Requested-With": "XMLHttpRequest"}, &payload)
	if err != nil {
		return checkinErrorResult(err)
	}
	return anyRouterCheckinPayload(payload)
}

func anyRouterCheckinPayload(payload envelope) (CheckinResult, error) {
	message := strings.TrimSpace(payload.Message)
	if isAlreadyCheckedMessage(message) {
		return CheckinResult{Status: CheckinAlreadyChecked, Message: message}, nil
	}
	if !payload.Success {
		failure := responseError(payload, http.StatusOK)
		return CheckinResult{OutcomeKnown: true, Status: checkinStatusFromCode(ErrorCode(failure)), Message: message}, failure
	}
	lower := strings.ToLower(message)
	if strings.Contains(lower, "success") || strings.Contains(message, "签到成功") {
		return CheckinResult{Status: CheckinSuccess, RewardText: checkinRewardText(payload.Data), Message: message}, nil
	}
	if message == "" {
		return CheckinResult{Status: CheckinSuccess}, nil
	}
	return CheckinResult{Status: CheckinFailed, Message: message}, &Error{Code: CodeRequestFailed, Message: "AnyRouter returned an unrecognized check-in result"}
}

func anyRouterShouldFallbackToCookie(message string, err error) bool {
	code := ErrorCode(err)
	switch code {
	case CodeUnsupported, CodeExpired, CodeUserIDRequired:
		return true
	case CodeInvalidResponse, CodeTimeout, CodeRateLimited, CodeBrowserRequired:
		return false
	}
	// The provider message is trustworthy only after a complete envelope was
	// decoded. It may describe a legacy session rejection even when the generic
	// response classifier cannot assign a code.
	if code != CodeRequestFailed {
		return false
	}
	text := strings.ToLower(strings.TrimSpace(message + " " + ErrorMessage(err)))
	return strings.Contains(text, "not login") || strings.Contains(text, "not logged") || strings.Contains(text, "unauthorized") || strings.Contains(text, "forbidden") || strings.Contains(text, "未登录") || strings.Contains(text, "未提供")
}

func anyRouterSessionCookie(accessToken string) string {
	raw := strings.TrimSpace(strings.TrimPrefix(strings.TrimSpace(accessToken), "Bearer "))
	if raw == "" {
		return ""
	}
	if strings.Contains(raw, "=") {
		return raw
	}
	return "session=" + raw
}

func (p *AnyRouter) ListAnnouncements(ctx context.Context, req AccountRequest) ([]Announcement, error) {
	return p.family.ListAnnouncements(ctx, req)
}

// checkinStatusFromCode maps a provider error code onto the status recorded for
// a check-in attempt.
//
// New API answers every check-in failure - a rejected credential, a disabled
// switch, an unmet Turnstile challenge - with HTTP 200 and success:false, so the
// payload path has to reach the same verdict as the transport path. Filing a
// browser challenge as a plain failure mislabels last_checkin_status, leaves
// browser_required_count at zero, and raises a failure notification for
// something no retry can fix.
func checkinStatusFromCode(code string) string {
	switch code {
	case CodeBrowserRequired:
		return CheckinBrowserRequired
	case CodeUnsupported:
		return CheckinUnsupported
	default:
		return CheckinFailed
	}
}

func checkinErrorResult(err error) (CheckinResult, error) {
	return CheckinResult{Status: checkinStatusFromCode(ErrorCode(err))}, err
}

// isAlreadyCheckedMessage recognizes the "you have already checked in" wording
// shared by the New API family.
//
// "已经签到" is not interchangeable with "已签到": Veloera answers with
// "你今天已经签到过了", where the two characters are split by "经". Missing that
// phrasing filed a completed day as a failure, which raised a failure
// notification and kept the retry budget running against a site that
// could not succeed again until tomorrow.
func isAlreadyCheckedMessage(message string) bool {
	lower := strings.ToLower(strings.TrimSpace(message))
	return strings.Contains(lower, "already") || strings.Contains(message, "已签到") ||
		strings.Contains(message, "已经签到") || strings.Contains(message, "重复签到") || strings.Contains(message, "今日已")
}
