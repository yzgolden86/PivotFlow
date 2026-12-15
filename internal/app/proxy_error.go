package app

import (
	"context"
	"errors"
	"log"
	"net/http"
	"strings"
	"time"

	"github.com/yzgolden86/PivotFlow/internal/cooldown"
	"github.com/yzgolden86/PivotFlow/internal/model"
	"github.com/yzgolden86/PivotFlow/internal/protocol"
	"github.com/yzgolden86/PivotFlow/internal/util"
)

// ============================================================================
// 错误处理核心函数
// ============================================================================

const cooldownWriteTimeout = 3 * time.Second

func cooldownWriteContext(ctx context.Context) (context.Context, context.CancelFunc) {
	// 断开请求取消链，但保留 ctx.Value（例如 trace ID）。
	// 避免客户端取消/首字节超时导致冷却写入或清理被短路，从而出现“坏 Key/渠道反复被打爆”或“冷却未清除”的假象。
	return context.WithTimeout(context.WithoutCancel(ctx), cooldownWriteTimeout)
}

func (s *Server) applyCooldownDecision(
	ctx context.Context,
	cfg *model.Config,
	in cooldown.ErrorInput,
) cooldown.Decision {
	cooldownCtx, cancel := cooldownWriteContext(ctx)
	defer cancel()

	in = s.completeCooldownInput(cfg, in)

	var decision cooldown.Decision
	if cfg.RetryOtherKeysOnFailure {
		var err error
		decision, _, err = s.cooldownManager.ApplyEffectWithKeyFallback(cooldownCtx, in)
		if err != nil {
			log.Printf("[WARN] ApplyEffectWithKeyFallback failed (channel=%d, key=%d): %v", in.ChannelID, in.KeyIndex, err)
			return cooldown.Decision{Retry: cooldown.RetryNone, Effect: cooldown.EffectNone}
		}
		// ApplyEffectWithKeyFallback already handles exhaustion promotion
	} else {
		var err error
		decision, err = s.cooldownManager.Decide(cooldownCtx, in)
		if err != nil {
			log.Printf("[WARN] Decide failed (channel=%d, key=%d): %v", in.ChannelID, in.KeyIndex, err)
			return cooldown.Decision{Retry: cooldown.RetryNone, Effect: cooldown.EffectNone}
		}
		exhausted := s.cooldownManager.ApplyEffect(cooldownCtx, decision, in.ChannelID, in.KeyIndex, in.StatusCode)
		if exhausted {
			// Resource exhaustion: key/model cooldown promoted to channel cooldown
			decision.Retry = cooldown.RetryNextChannel
		}
	}

	if decision.Retry == cooldown.RetryNextKey || decision.Retry == cooldown.RetryNextChannel {
		s.invalidateChannelRelatedCache(cfg.ID)
	}

	return decision
}

func (s *Server) decideCooldownAction(
	ctx context.Context,
	cfg *model.Config,
	in cooldown.ErrorInput,
) cooldown.Decision {
	in = s.completeCooldownInput(cfg, in)
	decision, _ := s.cooldownManager.Decide(ctx, in)
	return decision
}

func (s *Server) completeCooldownInput(cfg *model.Config, in cooldown.ErrorInput) cooldown.ErrorInput {
	in.CooldownDetectionRules, _ = s.effectiveChannelCooldownDetectionRules(cfg.CooldownDetectionRules)
	if strings.TrimSpace(in.Model) != "" && len(in.ChannelModels) == 0 {
		in.ChannelModels = s.channelModelCooldownKeys(cfg)
	}
	return in
}

func (s *Server) effectiveChannelCooldownDetectionRules(channelRules *model.CooldownDetectionRules) (*model.CooldownDetectionRules, bool) {
	if channelRules == nil || channelRules.IsEmpty() {
		return s.globalCooldownDetectionRules, true
	}
	return channelRules, false
}

