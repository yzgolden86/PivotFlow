package app

import (
	"encoding/json"
	"regexp"
	"strings"
	"sync"
	"time"

	"github.com/yzgolden86/PivotFlow/internal/model"
	"github.com/yzgolden86/PivotFlow/internal/protocol"
)

const unsupportedProtocolCapabilityTTL = 10 * time.Minute

// protocolUnsupported 是能力缓存的哨兵值：已探测且确认该 URL 不支持当前请求族。
// 与「无缓存条目」（尚未探测，get 返回 known=false）区分开。
const protocolUnsupported protocol.Protocol = ""

var negatedEnglishProtocolUnavailability = regexp.MustCompile(`(?i)\b(?:not(?:\s+(?:currently|yet|actually|presently))?(?:\s+been)?|(?:isn['’]t|aren['’]t|wasn['’]t|weren['’]t)(?:\s+(?:currently|yet|actually|presently))?(?:\s+been)?|(?:hasn['’]t|haven['’]t|hadn['’]t)(?:\s+(?:currently|yet|actually|presently))?\s+been)\s+(?:disabled|unavailable|unsupported)\b`)

var (
	englishResponsesModelRejection = regexp.MustCompile(`(?i)\bmodel\b[^\n]{0,96}\b(?:does\s+not|doesn['’]t|is\s+not|isn['’]t|not)\s+support\b[^.\n]{0,96}/v1/responses\b`)
	chineseResponsesModelRejection = regexp.MustCompile(`模型[^。\n]{0,48}不支持[^。\n]{0,48}/v1/responses\b`)
)

var automaticFallbackProtocolOrder = [...]protocol.Protocol{
	protocol.OpenAI,
	protocol.Anthropic,
	protocol.Codex,
	protocol.Gemini,
}

var localFallbackProtocolOrder = [...]protocol.Protocol{
	protocol.Anthropic,
	protocol.Codex,
	protocol.OpenAI,
	protocol.Gemini,
}

func explicitProtocolFallbackHint(body []byte, upstreamPath string) bool {
	lowerBody := strings.ToLower(string(body))
	current, alternate := "", ""
	switch {
	case strings.Contains(upstreamPath, "/v1/responses"):
		current, alternate = "/v1/responses", "/v1/chat/completions"
	case strings.Contains(upstreamPath, "/v1/chat/completions"):
		current, alternate = "/v1/chat/completions", "/v1/responses"
	default:
		return false
	}
	currentIndex := strings.Index(lowerBody, current)
	alternateIndex := strings.Index(lowerBody, alternate)
	if currentIndex < 0 || alternateIndex <= currentIndex {
		return false
	}
	contextStart := max(0, currentIndex-96)
	currentContext := lowerBody[contextStart:alternateIndex]
	if containsNegatedProtocolUnavailability(currentContext) {
		return false
	}
	if containsAnyText(currentContext,
		"is supported", "is available", "is enabled", "still works", "remains supported",
	) ||
		containsAffirmativeAvailability(currentContext, "可用") ||
		containsAffirmativeAvailability(currentContext, "受支持") {
		return false
	}
	disabled := containsAnyText(currentContext,
		"已停用", "已禁用", "不可用", "未可用", "不支持", "未受支持",
		"disabled", "unsupported", "not supported", "not available", "unavailable", "not enabled",
	)
	if !disabled {
		return false
	}
	recommendationStart := currentIndex + len(current)
	recommendationEnd := min(len(lowerBody), alternateIndex+len(alternate)+48)
	recommendationContext := lowerBody[recommendationStart:recommendationEnd]
	recommended := containsAnyText(recommendationContext,
		"请改用", "请使用", "请调用", "改用", "切换到",
		"please use", "please switch", "switch to", "use "+alternate,
	)
	return disabled && recommended
}

func containsNegatedProtocolUnavailability(value string) bool {
	return negatedEnglishProtocolUnavailability.MatchString(value) ||
		containsAnyText(value,
			"并非不可用", "并非不可支持", "并非不支持",
			"并不是不可用", "并不是不支持", "不是不可用", "不是不支持",
			"未停用", "尚未停用", "并未停用", "没有被停用",
		)
}

func containsAffirmativeAvailability(value, marker string) bool {
	for offset := 0; offset < len(value); {
		index := strings.Index(value[offset:], marker)
		if index < 0 {
			return false
		}
		index += offset
		prefix := strings.TrimSpace(value[:index])
		if !strings.HasSuffix(prefix, "不") && !strings.HasSuffix(prefix, "未") {
			return true
		}
		offset = index + len(marker)
	}
	return false
}

func containsAnyText(value string, candidates ...string) bool {
	for _, candidate := range candidates {
		if strings.Contains(value, candidate) {
			return true
		}
	}
	return false
}

