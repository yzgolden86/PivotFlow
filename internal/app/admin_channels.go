package app

import (
	"context"
	"errors"
	"fmt"
	"log"
	"net/http"
	"slices"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/yzgolden86/PivotFlow/internal/antigravityauth"
	"github.com/yzgolden86/PivotFlow/internal/codexauth"
	"github.com/yzgolden86/PivotFlow/internal/model"
	"github.com/yzgolden86/PivotFlow/internal/storage"

	"github.com/bytedance/sonic"
	"github.com/gin-gonic/gin"
)

func findAPIKeyByValue(keys []*model.APIKey, value string) (*model.APIKey, bool) {
	for _, key := range keys {
		if key != nil && key.APIKey == value {
			return key, true
		}
	}
	return nil, false
}

// ==================== 渠道CRUD管理 ====================
// 从admin.go拆分渠道CRUD,遵循SRP原则

// HandleChannels 处理渠道列表请求
func (s *Server) HandleChannels(c *gin.Context) {
	switch c.Request.Method {
	case "GET":
		s.handleListChannels(c)
	case "POST":
		s.handleCreateChannel(c)
	default:
		RespondErrorMsg(c, 405, "method not allowed")
	}
}

func channelKeyStrategy(apiKeys []*model.APIKey) string {
	if len(apiKeys) > 0 && apiKeys[0].KeyStrategy != "" {
		return apiKeys[0].KeyStrategy
	}
	return model.KeyStrategySequential
}

// 获取渠道列表
// 使用批量查询优化N+1问题
// filterConfigs 用谓词筛选 *model.Config 切片，消除 handleListChannels 中重复的
// "make/for/append/cfgs=filtered" 五行片段。空容量预分配避免短切片再次扩容。
func filterConfigs(cfgs []*model.Config, keep func(*model.Config) bool) []*model.Config {
	out := make([]*model.Config, 0, len(cfgs))
	for _, cfg := range cfgs {
		if keep(cfg) {
			out = append(out, cfg)
		}
	}
	return out
}

func configHasURLProtocol(cfg *model.Config, configuredProtocol string) bool {
	configuredProtocol = strings.ToLower(strings.TrimSpace(configuredProtocol))
	if cfg == nil || configuredProtocol == "" {
		return false
	}
	for _, entry := range cfg.URLs {
		if configuredProtocol == "auto" {
			if entry.UsesAutomaticProtocolDetection() {
				return true
			}
			continue
		}
		if !entry.UsesAutomaticProtocolDetection() && entry.SupportsProtocol(configuredProtocol) {
			return true
		}
	}
	return false
}

type channelCooldownSnapshot struct {
	channels map[int64]time.Time
	keys     map[int64]map[int]time.Time
	models   map[int64]map[string]time.Time
}

func (s *Server) loadChannelCooldownSnapshot(ctx context.Context) channelCooldownSnapshot {
	snapshot := channelCooldownSnapshot{}
	var err error

	snapshot.channels, err = s.getAllChannelCooldowns(ctx)
	if err != nil {
		log.Printf("[WARN] 批量查询渠道冷却状态失败: %v", err)
		snapshot.channels = make(map[int64]time.Time)
	}
	snapshot.keys, err = s.getAllKeyCooldowns(ctx)
	if err != nil {
		log.Printf("[WARN] 批量查询Key冷却状态失败: %v", err)
		snapshot.keys = make(map[int64]map[int]time.Time)
	}
	snapshot.models, err = s.getAllModelCooldowns(ctx)
	if err != nil {
		log.Printf("[WARN] 批量查询模型冷却状态失败: %v", err)
		snapshot.models = make(map[int64]map[string]time.Time)
	}
	return snapshot
}

func (snapshot channelCooldownSnapshot) hasActiveCooldown(channelID int64, now time.Time) bool {
	if until, ok := snapshot.channels[channelID]; ok && until.After(now) {
		return true
	}
	for _, until := range snapshot.keys[channelID] {
		if until.After(now) {
			return true
		}
	}
	for _, until := range snapshot.models[channelID] {
		if until.After(now) {
			return true
		}
	}
	return false
}

func (s *Server) handleListChannels(c *gin.Context) {
	ctx := c.Request.Context()
	cfgs, err := s.store.ListConfigs(ctx)
	if err != nil {
		RespondError(c, http.StatusInternalServerError, err)
		return
	}
	// Keep the global enabled count separate from the current filtered page.
	// The console uses this to avoid presenting a page-local count as the
	// number of enabled channels in the whole system.
	enabledCount := 0
	for _, cfg := range cfgs {
		if cfg != nil && cfg.Enabled {
			enabledCount++
		}
	}

	bindings, err := s.store.ListSiteChannelBindings(ctx)
	if err != nil {
		RespondError(c, http.StatusInternalServerError, err)
		return
	}
	projectedChannelIDs := make(map[int64]struct{}, len(bindings))
	siteBindings := make(map[int64]*model.SiteChannelBinding, len(bindings))
	for _, binding := range bindings {
		if binding == nil || binding.ChannelID <= 0 {
			continue
		}
		projectedChannelIDs[binding.ChannelID] = struct{}{}
		siteBindings[binding.ChannelID] = binding
	}

	now := time.Now()

	// 三类冷却必须使用同一份快照，否则筛选结果和列表状态会互相矛盾。
	cooldowns := s.loadChannelCooldownSnapshot(ctx)

	// 应用所有列表过滤（type / channel_name|search / status / model|model_like）
	// 注意：筛选下拉的全集走独立接口 /admin/channels/filter-options，
	// 这里只负责按所有筛选条件返回当前页，避免列表数据与下拉选项耦合。
	cfgs = applyChannelListFilters(cfgs, c, cooldowns, now)
	cfgs = filterChannelConfigsBySource(cfgs, strings.TrimSpace(c.Query("source")), projectedChannelIDs)

	hasPagination := c.Query("limit") != "" || c.Query("offset") != ""

	// 批量查询所有API Keys（一次查询替代 N 次）
	allAPIKeys, err := s.store.GetAllAPIKeys(ctx)
	if err != nil {
		log.Printf("[WARN] 批量查询API Keys失败: %v", err)
		allAPIKeys = make(map[int64][]*model.APIKey) // 降级：使用空map
	}

	// 健康度模式检查
	healthEnabled := s.healthCache != nil && s.healthCache.Config().Enabled

	// 排序保持与路由的优先级顺序一致，同优先级最近创建的渠道排在前面。
	priorityMap, successRateMap := s.sortChannelsByEffectivePriority(cfgs, healthEnabled)
	applyRequestedChannelSort(cfgs, strings.TrimSpace(c.Query("sort")))

	totalCount := len(cfgs)

	if hasPagination {
		cfgs = paginateChannels(cfgs, c)
	}

	ectx := &channelEnrichmentContext{
		now:                 now,
		healthEnabled:       healthEnabled,
		priorityMap:         priorityMap,
		successRateMap:      successRateMap,
		channelCooldownsMap: cooldowns.channels,
		keyCooldownsMap:     cooldowns.keys,
		modelCooldownsMap:   cooldowns.models,
		apiKeysMap:          allAPIKeys,
		siteBindings:        siteBindings,
	}
	out := make([]ChannelWithCooldown, 0, len(cfgs))
	for _, cfg := range cfgs {
		out = append(out, ectx.enrichChannel(cfg))
	}

	// 填充空的重定向模型为请求模型（方便前端编辑时显示）
	for i := range out {
		for j := range out[i].ModelEntries {
			if out[i].Config.ModelEntries[j].RedirectModel == "" {
				out[i].Config.ModelEntries[j].RedirectModel = out[i].Config.ModelEntries[j].Model
			}
		}
	}

	// A channel with no models leaves ModelEntries nil, which marshals to JSON
	// null. The console declares `models` as a non-optional array, so a single
	// null is enough to make the channels page throw inside a useMemo; React
	// then unmounts the whole tree, so it is not just that page that goes
	// blank -- every route after it does too. A list field is a list: empty
	// means []. These configs come straight from ListConfigs and are scoped to
	// this request (not the shared config the proxy reads), so filling in the
	// zero value here cannot leak into other paths.
	for i := range out {
		if out[i].Config == nil {
			continue
		}
		if out[i].ModelEntries == nil {
			out[i].ModelEntries = []model.ModelEntry{}
		}
	}

	if hasPagination {
		c.JSON(http.StatusOK, gin.H{
			"success":       true,
			"data":          out,
			"count":         totalCount,
			"enabled_count": enabledCount,
		})
		return
	}
	c.JSON(http.StatusOK, gin.H{
		"success":       true,
		"data":          out,
		"enabled_count": enabledCount,
	})
}

