package app

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"log"
	"mime"
	"mime/multipart"
	"net/http"
	"strings"
	"time"

	"github.com/yzgolden86/PivotFlow/internal/config"
	"github.com/yzgolden86/PivotFlow/internal/cooldown"
	"github.com/yzgolden86/PivotFlow/internal/model"
	"github.com/yzgolden86/PivotFlow/internal/protocol"
	"github.com/yzgolden86/PivotFlow/internal/util"

	"github.com/bytedance/sonic"
	"github.com/gin-gonic/gin"
)

var errUnknownClientProtocol = errors.New("unknown client protocol for path")
var errBodyTooLarge = errors.New("request body too large")

// ErrAllKeysUnavailable 表示所有渠道密钥都不可用
var ErrAllKeysUnavailable = errors.New("all channel keys unavailable")

// ErrAllKeysExhausted 表示所有密钥都已耗尽
var ErrAllKeysExhausted = errors.New("all keys exhausted")

// ErrChannelRPMExceeded 表示渠道RPM限制已达到
var ErrChannelRPMExceeded = errors.New("channel rpm limit exceeded")

// ErrChannelConcurrencyExceeded 表示渠道并发限制已达到
var ErrChannelConcurrencyExceeded = errors.New("channel concurrency limit exceeded")

// ============================================================================
// 并发控制
// ============================================================================

// acquireConcurrencySlot 获取并发槽位，返回release函数和状态
// ok=false 表示客户端已取消请求
func (s *Server) acquireConcurrencySlot(c *gin.Context) (release func(), ok bool) {
	release, err := s.acquireConcurrencySlotForContext(c.Request.Context())
	if err == nil {
		return release, true
	}
	if errors.Is(err, context.DeadlineExceeded) {
		c.JSON(http.StatusGatewayTimeout, gin.H{"error": "request timeout while waiting for slot"})
		return nil, false
	}
	c.JSON(StatusClientClosedRequest, gin.H{"error": "request cancelled while waiting for slot"})
	return nil, false
}

func (s *Server) acquireConcurrencySlotForContext(ctx context.Context) (func(), error) {
	select {
	case s.concurrencySem <- struct{}{}:
		return func() { <-s.concurrencySem }, nil
	case <-ctx.Done():
		return nil, ctx.Err()
	}
}

// ============================================================================
// 请求解析
// ============================================================================

type incomingRequest struct {
	originalModel string
	body          []byte
	isStreaming   bool
	hasModel      bool
}

func (r incomingRequest) authorizationModel() string {
	if !r.hasModel {
		return ""
	}
	return r.originalModel
}

func parseIncomingRequest(c *gin.Context, bodyLimits requestBodyLimits) (incomingRequest, error) {
	requestPath := c.Request.URL.Path
	requestMethod := c.Request.Method

	// 读取请求体（带上限，防止大包打爆内存）
	maxBody := bodyLimits.maxForPath(requestPath)
	limited := io.LimitReader(c.Request.Body, maxBody+1)
	all, err := io.ReadAll(limited)
	if err != nil {
		return incomingRequest{}, fmt.Errorf("failed to read body: %w", err)
	}
	_ = c.Request.Body.Close()
	if int64(len(all)) > maxBody {
		return incomingRequest{}, errBodyTooLarge
	}

	var reqModel struct {
		Model string `json:"model"`
	}
	_ = sonic.Unmarshal(all, &reqModel)

	// multipart/form-data 支持：当 JSON 解析无 model 时，尝试从 multipart 表单字段提取
	if reqModel.Model == "" {
		if ct := c.Request.Header.Get("Content-Type"); ct != "" {
			mediaType, params, _ := mime.ParseMediaType(ct)
			if mediaType == "multipart/form-data" {
				if boundary := params["boundary"]; boundary != "" {
					reqModel.Model = extractModelFromMultipart(all, boundary)
				}
			}
		}
	}

	// 智能检测流式请求
	isStreaming := isStreamingRequest(requestPath, all)

	// Gemini 的真实请求目标在 URL 中，不能让可选 body.model 绕过授权。
	originalModel := reqModel.Model
	requestFamily := protocol.DetectRequestFamily(requestPath)
	if requestFamily == protocol.RequestFamilyGenerateContent || originalModel == "" {
		originalModel = extractModelFromPath(c.Request.URL.EscapedPath())
	}
	hasModel := originalModel != ""

	// GET 请求保留既有通配选路语义；Codex alpha/search 的业务模型保持为空。
	if originalModel == "" {
		switch {
		case requestFamily == protocol.RequestFamilyAlphaSearch:
		case requestMethod == http.MethodGet:
			originalModel = "*"
		default:
			return incomingRequest{}, fmt.Errorf("invalid JSON or missing model")
		}
	}

	return incomingRequest{
		originalModel: originalModel,
		body:          all,
		isStreaming:   isStreaming,
		hasModel:      hasModel,
	}, nil
}

