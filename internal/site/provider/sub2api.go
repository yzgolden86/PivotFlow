package provider

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/yzgolden86/PivotFlow/internal/model"
)

type Sub2API struct {
	clients ClientFactory
	family  *NewAPI
}

func NewSub2API(factory ClientFactory) *Sub2API {
	return &Sub2API{clients: factory, family: NewNewAPI(factory)}
}

func (p *Sub2API) ID() string { return model.SitePlatformSub2API }
func (p *Sub2API) Capabilities() ProviderCapabilities {
	return ProviderCapabilities{
		ServerCheckin: false, Balance: true, Models: true, Announcements: true,
		CredentialTypes: []string{model.CredentialTypeAccessToken, model.CredentialTypeAPIKey},
	}
}

type sub2Envelope struct {
	Code    any    `json:"code"`
	Message string `json:"message"`
	Data    any    `json:"data"`
}

func (p *Sub2API) Detect(ctx context.Context, baseURL string) (DetectionResult, error) {
	return p.DetectWithProxy(ctx, baseURL, "")
}

func (p *Sub2API) DetectWithProxy(ctx context.Context, baseURL, proxyURL string) (DetectionResult, error) {
	payload, contentType, err := p.probeWithProxy(ctx, baseURL, proxyURL, "/api/v1/auth/me")
	if err != nil {
		return DetectionResult{}, err
	}
	matched := false
	if strings.Contains(strings.ToLower(contentType), "json") {
		switch code := payload.Code.(type) {
		case string:
			normalized := strings.ToUpper(strings.TrimSpace(code))
			matched = normalized == "UNAUTHORIZED" || normalized == "API_KEY_REQUIRED"
		case float64:
			matched = code == 0 && payload.Data != nil
		}
	}
	return DetectionResult{Matched: matched, ProviderID: p.ID(), SystemName: "Sub2API", Capabilities: p.Capabilities()}, nil
}

func (p *Sub2API) RefreshAccount(ctx context.Context, req RefreshAccountRequest) (AccountSnapshot, error) {
	if req.Credentials.AccessToken == "" {
		return AccountSnapshot{}, &Error{Code: CodeUnsupported, Message: "Sub2API balance refresh requires a JWT access token"}
	}
	data, err := p.requestData(ctx, req, http.MethodGet, "/api/v1/auth/me")
	if err != nil {
		return AccountSnapshot{}, err
	}
	userID := profileUserID(data)
	if userID <= 0 {
		return AccountSnapshot{}, &Error{Code: CodeInvalidResponse, Message: "Sub2API identity is missing a valid user ID"}
	}
	username, _ := stringValue(data, "username")
	if username == "" {
		email, _ := stringValue(data, "email")
		username = strings.Split(email, "@")[0]
	}
	balanceValue, balanceOK := numberValue(data, "balance")
	var balance *float64
	if balanceOK {
		balance = &balanceValue
	}
	return AccountSnapshot{Username: username, UserID: userID, Balance: balance, Currency: "USD", Status: model.SiteAccountStatusHealthy}, nil
}

func (p *Sub2API) ResolveManagementCredentials(ctx context.Context, req AccountRequest) (Credentials, error) {
	credentials := req.Credentials
	credentials.AccessToken = strings.TrimSpace(strings.TrimPrefix(strings.TrimSpace(credentials.AccessToken), "Bearer "))
	if credentials.AccessToken == "" {
		return Credentials{}, &Error{Code: CodeUnsupported, Message: "Sub2API requires an Auth Token (JWT)"}
	}
	data, err := p.requestData(ctx, AccountRequest{BaseURL: req.BaseURL, ProxyURL: req.ProxyURL, Credentials: credentials}, http.MethodGet, "/api/v1/auth/me")
	if err != nil {
		return Credentials{}, err
	}
	if userID, ok := numberValue(data, "id"); ok && userID > 0 {
		credentials.UserID = int64(userID)
	}
	return credentials, nil
}