// evaluateCooldownRuleID 仅用于日志记录：评估冷却规则并返回命中的 rule_id。
// 只在有实际错误响应体时调用（网络错误无可信 body，不进规则匹配）。
func (s *Server) evaluateCooldownRuleID(cfg *model.Config, statusCode int, errorBody []byte) string {
	if cfg == nil || len(errorBody) == 0 {
		return ""
	}
	rules, _ := s.effectiveChannelCooldownDetectionRules(cfg.CooldownDetectionRules)
	if rules == nil || rules.IsEmpty() {
		return ""
	}
	evaluation := cooldown.EvaluateCooldownDetectionRules(rules, cooldown.DetectionInput{
		StatusCode: statusCode,
		ErrorBody:  errorBody,
	}, time.Now())
	if evaluation.Matched {
		return evaluation.RuleID
	}
	return ""
}

func (s *Server) channelModelCooldownKeys(cfg *model.Config) []string {
	if cfg == nil || len(cfg.ModelEntries) == 0 {
		return nil
	}

	seen := make(map[string]struct{}, len(cfg.ModelEntries))
	models := make([]string, 0, len(cfg.ModelEntries))
	for _, upstreamProtocol := range protocol.AllProtocols() {
		for _, entry := range cfg.ModelEntries {
			if entry.Disabled {
				continue
			}
			modelName := strings.TrimSpace(s.resolveFinalUpstreamModel(cfg, entry.Model, string(upstreamProtocol)))
			if modelName == "" {
				continue
			}
			if _, exists := seen[modelName]; exists {
				continue
			}
			seen[modelName] = struct{}{}
			models = append(models, modelName)
		}
	}
	return models
}

func httpErrorInput(channelID int64, keyIndex int, res *fwResult) cooldown.ErrorInput {
	if res == nil {
		return httpErrorInputFromParts(channelID, keyIndex, 0, nil, nil)
	}
	in := httpErrorInputFromParts(channelID, keyIndex, res.Status, res.Body, res.Header)
	if res.UpstreamStatus != 0 {
		in.UpstreamStatusCode = res.UpstreamStatus
	}
	return in
}

func httpErrorInputFromParts(
	channelID int64,
	keyIndex int,
	statusCode int,
	body []byte,
	headers map[string][]string,
) cooldown.ErrorInput {
	return cooldown.ErrorInput{
		ChannelID:          channelID,
		KeyIndex:           keyIndex,
		StatusCode:         statusCode,
		UpstreamStatusCode: statusCode,
		ErrorBody:          body,
		IsNetworkError:     false,
		Headers:            headers,
	}
}

func networkErrorInput(channelID int64, keyIndex int, statusCode int) cooldown.ErrorInput {
	return cooldown.ErrorInput{
		ChannelID:      channelID,
		KeyIndex:       keyIndex,
		StatusCode:     statusCode,
		ErrorBody:      nil,
		IsNetworkError: true,
		Headers:        nil,
	}
}

func cooldownInputForModel(in cooldown.ErrorInput, model string) cooldown.ErrorInput {
	in.Model = strings.TrimSpace(model)
	return in
}

func isProtocolEndpointMissing(res *fwResult) bool {
	if res == nil || res.ResponseCommitted {
		return false
	}
	return util.ShouldFallbackProtocol(res.Status, res.Body)
}