// requestBodyLimits 是单个 Server 的不可变请求体上限。
type requestBodyLimits struct {
	standard int64
	images   int64
}

func normalizeMaxBodyBytes(maxBodyBytes int64) int64 {
	if maxBodyBytes <= 0 {
		return config.DefaultMaxBodyBytes
	}
	return maxBodyBytes
}

func newRequestBodyLimits(maxBody, maxImageBody int) requestBodyLimits {
	if maxBody <= 0 {
		maxBody = config.DefaultMaxBodyBytes
	}
	if maxImageBody <= 0 {
		maxImageBody = config.DefaultMaxImageBodyBytes
	}
	return requestBodyLimits{standard: int64(maxBody), images: int64(maxImageBody)}
}

func (l requestBodyLimits) maxForPath(requestPath string) int64 {
	if l.standard <= 0 {
		l.standard = config.DefaultMaxBodyBytes
	}
	if l.images <= 0 {
		l.images = config.DefaultMaxImageBodyBytes
	}
	if strings.HasPrefix(requestPath, "/v1/images/") {
		return l.images
	}
	return l.standard
}

// extractModelFromMultipart 从 multipart/form-data 原始字节中提取 model 字段
func extractModelFromMultipart(body []byte, boundary string) string {
	reader := multipart.NewReader(bytes.NewReader(body), boundary)
	for {
		part, err := reader.NextPart()
		if err != nil {
			break
		}
		if part.FormName() == "model" {
			val, err := io.ReadAll(io.LimitReader(part, 256))
			_ = part.Close()
			if err == nil {
				return strings.TrimSpace(string(val))
			}
			break
		}
		_ = part.Close()
	}
	return ""
}

// ============================================================================
// 路由选择
// ============================================================================

// selectRouteCandidates 根据请求选择路由候选
// 从proxy.go提取，遵循SRP原则
func (s *Server) selectRouteCandidates(ctx context.Context, c *gin.Context, originalModel string, clientProtocol string) ([]*model.Config, error) {
	requestMethod := c.Request.Method
	requestFamily := protocol.DetectRequestFamily(c.Request.URL.Path)
	tokenHash := ""
	if value, ok := c.Get("token_hash"); ok {
		tokenHash, _ = value.(string)
	}
	stickyScope := stickyScopeKey(tokenHash)

	// 智能路由选择：根据请求类型选择不同的路由策略
	if requestMethod == http.MethodGet && clientProtocol == util.ProtocolGemini {
		// Gemini 模型列表请求仍可路由到任意启用渠道。
		return s.selectCandidatesByClientProtocol(ctx, util.ProtocolGemini, stickyScope)
	}

	if clientProtocol == "" {
		return nil, errUnknownClientProtocol
	}
	if requestFamily == protocol.RequestFamilyAlphaSearch {
		return s.selectAlphaSearchCandidates(ctx, originalModel, stickyScope)
	}

	return s.selectCandidatesByModelAndClientProtocol(ctx, originalModel, clientProtocol, stickyScope)
}

// ============================================================================
// 主请求处理器
// ============================================================================