func (p *Sub2API) RefreshCredentials(ctx context.Context, req AccountRequest) (Credentials, error) {
	refreshToken := strings.TrimSpace(req.Credentials.RefreshToken)
	if refreshToken == "" {
		return Credentials{}, &Error{Code: CodeExpired, Message: "Sub2API refresh token is required"}
	}
	var payload sub2Envelope
	err := p.family.doJSON(ctx, req, http.MethodPost, "/api/v1/auth/refresh", map[string]any{"refresh_token": refreshToken}, &payload)
	if err != nil {
		return Credentials{}, err
	}
	if !sub2SuccessCode(payload.Code) {
		message := strings.TrimSpace(payload.Message)
		if message == "" {
			message = "Sub2API rejected the refresh token"
		}
		return Credentials{}, &Error{Code: CodeExpired, Message: message}
	}
	accessToken := firstSub2String(payload.Data, "access_token", "accessToken", "token")
	if accessToken == "" {
		return Credentials{}, &Error{Code: CodeInvalidResponse, Message: "Sub2API refresh response is missing access_token"}
	}
	next := req.Credentials
	next.AccessToken = strings.TrimSpace(strings.TrimPrefix(accessToken, "Bearer "))
	if rotated := firstSub2String(payload.Data, "refresh_token", "refreshToken"); rotated != "" {
		next.RefreshToken = rotated
	}
	if expiresIn, ok := numberValue(payload.Data, "expires_in"); ok && expiresIn > 0 {
		next.ExpiresAt = time.Now().Add(time.Duration(expiresIn) * time.Second).UnixMilli()
	} else {
		next.ExpiresAt = 0
		next.ExpiresAt = next.EffectiveExpiresAt()
	}
	return next, nil
}

func (p *Sub2API) ListModels(ctx context.Context, req AccountRequest) ([]ModelSnapshot, error) {
	items, directErr := p.listModelsWithCredentials(ctx, req)
	if directErr == nil && len(items) > 0 {
		return items, nil
	}
	if req.Credentials.AccessToken == "" {
		return nil, directErr
	}
	apiKey, err := p.firstUsableAPIKey(ctx, req)
	if err != nil {
		if directErr != nil {
			return nil, directErr
		}
		return nil, err
	}
	fallback := req
	fallback.Credentials = Credentials{APIKey: apiKey}
	return p.listModelsWithCredentials(ctx, fallback)
}

func (p *Sub2API) Checkin(context.Context, AccountRequest) (CheckinResult, error) {
	return CheckinResult{Status: CheckinUnsupported, Message: "Sub2API does not support check-in"}, &Error{Code: CodeUnsupported, Message: "Sub2API does not support check-in"}
}

func (p *Sub2API) ListAnnouncements(ctx context.Context, req AccountRequest) ([]Announcement, error) {
	if req.Credentials.AccessToken == "" {
		return nil, &Error{Code: CodeUnsupported, Message: "Sub2API announcements require a JWT access token"}
	}
	data, err := p.requestData(ctx, req, http.MethodGet, "/api/v1/announcements?page=1&page_size=100")
	if err != nil {
		return nil, err
	}
	items := collectionItems(data)
	out := make([]Announcement, 0, len(items))
	for _, item := range items {
		id, idOK := numberValue(item, "id")
		title, _ := stringValue(item, "title")
		content, _ := stringValue(item, "content")
		if content == "" {
			content, _ = stringValue(item, "message")
		}
		if content == "" {
			content, _ = stringValue(item, "body")
		}
		if title == "" && content == "" {
			continue
		}
		if len(content) > 256<<10 {
			continue
		}
		if title == "" {
			title = "Sub2API announcement"
		}
		hashBytes := sha256.Sum256([]byte(title + "\n" + content))
		hash := hex.EncodeToString(hashBytes[:])
		sourceKey := "announcement:" + hash
		if idOK && id > 0 {
			sourceKey = "announcement:" + strconv.FormatInt(int64(id), 10)
		}
		upstreamCreated := parseProviderTime(valueFromMap(item, "created_at"))
		upstreamUpdated := parseProviderTime(valueFromMap(item, "updated_at"))
		out = append(out, Announcement{SourceKey: sourceKey, Title: title, ContentMarkdown: content, Level: "info", SourceURL: "/api/v1/announcements", UpstreamCreatedAt: upstreamCreated, UpstreamUpdatedAt: upstreamUpdated, ContentHash: hash})
	}
	return out, nil
}

