import type {
  APIResponse,
  Channel,
  ChannelEditorSnapshot,
  OAuthUsageSummary,
  ChannelKeyHealthSnapshot,
  ChannelFilters,
  ChannelMutation,
  ChannelModelsPreview,
  ChannelTestResult,
  RouteDiagnosticResponse,
  ModelRouteInventory,
  ModelRouteDiagnosticResponse,
  ModelRoutePolicySaveRequest,
  ModelRoutePolicyView,
  ModelCatalogFilters,
  ModelCatalogResponse,
  CatalogOverrideRecord,
  CatalogOverrideSaveResult,
  CatalogOverrideUpdate,
  DashboardRange,
  DashboardSnapshot,
  DashboardSummary,
  MetricPoint,
  LogEntry,
  LogFilters,
  LogsBootstrap,
  PaginatedResult,
  StatsFilters,
  StatsFilterOptions,
  StatsSnapshot,
  BalanceDiagnostics,
  CheckinAttempt,
  Site,
  SiteAccount,
  SiteAccountCapabilities,
  SiteCredentialVerification,
  SiteAnnouncement,
  SiteInventory,
  SiteAccountModel,
  SitePricingSnapshot,
  SiteProjectionResult,
  SiteTask,
	WebhookConfig,
  ActiveRequest,
  RequestTrace,
  RequestTraceExport,
  RequestTraceFilters,
  RequestTraceQuality,
  RequestTraceStats,
  RequestCacheObservation,
  AuthToken,
  AuthTokenList,
  SystemAccessToken,
  SystemAccessTokenList,
  FingerprintJob,
  FingerprintTestRecord,
  ModelFingerprint,
  ModelAliasInventory,
  SystemSetting,
  SystemSettingMutationResult,
  BackupDocument,
  BackupImportResult,
  BackupExportResult,
  BackupType,
  BackupWebDAVConfig,
  VersionInfo,
  RuntimeMetrics,
} from './types'
import { parseRuntimeMetrics } from './pages/runtimeHealth.ts'
import { parseRequestCacheObservation } from './pages/requestCache.ts'
import { catalogQuery, parseCatalogResponse } from './pages/modelCatalogPresentation.ts'
import { parseCatalogOverrideRecord } from './pages/modelCatalogOverrides.ts'
import { parseModelRoutePolicyView } from './pages/modelRoutePolicyPresentation.ts'
import { parseRequestTraceExport } from './pages/requestTraceExport.ts'

const TOKEN_KEY = 'pivotflow_token'
const EXPIRY_KEY = 'pivotflow_token_expiry'
const SITE_INVENTORY_TTL_MS = 45_000
const CHECKIN_ATTEMPTS_TTL_MS = 30_000
const CHANNELS_TTL_MS = 30_000

type CacheEntry<T> = { value: T; fetchedAt: number }
type CacheFlight<T> = {
  promise: Promise<T>
  controller: AbortController
  observers: number
  settled: boolean
  abandon: () => void
}
let siteInventoryCache: CacheEntry<SiteInventory> | null = null
let siteInventoryInFlight: CacheFlight<SiteInventory> | null = null
let siteInventoryGeneration = 0
const checkinAttemptsCache = new Map<number, CacheEntry<CheckinAttempt[]>>()
const checkinAttemptsInFlight = new Map<number, CacheFlight<CheckinAttempt[]>>()
const channelsCache = new Map<string, CacheEntry<PaginatedResult<Channel>>>()
const channelsInFlight = new Map<string, Promise<PaginatedResult<Channel>>>()
let channelsGeneration = 0

function abortError(): Error {
  const error = new Error('请求已取消')
  error.name = 'AbortError'
  return error
}

export function isAbortError(reason: unknown): boolean {
  if (typeof reason !== 'object' || reason === null) return false
  const candidate = reason as { name?: unknown; message?: unknown }
  if (candidate.name === 'AbortError') return true
  return typeof candidate.message === 'string' && /^signal is aborted without reason$/i.test(candidate.message.trim())
}

function normalizeRequestAbort(reason: unknown, signal?: AbortSignal | null): unknown {
  if (!isAbortError(reason)) return reason
  const signalReason = signal?.reason
  if (signalReason !== undefined && !isAbortError(signalReason)) return signalReason
  return abortError()
}

function waitWithSignal<T>(promise: Promise<T>, signal?: AbortSignal): Promise<T> {
  if (!signal) return promise
  if (signal.aborted) return Promise.reject(abortError())
  return new Promise<T>((resolve, reject) => {
    const aborted = () => reject(abortError())
    signal.addEventListener('abort', aborted, { once: true })
    promise.then(resolve, reject).finally(() => signal.removeEventListener('abort', aborted))
  })
}

function observeFlight<T>(flight: CacheFlight<T>, signal?: AbortSignal): Promise<T> {
  if (signal?.aborted) return Promise.reject(abortError())
  flight.observers += 1
  let released = false
  const release = () => {
    if (released) return
    released = true
    flight.observers -= 1
    if (!flight.settled && flight.observers === 0) {
      flight.controller.abort()
      flight.abandon()
    }
  }
  return waitWithSignal(flight.promise, signal).finally(release)
}

function endpointMissing(reason: unknown): boolean {
  const message = reason instanceof Error ? reason.message.toLowerCase() : ''
  return message === 'not_found' || message.startsWith('not_found:') || message.includes('(404)')
}

export async function getRuntimeMetrics(signal?: AbortSignal): Promise<RuntimeMetrics> {
  let value: unknown
  try {
    value = await apiRequest<unknown>('/admin/runtime-metrics', signal)
  } catch (reason) {
    if (endpointMissing(reason) || (reason instanceof Error && /HTTP 404\b/.test(reason.message))) {
      throw new Error('当前后端未提供运行指标接口，请更新后端后重试')
    }
    throw reason
  }
  return parseRuntimeMetrics(value)
}

export function peekSiteInventory(): SiteInventory | undefined {
  return siteInventoryCache?.value
}

export function peekCheckinAttempts(limit = 100): CheckinAttempt[] | undefined {
  return checkinAttemptsCache.get(limit)?.value
}

export function invalidateSiteInventory(): void {
  siteInventoryGeneration += 1
  siteInventoryCache = null
  const flight = siteInventoryInFlight
  siteInventoryInFlight = null
  flight?.controller.abort()
}