func (s *Server) logProxyResult(
	reqCtx *proxyRequestContext,
	cfg *model.Config,
	actualModel string,
	selectedKey string,
	statusCode int,
	duration float64,
	res *fwResult,
	errMsg string,
) {
	ruleID := ""
	// 只在错误场景且有响应体时尝试匹配冷却规则（网络错误无可信 body）
	if statusCode >= 400 && res != nil && len(res.Body) > 0 {
		ruleID = s.evaluateCooldownRuleID(cfg, statusCode, res.Body)
	}
	var snapshot *requestCostSnapshot
	if statusCode >= http.StatusOK && statusCode < http.StatusMultipleChoices && res != nil {
		snapshot = s.costSnapshotForProxy(reqCtx, cfg, actualModel, res)
	}
	entry := buildLogEntry(logEntryParams{
		RequestModel:     reqCtx.originalModel,
		ActualModel:      actualModel,
		RequestPath:      reqCtx.requestPath,
		ChannelID:        cfg.ID,
		StatusCode:       statusCode,
		Duration:         duration,
		IsStreaming:      reqCtx.isStreaming,
		APIKeyUsed:       selectedKey,
		AuthTokenID:      reqCtx.tokenID,
		ClientProtocol:   reqCtx.clientProtocol,
		UpstreamProtocol: reqCtx.upstreamProtocol,
		ClientIP:         reqCtx.clientIP,
		BaseURL:          reqCtx.baseURL,
		Result:           res,
		ErrMsg:           errMsg,
		StartTime:        reqCtx.attemptStartTime,
		DebugData:        reqCtx.debugData,
		CostMultiplier:   requestCostMultiplier(reqCtx, cfg),
		ThinkingEffort:   reqCtx.thinkingEffort,
		CostSnapshot:     snapshot,
		RuleID:           ruleID,
	})
	entry.RequestID = reqCtx.trace.id()
	entry.AttemptNumber = reqCtx.trace.number()
	s.AddLogAsync(entry)
}

// siteCostForLog prices a successful request with the owning site's own ratios.
// Returns nil whenever those prices are unavailable, so the log falls back to
// the local estimate instead of recording a number we cannot stand behind.
func (s *Server) siteCostForLog(actualModel, requestModel string, cfg *model.Config, statusCode int, res *fwResult) *float64 {
	if res == nil || cfg == nil || statusCode < http.StatusOK || statusCode >= http.StatusMultipleChoices {
		return nil
	}
	billingModel := strings.TrimSpace(actualModel)
	if billingModel == "" {
		billingModel = strings.TrimSpace(requestModel)
	}
	return s.siteCostForBillingModel(billingModel, cfg.ID, res)
}

func (s *Server) siteCostForBillingModel(billingModel string, channelID int64, res *fwResult) *float64 {
	if res == nil {
		return nil
	}
	if !res.siteEstimateResolved {
		estimate, ok := s.siteSourcedEstimate(billingModel, channelID, res)
		if ok {
			res.siteEstimate = &estimate
		}
		res.siteEstimateResolved = true
	}
	if res.siteEstimate == nil {
		return nil
	}
	return &res.siteEstimate.cost
}

// costSnapshotForProxy is used after a completed attempt. The same result is
// consumed sequentially by logging and token accounting, and the snapshot is
// scoped to that attempt rather than a global model-price cache.
func (s *Server) costSnapshotForProxy(reqCtx *proxyRequestContext, cfg *model.Config, actualModel string, res *fwResult) *requestCostSnapshot {
	if res == nil || reqCtx == nil || cfg == nil {
		return nil
	}
	if res.costSnapshot == nil {
		billingModel := resolveProxyBillingModel(reqCtx.requestPath, actualModel, reqCtx.originalModel)
		siteCost := s.siteCostForLog(actualModel, reqCtx.originalModel, cfg, res.Status, res)
		snapshot := resolveRequestCost(billingModel, res, requestCostMultiplier(reqCtx, cfg), siteCost, res.siteEstimate)
		res.costSnapshot = &snapshot
	}
	return res.costSnapshot
}

// costSourceForSiteCost labels an amount that has already been resolved. A
// non-nil site cost carries a site-price estimate; everything else is local.
func costSourceForSiteCost(siteCost *float64) string {
	if siteCost != nil {
		return costSourceSite
	}
	return costSourceLocal
}