// applyChannelListFilters 串联应用所有列表过滤条件：
//   - protocol: URL 显式声明的协议，或 auto（存在未声明协议的 URL）
//   - auth_type: api_key / codex_oauth（认证机制，不复用历史 channel_type）
//   - channel_name | search: 名称精确/模糊（互斥，channel_name 优先）
//   - status: enabled / disabled / cooldown（cooldown 包含渠道、Key、模型任一有效冷却）
//   - model | model_like: 模型精确/模糊（互斥，model 优先）
//
// 空字符串或 "all" 视为不过滤。
func applyChannelListFilters(cfgs []*model.Config, c *gin.Context, cooldowns channelCooldownSnapshot, now time.Time) []*model.Config {
	if configuredProtocol := strings.TrimSpace(c.Query("protocol")); configuredProtocol != "" && configuredProtocol != "all" {
		cfgs = filterConfigs(cfgs, func(cfg *model.Config) bool {
			return configHasURLProtocol(cfg, configuredProtocol)
		})
	}

	if authType := strings.TrimSpace(c.Query("auth_type")); authType != "" && authType != "all" {
		normalizedAuthType := model.NormalizeAuthType(authType)
		cfgs = filterConfigs(cfgs, func(cfg *model.Config) bool {
			return normalizedAuthType != "" && cfg.GetAuthType() == normalizedAuthType
		})
	}

	// channel_name | search（互斥）
	if name := strings.TrimSpace(c.Query("channel_name")); name != "" {
		cfgs = filterConfigs(cfgs, func(cfg *model.Config) bool {
			return strings.TrimSpace(cfg.Name) == name
		})
	} else if search := strings.TrimSpace(c.Query("search")); search != "" {
		searchLower := strings.ToLower(search)
		cfgs = filterConfigs(cfgs, func(cfg *model.Config) bool {
			return strings.Contains(strings.ToLower(strings.TrimSpace(cfg.Name)), searchLower)
		})
	}

	// status
	if status := strings.TrimSpace(c.Query("status")); status != "" && status != "all" {
		cfgs = filterConfigs(cfgs, func(cfg *model.Config) bool {
			switch status {
			case "enabled":
				return cfg.Enabled
			case "disabled":
				return !cfg.Enabled
			case "cooldown":
				return cooldowns.hasActiveCooldown(cfg.ID, now)
			}
			return false
		})
	}

	// model | model_like（互斥）
	if modelName := strings.TrimSpace(c.Query("model")); modelName != "" && modelName != "all" {
		cfgs = filterConfigs(cfgs, func(cfg *model.Config) bool {
			for _, entry := range cfg.ModelEntries {
				if entry.Model == modelName {
					return true
				}
			}
			return false
		})
	} else if modelLike := strings.TrimSpace(c.Query("model_like")); modelLike != "" && modelLike != "all" {
		modelLikeLower := strings.ToLower(modelLike)
		cfgs = filterConfigs(cfgs, func(cfg *model.Config) bool {
			for _, entry := range cfg.ModelEntries {
				if strings.Contains(strings.ToLower(strings.TrimSpace(entry.Model)), modelLikeLower) {
					return true
				}
			}
			return false
		})
	}

	return cfgs
}

func filterChannelConfigsBySource(cfgs []*model.Config, source string, projectedChannelIDs map[int64]struct{}) []*model.Config {
	source = strings.ToLower(strings.TrimSpace(source))
	if source == "" || source == "all" {
		return cfgs
	}
	return filterConfigs(cfgs, func(cfg *model.Config) bool {
		_, projected := projectedChannelIDs[cfg.ID]
		switch source {
		case "site_sync":
			return projected && cfg.GetAuthType() == model.AuthTypeAPIKey
		case "auth":
			return cfg.GetAuthType() != model.AuthTypeAPIKey
		case "manual":
			return !projected && cfg.GetAuthType() == model.AuthTypeAPIKey
		default:
			return false
		}
	})
}

// sortChannelsByEffectivePriority 计算有效优先级并按路由优先级顺序排序。
// 健康度数据只影响启用健康排序时的首要顺序，同优先级按创建时间和 ID 稳定排序。
// 返回的两个 map 供 enrichChannel 复用，避免重复计算。
func (s *Server) sortChannelsByEffectivePriority(cfgs []*model.Config, healthEnabled bool) (priorityMap, successRateMap map[int64]float64) {
	priorityMap = make(map[int64]float64, len(cfgs))
	successRateMap = make(map[int64]float64, len(cfgs))
	if healthEnabled {
		hcfg := s.healthCache.Config()
		samples := make([]float64, 0, len(cfgs))
		statsByID := make(map[int64]model.ChannelHealthStats, len(cfgs))
		for _, cfg := range cfgs {
			stats := s.healthCache.GetHealthStats(cfg.ID)
			statsByID[cfg.ID] = stats
			if stats.FirstByteSampleCount > 0 && stats.AvgFirstByteSeconds > 0 {
				samples = append(samples, stats.AvgFirstByteSeconds)
			}
		}
		medianTTFB := medianFloat64(samples)
		for _, cfg := range cfgs {
			stats := statsByID[cfg.ID]
			priorityMap[cfg.ID] = s.calculateEffectivePriority(cfg, stats, hcfg, medianTTFB)
			if stats.SampleCount > 0 {
				successRateMap[cfg.ID] = stats.SuccessRate
			}
		}
	}
	sortChannelConfigsByPriority(cfgs, priorityMap, healthEnabled)
	return priorityMap, successRateMap
}

func sortChannelConfigsByPriority(cfgs []*model.Config, effectivePriorities map[int64]float64, healthEnabled bool) {
	sort.SliceStable(cfgs, func(i, j int) bool {
		left, right := cfgs[i], cfgs[j]
		if healthEnabled && effectivePriorities[left.ID] != effectivePriorities[right.ID] {
			return effectivePriorities[left.ID] > effectivePriorities[right.ID]
		}
		if left.Priority != right.Priority {
			return left.Priority > right.Priority
		}
		if !left.CreatedAt.Equal(right.CreatedAt.Time) {
			return left.CreatedAt.After(right.CreatedAt.Time)
		}
		return left.ID > right.ID
	})
}

func applyRequestedChannelSort(cfgs []*model.Config, requested string) {
	if requested == "" || requested == "priority" {
		return
	}
	sort.SliceStable(cfgs, func(i, j int) bool {
		left, right := cfgs[i], cfgs[j]
		switch requested {
		case "newest":
			return left.ID > right.ID
		case "name":
			return strings.ToLower(left.Name) < strings.ToLower(right.Name)
		case "enabled":
			if left.Enabled != right.Enabled {
				return left.Enabled
			}
			return strings.ToLower(left.Name) < strings.ToLower(right.Name)
		case "models":
			leftCount, rightCount := len(left.ModelEntries), len(right.ModelEntries)
			if leftCount != rightCount {
				return leftCount > rightCount
			}
			return strings.ToLower(left.Name) < strings.ToLower(right.Name)
		default:
			return false
		}
	})
}

// paginateChannels 按 query 中的 limit/offset 截取 cfgs。
// limit: [1, 1000]，默认 20；offset: [0, +∞)，默认 0。offset 越界返回空切片。
func paginateChannels(cfgs []*model.Config, c *gin.Context) []*model.Config {
	limit := 20
	offset := 0
	if v, err := strconv.Atoi(strings.TrimSpace(c.DefaultQuery("limit", "20"))); err == nil && v > 0 {
		limit = min(v, 1000)
	}
	if v, err := strconv.Atoi(strings.TrimSpace(c.DefaultQuery("offset", "0"))); err == nil && v >= 0 {
		offset = v
	}
	totalCount := len(cfgs)
	if offset >= totalCount {
		return []*model.Config{}
	}
	end := min(offset+limit, totalCount)
	return cfgs[offset:end]
}

// channelEnrichmentContext 聚合 enrichChannel 所需的批量预计算数据，避免长参数列表。
type channelEnrichmentContext struct {
	now                 time.Time
	healthEnabled       bool
	priorityMap         map[int64]float64
	successRateMap      map[int64]float64
	channelCooldownsMap map[int64]time.Time
	keyCooldownsMap     map[int64]map[int]time.Time
	modelCooldownsMap   map[int64]map[string]time.Time
	apiKeysMap          map[int64][]*model.APIKey
	siteBindings        map[int64]*model.SiteChannelBinding
}