func (p *Sub2API) requestData(ctx context.Context, req AccountRequest, method, path string) (any, error) {
	var payload sub2Envelope
	if err := p.family.doJSON(ctx, req, method, path, nil, &payload); err != nil {
		return nil, err
	}
	if !sub2SuccessCode(payload.Code) {
		message := strings.TrimSpace(payload.Message)
		if message == "" {
			message = "Sub2API rejected the request"
		}
		code := CodeRequestFailed
		if sub2ExpiredResponse(payload.Code, message) {
			code = CodeExpired
		}
		return nil, &Error{Code: code, Message: message}
	}
	if payload.Data == nil {
		return nil, &Error{Code: CodeInvalidResponse, Message: "Sub2API response is missing data"}
	}
	return payload.Data, nil
}

func sub2ExpiredResponse(rawCode any, message string) bool {
	code := strings.ToLower(strings.TrimSpace(fmt.Sprint(rawCode)))
	if code == "401" || code == "403" || strings.Contains(code, "auth_failed") || strings.Contains(code, "unauthorized") || strings.Contains(code, "forbidden") || strings.Contains(code, "expired") {
		return true
	}
	lower := strings.ToLower(strings.TrimSpace(message))
	for _, marker := range []string{
		"unauthorized", "forbidden", "token expired", "expired token", "invalid token", "token invalid",
		"session expired", "未登录", "登录已过期", "令牌无效", "令牌已过期",
	} {
		if strings.Contains(lower, marker) {
			return true
		}
	}
	return false
}

func sub2SuccessCode(value any) bool {
	switch code := value.(type) {
	case float64:
		return code == 0
	case string:
		return strings.TrimSpace(code) == "0"
	default:
		return false
	}
}

func (p *Sub2API) listModelsWithCredentials(ctx context.Context, req AccountRequest) ([]ModelSnapshot, error) {
	var firstErr error
	for _, endpoint := range []string{"/v1/models", "/api/v1/models", "/v1beta/models", "/antigravity/v1/models", "/antigravity/v1beta/models", "/models"} {
		var payload any
		if err := p.family.doJSON(ctx, req, http.MethodGet, endpoint, nil, &payload); err != nil {
			if firstErr == nil {
				firstErr = err
			}
			continue
		}
		names := collectSub2ModelNames(payload)
		if len(names) == 0 {
			continue
		}
		out := make([]ModelSnapshot, 0, len(names))
		for _, name := range names {
			out = append(out, ModelSnapshot{Model: name, RouteType: "openai_chat", Source: "models_endpoint"})
		}
		return out, nil
	}
	if firstErr != nil {
		return nil, firstErr
	}
	return nil, &Error{Code: CodeUnsupported, Message: "Sub2API models endpoint returned no models"}
}

func collectSub2ModelNames(value any) []string {
	seen := map[string]struct{}{}
	out := make([]string, 0)
	var visit func(any)
	visit = func(current any) {
		switch item := current.(type) {
		case []any:
			for _, child := range item {
				visit(child)
			}
		case map[string]any:
			for _, key := range []string{"data", "items", "models", "list", "records", "rows"} {
				if child, ok := item[key]; ok {
					visit(child)
				}
			}
			for _, key := range []string{"id", "name", "model", "model_name", "modelName"} {
				if name, ok := stringValue(item, key); ok && name != "" {
					visit(name)
					break
				}
			}
		case string:
			name := strings.TrimPrefix(strings.TrimSpace(item), "models/")
			if name != "" {
				if _, exists := seen[name]; !exists {
					seen[name] = struct{}{}
					out = append(out, name)
				}
			}
		}
	}
	visit(value)
	return out
}

func (p *Sub2API) firstUsableAPIKey(ctx context.Context, req AccountRequest) (string, error) {
	items, err := p.ListRoutingKeys(ctx, req)
	if err != nil {
		return "", err
	}
	for _, item := range items {
		if item.Enabled && item.Key != "" {
			return item.Key, nil
		}
	}
	return "", &Error{Code: CodeUnsupported, Message: "Sub2API has no usable API key for model discovery"}
}