func (s *Server) updateTokenStatsForProxy(
	reqCtx *proxyRequestContext,
	cfg *model.Config,
	isSuccess bool,
	duration float64,
	res *fwResult,
	actualModel string,
) {
	requestModel := ""
	requestPath := ""
	if reqCtx != nil {
		requestModel = reqCtx.originalModel
		requestPath = reqCtx.requestPath
	}
	statusCode := 0
	if res != nil {
		statusCode = res.Status
	}
	billingModel := resolveProxyBillingModel(requestPath, actualModel, requestModel)
	// Resolve the charge once and pass the amount itself to token accounting.
	// Looking up only the source would let the token path keep the local list
	// price while the log stores the site charge.
	siteCost := s.siteCostForLog(actualModel, requestModel, cfg, statusCode, res)
	s.updateTokenStatsAsync(reqCtx.tokenHash, requestCostMultiplier(reqCtx, cfg), siteCost, isSuccess, duration, reqCtx.isStreaming, res, billingModel)
}

// handleNetworkError 处理网络错误
// 从proxy.go提取，遵循SRP原则
// [FIX] 2025-12: 添加 res 和 reqCtx 参数，用于保留 499 场景下已消耗的 token 统计
// 契约: reqCtx 不能为 nil（用于获取 originalModel, tokenHash, isStreaming）
func (s *Server) handleNetworkError(
	ctx context.Context,
	cfg *model.Config,
	keyIndex int,
	actualModel string, // [INFO] 重定向后的实际模型名称
	selectedKey string,
	_ int64, // authTokenID: API令牌ID（用于日志记录，2025-12新增，当前未使用）
	_ string, // clientIP: 客户端IP（用于日志记录，2025-12新增，当前未使用）
	duration float64,
	err error,
	res *fwResult, // [FIX] 流式响应中途取消时，res 包含已解析的 token 统计
	reqCtx *proxyRequestContext, // [FIX] 用于获取 tokenHash 和 isStreaming
	deferChannelCooldown bool,
) (*proxyResult, cooldown.Decision) {
	statusCode, _, shouldRetry := util.ClassifyError(err)

	// 记录日志：requestModel=原始请求模型，actualModel=实际转发模型
	// Duration 使用「当前渠道开始到现在」的累计耗时：覆盖渠道内多 Key/多 URL 的累计等待时间，
	// 但不跨越渠道边界，避免把先前渠道耗时算到本渠道日志上。
	s.logProxyResult(reqCtx, cfg, actualModel, selectedKey, statusCode, time.Since(reqCtx.channelStartTime).Seconds(), res, err.Error())

	failure := &proxyResult{
		status:           statusCode,
		body:             []byte(err.Error()),
		channelID:        &cfg.ID,
		duration:         duration,
		succeeded:        false,
		isClientCanceled: errors.Is(err, context.Canceled),
	}

	// [FIX] 2025-12: 保留 499 场景下已消耗的 token 统计
	// 场景：流式响应中途取消（用户点"停止"），上游已消耗 token 但之前被丢弃
	// 修复：即使请求失败，也记录已解析的 token 统计（用于计费和统计）
	// [FIX] 2026-01: 499（客户端取消）不计入 failure_count，与 logs 表聚合逻辑保持一致
	if statusCode != 499 && res != nil && hasConsumedTokens(res) {
		// isSuccess=false 表示请求失败，但仍记录已消耗的 token
		s.updateTokenStatsForProxy(reqCtx, cfg, false, duration, res, actualModel)
	}

	if !shouldRetry {
		failure.nextAction = cooldown.Decision{Retry: cooldown.RetryNone, Effect: cooldown.EffectNone}
		return failure, failure.nextAction
	}

	input := cooldownInputForModel(networkErrorInput(cfg.ID, keyIndex, statusCode), actualModel)
	input.ModelScoped = util.IsModelScopedNetworkError(err)
	if deferChannelCooldown {
		action := s.decideCooldownAction(ctx, cfg, input)
		keyFallback := cfg.RetryOtherKeysOnFailure &&
			s.cooldownManager.CanFallbackToOtherKey(s.completeCooldownInput(cfg, input))
		if action.Retry == cooldown.RetryNextChannel && !keyFallback {
			failure.nextAction = action
			return failure, action
		}
	}

	decision := s.applyCooldownDecision(ctx, cfg, input)
	failure.nextAction = decision
	return failure, decision
}