export function invalidateCheckinAttempts(): void {
  checkinAttemptsCache.clear()
  const flights = [...checkinAttemptsInFlight.values()]
  checkinAttemptsInFlight.clear()
  flights.forEach((flight) => flight.controller.abort())
}

export function invalidateChannels(): void {
  channelsGeneration += 1
  channelsCache.clear()
  channelsInFlight.clear()
}

function loginURL(): string {
  const redirect = `${window.location.pathname}${window.location.search}${window.location.hash}`
  return `/web/auth/?redirect=${encodeURIComponent(redirect)}`
}

function clearSession(): void {
  localStorage.removeItem(TOKEN_KEY)
  localStorage.removeItem(EXPIRY_KEY)
  localStorage.removeItem('pivotflow_web_role')
}

export class APIRequestError extends Error {
  readonly status: number
  readonly data: unknown
  constructor(message: string, status: number, data: unknown) {
    super(message)
    this.name = 'APIRequestError'
    this.status = status
    this.data = data
  }
}

async function requestEnvelope<T>(path: string, init: RequestInit = {}): Promise<APIResponse<T>> {
  const token = localStorage.getItem(TOKEN_KEY)
  const expiry = Number(localStorage.getItem(EXPIRY_KEY) || 0)
  if (!token || (expiry > 0 && Date.now() > expiry)) {
    clearSession()
    window.location.replace(loginURL())
    throw new Error('登录状态已失效')
  }

  let response: Response
  try {
    response = await fetch(path, {
      ...init,
      cache: init.cache ?? 'no-store',
      headers: {
        Authorization: `Bearer ${token}`,
        ...init.headers,
      },
    })
  } catch (reason) {
    throw normalizeRequestAbort(reason, init.signal)
  }
  if (localStorage.getItem(TOKEN_KEY) !== token) throw new Error('登录会话已变化，请刷新当前页面')
  if (response.status === 401) {
    clearSession()
    window.location.replace(loginURL())
    throw new Error('登录状态已失效')
  }

  let responseText: string
  try {
    responseText = await response.text()
  } catch (reason) {
    throw normalizeRequestAbort(reason, init.signal)
  }
  if (localStorage.getItem(TOKEN_KEY) !== token) throw new Error('登录会话已变化，请刷新当前页面')
  let payload: APIResponse<T>
  try {
    payload = JSON.parse(responseText) as APIResponse<T>
  } catch {
    const contentType = (response.headers.get('content-type') || '').toLowerCase()
    const looksLikeHTML = contentType.includes('text/html') || /^\s*(?:<!doctype\s+html|<html\b)/i.test(responseText)
    const status = `HTTP ${response.status}`
    if (looksLikeHTML) {
      throw new Error(`服务返回了 HTML 页面（${status}，接口 ${path}），请检查反向代理路由以及当前运行的后端版本`)
    }
    throw new Error(`服务返回了无法识别的数据（${status}，接口 ${path}）`)
  }
  if (!payload || typeof payload !== 'object' || typeof payload.success !== 'boolean') {
    throw new Error(`服务返回了不完整的数据（HTTP ${response.status}，接口 ${path}）`)
  }
  if (!response.ok || !payload.success) {
	const details = payload.data as unknown as { message?: string } | null
	const code = payload.error || `请求失败 (${response.status})`
	const message = typeof details?.message === 'string' ? details.message.trim() : ''
	throw new APIRequestError(message && message !== code ? `${code}: ${message}` : code, response.status, payload.data)
  }
  return payload
}

export async function apiRequest<T>(path: string, signal?: AbortSignal): Promise<T> {
  const payload = await requestEnvelope<T>(path, { signal })
  return payload.data
}

export async function apiMutation<T>(path: string, body?: unknown, method = 'POST', signal?: AbortSignal): Promise<T> {
  const payload = await requestEnvelope<T>(path, {
    method,
    signal,
    headers: body === undefined ? undefined : { 'Content-Type': 'application/json' },
    body: body === undefined ? undefined : JSON.stringify(body),
  })
  return payload.data
}

export function getDashboard(filters: StatsFilters, signal?: AbortSignal): Promise<DashboardSnapshot> {
  const params = new URLSearchParams({ range: filters.range })
  if (filters.channel_name) params.set('channel_name', filters.channel_name)
  if (filters.model) params.set('model', filters.model)
  if (filters.cost_source) params.set('cost_source', filters.cost_source)
  if (filters.cost_status) params.set('cost_status', filters.cost_status)
  if (filters.cost_basis) params.set('cost_basis', filters.cost_basis)
  return apiRequest<DashboardSnapshot>(`/admin/dashboard?${params}`, signal)
}

export function getDashboardSummary(range: DashboardRange, signal?: AbortSignal): Promise<DashboardSummary> {
  return apiRequest<DashboardSummary>(`/dashboard/summary?range=${range}`, signal)
}

export function checkForUpdates(): Promise<VersionInfo> {
  return apiMutation<VersionInfo>('/admin/version/check')
}


function channelParams(filters: ChannelFilters): URLSearchParams {
  const params = new URLSearchParams({
    limit: String(filters.limit),
    offset: String(filters.offset),
  })
  if (filters.search) params.set('search', filters.search)
  if (filters.status && filters.status !== 'all') params.set('status', filters.status)
  if (filters.source && filters.source !== 'all') params.set('source', filters.source)
  if (filters.sort) params.set('sort', filters.sort)
  return params
}

export function peekChannels(filters: ChannelFilters): PaginatedResult<Channel> | undefined {
  return channelsCache.get(channelParams(filters).toString())?.value
}

function channelResult(payload: APIResponse<Channel[]>): PaginatedResult<Channel> {
  return {
    data: payload.data.map((channel) => ({ ...channel, models: channel.models ?? [] })),
    count: payload.count ?? payload.data.length,
    enabled_count: typeof payload.enabled_count === 'number' ? payload.enabled_count : undefined,
  }
}