func isResponsesModelUnsupportedError(body []byte) bool {
	fields, ok := parseProtocolErrorFields(body)
	if !ok {
		return false
	}
	for _, code := range fields.codes {
		if strings.EqualFold(strings.TrimSpace(code), "RESPONSES_MODEL_NOT_SUPPORTED") {
			return true
		}
	}
	for _, message := range fields.messages {
		lowerMessage := strings.ToLower(message)
		if strings.EqualFold(strings.TrimSpace(message), "RESPONSES_MODEL_NOT_SUPPORTED") ||
			strings.Contains(lowerMessage, "model does not support responses") ||
			strings.Contains(lowerMessage, "模型不支持 responses api") {
			return true
		}
	}
	return false
}

// isResponsesModelScopedProtocolRejection distinguishes a model-specific
// Responses refusal from an endpoint-wide protocol rejection. Only the latter
// may teach the URL capability cache that Responses is unavailable.
func isResponsesModelScopedProtocolRejection(body []byte) bool {
	fields, ok := parseProtocolErrorFields(body)
	if !ok {
		return false
	}
	for _, message := range fields.messages {
		message = strings.TrimSpace(message)
		if englishResponsesModelRejection.MatchString(message) ||
			chineseResponsesModelRejection.MatchString(message) {
			return true
		}
	}
	return false
}

func isResponsesEndpointUnsupportedError(body []byte) bool {
	fields, ok := parseProtocolErrorFields(body)
	if !ok {
		return false
	}
	for _, code := range append(fields.codes, fields.messages...) {
		switch strings.ToLower(strings.TrimSpace(code)) {
		case "endpoint_disabled", "responses_endpoint_disabled":
			return true
		}
	}
	return false
}

type protocolErrorFields struct {
	codes    []string
	messages []string
}

func parseProtocolErrorFields(body []byte) (protocolErrorFields, bool) {
	var payload struct {
		Code     string          `json:"code"`
		Message  string          `json:"message"`
		Error    json.RawMessage `json:"error"`
		Response struct {
			Error struct {
				Code    string `json:"code"`
				Message string `json:"message"`
			} `json:"error"`
		} `json:"response"`
	}
	if json.Unmarshal(body, &payload) != nil {
		return protocolErrorFields{}, false
	}
	codes := []string{payload.Code}
	messages := []string{payload.Message}
	var errorObject struct {
		Code    string `json:"code"`
		Message string `json:"message"`
	}
	if json.Unmarshal(payload.Error, &errorObject) == nil {
		codes = append(codes, errorObject.Code)
		messages = append(messages, errorObject.Message)
	}
	var errorString string
	if json.Unmarshal(payload.Error, &errorString) == nil {
		messages = append(messages, errorString)
	}
	codes = append(codes, payload.Response.Error.Code)
	messages = append(messages, payload.Response.Error.Message)
	return protocolErrorFields{codes: codes, messages: messages}, true
}

func supportsProtocolCandidate(client, upstream protocol.Protocol, family protocol.RequestFamily) bool {
	return client == upstream || protocol.SupportsTransformFamily(client, upstream, family)
}

func configCanUseUpstreamProtocol(cfg *model.Config, upstream protocol.Protocol) bool {
	if cfg == nil || !protocol.IsValid(upstream) {
		return false
	}
	for _, entry := range cfg.URLs {
		if entry.SupportsProtocol(string(upstream)) {
			return true
		}
	}
	return false
}

func localUpstreamProtocolOrder(urls model.ChannelURLs) []protocol.Protocol {
	seen := make(map[protocol.Protocol]struct{}, len(localFallbackProtocolOrder))
	ordered := make([]protocol.Protocol, 0, len(localFallbackProtocolOrder))
	for _, entry := range urls {
		for _, configured := range entry.Protocols {
			candidate := protocol.Protocol(configured)
			if !protocol.IsValid(candidate) {
				continue
			}
			if _, exists := seen[candidate]; exists {
				continue
			}
			seen[candidate] = struct{}{}
			ordered = append(ordered, candidate)
		}
	}
	if len(ordered) > 0 {
		return ordered
	}
	return append([]protocol.Protocol(nil), localFallbackProtocolOrder[:]...)
}

func prioritizeProtocolCandidate(candidates []protocol.Protocol, preferred protocol.Protocol) []protocol.Protocol {
	for idx, candidate := range candidates {
		if candidate != preferred || idx == 0 {
			continue
		}
		ordered := make([]protocol.Protocol, 0, len(candidates))
		ordered = append(ordered, candidate)
		ordered = append(ordered, candidates[:idx]...)
		ordered = append(ordered, candidates[idx+1:]...)
		return ordered
	}
	return candidates
}