// handleSpecialRoutes 处理特殊路由（模型列表、token计数等）
// 返回 true 表示已处理，调用方应直接返回
func (s *Server) handleSpecialRoutes(c *gin.Context) bool {
	path := c.Request.URL.Path
	method := c.Request.Method

	switch {
	case method == http.MethodGet && path == "/v1/models":
		s.handleListOpenAIModels(c)
		return true
	case method == http.MethodGet && path == "/v1beta/models":
		s.handleListGeminiModels(c)
		return true
	case method == http.MethodPost && path == "/v1/messages/count_tokens":
		s.handleCountTokens(c)
		return true
	}
	return false
}

// HandleProxyRequest 通用透明代理处理器
func (s *Server) HandleProxyRequest(c *gin.Context) {
	if isResponsesWebsocketUpgradeRequest(c.Request) {
		s.HandleResponsesWebsocket(c)
		return
	}

	startTime := time.Now()
	tokenValue, _ := c.Get("token_id")
	requestTokenID, _ := tokenValue.(int64)
	var trace *requestTrace
	path := c.Request.URL.Path
	localMetadata := c.Request.Method == http.MethodGet && (path == "/v1/models" || path == "/v1beta/models") ||
		c.Request.Method == http.MethodPost && path == "/v1/messages/count_tokens"
	if !localMetadata {
		trace = newRequestTrace(startTime, requestTokenID, "http")
		c.Header(requestIDHeader, trace.id())
	}
	finalTraceStatus := 0
	defer func() {
		status := finalTraceStatus
		if status == 0 {
			status = c.Writer.Status()
		}
		s.persistRequestTrace(trace, status, status == StatusClientClosedRequest)
	}()

	// 并发控制
	waitStart := time.Now()
	release, ok := s.acquireConcurrencySlot(c)
	trace.setWait(time.Since(waitStart))
	if !ok {
		return
	}
	defer release()
	releaseBilling, billingOK := s.acquireBillingForHTTP(c)
	if !billingOK {
		return
	}
	defer releaseBilling()

	// 特殊路由优先处理
	if s.handleSpecialRoutes(c) {
		return
	}

	requestMethod := c.Request.Method

	// 提前获取客户端协议和认证信息，在解析请求体前检查协议限制
	clientProtocol, effectiveRequestPath := clientRequestMetadata(c)
	trace.setRequest("", string(clientProtocol), false)
	tokenHashStr := ""
	if v, ok := c.Get("token_hash"); ok {
		tokenHashStr, _ = v.(string)
	}

	// 检查协议限制（2026-09新增）
	// 必须在解析请求体之前检查，避免无权限请求消耗资源
	if tokenHashStr != "" && clientProtocol != "" {
		if !s.authService.IsProtocolAllowed(tokenHashStr, string(clientProtocol)) {
			c.JSON(http.StatusForbidden, gin.H{
				"error": fmt.Sprintf("protocol '%s' is not allowed for this token", clientProtocol),
			})
			return
		}
	}

	incoming, err := parseIncomingRequest(c, s.bodyLimits)
	if err != nil {
		if errors.Is(err, errBodyTooLarge) {
			c.JSON(http.StatusRequestEntityTooLarge, gin.H{"error": err.Error()})
			return
		}
		c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
		return
	}
	originalModel := incoming.originalModel
	all := incoming.body
	isStreaming := incoming.isStreaming
	if clientProtocol == protocol.Gemini {
		// Preserve escaped model bytes through routing/redirects and upstream
		// URL construction; decoded ?, # and % must remain model characters.
		effectiveRequestPath = c.Request.URL.EscapedPath()
	}
	trace.setRequest(originalModel, string(clientProtocol), isStreaming)

	if err := validateClientBodyMatchesProtocol(clientProtocol, all); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
		return
	}
	if protocol.DetectRequestFamily(effectiveRequestPath) == protocol.RequestFamilyAlphaSearch {
		all = sanitizeCodexAlphaSearchBody(all)
	}

	thinkingEffort := extractThinkingEffortFromJSON(all)

	tokenID, _ := c.Get("token_id")
	tokenIDInt64, _ := tokenID.(int64)

	if !s.enforceTokenLimits(c, tokenHashStr, incoming.authorizationModel()) {
		return
	}

	timeout := parseTimeout(c.Request.URL.Query(), c.Request.Header)
	ctx := c.Request.Context()
	var cancel context.CancelFunc
	if timeout > 0 {
		ctx, cancel = context.WithTimeout(ctx, timeout)
		defer cancel()
	}

	cacheTicket, cacheReason := s.beginRequestCache(c.Request, incoming, tokenHashStr, tokenIDInt64, clientProtocol)
	var cacheCapture *requestCacheCapture
	if cacheTicket == nil {
		// Quiet default-off traffic needs no cache badge or extra response header.
		if c.GetHeader(requestCacheHeader) != "" || s.requestCache != nil && s.requestCache.config.Enabled {
			trace.setCache("bypass", cacheReason)
			c.Header(requestCacheHeader, "bypass")
		}
	} else {
		defer s.requestCache.closeTicket(cacheTicket)
		cacheStatus := "miss"
		if cacheTicket.mode == "refresh" {
			cacheStatus = "refresh"
		}
		c.Header(requestCacheHeader, cacheStatus)
		// Candidate formation is read-only: a hit must not advance SWRR, pick a
		// credential, reserve an upstream slot, or alter sticky/cooldown state.
		view, cacheRouteErr := s.collectModelRouteSelection(ctx, originalModel, string(clientProtocol))
		if cacheRouteErr == nil {
			allowed, _ := s.authService.FilterAllowedChannels(tokenHashStr, view.channels)
			if len(allowed) > 0 {
				s.requestCache.markEligible()
				cached, reason := s.requestCache.lookup(cacheTicket, allowed, time.Now())
				cacheReason = reason
				if cached != nil {
					finalTraceStatus = s.writeRequestCacheHit(c, ctx, trace, cached, tokenHashStr, originalModel, startTime)
					return
				}
				cacheCapture = newRequestCacheCapture(c.Writer, s.requestCache, cacheTicket)
				defer cacheCapture.close()
			}
		}
		if cacheCapture == nil {
			cacheStatus, cacheReason = "bypass", "route_unavailable"
			c.Header(requestCacheHeader, cacheStatus)
			s.requestCache.bypass(cacheReason)
		}
		trace.setCache(cacheStatus, cacheReason)
	}

	var executionSession *responsesExecutionSession
	var routingSession *responsesExecutionSession
	var executionSessionRequestBody []byte
	var nativeRequestBody []byte
	if clientProtocol == protocol.Codex && isStreaming && requestMethod == http.MethodPost &&
		protocol.DetectRequestFamily(effectiveRequestPath) == protocol.RequestFamilyResponses {
		sessionID := responsesExecutionSessionID(c.Request.Header)
		// Ordinary HTTP requests only need process-local state when the client supplied
		// the explicit Session-Id contract. Cache routing hints are not conversation IDs.
		if tokenHashStr != "" && sessionID != "" {
			var releaseSession func()
			var errSession error
			executionSession, releaseSession, errSession = s.responsesExecutionSessions.acquire(tokenHashStr, sessionID)
			if errSession != nil {
				c.JSON(http.StatusTooManyRequests, gin.H{"error": errSession.Error()})
				return
			}
			defer releaseSession()
			if errAcquire := executionSession.acquireTurn(ctx); errAcquire != nil {
				c.JSON(http.StatusRequestTimeout, gin.H{"error": errAcquire.Error()})
				return
			}
			defer executionSession.releaseTurn()
			routingSession = executionSession
			replayBody, incrementalBody, localContinuation, errNormalize :=
				executionSession.transcript.normalizeHTTPRequests(all)
			if errNormalize != nil {
				c.JSON(http.StatusBadRequest, gin.H{"error": errNormalize.Error()})
				return
			}
			if !localContinuation {
				executionSession = nil
			} else {
				executionSessionRequestBody = replayBody
				// HTTP may continue an already established upstream websocket, but it must
				// never create one. Without an attached socket, preserve HTTP wire semantics.
				if _, connected := executionSession.upstream.targetSnapshot(); connected {
					all = replayBody
					nativeRequestBody = incrementalBody
				}
			}
		}
	}

	cands, err := s.selectRouteCandidates(ctx, c, originalModel, string(clientProtocol))
	if err != nil {
		if errors.Is(err, errUnknownClientProtocol) {
			c.JSON(http.StatusNotFound, gin.H{"error": "unsupported path"})
			return
		}
		c.JSON(http.StatusInternalServerError, gin.H{"error": "internal error"})
		return
	}

	if len(cands) == 0 {
		if protocol.DetectRequestFamily(effectiveRequestPath) == protocol.RequestFamilyAlphaSearch {
			writeEmptyAlphaSearchResponse(c.Writer)
			return
		}
		s.AddLogAsync(&model.LogEntry{
			RequestID:      trace.id(),
			Time:           model.JSONTime{Time: time.Now()},
			Model:          originalModel,
			LogSource:      model.LogSourceProxy,
			AuthTokenID:    tokenIDInt64,
			ClientProtocol: string(clientProtocol),
			StatusCode:     503,
			Message:        "no available upstream (all cooled or none)",
			IsStreaming:    isStreaming,
			ClientIP:       c.ClientIP(),
			ThinkingEffort: thinkingEffort,
		})
		c.JSON(http.StatusServiceUnavailable, gin.H{"error": "no available upstream (all cooled or none)"})
		return
	}

	if tokenHashStr != "" {
		filtered, restricted := s.authService.FilterAllowedChannels(tokenHashStr, cands)
		if restricted {
			cands = filtered
			if len(cands) == 0 {
				c.JSON(http.StatusForbidden, gin.H{
					"error": "no allowed upstream channel for this token",
				})
				return
			}
		}
	}
	if routingSession != nil {
		if channelID, ok := routingSession.routeChannelSnapshot(); ok {
			cands = prioritizePinnedCodexChannel(cands, channelID)
		}
	}

	reqCtx := &proxyRequestContext{
		trace:          trace,
		originalModel:  originalModel,
		clientProtocol: clientProtocol,
		requestMethod:  requestMethod,
		requestPath:    effectiveRequestPath,
		rawQuery:       c.Request.URL.RawQuery,
		body:           all,
		translatedBody: all,
		header:         c.Request.Header,
		isStreaming:    isStreaming,
		tokenHash:      tokenHashStr,
		tokenID:        tokenIDInt64,
		clientIP:       c.ClientIP(),
		startTime:      startTime,
		thinkingEffort: thinkingEffort,
	}
	if routingSession != nil {
		reqCtx.routingSession = routingSession
	}
	if executionSession != nil && nativeRequestBody != nil {
		reqCtx.nativeCodexWS = executionSession.upstream
		reqCtx.nativeCodexBody = nativeRequestBody
	}
	reqCtx.observer = &ForwardObserver{
		OnBytesRead: func(n int64) {
			s.activeRequests.AddBytes(reqCtx.activeReqID, n)
		},
		OnFirstByteRead: func() {
			s.activeRequests.SetClientFirstByteTime(reqCtx.activeReqID, time.Since(reqCtx.attemptStartTime))
		},
		OnUpstreamWebsocket: func(upstreamWebsocket bool) {
			s.activeRequests.SetUpstreamWebsocket(reqCtx.activeReqID, upstreamWebsocket)
		},
		OnDebugCapture: func(dc *debugCapture) {
			s.activeRequests.SetDebugCapture(reqCtx.activeReqID, dc)
		},
	}
	if cacheCapture != nil {
		reqCtx.observer.OnRequestCacheBypass = cacheCapture.block
	}
	defer func() {
		if reqCtx.activeReqID > 0 {
			s.activeRequests.Remove(reqCtx.activeReqID)
		}
	}()

	var forwardWriter http.ResponseWriter = c.Writer
	if cacheCapture != nil {
		forwardWriter = cacheCapture
	}
	forwardWriter = requestTraceFirstWriteWriter{ResponseWriter: forwardWriter, trace: trace}
	lastResult, succeeded := s.runProxyAttemptLoop(ctx, cands, reqCtx, forwardWriter)
	if lastResult != nil {
		finalTraceStatus = lastResult.status
		if !succeeded {
			finalTraceStatus = determineFinalClientStatus(lastResult)
			if finalTraceStatus >= 200 && finalTraceStatus < 300 {
				finalTraceStatus = http.StatusBadGateway
			}
		}
	}
	if succeeded {
		if cacheCapture != nil {
			s.finishRequestCacheFill(ctx, trace, cacheTicket, cacheCapture, lastResult, cands, clientProtocol, tokenHashStr, cacheReason)
		}
		if executionSession != nil && lastResult != nil && lastResult.hasResponsesTurn {
			s.responsesExecutionSessions.commit(executionSession, executionSessionRequestBody, lastResult.responsesTurn)
		}
		return
	}
	if cacheCapture != nil {
		reason := "upstream_error"
		if ctx.Err() != nil || lastResult != nil && lastResult.isClientCanceled {
			reason = "canceled"
		}
		trace.setCache(cacheTraceStatus(cacheTicket), reason)
		s.requestCache.reject(reason)
	}

	s.writeFinalProxyResponse(c, reqCtx, originalModel, isStreaming, lastResult, len(cands))
}