// enrichChannel 把单个 cfg 拼装为 ChannelWithCooldown：
// 渠道冷却剩余时间、健康度模式下的有效优先级与成功率、Key 策略、Key 与模型冷却详情。
func (ectx *channelEnrichmentContext) enrichChannel(cfg *model.Config) ChannelWithCooldown {
	metadata := channelOAuthMetadataFromCredential(cfg)
	oc := ChannelWithCooldown{
		Config:                       cfg,
		Source:                       channelSource(cfg, ectx.siteBindings[cfg.ID]),
		SiteSyncOwnership:            bindingOwnership(ectx.siteBindings[cfg.ID]),
		SiteAccountID:                siteAccountID(ectx.siteBindings[cfg.ID]),
		ProjectionKey:                projectionKey(ectx.siteBindings[cfg.ID]),
		CodexPlanType:                metadata.planType,
		CodexSubscriptionActiveUntil: metadata.subscriptionActiveUntil,
		AntigravityPaidTier:          metadata.antigravityPaidTier,
	}

	// 渠道级别冷却：使用批量查询结果（性能提升：N -> 1 次查询）
	if until, cooled := ectx.channelCooldownsMap[cfg.ID]; cooled && until.After(ectx.now) {
		oc.CooldownUntil = &until
		oc.CooldownRemainingMS = int64(until.Sub(ectx.now) / time.Millisecond)
	}

	// 健康度模式：使用预计算的有效优先级和成功率
	if ectx.healthEnabled {
		if rate, ok := ectx.successRateMap[cfg.ID]; ok {
			oc.SuccessRate = &rate
		}
		effPriority := ectx.priorityMap[cfg.ID]
		oc.EffectivePriority = &effPriority
	}

	// 从预加载的map中获取API Keys（O(1)查找）
	apiKeys := ectx.apiKeysMap[cfg.ID]

	// Key 策略属于渠道行为，详情和列表都必须返回同一语义。
	oc.KeyStrategy = channelKeyStrategy(apiKeys)

	keyCooldowns := make([]KeyCooldownInfo, 0, len(apiKeys))
	channelKeyCooldowns := ectx.keyCooldownsMap[cfg.ID]
	for _, apiKey := range apiKeys {
		keyInfo := KeyCooldownInfo{KeyIndex: apiKey.KeyIndex}
		if apiKey.Health.CheckedAt > 0 && apiKey.Health.Status != "healthy" {
			oc.KeyHealthIssueCount++
		}
		if until, cooled := channelKeyCooldowns[apiKey.KeyIndex]; cooled && until.After(ectx.now) {
			u := until
			keyInfo.CooldownUntil = &u
			keyInfo.CooldownRemainingMS = int64(until.Sub(ectx.now) / time.Millisecond)
		}
		keyCooldowns = append(keyCooldowns, keyInfo)
	}
	oc.KeyCooldowns = keyCooldowns
	effectiveKeyCount := 0
	for _, apiKey := range apiKeys {
		if apiKey == nil || apiKey.Disabled {
			continue
		}
		if until, ok := channelKeyCooldowns[apiKey.KeyIndex]; !ok || !until.After(ectx.now) {
			effectiveKeyCount++
		}
	}
	oc.EffectiveKeyCount = effectiveKeyCount
	oc.ModelCooldowns = activeModelCooldownInfos(ectx.modelCooldownsMap[cfg.ID], ectx.now)
	return oc
}

func channelSource(cfg *model.Config, binding *model.SiteChannelBinding) string {
	if binding != nil {
		return "site_sync"
	}
	if cfg != nil && cfg.GetAuthType() != model.AuthTypeAPIKey {
		return "auth"
	}
	return "manual"
}

func bindingOwnership(binding *model.SiteChannelBinding) string {
	if binding == nil {
		return ""
	}
	return binding.Ownership
}

func siteAccountID(binding *model.SiteChannelBinding) int64 {
	if binding == nil {
		return 0
	}
	return binding.SiteAccountID
}

func projectionKey(binding *model.SiteChannelBinding) string {
	if binding == nil {
		return ""
	}
	return binding.ProjectionKey
}

type channelOAuthMetadata struct {
	planType                string
	subscriptionActiveUntil *time.Time
	antigravityPaidTier     string
}

func channelOAuthMetadataFromCredential(cfg *model.Config) channelOAuthMetadata {
	if cfg == nil || cfg.OAuthCredential == "" {
		return channelOAuthMetadata{}
	}
	if cfg.UsesAntigravityOAuth() {
		credential, err := antigravityauth.ParseCredential([]byte(cfg.OAuthCredential))
		if err != nil {
			return channelOAuthMetadata{}
		}
		return channelOAuthMetadata{antigravityPaidTier: credential.PaidTier.DisplayName()}
	}
	if !cfg.UsesCodexOAuth() {
		return channelOAuthMetadata{}
	}
	credential, err := codexauth.ParseCredential([]byte(cfg.OAuthCredential))
	if err != nil {
		return channelOAuthMetadata{}
	}
	metadata := channelOAuthMetadata{planType: credential.PlanType}
	if until, ok := credential.SubscriptionActiveUntil(); ok {
		metadata.subscriptionActiveUntil = &until
	}
	return metadata
}

func activeModelCooldownInfos(cooldowns map[string]time.Time, now time.Time) []ModelCooldownInfo {
	infos := make([]ModelCooldownInfo, 0, len(cooldowns))
	for modelName, until := range cooldowns {
		if !until.After(now) {
			continue
		}
		u := until
		infos = append(infos, ModelCooldownInfo{
			Model:               modelName,
			CooldownUntil:       &u,
			CooldownRemainingMS: int64(until.Sub(now) / time.Millisecond),
		})
	}
	sort.Slice(infos, func(i, j int) bool {
		return infos[i].Model < infos[j].Model
	})
	return infos
}

// HandleChannelsFilterOptions 返回渠道筛选下拉的全集（渠道名/模型），
// 仅按 type/status 联动，与列表分页/搜索/模型筛选解耦。
// GET /admin/channels/filter-options?type=&status=
func (s *Server) HandleChannelsFilterOptions(c *gin.Context) {
	cfgs, err := s.store.ListConfigs(c.Request.Context())
	if err != nil {
		RespondError(c, http.StatusInternalServerError, err)
		return
	}

	status := strings.TrimSpace(c.Query("status"))
	var cooldowns channelCooldownSnapshot
	if status == "cooldown" {
		cooldowns = s.loadChannelCooldownSnapshot(c.Request.Context())
	}
	cfgs = filterChannelOptionConfigs(
		cfgs,
		strings.TrimSpace(c.Query("protocol")),
		status,
		cooldowns,
		time.Now(),
	)
	RespondJSON(c, http.StatusOK, buildChannelFilterOptions(cfgs))
}

// HandleCheckDuplicateChannel 检测渠道是否与已有渠道重复
// POST /admin/channels/check-duplicate
// 判断条件：任意规范化 URL 与已有渠道相交。
func (s *Server) HandleCheckDuplicateChannel(c *gin.Context) {
	var req CheckDuplicateRequest
	if err := BindAndValidate(c, &req); err != nil {
		RespondErrorMsg(c, http.StatusBadRequest, "invalid request: "+err.Error())
		return
	}
	// 构建新渠道 URL 集合（去除空行）
	newURLSet := make(map[string]struct{}, len(req.URLs))
	for _, entry := range req.URLs {
		newURLSet[entry.RuntimeURL()] = struct{}{}
	}

	cfgs, err := s.store.ListConfigs(c.Request.Context())
	if err != nil {
		RespondError(c, http.StatusInternalServerError, err)
		return
	}

	var duplicates []DuplicateChannelInfo
	for _, cfg := range cfgs {
		// 遍历已有渠道的 URL 行，检查是否与新渠道 URL 有交集
		for _, line := range cfg.GetURLs() {
			if _, ok := newURLSet[line]; ok {
				duplicates = append(duplicates, DuplicateChannelInfo{
					ID:   cfg.ID,
					Name: cfg.Name,
					URLs: cfg.URLs.Clone(),
				})
				break // 同一渠道只报告一次
			}
		}
	}

	if duplicates == nil {
		duplicates = []DuplicateChannelInfo{}
	}
	RespondJSON(c, http.StatusOK, CheckDuplicateResponse{Duplicates: duplicates})
}