// hasConsumedTokens 检查响应是否包含已消耗的 token 统计
// 用于判断是否需要在错误场景下记录 token 统计
func hasConsumedTokens(res *fwResult) bool {
	if res == nil {
		return false
	}
	return res.InputTokens > 0 || res.OutputTokens > 0 ||
		res.CacheReadInputTokens > 0 || res.CacheCreationInputTokens > 0
}

type tokenStatsUpdate struct {
	tokenHash           string
	isSuccess           bool
	duration            float64
	isStreaming         bool
	firstByteTime       float64
	promptTokens        int64
	completionTokens    int64
	cacheReadTokens     int64
	cacheCreationTokens int64
	costUSD             float64  // 标准成本
	costMultiplier      float64  // 渠道倍率（0=免费，<0 视为 1）
	siteCost            *float64 // 非 nil 时按站点价目表估算，已包含上游组倍率。
	costInvalid         bool
}

func (s *Server) tokenStatsWorker() {
	defer s.wg.Done()

	if s.tokenStatsCh == nil {
		return
	}

	for {
		select {
		case <-s.shutdownCh:
			s.drainTokenStats()
			return
		case upd := <-s.tokenStatsCh:
			s.applyTokenStatsUpdate(upd)
		}
	}
}

func (s *Server) drainTokenStats() {
	for {
		select {
		case upd := <-s.tokenStatsCh:
			s.applyTokenStatsUpdate(upd)
		default:
			return
		}
	}
}

func (s *Server) applyTokenStatsUpdate(upd tokenStatsUpdate) {
	updateCtx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()

	// 有效费用用于内存限额与 auth_tokens.effective_cost_usd。
	// 站点估算金额已包含上游价目表与用户组倍率，不能再乘本地渠道倍率。
	effectiveCostUSD := effectiveCost(upd.costUSD, upd.costMultiplier, costSourceForSiteCost(upd.siteCost))

	// 内存缓存是费用限额的实时权威来源。DB 落盘失败不能让限额 fail-open。
	if upd.isSuccess && upd.costUSD > 0 && s.authService != nil {
		s.authService.AddCostToCache(upd.tokenHash, util.USDToMicroUSD(effectiveCostUSD))
	}

	finish := s.tokenStatsOperation.Begin()
	if err := s.store.UpdateTokenStats(updateCtx, upd.tokenHash, upd.isSuccess, upd.duration, upd.isStreaming, upd.firstByteTime, upd.promptTokens, upd.completionTokens, upd.cacheReadTokens, upd.cacheCreationTokens, upd.costUSD, effectiveCostUSD); err != nil {
		// Token 被删除是正常的并发场景（请求进行中 token 被删除），静默忽略
		if strings.Contains(err.Error(), "token not found") {
			finish(nil)
			return
		}
		finish(err)
		log.Printf("[ERROR] 更新令牌统计失败 hash=%s: %v", upd.tokenHash, err)
		return
	}
	finish(nil)
}