func protocolCandidatesForURL(
	entry model.ChannelURL,
	transformMode string,
	clientProtocol protocol.Protocol,
	requestFamily protocol.RequestFamily,
	localProtocolOrder []protocol.Protocol,
) (candidates []protocol.Protocol, declared bool) {
	declared = !entry.UsesAutomaticProtocolDetection()
	appendIfSupported := func(upstream protocol.Protocol) {
		if entry.SupportsProtocol(string(upstream)) &&
			supportsProtocolCandidate(clientProtocol, upstream, requestFamily) {
			candidates = append(candidates, upstream)
		}
	}

	switch transformMode {
	case model.ProtocolTransformModeUpstream:
		if protocol.IsValid(clientProtocol) {
			appendIfSupported(clientProtocol)
		}
	case model.ProtocolTransformModeLocal:
		if declared {
			for _, configured := range entry.Protocols {
				appendIfSupported(protocol.Protocol(configured))
			}
		} else {
			for _, upstream := range localProtocolOrder {
				appendIfSupported(upstream)
			}
		}
	default:
		// OpenAI Chat is the legacy compatibility surface. When the client uses
		// it, negotiate the modern Responses API first, then retain Chat as the
		// compatibility fallback before other supported transformations.
		if !declared && clientProtocol == protocol.OpenAI && requestFamily == protocol.RequestFamilyChatCompletions {
			appendIfSupported(protocol.Codex)
		}
		if protocol.IsValid(clientProtocol) {
			appendIfSupported(clientProtocol)
		}
		for _, upstream := range automaticFallbackProtocolOrder {
			if upstream == clientProtocol ||
				(!declared && clientProtocol == protocol.OpenAI && requestFamily == protocol.RequestFamilyChatCompletions && upstream == protocol.Codex) {
				continue
			}
			appendIfSupported(upstream)
		}
		if declared && len(candidates) > 1 {
			candidates = candidates[:1]
		}
	}
	return candidates, declared
}

func channelTestRequestFamily(client protocol.Protocol) protocol.RequestFamily {
	switch client {
	case protocol.Anthropic:
		return protocol.RequestFamilyMessages
	case protocol.OpenAI:
		return protocol.RequestFamilyChatCompletions
	case protocol.Codex:
		return protocol.RequestFamilyResponses
	case protocol.Gemini:
		return protocol.RequestFamilyGenerateContent
	default:
		return protocol.RequestFamilyUnknown
	}
}

type protocolCapabilityKey struct {
	channelID      int64
	baseURL        string
	clientProtocol protocol.Protocol
	requestFamily  protocol.RequestFamily
}

type protocolCapabilityEntry struct {
	upstream   protocol.Protocol
	retryAfter time.Time
}

type protocolCapabilityCache struct {
	mu      sync.Mutex
	entries map[protocolCapabilityKey]protocolCapabilityEntry
}

// snapshotAt observes capability entries without deleting expired sentinels or
// learning a protocol. Expired unsupported observations permit a future retry.
func (c *protocolCapabilityCache) snapshotAt(now time.Time) map[protocolCapabilityKey]protocolCapabilityEntry {
	c.mu.Lock()
	defer c.mu.Unlock()
	result := make(map[protocolCapabilityKey]protocolCapabilityEntry, len(c.entries))
	for key, entry := range c.entries {
		if entry.upstream != protocolUnsupported || now.Before(entry.retryAfter) {
			result[key] = entry
		}
	}
	return result
}

// get 返回已学习的上游协议。成功条目不过期；known=false 表示未探测，或“不支持”
// 条目已到重试时间；known=true 且 upstream==protocolUnsupported 表示暂时确认不支持。
func (c *protocolCapabilityCache) get(key protocolCapabilityKey) (upstream protocol.Protocol, known bool) {
	c.mu.Lock()
	defer c.mu.Unlock()

	entry, ok := c.entries[key]
	if !ok {
		return protocolUnsupported, false
	}
	if entry.upstream == protocolUnsupported && !time.Now().Before(entry.retryAfter) {
		delete(c.entries, key)
		return protocolUnsupported, false
	}
	return entry.upstream, true
}

func (c *protocolCapabilityCache) set(key protocolCapabilityKey, upstream protocol.Protocol) {
	now := time.Now()
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.entries == nil {
		c.entries = make(map[protocolCapabilityKey]protocolCapabilityEntry)
	}
	// 成功能力属于稳定的 URL 配置，保留到进程重启或渠道配置变更；只有“不支持”
	// 哨兵需要定期重试。顺手清掉过期哨兵，避免未再次查询的 key 长期残留。
	for k, entry := range c.entries {
		if entry.upstream == protocolUnsupported && !entry.retryAfter.After(now) {
			delete(c.entries, k)
		}
	}
	entry := protocolCapabilityEntry{upstream: upstream}
	if upstream == protocolUnsupported {
		entry.retryAfter = now.Add(unsupportedProtocolCapabilityTTL)
	}
	c.entries[key] = entry
}

func (c *protocolCapabilityCache) clear() {
	c.mu.Lock()
	clear(c.entries)
	c.mu.Unlock()
}