export function getChannels(filters: ChannelFilters, signal?: AbortSignal, options: { force?: boolean; isolated?: boolean } = {}): Promise<PaginatedResult<Channel>> {
  const params = channelParams(filters)
  // Optional observations own their transport. They neither replace another
  // cache flight nor publish into its cache when returning late.
  if (options.isolated) return requestEnvelope<Channel[]>(`/admin/channels?${params}`, { signal }).then(channelResult)
  const key = params.toString()
  const cached = channelsCache.get(key)
  if (!options.force && cached && Date.now() - cached.fetchedAt < CHANNELS_TTL_MS) {
    return waitWithSignal(Promise.resolve(cached.value), signal)
  }
  let request = options.force ? undefined : channelsInFlight.get(key)
  if (!request) {
    const generation = channelsGeneration
    request = requestEnvelope<Channel[]>(`/admin/channels?${params}`).then((payload) => {
      const result = channelResult(payload)
      if (generation === channelsGeneration && channelsInFlight.get(key) === request) channelsCache.set(key, { value: result, fetchedAt: Date.now() })
      return result
    }).finally(() => {
      // A request invalidated by a mutation may finish after its replacement.
      // Only the current promise may clear the in-flight slot.
      if (channelsInFlight.get(key) === request) channelsInFlight.delete(key)
    })
    channelsInFlight.set(key, request)
  }
  return waitWithSignal(request, signal)
}

export async function setChannelsEnabled(channelIds: number[], enabled: boolean): Promise<unknown> {
  const result = await apiMutation('/admin/channels/batch-enabled', { channel_ids: channelIds, enabled })
  invalidateChannels()
  return result
}

export async function deleteChannels(channelIds: number[]): Promise<unknown> {
  const result = await apiMutation('/admin/channels/batch-delete', { channel_ids: channelIds })
  invalidateChannels()
  return result
}

export function fetchChannelModelsPreview(payload: {
  urls: import('./types').ChannelURL[]
  api_keys: string[]
  protocol?: string
}): Promise<ChannelModelsPreview> {
  return apiMutation<ChannelModelsPreview>('/admin/channels/models/fetch', payload)
}

export function getChannelEditor(channelId: number, signal?: AbortSignal): Promise<ChannelEditorSnapshot> {
  return apiRequest<ChannelEditorSnapshot>(`/admin/channels/${channelId}/editor`, signal)
}

export function fetchOAuthUsage(channelId: number, signal?: AbortSignal): Promise<OAuthUsageSummary> {
  return apiMutation<OAuthUsageSummary>(`/admin/channels/${channelId}/oauth-usage`, undefined, 'POST', signal)
}

export function getChannelKeyHealth(channelId: number, signal?: AbortSignal): Promise<ChannelKeyHealthSnapshot> {
	return apiRequest<ChannelKeyHealthSnapshot>(`/admin/channels/${channelId}/key-health`, signal)
}

export function getChannelRouteDiagnostics(channelId: number, model: string, clientProtocol = 'openai', tokenId = 0, signal?: AbortSignal): Promise<RouteDiagnosticResponse> {
	const params = new URLSearchParams({ model, client_protocol: clientProtocol })
	if (tokenId > 0) params.set('token_id', String(tokenId))
	return apiRequest<RouteDiagnosticResponse>(`/admin/channels/${channelId}/route-diagnostics?${params}`, signal)
}

export async function getModelRouteInventory(filters: { search?: string; limit?: number; offset?: number; enabled_only?: boolean }, signal?: AbortSignal): Promise<ModelRouteInventory> {
  const params = new URLSearchParams({ limit: String(filters.limit ?? 50), offset: String(filters.offset ?? 0) })
  if (filters.search) params.set('search', filters.search)
  if (filters.enabled_only !== undefined) params.set('enabled_only', String(filters.enabled_only))
  const value = await apiRequest<ModelRouteInventory>(`/admin/routing/models?${params}`, signal)
  if (value?.version !== 1) throw new Error('模型清单接口版本不兼容，请更新后端后重试')
  return value
}

export async function getModelRouteDiagnostics(filters: { model: string; client_protocol: string; token_id?: string; limit?: number; offset?: number }, signal?: AbortSignal): Promise<ModelRouteDiagnosticResponse> {
  const params = new URLSearchParams({ model: filters.model, client_protocol: filters.client_protocol, limit: String(filters.limit ?? 50), offset: String(filters.offset ?? 0) })
  if (filters.token_id) params.set('token_id', filters.token_id)
  const value = await apiRequest<ModelRouteDiagnosticResponse>(`/admin/routing/diagnostics?${params}`, signal)
  if (value?.version !== 1) throw new Error('模型诊断接口版本不兼容，请更新后端后重试')
  return value
}

export async function getModelRoutePolicy(model: string, signal?: AbortSignal): Promise<ModelRoutePolicyView> {
  const value = await apiRequest<unknown>(`/admin/routing/policy?model=${encodeURIComponent(model)}`, signal)
  return parseModelRoutePolicyView(value, model)
}

export async function saveModelRoutePolicy(update: ModelRoutePolicySaveRequest, signal?: AbortSignal): Promise<ModelRoutePolicyView> {
  const value = await apiMutation<unknown>('/admin/routing/policy', update, 'PUT', signal)
  return parseModelRoutePolicyView(value, update.model)
}

export async function deleteModelRoutePolicy(model: string, expectedRevision: string, signal?: AbortSignal): Promise<ModelRoutePolicyView> {
  const params = new URLSearchParams({ model, expected_revision: expectedRevision })
  const value = await apiMutation<unknown>(`/admin/routing/policy?${params}`, undefined, 'DELETE', signal)
  return parseModelRoutePolicyView(value, model)
}

export async function getModelCatalog(filters: ModelCatalogFilters = {}, signal?: AbortSignal): Promise<ModelCatalogResponse> {
  const value = await apiRequest<unknown>(`/admin/model-catalog?${catalogQuery(filters)}`, signal)
  return parseCatalogResponse(value)
}

export async function getModelCatalogOverride(model: string, signal?: AbortSignal): Promise<CatalogOverrideRecord> {
  const value = await apiRequest<unknown>(`/admin/model-catalog/override?model=${encodeURIComponent(model)}`, signal)
  return parseCatalogOverrideRecord(value, model)
}

export async function saveModelCatalogOverride(update: CatalogOverrideUpdate, signal?: AbortSignal): Promise<CatalogOverrideSaveResult> {
  const value = await apiMutation<unknown>('/admin/model-catalog/override', update, 'PUT', signal)
  if (!value || typeof value !== 'object' || !('record' in value) || !('replica_degraded' in value) || typeof value.replica_degraded !== 'boolean') throw new Error('人工覆盖保存结果不完整，请重新读取后确认')
  const record = parseCatalogOverrideRecord(value.record, update.model)
  if (record.revision !== update.expected_revision + 1) throw new Error('人工覆盖保存版本未确认，请重新读取后确认')
  return { record, replica_degraded: value.replica_degraded }
}