func determineFinalClientStatus(lastResult *proxyResult) int {
	if lastResult == nil || lastResult.status == 0 {
		return http.StatusServiceUnavailable
	}

	status := lastResult.status

	// 499处理：区分客户端取消 vs 上游返回的499
	if status == util.StatusClientClosedRequest {
		if lastResult.isClientCanceled {
			return status // 真正的客户端取消，透传499
		}
		return http.StatusBadGateway // 上游499，映射为502
	}

	// 仅映射内部状态码（596-599），其他全部透传
	return util.ClientStatusFor(status)
}

func shouldStopTryingChannels(result *proxyResult) bool {
	if result == nil {
		return true
	}
	// 客户端取消：立即停止
	if result.isClientCanceled {
		return true
	}
	return result.nextAction.Retry == cooldown.RetryNone
}

// enforceTokenLimits 检查 token 的模型限制与费用限额。
// 违规时已写响应并返回 false，调用方应直接 return。
func (s *Server) enforceTokenLimits(c *gin.Context, tokenHash, originalModel string) bool {
	// 检查令牌模型限制（2026-01新增）
	if tokenHash != "" && originalModel != "" {
		if !s.authService.IsModelAllowed(tokenHash, originalModel) {
			c.JSON(http.StatusForbidden, gin.H{
				"error": fmt.Sprintf("model '%s' is not allowed for this token", originalModel),
			})
			return false
		}
	}

	// 检查令牌费用限额（2026-01新增）
	// 设计决策：在请求开始时检查，费用在请求完成后记账。
	// 超额窗口：预检（IsCostLimitExceeded/RLock）与记账（AddCostToCache/Lock）之间是
	// check-then-act。设了 max_concurrency 时最多超额并发上限个请求；未设上限时 N 个并发
	// 请求可同时通过预检后全部超额——费用最终都会记账，限额是“滞后 N 个请求才封顶”，非永久绕过。
	// 原因：费用只有在请求完成后才能精确计算（token数量由上游返回），此处只能做预检查。
	// 严格“先扣费后请求”需复杂的预估+退款机制，不值得（YAGNI）。
	if tokenHash != "" {
		usedMicro, limitMicro, exceeded := s.authService.IsCostLimitExceeded(tokenHash)
		if exceeded {
			used := util.MicroUSDToUSD(usedMicro)
			limit := util.MicroUSDToUSD(limitMicro)
			c.JSON(http.StatusTooManyRequests, gin.H{
				"error": gin.H{
					"message": fmt.Sprintf("Cost limit exceeded: $%.2f used of $%.2f limit", used, limit),
					"type":    "insufficient_quota",
					"code":    "cost_limit_exceeded",
				},
			})
			return false
		}
	}

	return true
}