// 创建新渠道
func (s *Server) handleCreateChannel(c *gin.Context) {
	var req ChannelRequest
	if err := BindAndValidate(c, &req); err != nil {
		RespondErrorMsg(c, http.StatusBadRequest, "invalid request: "+err.Error())
		return
	}
	if req.AuthType != model.AuthTypeAPIKey {
		RespondErrorMsg(c, http.StatusBadRequest, "OAuth channels must be created by login or credential import")
		return
	}

	channelConfig := req.ToConfig()
	keyStrategy := strings.TrimSpace(req.KeyStrategy)
	if keyStrategy == "" {
		keyStrategy = model.KeyStrategySequential // 默认策略
	}
	apiKeyEntries := req.normalizeAPIKeys()
	var created *model.Config
	err := storage.WithConfigurationTransaction(c.Request.Context(), s.store, func(txCtx context.Context, tx storage.Store) error {
		var err error
		created, err = tx.CreateConfig(txCtx, channelConfig)
		if err != nil {
			return err
		}

		now := time.Now()
		keysToCreate := make([]*model.APIKey, 0, len(apiKeyEntries))
		for index, entry := range apiKeyEntries {
			// 未单独填写时继承渠道倍率；显式 0 仍表示免费 Key。
			costMultiplier := channelConfig.CostMultiplier
			if entry.CostMultiplier != nil {
				costMultiplier = *entry.CostMultiplier
			}
			keysToCreate = append(keysToCreate, &model.APIKey{
				ChannelID:         created.ID,
				KeyIndex:          index,
				APIKey:            entry.APIKey,
				Note:              entry.Note,
				KeyStrategy:       keyStrategy,
				AllowedModels:     entry.AllowedModels,
				ModelScopeEmpty:   entry.ModelScopeEmpty != nil && *entry.ModelScopeEmpty,
				CostMultiplier:    costMultiplier,
				CostMultiplierSet: true,
				Disabled:          entry.Disabled,
				CreatedAt:         model.JSONTime{Time: now},
				UpdatedAt:         model.JSONTime{Time: now},
			})
		}
		return tx.CreateAPIKeysBatch(txCtx, keysToCreate)
	})
	if err != nil && !storage.IsConfigurationCacheDegraded(err) {
		RespondError(c, http.StatusInternalServerError, err)
		return
	}
	if storage.IsConfigurationCacheDegraded(err) {
		log.Printf("[WARN] 渠道创建已提交，但缓存镜像失败 (channel=%d): %v", created.ID, err)
	}

	// 新增渠道后，失效渠道列表缓存使选择器立即可见
	s.InvalidateChannelListCache()

	RespondJSON(c, http.StatusCreated, created)
}

// HandleChannelByID 处理单个渠道的CRUD操作
func (s *Server) HandleChannelByID(c *gin.Context) {
	id, err := ParseInt64Param(c, "id")
	if err != nil {
		RespondErrorMsg(c, http.StatusBadRequest, "invalid channel id")
		return
	}

	// [INFO] Linus风格：直接switch，删除不必要的抽象
	switch c.Request.Method {
	case "GET":
		s.handleGetChannel(c, id)
	case "PUT":
		s.handleUpdateChannel(c, id)
	case "DELETE":
		s.handleDeleteChannel(c, id)
	default:
		RespondErrorMsg(c, 405, "method not allowed")
	}
}

func (s *Server) HandleRestoreChannelAutoSync(c *gin.Context) {
	id, err := ParseInt64Param(c, "id")
	if err != nil {
		RespondErrorMsg(c, http.StatusBadRequest, "invalid channel id")
		return
	}
	if _, err := s.store.GetConfig(c.Request.Context(), id); err != nil {
		RespondError(c, http.StatusNotFound, fmt.Errorf("channel not found"))
		return
	}
	if err := s.store.SetSiteProjectionOwnership(c.Request.Context(), id, "projected"); err != nil {
		if strings.Contains(err.Error(), "not found") {
			RespondErrorMsg(c, http.StatusNotFound, "site sync binding not found")
			return
		}
		RespondError(c, http.StatusInternalServerError, err)
		return
	}
	s.InvalidateChannelListCache()
	RespondJSON(c, http.StatusOK, gin.H{"id": id, "site_sync_ownership": "projected"})
}

// 获取单个渠道（包含key_strategy信息）
func (s *Server) handleGetChannel(c *gin.Context, id int64) {
	cfg, err := s.store.GetConfig(c.Request.Context(), id)
	if err != nil {
		RespondError(c, http.StatusNotFound, fmt.Errorf("channel not found"))
		return
	}
	detail, _, err := s.buildChannelDetail(c.Request.Context(), id, cfg)
	if err != nil {
		RespondError(c, http.StatusInternalServerError, err)
		return
	}

	RespondJSON(c, http.StatusOK, detail)
}

func (s *Server) buildChannelDetail(ctx context.Context, id int64, cfg *model.Config) (ChannelWithCooldown, []*model.APIKey, error) {
	// 填充空的重定向模型为请求模型（方便前端编辑时显示）
	for i := range cfg.ModelEntries {
		if cfg.ModelEntries[i].RedirectModel == "" {
			cfg.ModelEntries[i].RedirectModel = cfg.ModelEntries[i].Model
		}
	}

	apiKeys, err := s.getAPIKeys(ctx, id)
	if err != nil {
		return ChannelWithCooldown{}, nil, err
	}
	if apiKeys == nil {
		apiKeys = make([]*model.APIKey, 0)
	}
	allModelCooldowns, err := s.getAllModelCooldowns(ctx)
	if err != nil {
		log.Printf("[WARN] 查询渠道模型冷却状态失败 (channel=%d): %v", id, err)
		allModelCooldowns = make(map[int64]map[string]time.Time)
	}

	metadata := channelOAuthMetadataFromCredential(cfg)
	binding, err := s.siteBindingForChannel(ctx, id)
	if err != nil {
		return ChannelWithCooldown{}, nil, err
	}
	return ChannelWithCooldown{
		Config:                       cfg,
		Source:                       channelSource(cfg, binding),
		SiteSyncOwnership:            bindingOwnership(binding),
		SiteAccountID:                siteAccountID(binding),
		ProjectionKey:                projectionKey(binding),
		CodexPlanType:                metadata.planType,
		CodexSubscriptionActiveUntil: metadata.subscriptionActiveUntil,
		AntigravityPaidTier:          metadata.antigravityPaidTier,
		KeyStrategy:                  channelKeyStrategy(apiKeys),
		ModelCooldowns:               activeModelCooldownInfos(allModelCooldowns[id], time.Now()),
	}, apiKeys, nil
}

func (s *Server) siteBindingForChannel(ctx context.Context, channelID int64) (*model.SiteChannelBinding, error) {
	bindings, err := s.store.ListSiteChannelBindings(ctx)
	if err != nil {
		return nil, err
	}
	for _, binding := range bindings {
		if binding != nil && binding.ChannelID == channelID {
			return binding, nil
		}
	}
	return nil, nil
}

// handleGetChannelKeys 获取渠道的所有 API Keys
// GET /admin/channels/{id}/keys
func (s *Server) handleGetChannelKeys(c *gin.Context, id int64) {
	apiKeys, err := s.getAPIKeys(c.Request.Context(), id)
	if err != nil {
		RespondError(c, http.StatusInternalServerError, err)
		return
	}
	if apiKeys == nil {
		apiKeys = make([]*model.APIKey, 0)
	}
	RespondJSON(c, http.StatusOK, apiKeys)
}

// HandleChannelModelStats 返回渠道当天的按模型轻量统计。
// GET /admin/channels/:id/model-stats
func (s *Server) HandleChannelModelStats(c *gin.Context) {
	id, err := ParseInt64Param(c, "id")
	if err != nil {
		RespondErrorMsg(c, http.StatusBadRequest, "invalid channel id")
		return
	}
	if _, err := s.store.GetConfig(c.Request.Context(), id); err != nil {
		RespondError(c, http.StatusNotFound, fmt.Errorf("channel not found"))
		return
	}

	result, err := s.getChannelModelStats(c.Request.Context(), id)
	if err != nil {
		RespondError(c, http.StatusInternalServerError, err)
		return
	}
	RespondJSON(c, http.StatusOK, result)
}