export async function setChannelKeyEnabled(channelId: number, keyIndex: number, keyId: number, enabled: boolean): Promise<void> {
  await apiMutation(`/admin/channels/${channelId}/key-${enabled ? 'enable' : 'disable'}`, { key_index: keyIndex, key_id: keyId })
  invalidateChannels()
}

export async function deleteChannelKey(channelId: number, keyIndex: number, keyId: number): Promise<void> {
  await apiMutation(`/admin/channels/${channelId}/keys/${keyIndex}?key_id=${keyId}`, undefined, 'DELETE')
  invalidateChannels()
}

export async function createChannel(payload: ChannelMutation): Promise<Channel> {
  const result = await apiMutation<Channel>('/admin/channels', payload)
  invalidateChannels()
  return result
}

export async function updateChannel(channelId: number, payload: ChannelMutation): Promise<Channel> {
  const result = await apiMutation<Channel>(`/admin/channels/${channelId}`, payload, 'PUT')
  invalidateChannels()
  return result
}

export async function updateChannelPriority(channelId: number, priority: number, expectedRevision: number): Promise<Channel> {
  const result = await apiMutation<Channel>(`/admin/channels/${channelId}/priority`, {
    priority,
    expected_revision: expectedRevision,
  }, 'PATCH')
  invalidateChannels()
  return result
}

export async function restoreChannelSiteSync(channelId: number): Promise<void> {
  await apiMutation(`/admin/channels/${channelId}/site-sync-restore`, undefined, 'POST')
  invalidateChannels()
}

export async function deleteChannel(channelId: number): Promise<{ id: number }> {
  const result = await apiMutation<{ id: number }>(`/admin/channels/${channelId}`, undefined, 'DELETE')
  invalidateChannels()
  return result
}

export async function importOAuthCredentials(files: File[]): Promise<{ created: number; skipped: number; failed: number }> {
  const form = new FormData()
  files.forEach((file) => form.append('files', file))
  const payload = await requestEnvelope<{ created: number; skipped: number; failed: number }>('/admin/oauth/credentials/import', {
    method: 'POST',
    body: form,
  })
  return payload.data
}

export function getLogsBootstrap(range: DashboardRange, signal?: AbortSignal): Promise<LogsBootstrap> {
  return apiRequest<LogsBootstrap>(`/admin/logs/bootstrap?range=${range}`, signal)
}

export async function getLogs(filters: LogFilters, signal?: AbortSignal): Promise<PaginatedResult<LogEntry>> {
  const params = new URLSearchParams({
    range: filters.range,
    limit: String(filters.limit),
    offset: String(filters.offset),
  })
  if (filters.channel_name) params.set('channel_name', filters.channel_name)
  if (filters.auth_token_id) params.set('auth_token_id', String(filters.auth_token_id))
  if (filters.model) params.set('model', filters.model)
  if (filters.search) params.set('search', filters.search)
  if (filters.status_code) params.set('status_code', filters.status_code)
  if (filters.log_source) params.set('log_source', filters.log_source)
  if (filters.cost_source) params.set('cost_source', filters.cost_source)
  if (filters.cost_status) params.set('cost_status', filters.cost_status)
  if (filters.cost_basis) params.set('cost_basis', filters.cost_basis)
  const payload = await requestEnvelope<LogEntry[]>(`/admin/logs?${params}`, { signal })
  return { data: payload.data, count: payload.count ?? payload.data.length }
}

function requestTraceParams(filters: Pick<RequestTraceFilters, 'range' | 'search' | 'outcome' | 'auth_token_id' | 'model' | 'client_protocol' | 'upstream_failures_only'>): URLSearchParams {
  const params = new URLSearchParams({ range: filters.range })
  if (filters.search) params.set('search', filters.search)
  if (filters.outcome) params.set('outcome', filters.outcome)
  if (filters.auth_token_id) params.set('auth_token_id', String(filters.auth_token_id))
  if (filters.model) params.set('model', filters.model)
  if (filters.client_protocol) params.set('client_protocol', filters.client_protocol)
  if (filters.upstream_failures_only) params.set('upstream_failures', '1')
  return params
}

export async function getRequestTraces(filters: RequestTraceFilters, signal?: AbortSignal): Promise<PaginatedResult<RequestTrace>> {
  const params = requestTraceParams(filters)
  params.set('limit', String(filters.limit))
  params.set('offset', String(filters.offset))
  const payload = await requestEnvelope<RequestTrace[]>(`/admin/request-traces?${params}`, { signal })
  return { data: payload.data, count: payload.count ?? payload.data.length }
}

export function getRequestTraceStats(
  filters: Pick<RequestTraceFilters, 'range' | 'search' | 'outcome' | 'auth_token_id' | 'model' | 'client_protocol' | 'upstream_failures_only'>,
  signal?: AbortSignal,
): Promise<RequestTraceStats> {
  return apiRequest<RequestTraceStats>(`/admin/request-traces/stats?${requestTraceParams(filters)}`, signal)
}

export function getRequestTraceQuality(
  filters: Pick<RequestTraceFilters, 'range' | 'search' | 'outcome' | 'auth_token_id' | 'model' | 'client_protocol' | 'upstream_failures_only'>,
  signal?: AbortSignal,
): Promise<RequestTraceQuality> {
  return apiRequest<RequestTraceQuality>(`/admin/request-traces/quality?${requestTraceParams(filters)}`, signal)
}

export function getRequestTrace(requestId: string, signal?: AbortSignal): Promise<RequestTrace> {
  return apiRequest<RequestTrace>(`/admin/request-traces/${encodeURIComponent(requestId)}`, signal)
}

export async function exportRequestTraces(
  filters: Pick<RequestTraceFilters, 'range' | 'search' | 'outcome' | 'auth_token_id' | 'model' | 'client_protocol' | 'upstream_failures_only'>,
  signal?: AbortSignal,
): Promise<RequestTraceExport> {
  const value = await apiRequest<unknown>(`/admin/request-traces/export?${requestTraceParams(filters)}`, signal)
  return parseRequestTraceExport(value)
}

export async function getRequestCacheObservation(signal?: AbortSignal): Promise<RequestCacheObservation> {
  const value = await apiRequest<unknown>('/admin/request-cache', signal)
  return parseRequestCacheObservation(value)
}