func (p *Sub2API) ListRoutingKeys(ctx context.Context, req AccountRequest) ([]RoutingKeySnapshot, error) {
	if req.Credentials.AccessToken == "" {
		return nil, &Error{Code: CodeUnsupported, Message: "Sub2API routing key discovery requires a JWT access token"}
	}
	for _, endpoint := range []string{"/api/v1/keys?page=1&page_size=100", "/api/v1/api-keys?page=1&page_size=100", "/api/v1/keys", "/api/v1/api-keys"} {
		data, err := p.requestData(ctx, req, http.MethodGet, endpoint)
		if err != nil {
			// /auth/me can accept the credential while the deployment forbids
			// listing management keys. Keep that permission failure distinct
			// from an expired session so credential repair can still succeed.
			if ErrorCode(err) == CodeExpired && ErrorStatusCode(err) == http.StatusForbidden {
				return nil, &Error{
					Code:       CodeRoutingKeyUnavailable,
					StatusCode: http.StatusForbidden,
					Message:    "Sub2API key list permission is unavailable",
				}
			}
			// Only an unavailable endpoint permits compatibility fallback. Preserve
			// authentication, rate-limit and transport errors for bounded recovery.
			if ErrorCode(err) != CodeUnsupported {
				return nil, err
			}
			continue
		}
		items := collectionItems(data)
		out := make([]RoutingKeySnapshot, 0, len(items))
		for index, item := range items {
			key := normalizeSub2Token(firstSub2String(item, "key", "token", "api_key", "apiKey", "access_token", "accessToken"))
			if key == "" {
				continue
			}
			name, _ := stringValue(item, "name")
			if name == "" {
				name = fmt.Sprintf("token-%d", index+1)
			}
			itemMap, _ := item.(map[string]any)
			id := strings.TrimSpace(fmt.Sprint(itemMap["id"]))
			if id == "<nil>" {
				id = ""
			}
			group, groupModels, protocols := sub2RoutingGroup(item)
			models := groupModels
			if len(models) == 0 {
				models = modelNames(itemMap["models"])
			}
			if len(models) == 0 {
				models = modelNames(itemMap["allowed_models"])
			}
			out = append(out, RoutingKeySnapshot{ID: id, Name: name, Group: group, Protocols: protocols, Models: models, Key: key, Enabled: sub2RoutingKeyEnabled(item)})
		}
		if len(out) > 0 {
			return out, nil
		}
	}
	return nil, &Error{Code: CodeUnsupported, Message: "Sub2API has no usable API key for model discovery"}
}

// sub2RoutingGroup keeps the group identity readable and stable. Some Sub2API
// deployments return group as a full object; formatting that object with
// fmt.Sprint produces map[...] and later turns it into a bogus routing key.
func sub2RoutingGroup(value any) (string, []string, []string) {
	item, ok := value.(map[string]any)
	if !ok {
		return "", nil, nil
	}
	for _, key := range []string{"group_id", "groupId"} {
		if raw, exists := item[key]; exists {
			if id := scalarSub2String(raw); id != "" {
				if group, ok := item["group"].(map[string]any); ok {
					if label := firstSub2String(group, "name", "title", "label"); label != "" {
						return label, sub2GroupModels(group), sub2GroupProtocols(group)
					}
				}
				return id, nil, nil
			}
		}
	}
	if raw, exists := item["group"]; exists {
		switch group := raw.(type) {
		case string, float64, json.Number:
			return scalarSub2String(group), nil, nil
		case map[string]any:
			label := firstSub2String(group, "name", "title", "label", "display_name", "displayName")
			if label == "" {
				label = firstSub2String(group, "id", "group_id", "groupId")
			}
			return label, sub2GroupModels(group), sub2GroupProtocols(group)
		}
	}
	return firstSub2String(item, "group_name", "groupName"), nil, nil
}

func sub2GroupModels(group map[string]any) []string {
	for _, key := range []string{"models", "allowed_models", "model_limits", "model_list", "modelList"} {
		if models := modelNames(group[key]); len(models) > 0 {
			return models
		}
	}
	return nil
}

func sub2GroupProtocols(group map[string]any) []string {
	platform := strings.ToLower(firstSub2String(group, "platform", "protocol", "provider_type", "providerType"))
	switch platform {
	case "anthropic", "claude":
		return []string{"anthropic"}
	case "gemini", "google", "antigravity":
		return []string{"gemini"}
	case "openai", "openai-compatible", "openai_compatible":
		return []string{"openai"}
	default:
		return nil
	}
}

func scalarSub2String(value any) string {
	switch raw := value.(type) {
	case string:
		return strings.TrimSpace(raw)
	case float64:
		return strconv.FormatFloat(raw, 'f', -1, 64)
	case json.Number:
		return strings.TrimSpace(raw.String())
	default:
		return ""
	}
}