func (s *Server) getChannelModelStats(ctx context.Context, id int64) ([]ChannelModelStats, error) {
	params := &PaginationParams{Range: "today"}
	startTime, endTime := params.GetTimeRange()
	filter := &model.LogFilter{
		ChannelID: &id,
		LogSource: model.LogSourceProxy,
	}
	stats, err := s.statsCache.GetStatsLite(ctx, startTime, endTime, filter)
	if err != nil {
		return nil, err
	}
	result := make([]ChannelModelStats, 0, len(stats))
	for _, entry := range stats {
		result = append(result, ChannelModelStats{
			Model:                   entry.Model,
			Success:                 entry.Success,
			Error:                   entry.Error,
			Total:                   entry.Total,
			AvgFirstByteTimeSeconds: entry.AvgFirstByteTimeSeconds,
			AvgDurationSeconds:      entry.AvgDurationSeconds,
		})
	}
	return result, nil
}

// HandleChannelURLStats 返回渠道各URL的实时状态（延迟、冷却）
// GET /admin/channels/:id/url-stats
func (s *Server) HandleChannelURLStats(c *gin.Context) {
	id, err := ParseInt64Param(c, "id")
	if err != nil {
		RespondErrorMsg(c, http.StatusBadRequest, "invalid channel id")
		return
	}

	cfg, err := s.store.GetConfig(c.Request.Context(), id)
	if err != nil {
		RespondErrorMsg(c, http.StatusNotFound, "channel not found")
		return
	}

	urls := cfg.GetURLs()
	if len(urls) == 0 || s.urlSelector == nil {
		RespondJSON(c, http.StatusOK, []URLStat{})
		return
	}

	stats := s.urlSelector.GetURLStats(id, urls)
	RespondJSON(c, http.StatusOK, stats)
}

// HandleURLDisable 手动禁用渠道的指定URL
// POST /admin/channels/:id/url-disable
func (s *Server) HandleURLDisable(c *gin.Context) {
	s.handleURLToggle(c, true)
}

// HandleURLEnable 重新启用渠道的指定URL
// POST /admin/channels/:id/url-enable
func (s *Server) HandleURLEnable(c *gin.Context) {
	s.handleURLToggle(c, false)
}

func (s *Server) handleURLToggle(c *gin.Context, disable bool) {
	id, err := ParseInt64Param(c, "id")
	if err != nil {
		RespondErrorMsg(c, http.StatusBadRequest, "invalid channel id")
		return
	}

	var req struct {
		URL string `json:"url" binding:"required"`
	}
	if err := c.ShouldBindJSON(&req); err != nil {
		RespondErrorMsg(c, http.StatusBadRequest, "url is required")
		return
	}

	cfg, err := s.store.GetConfig(c.Request.Context(), id)
	if err != nil {
		RespondErrorMsg(c, http.StatusNotFound, "channel not found")
		return
	}

	// 验证URL属于该渠道
	urls := cfg.GetURLs()
	if !slices.Contains(urls, req.URL) {
		RespondErrorMsg(c, http.StatusBadRequest, "url not found in channel")
		return
	}

	if s.urlSelector == nil {
		RespondErrorMsg(c, http.StatusServiceUnavailable, "url selector not available")
		return
	}

	if err := s.store.SetURLDisabled(c.Request.Context(), id, req.URL, disable); err != nil {
		RespondErrorMsg(c, http.StatusInternalServerError, "persist url state failed")
		return
	}

	if disable {
		s.urlSelector.DisableURL(id, req.URL)
	} else {
		s.urlSelector.EnableURL(id, req.URL)
	}

	RespondJSON(c, http.StatusOK, gin.H{"ok": true})
}

// HandleAPIKeyDisable 手动禁用渠道的指定 API Key
// POST /admin/channels/:id/key-disable
func (s *Server) HandleAPIKeyDisable(c *gin.Context) {
	s.handleAPIKeyToggle(c, true)
}

// HandleAPIKeyEnable 重新启用渠道的指定 API Key
// POST /admin/channels/:id/key-enable
func (s *Server) HandleAPIKeyEnable(c *gin.Context) {
	s.handleAPIKeyToggle(c, false)
}

func (s *Server) handleAPIKeyToggle(c *gin.Context, disable bool) {
	id, err := ParseInt64Param(c, "id")
	if err != nil {
		RespondErrorMsg(c, http.StatusBadRequest, "invalid channel id")
		return
	}

	var req struct {
		KeyIndex *int   `json:"key_index"`
		KeyID    *int64 `json:"key_id"`
	}
	if err := c.ShouldBindJSON(&req); err != nil {
		RespondErrorMsg(c, http.StatusBadRequest, "key_index is required")
		return
	}
	if req.KeyIndex == nil || *req.KeyIndex < 0 {
		RespondErrorMsg(c, http.StatusBadRequest, "invalid key_index")
		return
	}
	keyIndex := *req.KeyIndex
	if !s.requireMutableAPIKeys(c, id) {
		return
	}

	key, err := s.store.GetAPIKey(c.Request.Context(), id, keyIndex)
	if err != nil {
		RespondErrorMsg(c, http.StatusNotFound, "api key not found")
		return
	}
	if !requireAPIKeyIdentity(c, req.KeyID, key.ID) {
		return
	}

	if err := s.store.MarkSiteProjectionManual(c.Request.Context(), id); err != nil {
		RespondError(c, http.StatusInternalServerError, err)
		return
	}
	if err := s.store.SetAPIKeyDisabled(c.Request.Context(), id, keyIndex, disable); err != nil {
		RespondErrorMsg(c, http.StatusInternalServerError, "persist key disabled state failed")
		return
	}

	s.InvalidateAPIKeysCache(id)
	s.invalidateCooldownCache()
	s.InvalidateChannelListCache()

	RespondJSON(c, http.StatusOK, gin.H{"ok": true})
}