export async function clearRequestCache(signal?: AbortSignal): Promise<RequestCacheObservation> {
  const value = await apiMutation<unknown>('/admin/request-cache', undefined, 'DELETE', signal)
  return parseRequestCacheObservation(value)
}

export function getStats(filters: StatsFilters, signal?: AbortSignal): Promise<StatsSnapshot> {
  const params = new URLSearchParams({ range: filters.range })
  if (filters.channel_name) params.set('channel_name', filters.channel_name)
  if (filters.model) params.set('model', filters.model)
  if (filters.cost_source) params.set('cost_source', filters.cost_source)
  if (filters.cost_status) params.set('cost_status', filters.cost_status)
  if (filters.cost_basis) params.set('cost_basis', filters.cost_basis)
  return apiRequest<StatsSnapshot>(`/admin/stats?${params}`, signal)
}

export function getUsageTrend(filters: StatsFilters, signal?: AbortSignal): Promise<MetricPoint[]> {
  const params = new URLSearchParams({ range: filters.range, bucket_min: filters.range === 'today' ? '180' : '1440' })
  if (filters.channel_name) params.set('channel_name', filters.channel_name)
  if (filters.model) params.set('model', filters.model)
  if (filters.cost_source) params.set('cost_source', filters.cost_source)
  if (filters.cost_status) params.set('cost_status', filters.cost_status)
  if (filters.cost_basis) params.set('cost_basis', filters.cost_basis)
  return apiRequest<MetricPoint[] | null>(`/admin/metrics?${params}`, signal).then((points) => points ?? [])
}

export function getStatsFilterOptions(range: DashboardRange, signal?: AbortSignal): Promise<StatsFilterOptions> {
  return apiRequest<StatsFilterOptions>(`/admin/stats/filter-options?range=${range}`, signal)
}

export function getBalanceDiagnostics(signal?: AbortSignal): Promise<BalanceDiagnostics> {
  return apiRequest<BalanceDiagnostics>('/admin/balance-diagnostics', signal)
}

export function testChannel(
  channelId: number,
  payload: { model: string; content: string; stream: boolean; client_protocol: string; key_index?: number; key_id?: number; max_tokens?: number },
  signal?: AbortSignal,
): Promise<ChannelTestResult> {
  return apiMutation<ChannelTestResult>(`/admin/channels/${channelId}/test`, payload, 'POST', signal)
}

export function getSites(signal?: AbortSignal): Promise<Site[]> {
  return apiRequest<Site[]>('/admin/sites', signal)
}

export async function createSite(payload: {
  name: string
  base_url: string
  platform: string
  timezone: string
  use_system_proxy?: boolean
  proxy_url?: string
  external_checkin_url?: string
  tags?: string[]
	account?: {
		label: string
		credential_type: string
		credential: { api_key?: string; access_token?: string; refresh_token?: string; expires_at?: number; cookie?: string; user_id?: number; username?: string; password?: string }
		enabled: boolean
		auto_checkin: boolean
		auto_refresh: boolean
		timezone?: string
	}
}): Promise<Site> {
  const result = await apiMutation<Site>('/admin/sites', payload)
  invalidateSiteInventory()
  invalidateCheckinAttempts()
  return result
}

export async function updateSite(siteId: number, payload: Partial<Pick<Site,
  'name' | 'base_url' | 'platform' | 'timezone' | 'use_system_proxy' | 'proxy_url' | 'external_checkin_url' | 'enabled'
>>): Promise<Site> {
  const result = await apiMutation<Site>(`/admin/sites/${siteId}`, payload, 'PATCH')
  invalidateSiteInventory()
  return result
}

export async function deleteSite(siteId: number): Promise<{ id: number; deleted: boolean }> {
  const result = await apiMutation<{ id: number; deleted: boolean }>(`/admin/sites/${siteId}`, undefined, 'DELETE')
  invalidateSiteInventory()
  invalidateCheckinAttempts()
  invalidateChannels()
  return result
}

export async function probeSite(siteId: number): Promise<{ matched: boolean; provider_id: string; system_name?: string }> {
  const result = await apiMutation<{ matched: boolean; provider_id: string; system_name?: string }>(`/admin/sites/${siteId}/probe`)
  invalidateSiteInventory()
  return result
}

export function getSiteAccounts(siteId: number, signal?: AbortSignal): Promise<SiteAccount[]> {
  return apiRequest<SiteAccount[]>(`/admin/sites/${siteId}/accounts`, signal)
}

async function fetchSiteInventory(signal?: AbortSignal): Promise<SiteInventory> {
  try {
    return await apiRequest<SiteInventory>('/admin/site-inventory', signal)
  } catch (reason) {
    if (!endpointMissing(reason)) throw reason
    const sites = await getSites(signal)
    const groups = await Promise.all(sites.map((site) => getSiteAccounts(site.id, signal)))
    return { sites, accounts: groups.flat() }
  }
}

export function getSiteInventory(signal?: AbortSignal, options: { force?: boolean; isolated?: boolean } = {}): Promise<SiteInventory> {
  if (signal?.aborted) return Promise.reject(abortError())
  if (options.isolated) return fetchSiteInventory(signal)
  const now = Date.now()
  if (!options.force && siteInventoryCache && now - siteInventoryCache.fetchedAt < SITE_INVENTORY_TTL_MS) {
    return waitWithSignal(Promise.resolve(siteInventoryCache.value), signal)
  }
  if (options.force && siteInventoryInFlight) {
    const previous = siteInventoryInFlight
    siteInventoryInFlight = null
    previous.controller.abort()
  }
  if (!siteInventoryInFlight) {
    const generation = siteInventoryGeneration
    const controller = new AbortController()
    const flight = {
      promise: undefined as unknown as Promise<SiteInventory>,
      controller,
      observers: 0,
      settled: false,
      abandon: () => { if (siteInventoryInFlight === flight) siteInventoryInFlight = null },
    }
    flight.promise = fetchSiteInventory(controller.signal).then((value) => {
      if (generation === siteInventoryGeneration && siteInventoryInFlight === flight) siteInventoryCache = { value, fetchedAt: Date.now() }
      return value
    }).finally(() => {
      flight.settled = true
      flight.abandon()
    })
    siteInventoryInFlight = flight
  }
  return observeFlight(siteInventoryInFlight, signal)
}