// updateTokenStatsAsync 异步更新Token统计（DRY原则：消除重复代码）
// 参数:
//   - tokenHash: Token哈希值
//   - costMultiplier: 渠道成本倍率（0=免费，<0 视为 1），影响 AddCostToCache 的累加口径
//   - siteCost: 站点价目估算；非 nil 时优先使用，缺失时回退本地公开价估算
//   - isSuccess: 请求是否成功
//   - duration: 请求耗时
//   - isStreaming: 是否流式请求
//   - res: 转发结果（成功时用于提取token数量，失败时传nil）
//   - actualModel: 实际模型名称（用于计费）
func (s *Server) updateTokenStatsAsync(tokenHash string, costMultiplier float64, siteCost *float64, isSuccess bool, duration float64, isStreaming bool, res *fwResult, actualModel string) {
	if tokenHash == "" {
		return
	}

	var promptTokens, completionTokens, cacheReadTokens, cacheCreationTokens int64
	var costUSD float64
	var firstByteTime float64
	var costInvalid bool

	if res != nil {
		firstByteTime = res.FirstByteTime
	}
	if isSuccess && res != nil {
		promptTokens = int64(res.InputTokens)
		completionTokens = int64(res.OutputTokens)
		cacheReadTokens = int64(res.CacheReadInputTokens)
		cacheCreationTokens = int64(res.CacheCreationInputTokens)
		snapshot := res.costSnapshot
		if snapshot == nil {
			computed := resolveRequestCost(actualModel, res, costMultiplier, siteCost, res.siteEstimate)
			snapshot = &computed
			res.costSnapshot = snapshot
		}
		costUSD = snapshot.cost
		costInvalid = snapshot.status == model.CostStatusInvalid
		costMultiplier = snapshot.multiplier
		if snapshot.source == costSourceSite {
			if siteCost == nil {
				// The frozen source decides accounting even if a compatibility
				// caller no longer supplies the resolved site amount pointer.
				siteCost = &snapshot.cost
			}
		} else {
			siteCost = nil
		}

		// 财务安全检查：费用为0但有token消耗时告警（可能是定价缺失）
		if costUSD == 0.0 && (res.InputTokens > 0 || res.OutputTokens > 0) {
			log.Printf("[WARN] 计费 cost=0 但有 token 消耗（可能定价缺失） model=%s in=%d out=%d cache_r=%d cache_5m=%d cache_1h=%d",
				actualModel, res.InputTokens, res.OutputTokens, res.CacheReadInputTokens, res.Cache5mInputTokens, res.Cache1hInputTokens)
		}
	}

	upd := tokenStatsUpdate{
		tokenHash:           tokenHash,
		isSuccess:           isSuccess,
		duration:            duration,
		isStreaming:         isStreaming,
		firstByteTime:       firstByteTime,
		promptTokens:        promptTokens,
		completionTokens:    completionTokens,
		cacheReadTokens:     cacheReadTokens,
		cacheCreationTokens: cacheCreationTokens,
		costUSD:             costUSD,
		costMultiplier:      costMultiplier,
		siteCost:            siteCost,
		costInvalid:         costInvalid,
	}
	if isSuccess && s.billing != nil {
		event := newTokenSettlement(upd)
		if event.CostInvalid {
			s.billing.invalidCosts.Add(1)
		}
		if s.authService != nil {
			s.authService.AddCostToCache(tokenHash, util.USDToMicroUSD(event.EffectiveCostUSD))
		}
		s.billing.record(event)
		return
	}

	// ✅ shutdown期间仍需保证在途请求的计费/用量落库：
	// - 这时 worker 可能正在退出/队列可能不再被消费
	// - 直接同步写入可避免“优雅关闭=静默丢账单”的时序窗口
	if s.isShuttingDown.Load() || isSuccess {
		s.applyTokenStatsUpdate(upd)
		return
	}

	// Only non-billing failure statistics may be discarded under saturation.
	if s.tokenStatsCh == nil {
		return
	}
	select {
	case s.tokenStatsCh <- upd:
	default:
		count := s.tokenStatsDropCount.Add(1)
		s.tokenStatsLastDroppedAt.Store(time.Now().UnixMilli())
		if count%100 == 1 {
			log.Printf("[WARN] Token统计队列已满，失败请求统计被丢弃 (累计: %d)", count)
		}
	}
}