// 更新渠道
func (s *Server) handleUpdateChannel(c *gin.Context, id int64) {
	// 解析请求为通用map以支持部分更新
	var rawReq map[string]any
	if err := c.ShouldBindJSON(&rawReq); err != nil {
		RespondErrorMsg(c, http.StatusBadRequest, "invalid request format")
		return
	}

	// 检查是否为简单的enabled字段更新
	if len(rawReq) == 1 {
		if enabled, ok := rawReq["enabled"].(bool); ok {
			upd, err := s.store.UpdateChannelEnabled(c.Request.Context(), id, enabled)
			if err != nil {
				if strings.Contains(err.Error(), "not found") {
					RespondError(c, http.StatusNotFound, fmt.Errorf("channel not found"))
				} else {
					RespondError(c, http.StatusInternalServerError, err)
				}
				return
			}
			if enabled {
				s.clearAllChannelCooldowns(c.Request.Context(), id)
			}
			// enabled 状态变更影响渠道选择，必须立即失效缓存
			s.InvalidateChannelListCache()
			RespondJSON(c, http.StatusOK, upd)
			return
		}
	}

	readExisting := s.store.GetConfig
	if _, guarded := rawReq["expected_oauth_model_revision"]; guarded {
		readExisting = s.store.GetOAuthConfig
	}
	existing, err := readExisting(c.Request.Context(), id)
	if err != nil {
		RespondError(c, http.StatusNotFound, fmt.Errorf("channel not found"))
		return
	}

	// 处理完整更新：重新序列化为ChannelRequest
	reqBytes, err := sonic.Marshal(rawReq)
	if err != nil {
		RespondErrorMsg(c, http.StatusBadRequest, "invalid request format")
		return
	}

	var req ChannelRequest
	if err := sonic.Unmarshal(reqBytes, &req); err != nil {
		RespondErrorMsg(c, http.StatusBadRequest, "invalid request format")
		return
	}
	if strings.TrimSpace(req.AuthType) == "" {
		req.AuthType = existing.GetAuthType()
	}
	if existing.UsesOAuth() {
		if req.AuthType != existing.GetAuthType() {
			RespondErrorMsg(c, http.StatusConflict, "OAuth channel auth_type is read-only")
			return
		}
		if len(req.normalizeAPIKeys()) != 0 {
			RespondErrorMsg(c, http.StatusConflict, "OAuth channel API keys are read-only")
			return
		}
		if _, submitted := rawReq["key_strategy"]; submitted {
			RespondErrorMsg(c, http.StatusConflict, "OAuth channel key strategy is read-only")
			return
		}
	}
	if existing.UsesCodexOAuth() {
		credential, parseErr := codexauth.ParseCredential([]byte(existing.OAuthCredential))
		if parseErr != nil {
			RespondError(c, http.StatusInternalServerError, parseErr)
			return
		}
		req.Models = filterCodexOAuthModelEntries(req.Models, credential.PlanType)
	}

	if err := req.Validate(); err != nil {
		RespondErrorMsg(c, http.StatusBadRequest, err.Error())
		return
	}

	newKeys := req.normalizeAPIKeys()
	nextConfig := req.ToConfig()
	var upd *model.Config
	changedFields := []string{}
	err = storage.WithConfigurationTransaction(c.Request.Context(), s.store, func(txCtx context.Context, tx storage.Store) error {
		current, err := tx.GetConfig(txCtx, id)
		if err != nil {
			return err
		}
		currentKeys := []*model.APIKey(nil)
		if !current.UsesOAuth() {
			currentKeys, err = tx.GetAPIKeys(txCtx, id)
			if err != nil {
				return fmt.Errorf("load current api keys: %w", err)
			}
		}
		keyPlan := planChannelKeyEditorChanges(currentKeys, newKeys, req.KeyStrategy)
		changedFields = channelEditorChangedFieldCategories(current, nextConfig, keyPlan)
		if keyPlan.changesKeys() {
			if err := tx.MarkSiteProjectionManual(txCtx, id); err != nil {
				return fmt.Errorf("mark site projection manual: %w", err)
			}
		}

		if _, guarded := rawReq["expected_oauth_model_revision"]; guarded {
			upd, err = updateOAuthEditorConfig(txCtx, tx, id, req.ExpectedOAuthModelRevision, nextConfig)
		} else {
			upd, err = tx.UpdateConfig(txCtx, id, nextConfig)
		}
		if err != nil {
			return err
		}

		// Key或策略变化时更新API Keys。所有写入都与渠道 revision 条件更新共享同一事务。
		if current.UsesOAuth() {
			// OAuth 凭证只由登录、导入和刷新链路维护。
		} else if keyPlan.keyChanged {
			disabledByAPIKey := make(map[string]bool, len(currentKeys))
			healthByAPIKey := make(map[string]model.APIKeyHealth, len(currentKeys))
			for _, oldKey := range currentKeys {
				if oldKey == nil {
					continue
				}
				healthByAPIKey[oldKey.APIKey] = oldKey.Health
				if oldKey.Disabled {
					disabledByAPIKey[oldKey.APIKey] = true
				}
			}

			if err := tx.DeleteAllAPIKeys(txCtx, id); err != nil {
				return fmt.Errorf("delete old api keys: %w", err)
			}

			now := time.Now()
			apiKeys := make([]*model.APIKey, 0, len(newKeys))
			for index, key := range newKeys {
				// 新增 Key 未填写倍率时继承当前渠道默认倍率；保留已存在
				// Key 的倍率，避免编辑渠道时意外覆盖管理员的单 Key 设置。
				costMultiplier := req.CostMultiplier
				costMultiplierSet := true
				allowedModels := key.AllowedModels
				modelScopeEmpty := key.ModelScopeEmpty != nil && *key.ModelScopeEmpty
				if key.CostMultiplier != nil {
					costMultiplier = *key.CostMultiplier
				}
				if oldKey, ok := findAPIKeyByValue(currentKeys, key.APIKey); ok {
					if key.AllowedModels == nil {
						allowedModels = oldKey.AllowedModels
					}
					if key.ModelScopeEmpty == nil {
						modelScopeEmpty = oldKey.ModelScopeEmpty
					}
					if key.CostMultiplier == nil {
						costMultiplier = oldKey.CostMultiplier
						costMultiplierSet = true
					}
				}
				apiKeys = append(apiKeys, &model.APIKey{
					ChannelID:         id,
					KeyIndex:          index,
					APIKey:            key.APIKey,
					Note:              key.Note,
					KeyStrategy:       keyPlan.strategy,
					AllowedModels:     allowedModels,
					ModelScopeEmpty:   modelScopeEmpty,
					CostMultiplier:    costMultiplier,
					CostMultiplierSet: costMultiplierSet,
					Disabled:          disabledByAPIKey[key.APIKey],
					Health:            healthByAPIKey[key.APIKey],
					CreatedAt:         model.JSONTime{Time: now},
					UpdatedAt:         model.JSONTime{Time: now},
				})
			}
			if len(apiKeys) > 0 {
				if err := tx.CreateAPIKeysBatch(txCtx, apiKeys); err != nil {
					return fmt.Errorf("create api keys: %w", err)
				}
			}
		} else {
			// Key内容未变化：策略和备注都是独立元数据，不能重建 Key 导致禁用状态丢失。
			if keyPlan.strategyChanged {
				if err := tx.UpdateAPIKeysStrategy(txCtx, id, keyPlan.strategy); err != nil {
					return fmt.Errorf("update api key strategy: %w", err)
				}
			}
			if keyPlan.noteChanged {
				if err := tx.UpdateAPIKeyNotes(txCtx, id, keyPlan.notesByIndex); err != nil {
					return fmt.Errorf("update api key notes: %w", err)
				}
			}
			if keyPlan.metadataChanged {
				if err := tx.UpdateAPIKeyMetadata(txCtx, id, keyPlan.metadataByIndex); err != nil {
					return fmt.Errorf("update api key metadata: %w", err)
				}
			}
		}

		upd, err = tx.GetConfig(txCtx, id)
		return err
	})
	if err != nil {
		if storage.IsConfigurationCacheDegraded(err) {
			// The authoritative transaction committed; cache mirroring is stale.
		} else if errors.Is(err, storage.ErrConfigRevisionConflict) || errors.Is(err, errOAuthEditorConflict) {
			if len(changedFields) == 0 && errors.Is(err, errOAuthEditorConflict) {
				changedFields = []string{"oauth"}
			}
			s.respondChannelConfigConflict(c, id, changedFields)
			return
		} else if strings.Contains(strings.ToLower(err.Error()), "not found") {
			RespondError(c, http.StatusNotFound, fmt.Errorf("channel not found"))
			return
		} else {
			log.Printf("[ERROR] 更新渠道失败 (channel=%d): %v", id, err)
			RespondError(c, http.StatusInternalServerError, err)
			return
		}
	}

	// 编辑保存后重置渠道、Key 和模型冷却状态。
	s.clearAllChannelCooldowns(c.Request.Context(), id)

	// 渠道更新后刷新缓存，确保选择器立即生效
	s.InvalidateChannelListCache()

	// URL 更新后立即清理失效的 URL 状态（内存+数据库同步）
	if s.urlSelector != nil {
		s.urlSelector.PruneChannel(id, upd.GetURLs())
	}
	// 同步清理数据库中已移除URL的禁用状态记录
	s.cleanupOrphanedURLStates(c.Request.Context(), id, upd.GetURLs())

	RespondJSON(c, http.StatusOK, upd)
}

// clearAllChannelCooldowns 清除渠道的全部冷却状态并立即失效选择器相关缓存。
// 清除失败不回滚已经成功的渠道配置更新，但必须记录并丢弃缓存快照。
func (s *Server) clearAllChannelCooldowns(ctx context.Context, channelID int64) {
	if s.cooldownManager != nil {
		if err := s.cooldownManager.ClearAllCooldowns(ctx, channelID); err != nil {
			log.Printf("[WARN] 清除渠道全部冷却状态失败 (channel=%d): %v", channelID, err)
		}
	}
	s.invalidateChannelRelatedCache(channelID)
}

// 删除渠道
func (s *Server) handleDeleteChannel(c *gin.Context, id int64) {
	deleted, err := s.deleteChannelByID(c.Request.Context(), id)
	if err != nil {
		RespondError(c, http.StatusInternalServerError, err)
		return
	}
	if !deleted {
		RespondErrorMsg(c, http.StatusNotFound, "channel not found")
		return
	}

	s.InvalidateChannelListCache()
	// 删除渠道后必须同步失效该渠道的 API Keys 缓存，
	// 否则若后续以同 ID 重新创建渠道（显式主键路径，例如混合存储恢复），可能读到旧 keys。
	s.InvalidateAPIKeysCache(id)
	RespondJSON(c, http.StatusOK, gin.H{"id": id})
}

// cleanupOrphanedURLStates 清理数据库中已移除URL的禁用状态记录，失败仅警告不影响主流程
func (s *Server) cleanupOrphanedURLStates(ctx context.Context, channelID int64, keepURLs []string) {
	if s.store == nil {
		return
	}

	if err := s.store.CleanupOrphanedURLStates(ctx, channelID, keepURLs); err != nil {
		log.Printf("[WARN] 清理孤立URL状态失败 (channel=%d, urls=%d): %v", channelID, len(keepURLs), err)
	}
}