// runProxyAttemptLoop 按优先级遍历候选渠道。
// 返回最后一次结果（可能 nil），调用方据此决定是否兜底响应。
// succeeded 时内部已写响应，调用方应停止后续 writeFinal 步骤。
func (s *Server) runProxyAttemptLoop(
	ctx context.Context,
	cands []*model.Config,
	reqCtx *proxyRequestContext,
	w http.ResponseWriter,
) (lastResult *proxyResult, succeeded bool) {
	return s.runProxyAttemptLoopWithFailureBoundary(ctx, cands, reqCtx, w, nil)
}

func (s *Server) runProxyAttemptLoopWithFailureBoundary(
	ctx context.Context,
	cands []*model.Config,
	reqCtx *proxyRequestContext,
	w http.ResponseWriter,
	stopAfterFailure func(current, next *model.Config, result *proxyResult) bool,
) (lastResult *proxyResult, succeeded bool) {
	sawAlphaSearchUnsupported := false
	stickyScope := stickyScopeKey(reqCtx.tokenHash)
	for index, cfg := range cands {
		beforeAttempt := reqCtx.trace.number()
		result, err := s.tryChannelWithKeys(ctx, cfg, reqCtx, w)
		if reqCtx.trace.number() == beforeAttempt && (err != nil || result != nil && !result.succeeded) {
			reason, status := "channel_unavailable", http.StatusServiceUnavailable
			switch {
			case errors.Is(err, ErrAllKeysUnavailable):
				reason = "all_keys_unavailable"
			case errors.Is(err, ErrChannelRPMExceeded):
				reason, status = "channel_rpm_limit", http.StatusTooManyRequests
			case errors.Is(err, ErrChannelConcurrencyExceeded):
				reason, status = "channel_concurrency_limit", http.StatusTooManyRequests
			case result != nil:
				status = result.status
			}
			reqCtx.trace.skipped(cfg, -1, "", reason, status)
		}

		// 所有Key冷却：触发渠道级冷却(503)，防止后续请求重复尝试
		// 使用 cooldownManager.HandleError 统一处理（DRY原则）
		// 以下几种「未能真正发出请求」的跳过分支同样要清除粘性：
		// 渠道此刻不可用，继续把它当作首选只会让每个请求都先撞一次墙。
		if err != nil && errors.Is(err, ErrAllKeysUnavailable) {
			log.Printf("[ROUTE] 渠道 %s (ID=%d) 未尝试：所有 Key 当前不可用（冷却或已被本请求尝试）", cfg.Name, cfg.ID)
			s.stickyRouter.forget(stickyScope, reqCtx.originalModel)
			// 统一走 applyCooldownDecision：断开取消链+按决策执行缓存失效
			s.applyCooldownDecision(ctx, cfg, httpErrorInputFromParts(cfg.ID, cooldown.NoKeyIndex, 503, nil, nil))
			continue
		}

		// [WARN] 所有Key验证失败，尝试下一个渠道
		if err != nil && errors.Is(err, ErrAllKeysExhausted) {
			log.Printf("[WARN] 渠道 %s (ID=%d) 所有Key验证失败，跳过该渠道", cfg.Name, cfg.ID)
			s.stickyRouter.forget(stickyScope, reqCtx.originalModel)
			continue
		}

		if err != nil && errors.Is(err, ErrChannelRPMExceeded) {
			log.Printf("[INFO] 渠道 %s (ID=%d) 已达到RPM限制，跳过该渠道", cfg.Name, cfg.ID)
			s.stickyRouter.forget(stickyScope, reqCtx.originalModel)
			continue
		}

		if err != nil && errors.Is(err, ErrChannelConcurrencyExceeded) {
			log.Printf("[INFO] 渠道 %s (ID=%d) 已达到并发限制，跳过该渠道", cfg.Name, cfg.ID)
			s.stickyRouter.forget(stickyScope, reqCtx.originalModel)
			continue
		}

		if result != nil {
			if result.protocolCapabilityMissing && protocol.DetectRequestFamily(reqCtx.requestPath) == protocol.RequestFamilyAlphaSearch {
				sawAlphaSearchUnsupported = true
			}
			if result.succeeded {
				// 粘性策略据此在下个请求继续使用该渠道。
				// 无条件记录：策略关闭时 selector 不会读取，开关切换后立即生效。
				s.stickyRouter.remember(stickyScope, reqCtx.originalModel, cfg.ID)
				return result, true
			}

			lastResult = result
			// 该渠道本次失败，清除粘性，下个请求回到正常轮询。
			s.stickyRouter.forget(stickyScope, reqCtx.originalModel)
			if index+1 < len(cands) {
				log.Printf("[ROUTE] 渠道 %s (ID=%d) 返回 %d，下一步=%v，继续检查后续候选", cfg.Name, cfg.ID, result.status, result.nextAction)
			}

			// 客户端已取消：别再浪费资源“重试”了。
			if result.isClientCanceled {
				break
			}

			if shouldStopTryingChannels(result) {
				break
			}

			if stopAfterFailure != nil && index+1 < len(cands) &&
				stopAfterFailure(cfg, cands[index+1], result) {
				break
			}
		}
	}
	if sawAlphaSearchUnsupported &&
		protocol.DetectRequestFamily(reqCtx.requestPath) == protocol.RequestFamilyAlphaSearch &&
		(lastResult == nil || (!lastResult.isClientCanceled && lastResult.nextAction.Retry != cooldown.RetryNone)) {
		writeEmptyAlphaSearchResponse(w)
		return &proxyResult{status: http.StatusOK, succeeded: true, nextAction: cooldown.Decision{Retry: cooldown.RetryNone, Effect: cooldown.EffectNone}}, true
	}

	return lastResult, false
}