// handleProxySuccess 处理代理成功响应（业务逻辑层）
// 使用 cooldownManager 统一管理冷却状态清除
// 注意：与 handleSuccessResponse（HTTP层）不同
func (s *Server) handleProxySuccess(
	ctx context.Context,
	cfg *model.Config,
	keyIndex int,
	actualModel string,
	selectedKey string,
	res *fwResult,
	duration float64,
	reqCtx *proxyRequestContext,
) (*proxyResult, cooldown.Decision) {
	cooldownCtx, cancel := cooldownWriteContext(ctx)
	defer cancel()

	// Clear channel cooldown (always)
	channelDecision := cooldown.Decision{
		Retry:  cooldown.RetryNone,
		Effect: cooldown.EffectClearChannelCooldown,
	}
	_ = s.cooldownManager.ApplyEffect(cooldownCtx, channelDecision, cfg.ID, keyIndex, res.Status)

	// Clear key cooldown (only if keyIndex is valid)
	if keyIndex != cooldown.NoKeyIndex {
		keyDecision := cooldown.Decision{
			Retry:  cooldown.RetryNone,
			Effect: cooldown.EffectClearKeyCooldown,
		}
		_ = s.cooldownManager.ApplyEffect(cooldownCtx, keyDecision, cfg.ID, keyIndex, res.Status)
	}

	// Clear model cooldown (only if model exists and has active cooldown)
	if actualModel != "" && s.hasActiveModelCooldown(ctx, cfg.ID, actualModel) {
		modelDecision := cooldown.Decision{
			Retry:  cooldown.RetryNone,
			Effect: cooldown.EffectClearModelCooldown,
			Model:  actualModel,
		}
		_ = s.cooldownManager.ApplyEffect(cooldownCtx, modelDecision, cfg.ID, keyIndex, res.Status)
	}

	// 冷却状态已恢复，刷新相关缓存避免下次命中过期数据
	s.invalidateChannelRelatedCache(cfg.ID)

	if cfg.RetryOtherKeysOnFailure && reqCtx.routingSession != nil {
		reqCtx.routingSession.rememberPreferredChannel(cfg.ID)
	}

	// 记录成功日志
	s.logProxyResult(reqCtx, cfg, actualModel, selectedKey, res.Status, duration, res, "")
	costSnapshot := s.costSnapshotForProxy(reqCtx, cfg, actualModel, res)

	// 异步更新Token统计
	s.updateTokenStatsForProxy(reqCtx, cfg, true, duration, res, actualModel)

	return &proxyResult{
		status:                      res.Status,
		header:                      res.Header,
		channelID:                   &cfg.ID,
		duration:                    duration,
		costSnapshot:                costSnapshot,
		firstByteTime:               res.FirstByteTime,
		succeeded:                   true,
		protocolCapabilityLearnable: isCompleteProtocolResponse(reqCtx, res),
		nextAction:                  cooldown.Decision{Retry: cooldown.RetryNone, Effect: cooldown.EffectNone},
		responsesTurn:               res.ResponsesTurnResult,
		hasResponsesTurn:            res.HasResponsesTurnResult,
	}, cooldown.Decision{Retry: cooldown.RetryNone, Effect: cooldown.EffectNone}
}

func isCompleteProtocolResponse(reqCtx *proxyRequestContext, res *fwResult) bool {
	if reqCtx == nil || res == nil || res.StreamDiagMsg != "" || res.SSEErrorEvent != nil {
		return false
	}
	contentType := strings.ToLower(res.Header.Get("Content-Type"))
	if reqCtx.isStreaming || strings.Contains(contentType, "text/event-stream") {
		return res.StreamComplete && res.ProtocolSuccess
	}
	// Responses can finish the HTTP body with a terminal status other than
	// completed. Only a successful Response terminal may teach reusable protocol
	// capability; ordinary JSON protocols have no such terminal contract here.
	if reqCtx.upstreamProtocol == protocol.Codex {
		// IsStreamComplete describes an SSE terminator. A fully-read native JSON
		// response instead has a successful terminal status, so ProtocolSuccess is
		// the complete-body signal here.
		return res.ProtocolSuccess
	}
	return true
}