func normalizeSub2Token(value string) string {
	value = strings.TrimSpace(value)
	for strings.HasPrefix(strings.ToLower(value), "bearer ") {
		value = strings.TrimSpace(value[len("Bearer "):])
	}
	return value
}

func firstSub2String(value any, keys ...string) string {
	for _, key := range keys {
		if result, ok := stringValue(value, key); ok && result != "" {
			return result
		}
	}
	return ""
}

func sub2RoutingKeyEnabled(value any) bool {
	if item, ok := value.(map[string]any); ok {
		for _, key := range []string{"disabled", "enabled", "is_enabled", "active", "status"} {
			raw, exists := item[key]
			if !exists {
				continue
			}
			if key == "disabled" {
				return strings.EqualFold(strings.TrimSpace(fmt.Sprint(raw)), "false") || strings.TrimSpace(fmt.Sprint(raw)) == "0"
			}
			status := strings.TrimSpace(fmt.Sprint(raw))
			return !isDisabledProviderStatus(status)
		}
	}
	return true
}

func (p *Sub2API) probe(ctx context.Context, baseURL, path string) (sub2Envelope, string, error) {
	return p.probeWithProxy(ctx, baseURL, "", path)
}

func (p *Sub2API) probeWithProxy(ctx context.Context, baseURL, proxyURL, path string) (sub2Envelope, string, error) {
	if err := ValidateBaseURL(baseURL, p.clients.AllowPrivate); err != nil {
		return sub2Envelope{}, "", err
	}
	client, err := p.clients.New(proxyURL)
	if err != nil {
		return sub2Envelope{}, "", err
	}
	base, err := url.Parse(strings.TrimRight(baseURL, "/"))
	if err != nil {
		return sub2Envelope{}, "", err
	}
	target, err := base.Parse(path)
	if err != nil || !strings.EqualFold(target.Hostname(), base.Hostname()) {
		return sub2Envelope{}, "", errors.New("provider target changed host")
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, target.String(), nil)
	if err != nil {
		return sub2Envelope{}, "", err
	}
	req.Header.Set("Accept", "application/json")
	resp, err := client.Do(req)
	if err != nil {
		var providerErr *Error
		if errors.As(err, &providerErr) {
			return sub2Envelope{}, "", providerErr
		}
		return sub2Envelope{}, "", &Error{Code: CodeRequestFailed, Message: "provider request failed"}
	}
	defer func() { _ = resp.Body.Close() }()
	raw, err := io.ReadAll(io.LimitReader(resp.Body, maxResponseBytes+1))
	if err != nil || int64(len(raw)) > maxResponseBytes {
		return sub2Envelope{}, "", &Error{Code: CodeInvalidResponse, Message: "invalid provider response"}
	}
	var payload sub2Envelope
	if err := json.Unmarshal(raw, &payload); err != nil {
		return sub2Envelope{}, resp.Header.Get("Content-Type"), &Error{Code: CodeInvalidResponse, Message: "provider returned invalid JSON"}
	}
	return payload, resp.Header.Get("Content-Type"), nil
}

func collectionItems(value any) []any {
	if items, ok := value.([]any); ok {
		return items
	}
	if m, ok := value.(map[string]any); ok {
		for _, key := range []string{"items", "list", "data", "records", "rows"} {
			if items, ok := m[key].([]any); ok {
				return items
			}
		}
	}
	return nil
}

func valueFromMap(value any, key string) any {
	if m, ok := value.(map[string]any); ok {
		return m[key]
	}
	return nil
}

func parseProviderTime(value any) int64 {
	switch v := value.(type) {
	case float64:
		if v > 1e12 {
			return int64(v)
		}
		return int64(v * 1000)
	case string:
		if numeric, err := strconv.ParseInt(strings.TrimSpace(v), 10, 64); err == nil {
			if numeric > 1e12 {
				return numeric
			}
			return numeric * 1000
		}
		if parsed, err := time.Parse(time.RFC3339, v); err == nil {
			return parsed.UnixMilli()
		}
	}
	return 0
}

func isDisabledProviderStatus(status string) bool {
	normalized := strings.ToLower(strings.TrimSpace(status))
	return normalized == "inactive" || normalized == "disabled" || normalized == "false" || normalized == "0" || normalized == "quota_exhausted" || normalized == "expired"
}