export async function createSiteAccount(siteId: number, payload: {
  label: string
  credential_type: string
	credential: { api_key?: string; access_token?: string; refresh_token?: string; expires_at?: number; cookie?: string; user_id?: number; username?: string; password?: string }
  enabled: boolean
  auto_checkin: boolean
  auto_refresh: boolean
  timezone?: string
}): Promise<SiteAccount> {
  const result = await apiMutation<SiteAccount>(`/admin/sites/${siteId}/accounts`, payload)
  invalidateSiteInventory()
  invalidateCheckinAttempts()
  return result
}

export async function updateSiteAccount(accountId: number, payload: Partial<Pick<SiteAccount,
  'label' | 'enabled' | 'auto_checkin' | 'auto_refresh' | 'timezone' | 'credential_type'
>> & { credential?: { api_key?: string; access_token?: string; refresh_token?: string; expires_at?: number; cookie?: string; user_id?: number; username?: string; password?: string } }): Promise<SiteAccount> {
  const result = await apiMutation<SiteAccount>(`/admin/site-accounts/${accountId}`, payload, 'PATCH')
  invalidateSiteInventory()
  return result
}

export function verifySiteAccountCredential(accountId: number, payload: {
  credential_type: string
  credential: { api_key?: string; access_token?: string; refresh_token?: string; expires_at?: number; cookie?: string; user_id?: number; username?: string; password?: string }
}): Promise<SiteCredentialVerification> {
  return apiMutation<SiteCredentialVerification>(`/admin/site-accounts/${accountId}/credential/verify`, payload)
}

export function getSiteAccountCapabilities(accountId: number, signal?: AbortSignal): Promise<SiteAccountCapabilities> {
  return apiRequest<SiteAccountCapabilities>(`/admin/site-accounts/${accountId}/capabilities`, signal)
}

export function getSiteChannelBindings(signal?: AbortSignal): Promise<import('./types').SiteChannelBinding[]> {
  return apiRequest<import('./types').SiteChannelBinding[]>('/admin/site-channel-bindings', signal)
}

export async function deleteSiteAccount(accountId: number): Promise<{ id: number; deleted: boolean }> {
  const result = await apiMutation<{ id: number; deleted: boolean }>(`/admin/site-accounts/${accountId}`, undefined, 'DELETE')
  invalidateSiteInventory()
  invalidateCheckinAttempts()
  invalidateChannels()
  return result
}

export function startAccountTask(accountId: number, kind: 'checkin' | 'refresh' | 'model_refresh', signal?: AbortSignal): Promise<{ task_id: string; merged?: boolean }> {
  const suffix = kind === 'model_refresh' ? 'models/refresh' : kind
  return apiMutation(`/admin/site-accounts/${accountId}/${suffix}`, undefined, 'POST', signal)
}

export function getSiteTask(taskId: string, signal?: AbortSignal): Promise<SiteTask> {
  return apiRequest<SiteTask>(`/admin/site-tasks/${encodeURIComponent(taskId)}`, signal)
}

export function getActiveSiteTasks(signal?: AbortSignal): Promise<SiteTask[]> {
  return apiRequest<SiteTask[]>('/admin/site-tasks', signal)
}

export function cancelSiteTask(taskId: string): Promise<{ cancelled: boolean; status: SiteTask['status'] }> {
  return apiMutation(`/admin/site-tasks/${encodeURIComponent(taskId)}/cancel`, undefined, 'POST', AbortSignal.timeout(8_000))
}

export function invalidateSiteTaskData(kind: string): void {
  invalidateSiteInventory()
  if (kind === 'checkin') invalidateCheckinAttempts()
  if (kind === 'model_refresh') invalidateChannels()
}

export async function getSiteModels(filters: {
  site_id?: number
  account_id?: number
  include_disabled?: boolean
  limit?: number
  offset?: number
} = {}, signal?: AbortSignal): Promise<PaginatedResult<SiteAccountModel>> {
  const params = new URLSearchParams({
    limit: String(filters.limit ?? 1000),
    offset: String(filters.offset ?? 0),
  })
  if (filters.site_id) params.set('site_id', String(filters.site_id))
  if (filters.account_id) params.set('account_id', String(filters.account_id))
  if (filters.include_disabled) params.set('include_disabled', 'true')
  const payload = await requestEnvelope<SiteAccountModel[]>(`/admin/site-models?${params}`, { signal })
  return { data: payload.data, count: payload.count ?? payload.data.length }
}

export function testSiteAccountModel(
  accountId: number,
  payload: { model: string; content: string; stream: boolean; client_protocol: string },
): Promise<ChannelTestResult> {
  return apiMutation<ChannelTestResult>(`/admin/site-accounts/${accountId}/model-probe`, payload)
}

export function getSitePricing(filters: { site_id: number; refresh?: boolean }, signal?: AbortSignal): Promise<SitePricingSnapshot> {
  const params = new URLSearchParams({ site_id: String(filters.site_id) })
  if (filters.refresh) params.set('refresh', 'true')
  return apiRequest<SitePricingSnapshot>(`/admin/site-pricing?${params}`, signal)
}

export async function waitForSiteTask(taskId: string, signal?: AbortSignal, timeoutMs = 120_000): Promise<SiteTask> {
  const startedAt = Date.now()
  while (Date.now() - startedAt < timeoutMs) {
    const task = await getSiteTask(taskId, signal)
    if (task.status === 'unknown') throw new Error('任务结果待确认，请核实原任务，避免重复操作')
    if (['success', 'partial', 'failed', 'cancelled'].includes(task.status)) return task
    await abortableDelay(500, signal)
  }
  throw new Error('任务等待超时')
}

export async function runAccountTask(accountId: number, kind: 'checkin' | 'refresh' | 'model_refresh', signal?: AbortSignal): Promise<SiteTask> {
  const queued = await startAccountTask(accountId, kind)
  const result = await waitForSiteTask(queued.task_id, signal)
  invalidateSiteInventory()
  if (kind === 'checkin') invalidateCheckinAttempts()
  if (kind === 'model_refresh') invalidateChannels()
  return result
}

export async function recoverCheckinAttempt(
  accountId: number,
  payload: { attempt_id: number; attempt_no: number; action: 'recheck' | 'confirm_checked'; confirmed: boolean },
): Promise<import('./types').CheckinRecoveryResponse> {
  const result = await apiMutation<import('./types').CheckinRecoveryResponse>(
    `/admin/site-accounts/${accountId}/checkin-recovery`,
    payload,
  )
  invalidateSiteInventory()
  invalidateCheckinAttempts()
  return result
}
export async function getCheckinAttempts(accountId: number, signal?: AbortSignal): Promise<CheckinAttempt[]> {
  return apiRequest<CheckinAttempt[]>(`/admin/site-accounts/${accountId}/checkin-runs?limit=100`, signal)
}

