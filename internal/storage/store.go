package storage

import (
	"context"
	"time"

	"github.com/yzgolden86/PivotFlow/internal/model"
	sqlstore "github.com/yzgolden86/PivotFlow/internal/storage/sql"
	"github.com/yzgolden86/PivotFlow/internal/util"
)

// ErrSettingNotFound 系统设置未找到错误（重导出自 model 包以保持兼容性）
var ErrSettingNotFound = model.ErrSettingNotFound

// ErrChannelCostConflict reports a reused event ID with a different payload.
var ErrChannelCostConflict = sqlstore.ErrChannelCostConflict

// ErrConfigRevisionConflict reports a stale channel-editor revision.
var ErrConfigRevisionConflict = sqlstore.ErrConfigRevisionConflict

// Store 数据持久化接口
// [REFACTOR] 2025-12：合并子接口，所有方法平铺
// 理由：8个子接口无任何地方被独立使用，所有消费者都依赖完整 Store
type Store interface {
	SiteStore
	// RestoreSiteAccountModels replaces one account's complete model list using
	// backup-owned flags and routing metadata. Storage keeps the target's
	// observation timestamps for retained models and ignores archived runtime
	// timestamps supplied in the restore payload.
	RestoreSiteAccountModels(ctx context.Context, accountID int64, models []model.SiteAccountModel) error
	// === Channel Management ===
	ListConfigs(ctx context.Context) ([]*model.Config, error)
	ListConfigMetadata(ctx context.Context) ([]*model.Config, error)
	GetConfig(ctx context.Context, id int64) (*model.Config, error)
	CreateConfig(ctx context.Context, c *model.Config) (*model.Config, error)
	UpdateConfig(ctx context.Context, id int64, upd *model.Config) (*model.Config, error)
	UpdateOAuthCredential(ctx context.Context, id int64, credential string) error
	// OAuth renewal reads the authoritative store, never an asynchronous replica.
	GetOAuthConfig(ctx context.Context, id int64) (*model.Config, error)
	ClaimChannelCredentialExchange(ctx context.Context, exchange *model.ChannelCredentialExchange) (bool, error)
	GetChannelCredentialExchange(ctx context.Context, id int64, generation string) (*model.ChannelCredentialExchange, error)
	ListPendingChannelCredentialExchanges(ctx context.Context, id int64) ([]*model.ChannelCredentialExchange, error)
	SaveChannelCredentialExchangeOutcome(ctx context.Context, exchange *model.ChannelCredentialExchange) error
	CompareAndSwapOAuthCredential(ctx context.Context, id int64, authType, previous, next string) (bool, error)
	CompareAndSwapOAuthModels(ctx context.Context, previous *model.Config, next []model.ModelEntry, scheduled string) (bool, error)
	UpdateChannelEnabled(ctx context.Context, id int64, enabled bool) (*model.Config, error)
	// UpdateConfigPriority updates only the routing priority when the editor's
	// revision still matches, leaving keys, models and credentials untouched.
	UpdateConfigPriority(ctx context.Context, id int64, priority int, expectedRevision uint64) (*model.Config, error)
	// CascadeSiteSuspend stops or restores everything owned by one site.
	//
	// Disabling marks each still-enabled account and projected channel with
	// suspended_by_site and turns it off. Enabling only restores rows carrying
	// that mark, so anything the user had stopped by hand stays stopped.
	// Returns how many accounts and channels actually changed.
	CascadeSiteSuspend(ctx context.Context, siteID int64, enable bool) (accounts int, channels int, err error)
	// ClearSiteAccountSuspendMark drops the cascade mark after a manual toggle.
	// Without it, re-enabling the site would revive an account the user had just
	// stopped on purpose. Background writers must not call this.
	ClearSiteAccountSuspendMark(ctx context.Context, accountID int64) error
	BatchPatchConfigs(ctx context.Context, channelIDs []int64, patch model.BatchConfigPatch) (model.BatchConfigPatchResult, error)
	DeleteConfig(ctx context.Context, id int64) error
	GetEnabledChannelsByModel(ctx context.Context, modelName string) ([]*model.Config, error)
	BatchUpdatePriority(ctx context.Context, updates []struct {
		ID       int64
		Priority int
	}) (int64, error)

	// === Channel URL Runtime State ===
	// 持久化URL级运行态（当前仅记录手动禁用），重启后由URLSelector回填
	LoadDisabledURLs(ctx context.Context) (map[int64][]string, error)
	SetURLDisabled(ctx context.Context, channelID int64, url string, disabled bool) error
	CleanupOrphanedURLStates(ctx context.Context, channelID int64, keepURLs []string) error

	// === API Key Management ===
	GetAPIKeys(ctx context.Context, channelID int64) ([]*model.APIKey, error)
	GetAPIKey(ctx context.Context, channelID int64, keyIndex int) (*model.APIKey, error)
	GetAllAPIKeys(ctx context.Context) (map[int64][]*model.APIKey, error)
	GetAllAPIKeyMetadata(ctx context.Context) (map[int64][]*model.APIKey, error)
	CreateAPIKeysBatch(ctx context.Context, keys []*model.APIKey) error
	UpdateAPIKeysStrategy(ctx context.Context, channelID int64, strategy string) error
	UpdateAPIKeyNotes(ctx context.Context, channelID int64, notesByIndex map[int]string) error
	UpdateAPIKeyMetadata(ctx context.Context, channelID int64, metadataByIndex map[int]model.APIKey) error
	SetAPIKeyDisabled(ctx context.Context, channelID int64, keyIndex int, disabled bool) error
	DeleteAPIKey(ctx context.Context, channelID int64, keyIndex int) error
	CompactKeyIndices(ctx context.Context, channelID int64, removedIndex int) error
	DeleteAllAPIKeys(ctx context.Context, channelID int64) error

	// === Cooldown Management ===
	ConfigureCooldown(settings util.CooldownSettings)
	// Channel-level cooldown
	GetAllChannelCooldowns(ctx context.Context) (map[int64]time.Time, error)
	BumpChannelCooldown(ctx context.Context, channelID int64, now time.Time, statusCode int) (time.Duration, error)
	ResetChannelCooldown(ctx context.Context, channelID int64) error
	ResetAllCooldowns(ctx context.Context, channelID int64) error
	SetChannelCooldown(ctx context.Context, channelID int64, until time.Time) error
	// Key-level cooldown
	GetAllKeyCooldowns(ctx context.Context) (map[int64]map[int]time.Time, error)
	BumpKeyCooldown(ctx context.Context, channelID int64, keyIndex int, now time.Time, statusCode int) (time.Duration, error)
	ResetKeyCooldown(ctx context.Context, channelID int64, keyIndex int) error
	SetKeyCooldown(ctx context.Context, channelID int64, keyIndex int, until time.Time) error
	// Model-level cooldown
	GetAllModelCooldowns(ctx context.Context) (map[int64]map[string]time.Time, error)
	BumpModelCooldown(ctx context.Context, channelID int64, model string, now time.Time, statusCode int) (time.Duration, error)
	SetModelCooldown(ctx context.Context, channelID int64, model string, until time.Time) error
	ResetModelCooldown(ctx context.Context, channelID int64, model string) error

	// === Log Management ===
	AddLog(ctx context.Context, e *model.LogEntry) error
	BatchAddLogs(ctx context.Context, logs []*model.LogEntry) error
	ListLogs(ctx context.Context, since time.Time, limit, offset int, filter *model.LogFilter) ([]*model.LogEntry, error)
	ListLogsRange(ctx context.Context, since, until time.Time, limit, offset int, filter *model.LogFilter) ([]*model.LogEntry, error)
	ListLogsRangeWithCount(ctx context.Context, since, until time.Time, limit, offset int, filter *model.LogFilter) ([]*model.LogEntry, int, error)
	CountLogs(ctx context.Context, since time.Time, filter *model.LogFilter) (int, error)
	CountLogsRange(ctx context.Context, since, until time.Time, filter *model.LogFilter) (int, error)
	GetCostSummary(ctx context.Context, since, until time.Time, filter *model.LogFilter) (*model.CostSummary, error)
	GetTodayChannelURLStats(ctx context.Context, dayStart time.Time) ([]model.ChannelURLLogStat, error)
	CleanupLogsBefore(ctx context.Context, cutoff time.Time) error

	// === Request History ===
	BatchAddRequestTraces(ctx context.Context, traces []*model.RequestTrace) error
	GetRequestTrace(ctx context.Context, id string, authTokenID *int64) (*model.RequestTrace, error)
	ListRequestTraces(ctx context.Context, since, until time.Time, limit, offset int, filter *model.RequestTraceFilter) ([]*model.RequestTrace, int, error)
	GetRequestTraceStats(ctx context.Context, since, until time.Time, filter *model.RequestTraceFilter) (*model.RequestTraceStats, error)
	GetRequestTraceQuality(ctx context.Context, since, until time.Time, filter *model.RequestTraceFilter) (*model.RequestTraceQuality, error)

	// === Debug Log Management ===
	AddDebugLog(ctx context.Context, e *model.DebugLogEntry) error
	GetDebugLogByLogID(ctx context.Context, logID int64) (*model.DebugLogEntry, error)
	CleanupDebugLogsBatch(ctx context.Context, cutoff time.Time, limit int) (int64, error)
	TruncateDebugLogs(ctx context.Context) error

	// === Metrics & Statistics ===
	AggregateRangeWithFilter(ctx context.Context, since, until time.Time, bucket time.Duration, filter *model.LogFilter) ([]model.MetricPoint, error)
	GetDistinctModels(ctx context.Context, since, until time.Time, filter *model.LogFilter) ([]string, error)
	GetDistinctStatusCodes(ctx context.Context, since, until time.Time, filter *model.LogFilter) ([]int, error)
	GetDistinctChannels(ctx context.Context, since, until time.Time, filter *model.LogFilter) ([]model.ChannelNameID, error)
	GetStats(ctx context.Context, startTime, endTime time.Time, filter *model.LogFilter, isToday bool) ([]model.StatsEntry, error)
	GetStatsLite(ctx context.Context, startTime, endTime time.Time, filter *model.LogFilter) ([]model.StatsEntry, error) // 轻量版：跳过RPM计算和渠道名填充
	GetClientProtocolStats(ctx context.Context, startTime, endTime time.Time, filter *model.LogFilter) ([]model.ClientProtocolStats, error)
	GetRPMStats(ctx context.Context, startTime, endTime time.Time, filter *model.LogFilter, isToday bool) (*model.RPMStats, error)
	GetChannelSuccessRates(ctx context.Context, since time.Time) (map[int64]model.ChannelHealthStats, error)
	GetHealthTimeline(ctx context.Context, params model.HealthTimelineParams) ([]model.HealthTimelineRow, error)
	GetTodayChannelCosts(ctx context.Context, todayStart time.Time) (map[int64]float64, error) // 获取今日各渠道成本（启动时加载）
	// === Durable Channel Cost Events ===
	ApplyChannelCostEvent(ctx context.Context, event model.ChannelCostEvent) error
	GetChannelCostsForDay(ctx context.Context, dayBucket string) (map[int64]float64, error)

	// === Auth Token Management ===
	CreateAuthToken(ctx context.Context, token *model.AuthToken) error
	EnsureAuthToken(ctx context.Context, token *model.AuthToken) (bool, error)
	GetAuthToken(ctx context.Context, id int64) (*model.AuthToken, error)
	GetAuthTokenByValue(ctx context.Context, tokenHash string) (*model.AuthToken, error)
	ListAuthTokens(ctx context.Context) ([]*model.AuthToken, error)
	ListActiveAuthTokens(ctx context.Context) ([]*model.AuthToken, error)
	UpdateAuthToken(ctx context.Context, token *model.AuthToken) error
	DeleteAuthToken(ctx context.Context, id int64) error
	UpdateTokenLastUsed(ctx context.Context, tokenHash string, now time.Time) error
	UpdateTokenStats(ctx context.Context, tokenHash string, isSuccess bool, duration float64, isStreaming bool, firstByteTime float64, promptTokens int64, completionTokens int64, cacheReadTokens int64, cacheCreationTokens int64, costUSD float64, effectiveCostUSD float64) error
	ApplyTokenSettlement(ctx context.Context, event model.TokenSettlement) error
	GetAuthTokenStatsInRange(ctx context.Context, startTime, endTime time.Time) (map[int64]*model.AuthTokenRangeStats, error)
	FillAuthTokenRPMStats(ctx context.Context, stats map[int64]*model.AuthTokenRangeStats, startTime, endTime time.Time, isToday bool) error

	// === System access tokens (management-plane diagnostics) ===
	CreateSystemAccessToken(ctx context.Context, token *model.SystemAccessToken) error
	GetSystemAccessTokenByHash(ctx context.Context, tokenHash string) (*model.SystemAccessToken, error)
	ListSystemAccessTokens(ctx context.Context) ([]*model.SystemAccessToken, error)
	UpdateSystemAccessToken(ctx context.Context, token *model.SystemAccessToken) error
	DeleteSystemAccessToken(ctx context.Context, id int64) error
	UpdateSystemAccessTokenLastUsed(ctx context.Context, tokenHash string, now time.Time) error

	// === Web Session Management ===
	GetAdminSessionState(ctx context.Context) (model.AdminSessionState, bool, error)
	CompareAndSwapAdminSessionState(ctx context.Context, expectedGeneration string, state model.AdminSessionState) (bool, error)
	CreateWebSession(ctx context.Context, token string, session model.WebSession) error
	GetWebSession(ctx context.Context, token string) (model.WebSession, bool, error)
	DeleteWebSession(ctx context.Context, token string) error
	DeleteWebSessionsByAuthTokenID(ctx context.Context, authTokenID int64) error
	CleanExpiredWebSessions(ctx context.Context) error
	LoadWebSessions(ctx context.Context) (map[string]model.WebSession, error)

	// === System Settings ===
	GetSetting(ctx context.Context, key string) (*model.SystemSetting, error)
	ListAllSettings(ctx context.Context) ([]*model.SystemSetting, error)
	UpdateSetting(ctx context.Context, key, value string) error
	CompareAndSwapSetting(ctx context.Context, key, expectedValue, newValue string) (bool, error)
	BatchUpdateSettings(ctx context.Context, updates map[string]string) error
	GetBackupConfig(ctx context.Context) (*model.BackupConfig, error)
	UpsertBackupConfig(ctx context.Context, config *model.BackupConfig) error

	// === Model Fingerprint Management ===
	ListModelFingerprints(ctx context.Context) ([]*model.ModelFingerprint, error)
	GetModelFingerprint(ctx context.Context, id int64) (*model.ModelFingerprint, error)
	ModelFingerprintNameExists(ctx context.Context, name string) (bool, error)
	CreateModelFingerprint(ctx context.Context, fp *model.ModelFingerprint) (*model.ModelFingerprint, error)
	DeleteModelFingerprint(ctx context.Context, id int64) error
	ClearFingerprintChannelID(ctx context.Context, channelID int64) error

	// === Fingerprint Test Results ===
	CreateFingerprintTestResult(ctx context.Context, rec *model.FingerprintTestRecord) error
	ListFingerprintTestResults(ctx context.Context, limit int) ([]*model.FingerprintTestRecord, error)
	DeleteFingerprintTestResult(ctx context.Context, id int64) error

	// === Batch Operations ===
	ImportChannelBatch(ctx context.Context, channels []*model.ChannelWithKeys) (created, updated int, err error)

	// === Infrastructure ===
	Ping(ctx context.Context) error
	Close() error
}