// handleStreamingErrorNoRetry 处理流式响应中途检测到的错误（597/599）
// 场景：HTTP 200 已发送，流传输中途检测到 SSE error 或流不完整
// 关键：响应头已发送，重试在 HTTP 协议层面不可能，只触发冷却+记录日志
func (s *Server) handleStreamingErrorNoRetry(
	ctx context.Context,
	cfg *model.Config,
	keyIndex int,
	actualModel string,
	selectedKey string,
	res *fwResult,
	duration float64,
	reqCtx *proxyRequestContext,
) (*proxyResult, cooldown.Decision) {
	// 记录错误日志
	s.logProxyResult(reqCtx, cfg, actualModel, selectedKey, res.Status, duration, res, res.StreamDiagMsg)

	// 触发冷却（保护后续请求）
	decision := s.applyCooldownDecision(ctx, cfg, cooldownInputForModel(httpErrorInput(cfg.ID, keyIndex, res), actualModel))
	decision.Retry = cooldown.RetryNone

	// 返回"成功"：数据已发送给客户端，不触发重试
	return &proxyResult{
		status:     res.Status,
		channelID:  &cfg.ID,
		duration:   duration,
		succeeded:  true, // 关键：标记为成功，避免触发重试逻辑
		nextAction: decision,
	}, decision
}

// handleProxyErrorResponse 处理代理错误响应（业务逻辑层）
// 从proxy.go提取，遵循SRP原则
// 注意：与 handleErrorResponse（HTTP层）不同
func (s *Server) handleProxyErrorResponse(
	ctx context.Context,
	cfg *model.Config,
	keyIndex int,
	actualModel string,
	selectedKey string,
	res *fwResult,
	duration float64,
	reqCtx *proxyRequestContext,
	deferChannelCooldown bool,
	forceReturnClient bool,
) (*proxyResult, cooldown.Decision) {
	// 日志改进: 明确标识上游返回的499错误
	errMsg := ""
	if res.Status == 499 {
		errMsg = "upstream returned 499 (not client cancel)"
	}

	// Duration 使用「当前渠道开始到现在」的累计耗时（覆盖同渠道多URL尝试，不跨渠道）
	s.logProxyResult(reqCtx, cfg, actualModel, selectedKey, res.Status, time.Since(reqCtx.channelStartTime).Seconds(), res, errMsg)

	// [FIX] 2026-01: 499（客户端取消）不计入成功/失败统计，与 logs 表聚合逻辑保持一致
	if res.Status != 499 {
		// 异步更新Token统计（失败请求不计费）
		s.updateTokenStatsForProxy(reqCtx, cfg, false, duration, res, actualModel)
	}

	failure := &proxyResult{
		status:    res.Status,
		header:    res.Header,
		body:      res.Body,
		channelID: &cfg.ID,
		duration:  duration,
		succeeded: false,
	}

	if forceReturnClient {
		failure.nextAction = cooldown.Decision{Retry: cooldown.RetryNone, Effect: cooldown.EffectNone}
		return failure, failure.nextAction
	}

	input := cooldownInputForModel(httpErrorInput(cfg.ID, keyIndex, res), actualModel)
	if deferChannelCooldown {
		action := s.decideCooldownAction(ctx, cfg, input)
		keyFallback := cfg.RetryOtherKeysOnFailure &&
			s.cooldownManager.CanFallbackToOtherKey(s.completeCooldownInput(cfg, input))
		if action.Retry == cooldown.RetryNextChannel && !keyFallback {
			failure.nextAction = action
			failure.deferredCooldown = &input
			return failure, action
		}
	}

	decision := s.applyCooldownDecision(ctx, cfg, input)
	failure.nextAction = decision
	return failure, decision
}