async function fetchCheckinAttemptsBatch(limit: number, signal?: AbortSignal): Promise<CheckinAttempt[]> {
  try {
    return await apiRequest<CheckinAttempt[]>(`/admin/checkin-attempts?limit=${limit}`, signal)
  } catch (reason) {
    if (!endpointMissing(reason)) throw reason
    const inventory = await getSiteInventory(signal)
    const groups = await Promise.all(inventory.accounts.map((account) => getCheckinAttempts(account.id, signal)))
    return groups.flat()
  }
}

export function getCheckinAttemptsBatch(limit = 100, signal?: AbortSignal, options: { force?: boolean } = {}): Promise<CheckinAttempt[]> {
  if (signal?.aborted) return Promise.reject(abortError())
  const now = Date.now()
  const cached = checkinAttemptsCache.get(limit)
  if (!options.force && cached && now - cached.fetchedAt < CHECKIN_ATTEMPTS_TTL_MS) {
    return waitWithSignal(Promise.resolve(cached.value), signal)
  }
  if (options.force) {
    const previous = checkinAttemptsInFlight.get(limit)
    if (previous) {
      checkinAttemptsInFlight.delete(limit)
      previous.controller.abort()
    }
  }
  let flight = checkinAttemptsInFlight.get(limit)
  if (!flight) {
    const controller = new AbortController()
    const created = {
      promise: undefined as unknown as Promise<CheckinAttempt[]>,
      controller,
      observers: 0,
      settled: false,
      abandon: () => { if (checkinAttemptsInFlight.get(limit) === created) checkinAttemptsInFlight.delete(limit) },
    }
    created.promise = fetchCheckinAttemptsBatch(limit, controller.signal).then((value) => {
      if (checkinAttemptsInFlight.get(limit) === created) checkinAttemptsCache.set(limit, { value, fetchedAt: Date.now() })
      return value
    }).finally(() => {
      created.settled = true
      created.abandon()
    })
    checkinAttemptsInFlight.set(limit, created)
    flight = created
  }
  return observeFlight(flight, signal)
}

export async function projectSiteAccount(accountId: number, payload: {
  projection_key: string
  name?: string
  api_key?: string
  force: boolean
}): Promise<SiteProjectionResult> {
  const result = await apiMutation<SiteProjectionResult>(`/admin/site-accounts/${accountId}/project`, payload)
  invalidateChannels()
  return result
}

export async function getAnnouncements(filters: {
  site_id?: number
  unread?: boolean
  limit: number
  offset: number
}, signal?: AbortSignal): Promise<PaginatedResult<SiteAnnouncement>> {
  const params = new URLSearchParams({ limit: String(filters.limit), offset: String(filters.offset) })
  if (filters.site_id) params.set('site_id', String(filters.site_id))
  if (filters.unread) params.set('unread', 'true')
  let lastError: unknown
  for (let attempt = 0; attempt < 2; attempt += 1) {
    try {
      const payload = await requestEnvelope<SiteAnnouncement[]>(`/admin/announcements?${params}`, { signal })
      return { data: payload.data, count: payload.count ?? payload.data.length }
    } catch (reason) {
      lastError = reason
      if (signal?.aborted || (reason instanceof Error && /登录状态已失效/.test(reason.message))) throw reason
      if (attempt === 0) await abortableDelay(250, signal)
    }
  }
  throw lastError instanceof Error ? lastError : new Error(String(lastError || '公告请求失败'))
}

export function refreshAnnouncements(siteId = 0, signal?: AbortSignal): Promise<{ task_id: string; merged?: boolean }> {
  return apiMutation('/admin/announcements/refresh', { site_id: siteId }, 'POST', signal)
}

export function markAnnouncementRead(id: number): Promise<{ id: number; read: boolean }> {
  return apiMutation(`/admin/announcements/${id}/read`)
}

export function markAllAnnouncementsRead(siteId = 0): Promise<{ read: boolean }> {
  return apiMutation('/admin/announcements/read-all', { site_id: siteId })
}

export function getWebhookConfig(signal?: AbortSignal): Promise<WebhookConfig> {
	return apiRequest<WebhookConfig>('/admin/webhook', signal)
}

export function updateWebhookConfig(payload: {
	enabled: boolean
	url?: string
	telegram_enabled: boolean
	telegram_bot_token?: string
	telegram_chat_id?: string
	telegram_use_system_proxy: boolean
	telegram_clear?: boolean
	low_balance_enabled: boolean
	low_balance_threshold: number
	checkin_failure_enabled: boolean
	cooldown_minutes: number
}): Promise<WebhookConfig> {
	return apiMutation<WebhookConfig>('/admin/webhook', payload, 'PUT')
}

export function testWebhook(target: 'webhook' | 'telegram' = 'webhook'): Promise<{ status: string; attempts: number }> {
	return apiMutation(`/admin/webhook/test?target=${target}`)
}

export function getAuthTokens(range: DashboardRange, signal?: AbortSignal): Promise<AuthTokenList> {
  return apiRequest<AuthTokenList>(`/admin/auth-tokens?range=${range}`, signal)
}

// Dropdowns need token metadata, not the RPM and cost scans enabled by range.
export async function getAuthTokenOptions(signal?: AbortSignal): Promise<AuthToken[]> {
  const result = await apiRequest<AuthTokenList>('/admin/auth-tokens', signal)
  return result.tokens
}

export function createAuthToken(payload: {
  description: string
  expires_at: number | null
  is_active: boolean
  allowed_models: string[]
  allowed_channel_ids: number[]
  channel_restriction_mode: 'allow' | 'deny'
  cost_limit_usd: number
  max_concurrency: number
}): Promise<AuthToken> {
  return apiMutation<AuthToken>('/admin/auth-tokens', payload)
}

export function updateAuthToken(tokenId: number, payload: Partial<{
  description: string
  expires_at: number | null
  is_active: boolean
  allowed_models: string[]
  allowed_channel_ids: number[]
  channel_restriction_mode: 'allow' | 'deny'
  cost_limit_usd: number
  max_concurrency: number
}>): Promise<AuthToken> {
  return apiMutation<AuthToken>(`/admin/auth-tokens/${tokenId}`, payload, 'PUT')
}