func writeEmptyAlphaSearchResponse(w http.ResponseWriter) {
	header := make(http.Header, 2)
	header.Set("Content-Type", "application/json; charset=utf-8")
	header.Set("X-PivotFlow-Search-Fallback", "empty")
	writeResponseWithHeaders(w, http.StatusOK, header, []byte(`{"encrypted_output":null,"output":"","results":[]}`))
}

// writeFinalProxyResponse 所有渠道失败时写最终响应：
// 计算 finalStatus、决定 skipLog、透传 body 或 JSON 错误。
func (s *Server) writeFinalProxyResponse(
	c *gin.Context,
	reqCtx *proxyRequestContext,
	originalModel string,
	isStreaming bool,
	lastResult *proxyResult,
	candidateCount int,
) {
	// 所有渠道都失败：返回“最后一次实际失败”的状态码（并映射内部状态码），避免一律伪装成503。
	finalStatus := determineFinalClientStatus(lastResult)

	msg := "exhausted backends"
	if lastResult != nil && lastResult.isClientCanceled {
		msg = "client closed request (context canceled)"
	} else if lastResult != nil && lastResult.status == 499 && finalStatus != 499 {
		// 上游返回 499 没有任何“客户端取消”的语义价值：对外统一视为网关错误。
		msg = "upstream returned 499 (mapped)"
	} else if finalStatus != http.StatusServiceUnavailable {
		msg = fmt.Sprintf("upstream status %d", finalStatus)
	}

	// 过滤不需要汇总日志的场景
	// - 客户端取消（499）：已在 handleNetworkError 中记录渠道级日志
	// - 客户端错误（400）：已在渠道级日志记录，汇总日志冗余
	// - 候选池 ≤1：实际只尝试了 1 个渠道，渠道级日志已完整反映失败原因，汇总日志冗余
	skipLog := lastResult != nil && (lastResult.isClientCanceled || finalStatus == http.StatusBadRequest)
	skipLog = skipLog || candidateCount <= 1
	if !skipLog {
		s.AddLogAsync(&model.LogEntry{
			RequestID:      reqCtx.trace.id(),
			AuthTokenID:    reqCtx.tokenID,
			Time:           model.JSONTime{Time: reqCtx.startTime},
			Model:          originalModel,
			LogSource:      model.LogSourceProxy,
			ClientProtocol: string(reqCtx.clientProtocol),
			StatusCode:     finalStatus,
			Message:        msg,
			Duration:       time.Since(reqCtx.startTime).Seconds(),
			IsStreaming:    isStreaming,
			ClientIP:       reqCtx.clientIP,
		})
	}

	if lastResult != nil && lastResult.status != 0 {
		// 透明代理原则：透传所有上游响应（状态码+header+body）
		writeResponseWithHeaders(c.Writer, finalStatus, lastResult.header, lastResult.body)
		return
	}

	disableResponseWriteTimeout(c.Writer, "最终响应")
	c.JSON(finalStatus, gin.H{"error": "no upstream available"})
}