func (s *Server) requireMutableAPIKeys(c *gin.Context, channelID int64) bool {
	cfg, err := s.store.GetConfig(c.Request.Context(), channelID)
	if err != nil {
		RespondError(c, http.StatusNotFound, err)
		return false
	}
	if cfg.UsesOAuth() {
		RespondErrorMsg(c, http.StatusConflict, "OAuth channel API keys are read-only")
		return false
	}
	return true
}

// HandleDeleteAPIKey 删除渠道下的单个Key，并保持key_index连续
func (s *Server) HandleDeleteAPIKey(c *gin.Context) {
	// 解析渠道ID
	channelID, err := ParseInt64Param(c, "id")
	if err != nil {
		RespondErrorMsg(c, http.StatusBadRequest, "invalid channel id")
		return
	}

	// 解析Key索引
	keyIndexStr := c.Param("keyIndex")
	keyIndex, err := strconv.Atoi(keyIndexStr)
	if err != nil || keyIndex < 0 {
		RespondErrorMsg(c, http.StatusBadRequest, "invalid key index")
		return
	}

	ctx := c.Request.Context()
	if !s.requireMutableAPIKeys(c, channelID) {
		return
	}

	// 获取当前Keys，确认目标存在并计算剩余数量
	apiKeys, err := s.store.GetAPIKeys(ctx, channelID)
	if err != nil {
		RespondError(c, http.StatusNotFound, err)
		return
	}
	if len(apiKeys) == 0 {
		RespondErrorMsg(c, http.StatusNotFound, "channel has no keys")
		return
	}

	var expectedID *int64
	if rawID, provided := c.GetQuery("key_id"); provided {
		parsedID, parseErr := strconv.ParseInt(rawID, 10, 64)
		if parseErr != nil || parsedID <= 0 {
			RespondErrorMsg(c, http.StatusBadRequest, "invalid key_id")
			return
		}
		expectedID = &parsedID
	}
	found := false
	for _, k := range apiKeys {
		if k.KeyIndex == keyIndex {
			if !requireAPIKeyIdentity(c, expectedID, k.ID) {
				return
			}
			found = true
			break
		}
	}
	if !found {
		RespondErrorMsg(c, http.StatusNotFound, "key not found")
		return
	}

	if err := s.store.MarkSiteProjectionManual(ctx, channelID); err != nil {
		RespondError(c, http.StatusInternalServerError, err)
		return
	}
	// 删除目标Key
	if err := s.store.DeleteAPIKey(ctx, channelID, keyIndex); err != nil {
		RespondError(c, http.StatusInternalServerError, err)
		return
	}

	// 紧凑索引，确保key_index连续
	if err := s.store.CompactKeyIndices(ctx, channelID, keyIndex); err != nil {
		RespondError(c, http.StatusInternalServerError, err)
		return
	}

	remaining := len(apiKeys) - 1

	// 失效缓存
	s.InvalidateAPIKeysCache(channelID)
	s.invalidateCooldownCache()
	s.InvalidateChannelListCache()

	RespondJSON(c, http.StatusOK, gin.H{
		"remaining_keys": remaining,
	})
}

// HandleAddModels 添加模型到渠道（去重）
// POST /admin/channels/:id/models
func (s *Server) HandleAddModels(c *gin.Context) {
	channelID, err := ParseInt64Param(c, "id")
	if err != nil {
		RespondErrorMsg(c, http.StatusBadRequest, "invalid channel id")
		return
	}

	var req struct {
		Models []model.ModelEntry `json:"models" binding:"required,min=1"`
	}
	if err := c.ShouldBindJSON(&req); err != nil {
		RespondErrorMsg(c, http.StatusBadRequest, "invalid request")
		return
	}

	ctx := c.Request.Context()
	cfg, err := s.store.GetConfig(ctx, channelID)
	if err != nil {
		RespondError(c, http.StatusNotFound, err)
		return
	}

	// 验证模型条目（DRY: 使用 ModelEntry.Validate()）
	for i := range req.Models {
		if err := req.Models[i].Validate(); err != nil {
			RespondErrorMsg(c, http.StatusBadRequest, fmt.Sprintf("models[%d]: %s", i, err.Error()))
			return
		}
	}

	// 去重合并（大小写不敏感，兼容 MySQL utf8mb4_general_ci 排序规则）
	existing := make(map[string]bool)
	for _, e := range cfg.ModelEntries {
		existing[strings.ToLower(e.Model)] = true
	}
	for _, e := range req.Models {
		key := strings.ToLower(e.Model)
		if !existing[key] {
			cfg.ModelEntries = append(cfg.ModelEntries, e)
			existing[key] = true
		}
	}

	if _, err := s.store.UpdateConfig(ctx, channelID, cfg); err != nil {
		RespondError(c, http.StatusInternalServerError, err)
		return
	}

	s.InvalidateChannelListCache()
	RespondJSON(c, http.StatusOK, gin.H{"total": len(cfg.ModelEntries)})
}

// HandleDeleteModels 删除渠道中的指定模型
// DELETE /admin/channels/:id/models
func (s *Server) HandleDeleteModels(c *gin.Context) {
	channelID, err := ParseInt64Param(c, "id")
	if err != nil {
		RespondErrorMsg(c, http.StatusBadRequest, "invalid channel id")
		return
	}

	var req struct {
		Models []string `json:"models" binding:"required,min=1"` // 只需要模型名称列表
	}
	if err := c.ShouldBindJSON(&req); err != nil {
		RespondErrorMsg(c, http.StatusBadRequest, "invalid request")
		return
	}

	ctx := c.Request.Context()
	cfg, err := s.store.GetConfig(ctx, channelID)
	if err != nil {
		RespondError(c, http.StatusNotFound, err)
		return
	}

	// 过滤掉要删除的模型（大小写不敏感，兼容 MySQL utf8mb4_general_ci）
	toDelete := make(map[string]bool)
	for _, m := range req.Models {
		toDelete[strings.ToLower(m)] = true
	}
	remaining := make([]model.ModelEntry, 0, len(cfg.ModelEntries))
	for _, e := range cfg.ModelEntries {
		if !toDelete[strings.ToLower(e.Model)] {
			remaining = append(remaining, e)
		}
	}

	cfg.ModelEntries = remaining
	if _, err := s.store.UpdateConfig(ctx, channelID, cfg); err != nil {
		RespondError(c, http.StatusInternalServerError, err)
		return
	}

	s.InvalidateChannelListCache()
	RespondJSON(c, http.StatusOK, gin.H{"remaining": len(remaining)})
}

// HandleBatchUpdatePriority 批量更新渠道优先级
// POST /admin/channels/batch-priority
// 使用单条批量 UPDATE 语句更新多个渠道优先级
func (s *Server) HandleBatchUpdatePriority(c *gin.Context) {
	var req struct {
		Updates []struct {
			ID       int64 `json:"id"`
			Priority int   `json:"priority"`
		} `json:"updates"`
	}

	if err := c.ShouldBindJSON(&req); err != nil {
		RespondError(c, http.StatusBadRequest, err)
		return
	}

	if len(req.Updates) == 0 {
		RespondError(c, http.StatusBadRequest, fmt.Errorf("updates cannot be empty"))
		return
	}

	ctx := c.Request.Context()

	// 转换为storage层的类型
	updates := make([]struct {
		ID       int64
		Priority int
	}, len(req.Updates))
	for i, u := range req.Updates {
		updates[i] = struct {
			ID       int64
			Priority int
		}{ID: u.ID, Priority: u.Priority}
	}

	// 调用storage层批量更新方法
	rowsAffected, err := s.store.BatchUpdatePriority(ctx, updates)
	if err != nil {
		log.Printf("批量优先级更新失败: %v", err)
		RespondError(c, http.StatusInternalServerError, err)
		return
	}

	// 清除缓存
	s.InvalidateChannelListCache()

	RespondJSON(c, http.StatusOK, gin.H{
		"updated": rowsAffected,
		"total":   len(req.Updates),
	})
}