export function deleteAuthToken(tokenId: number): Promise<{ id: number }> {
  return apiMutation(`/admin/auth-tokens/${tokenId}`, undefined, 'DELETE')
}

export function revealAuthToken(tokenId: number, signal?: AbortSignal): Promise<{ id: number; token: string; token_hint: string }> {
  return apiRequest(`/admin/auth-tokens/${tokenId}/reveal`, signal)
}

export function getSystemAccessTokens(signal?: AbortSignal): Promise<SystemAccessTokenList> {
  return apiRequest<SystemAccessTokenList>('/admin/system-access-tokens', signal)
}

export function createSystemAccessToken(payload: { description: string; scopes: string[]; expires_at: number; is_active: boolean }): Promise<SystemAccessToken> {
  return apiMutation<SystemAccessToken>('/admin/system-access-tokens', payload)
}

export function updateSystemAccessToken(tokenId: number, payload: Partial<{ description: string; scopes: string[]; expires_at: number; is_active: boolean }>): Promise<SystemAccessToken> {
  return apiMutation<SystemAccessToken>(`/admin/system-access-tokens/${tokenId}`, payload, 'PATCH')
}

export function deleteSystemAccessToken(tokenId: number): Promise<{ id: number }> {
  return apiMutation(`/admin/system-access-tokens/${tokenId}`, undefined, 'DELETE')
}

export function getSystemSettings(signal?: AbortSignal): Promise<SystemSetting[]> {
  return apiRequest<SystemSetting[]>('/admin/settings', signal)
}

export function getModelAliasInventory(signal?: AbortSignal): Promise<ModelAliasInventory> {
  return apiRequest<ModelAliasInventory>('/admin/model-alias-inventory', signal)
}

export function updateSystemSettings(
  values: Record<string, string>,
  expectedRevisions: Record<string, string> = {},
): Promise<SystemSettingMutationResult> {
  const body = Object.keys(expectedRevisions).length > 0
    ? { values, expected_revisions: expectedRevisions }
    : values
  return apiMutation('/admin/settings/batch', body)
}

export function resetSystemSetting(key: string, expectedRevision?: string): Promise<SystemSettingMutationResult> {
  return apiMutation(`/admin/settings/${encodeURIComponent(key)}/reset`, expectedRevision ? { expected_revision: expectedRevision } : undefined)
}

export function exportBackup(type: BackupType): Promise<BackupDocument> {
  return apiRequest<BackupDocument>(`/admin/backup/export?type=${encodeURIComponent(type)}`)
}

export function importBackup(data: BackupDocument): Promise<BackupImportResult> {
  return apiMutation<BackupImportResult>('/admin/backup/import', { data })
}

export function getBackupWebDAV(signal?: AbortSignal): Promise<BackupWebDAVConfig> {
  return apiRequest<BackupWebDAVConfig>('/admin/backup/webdav', signal)
}

export function updateBackupWebDAV(payload: {
  enabled: boolean
  file_url: string
  username: string
  password?: string
  clear_password?: boolean
  export_type: BackupType
  auto_sync_enabled: boolean
  auto_sync_interval_hours: number
}): Promise<BackupWebDAVConfig> {
  return apiMutation<BackupWebDAVConfig>('/admin/backup/webdav', payload, 'PUT')
}

export function uploadBackupToWebDAV(type: BackupType): Promise<BackupExportResult> {
  return apiMutation('/admin/backup/webdav/export', { type })
}

export function restoreBackupFromWebDAV(): Promise<BackupImportResult> {
  return apiMutation('/admin/backup/webdav/import')
}

export async function getActiveRequests(signal?: AbortSignal): Promise<ActiveRequest[]> {
  const payload = await requestEnvelope<ActiveRequest[]>('/admin/active-requests', { signal })
  return payload.data
}

export function getActiveRequestDebug(requestId: number, signal?: AbortSignal): Promise<unknown> {
  return apiRequest(`/admin/active-requests/${requestId}/debug-log`, signal)
}

export function getFingerprints(signal?: AbortSignal): Promise<ModelFingerprint[]> {
  return apiRequest<ModelFingerprint[]>('/admin/fingerprints', signal)
}

export function getFingerprintResults(signal?: AbortSignal): Promise<FingerprintTestRecord[]> {
  return apiRequest<FingerprintTestRecord[]>('/admin/fingerprints/test-results', signal)
}

export function startFingerprintCalibration(payload: {
  name: string; channel_id: number; model: string; client_protocol: string
  iterations: number; concurrency: number; key_index: number; stream: boolean
}): Promise<{ job_id: string }> {
  return apiMutation('/admin/fingerprints/calibrate', payload)
}

export function startFingerprintTest(payload: {
  channel_id: number; model: string; client_protocol: string; fingerprint_id?: number
  iterations: number; concurrency: number; key_index: number; stream: boolean
}): Promise<{ job_id: string }> {
  return apiMutation('/admin/fingerprints/test', payload)
}

export function getFingerprintJob(jobId: string, signal?: AbortSignal): Promise<FingerprintJob> {
  return apiRequest(`/admin/fingerprints/jobs/${encodeURIComponent(jobId)}`, signal)
}

export async function waitForFingerprintJob(jobId: string, signal?: AbortSignal, timeoutMs = 180_000): Promise<FingerprintJob> {
  const startedAt = Date.now()
  while (Date.now() - startedAt < timeoutMs) {
    const job = await getFingerprintJob(jobId, signal)
    if (['succeeded', 'failed', 'cancelled'].includes(job.status)) return job
    await abortableDelay(600, signal)
  }
  throw new Error('指纹任务等待超时')
}

export function deleteFingerprint(id: number): Promise<{ deleted: boolean }> {
  return apiMutation(`/admin/fingerprints/${id}`, undefined, 'DELETE')
}

function abortableDelay(ms: number, signal?: AbortSignal): Promise<void> {
  return new Promise((resolve, reject) => {
    if (signal?.aborted) { reject(new DOMException('Aborted', 'AbortError')); return }
    const onAbort = () => { window.clearTimeout(timer); reject(new DOMException('Aborted', 'AbortError')) }
    const timer = window.setTimeout(() => { signal?.removeEventListener('abort', onAbort); resolve() }, ms)
    signal?.addEventListener('abort', onAbort, { once: true })
  })
}