// HandleChannelPriority updates one channel priority from the inline row
// editor. The expected revision prevents a stale row from overwriting a newer
// channel configuration.
func (s *Server) HandleChannelPriority(c *gin.Context) {
	id, err := strconv.ParseInt(strings.TrimSpace(c.Param("id")), 10, 64)
	if err != nil || id <= 0 {
		RespondErrorMsg(c, http.StatusBadRequest, "invalid channel id")
		return
	}
	var req struct {
		Priority         *int    `json:"priority"`
		ExpectedRevision *uint64 `json:"expected_revision"`
	}
	if err := c.ShouldBindJSON(&req); err != nil {
		RespondErrorMsg(c, http.StatusBadRequest, "invalid priority update")
		return
	}
	if req.Priority == nil || req.ExpectedRevision == nil || *req.ExpectedRevision == 0 {
		RespondErrorMsg(c, http.StatusBadRequest, "priority and positive expected_revision are required")
		return
	}
	updated, err := s.store.UpdateConfigPriority(c.Request.Context(), id, *req.Priority, *req.ExpectedRevision)
	if err != nil {
		if errors.Is(err, storage.ErrConfigRevisionConflict) {
			s.respondChannelConfigConflict(c, id, []string{"routing"})
			return
		}
		if strings.Contains(strings.ToLower(err.Error()), "not found") {
			RespondError(c, http.StatusNotFound, fmt.Errorf("channel not found"))
			return
		}
		log.Printf("[ERROR] 行内更新渠道优先级失败 (channel=%d): %v", id, err)
		RespondError(c, http.StatusInternalServerError, err)
		return
	}
	s.InvalidateChannelListCache()
	RespondJSON(c, http.StatusOK, updated)
}

// HandleBatchSetEnabled 批量启用/禁用渠道
// POST /admin/channels/batch-enabled
func (s *Server) HandleBatchSetEnabled(c *gin.Context) {
	var req struct {
		ChannelIDs []int64 `json:"channel_ids"`
		Enabled    *bool   `json:"enabled"`
	}

	if err := c.ShouldBindJSON(&req); err != nil {
		RespondError(c, http.StatusBadRequest, err)
		return
	}
	if req.Enabled == nil {
		RespondError(c, http.StatusBadRequest, fmt.Errorf("enabled is required"))
		return
	}

	channelIDs := normalizeBatchChannelIDs(req.ChannelIDs)
	if len(channelIDs) == 0 {
		RespondError(c, http.StatusBadRequest, fmt.Errorf("channel_ids cannot be empty"))
		return
	}

	ctx := c.Request.Context()
	updated := 0
	unchanged := 0
	notFound := make([]int64, 0)

	for _, channelID := range channelIDs {
		cfg, err := s.store.GetConfig(ctx, channelID)
		if err != nil {
			notFound = append(notFound, channelID)
			continue
		}

		if cfg.Enabled == *req.Enabled {
			unchanged++
			if *req.Enabled {
				s.clearAllChannelCooldowns(ctx, channelID)
			}
			continue
		}

		cfg.Enabled = *req.Enabled
		if _, err := s.store.UpdateChannelEnabled(ctx, channelID, *req.Enabled); err != nil {
			log.Printf("批量启用更新渠道 %d 失败: %v", channelID, err)
			RespondError(c, http.StatusInternalServerError, err)
			return
		}
		if *req.Enabled {
			s.clearAllChannelCooldowns(ctx, channelID)
		}
		updated++
	}

	if updated > 0 {
		s.InvalidateChannelListCache()
	}

	RespondJSON(c, http.StatusOK, gin.H{
		"enabled":         *req.Enabled,
		"total":           len(channelIDs),
		"updated":         updated,
		"unchanged":       unchanged,
		"not_found":       notFound,
		"not_found_count": len(notFound),
	})
}

// HandleBatchPatchChannels atomically applies advanced settings to selected channels.
// POST /admin/channels/batch-advanced
func (s *Server) HandleBatchPatchChannels(c *gin.Context) {
	var req struct {
		ChannelIDs            []int64            `json:"channel_ids"`
		CostMultiplier        *float64           `json:"cost_multiplier"`
		ProtocolTransformMode *string            `json:"protocol_transform_mode"`
		Models                []model.ModelEntry `json:"models"`
		ModelImportMode       string             `json:"model_import_mode"`
	}

	if err := c.ShouldBindJSON(&req); err != nil {
		RespondError(c, http.StatusBadRequest, err)
		return
	}

	channelIDs := normalizeBatchChannelIDs(req.ChannelIDs)
	if len(channelIDs) == 0 {
		RespondError(c, http.StatusBadRequest, fmt.Errorf("channel_ids cannot be empty"))
		return
	}

	patch, err := (model.BatchConfigPatch{
		CostMultiplier:        req.CostMultiplier,
		ProtocolTransformMode: req.ProtocolTransformMode,
		ModelEntries:          req.Models,
		ModelImportMode:       req.ModelImportMode,
	}).Normalize()
	if err != nil {
		RespondError(c, http.StatusBadRequest, err)
		return
	}

	result, err := s.store.BatchPatchConfigs(c.Request.Context(), channelIDs, patch)
	if err != nil {
		log.Printf("批量更新渠道高级配置失败: %v", err)
		RespondError(c, http.StatusInternalServerError, err)
		return
	}
	if result.Updated > 0 {
		s.InvalidateChannelListCache()
	}

	RespondJSON(c, http.StatusOK, gin.H{
		"total":           len(channelIDs),
		"updated":         result.Updated,
		"unchanged":       result.Unchanged,
		"not_found":       result.NotFound,
		"not_found_count": len(result.NotFound),
	})
}

// HandleBatchDeleteChannels 批量删除渠道
func (s *Server) HandleBatchDeleteChannels(c *gin.Context) {
	var req struct {
		ChannelIDs []int64 `json:"channel_ids"`
	}

	if err := c.ShouldBindJSON(&req); err != nil {
		RespondError(c, http.StatusBadRequest, err)
		return
	}

	channelIDs := normalizeBatchChannelIDs(req.ChannelIDs)
	if len(channelIDs) == 0 {
		RespondError(c, http.StatusBadRequest, fmt.Errorf("channel_ids cannot be empty"))
		return
	}

	ctx := c.Request.Context()
	deleted := 0
	notFound := make([]int64, 0)

	for _, channelID := range channelIDs {
		wasDeleted, err := s.deleteChannelByID(ctx, channelID)
		if err != nil {
			log.Printf("批量删除渠道 %d 失败: %v", channelID, err)
			RespondError(c, http.StatusInternalServerError, err)
			return
		}
		if !wasDeleted {
			notFound = append(notFound, channelID)
			continue
		}
		deleted++
	}

	if deleted > 0 {
		s.InvalidateChannelListCache()
		// 同步失效所有 API Keys 缓存：批量删除涉及多个渠道，
		// 全量清空比逐个 InvalidateAPIKeysCache(id) 更便宜，且不会造成残留。
		s.InvalidateAllAPIKeysCache()
	}

	RespondJSON(c, http.StatusOK, gin.H{
		"total":           len(channelIDs),
		"deleted":         deleted,
		"not_found":       notFound,
		"not_found_count": len(notFound),
	})
}

func normalizeBatchChannelIDs(rawIDs []int64) []int64 {
	if len(rawIDs) == 0 {
		return nil
	}

	seen := make(map[int64]struct{}, len(rawIDs))
	ids := make([]int64, 0, len(rawIDs))
	for _, id := range rawIDs {
		if id <= 0 {
			continue
		}
		if _, exists := seen[id]; exists {
			continue
		}
		seen[id] = struct{}{}
		ids = append(ids, id)
	}
	return ids
}

func (s *Server) deleteChannelByID(ctx context.Context, id int64) (bool, error) {
	if id <= 0 {
		return false, nil
	}

	if _, err := s.store.GetConfig(ctx, id); err != nil {
		if strings.Contains(err.Error(), "not found") {
			return false, nil
		}
		return false, err
	}

	if err := s.store.DeleteConfig(ctx, id); err != nil {
		return false, err
	}
	if s.keySelector != nil {
		s.keySelector.RemoveChannelCounter(id)
	}
	if s.urlSelector != nil {
		s.urlSelector.RemoveChannel(id)
	}
	// 渠道已删除，任何指向它的粘性记录都必须失效。
	s.stickyRouter.forgetChannel(id)
	if s.channelRPMLimiter != nil {
		s.channelRPMLimiter.RemoveChannel(id)
	}
	if s.codexCredentials != nil {
		s.codexCredentials.invalidate(id)
	}
	if s.antigravityCredentials != nil {
		s.antigravityCredentials.invalidate(id)
	}
	return true, nil
}
