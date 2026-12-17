import type { CatalogField, ModelCatalogFilters, ModelCatalogPricing, ModelCatalogResponse } from '../types.ts'
import { modelRouteURL, routeProtocols, validObjectId, validRouteText } from './modelRoutes.ts'
import type { ModelRouteScope } from './modelRoutes.ts'

export function catalogBooleanLabel(field: CatalogField<boolean>): string {
  if (field.status === 'conflict') return '来源冲突'
  if (field.status === 'stale') return field.value ? '旧值：支持' : '旧值：不支持'
  if (field.status === 'unsupported') return '明确不支持'
  return field.status === 'known' && field.value ? '已知支持' : '未知'
}

export function catalogCountLabel(field: CatalogField<number>): string {
  if (field.status === 'conflict') return '来源冲突'
  if (!['known', 'stale'].includes(field.status) || !Number.isSafeInteger(field.value) || field.value <= 0) return '未知'
  return `${field.value.toLocaleString('en-US')}${field.status === 'stale' ? '（旧值）' : ''}`
}

export function catalogPriceLabel(price: ModelCatalogPricing, key: 'input_price' | 'output_price' | 'cache_read_price' | 'cache_write_price' | 'per_call_price'): string {
  if (price.status === 'conflict') return '来源冲突'
  const value = price[key]
  if (!['known', 'stale'].includes(price.status) || value === null || !Number.isFinite(value) || value < 0) return '未知'
  return `${price.currency || '币种未知'} ${value}${price.status === 'stale' || price.stale ? '（旧值）' : ''}`
}

export function catalogTime(value?: string): string {
  if (!value || value.startsWith('0001-')) return '时间未知'
  const date = new Date(value)
  return Number.isNaN(date.getTime()) ? '时间未知' : date.toLocaleString('zh-CN', { hour12: false })
}

export function catalogSourceLabel(source: string): string {
  return ({
    builtin: '内置价格目录',
    cache: 'models.dev 本地缓存',
    'models.dev': 'models.dev 厂商参考',
    channel_configuration: '渠道配置',
    cliproxy_static: '静态协议转换目录',
    manual_override: '人工元数据覆盖',
  } as Record<string, string>)[source] || source
}

export function catalogQuery(filters: ModelCatalogFilters): string {
  const limit = filters.limit ?? 50
  const offset = filters.offset ?? 0
  if (!Number.isSafeInteger(limit) || limit < 1 || limit > 100 || !Number.isSafeInteger(offset) || offset < 0) throw new Error('目录分页范围无效')
  const params = new URLSearchParams({ limit: String(limit), offset: String(offset) })
  for (const [key, maximum] of [['search', 512], ['provider', 128], ['model', 512]] as const) {
    const value = filters[key]
    if (value !== undefined && !validRouteText(value, maximum)) throw new Error('目录文本范围无效')
    if (value) params.set(key, value)
  }
  for (const [key, allowed] of [
    ['pricing_status', ['known', 'stale', 'unknown', 'conflict']],
    ['capability', ['tools', 'structured_output', 'reasoning', 'image', 'context']],
    ['source', ['builtin', 'models.dev', 'channel_configuration', 'cliproxy_static', 'manual_override']],
  ] as const) {
    const value = filters[key]
    if (value && !(allowed as readonly string[]).includes(value)) throw new Error('目录筛选无效')
    if (value) params.set(key, value)
  }
  if (filters.free_only !== undefined) params.set('free_only', String(filters.free_only))
  if (filters.client_protocol || filters.token_id) {
    if (!filters.model?.trim()) throw new Error('检查可用性需要完整模型名')
  }
  if (filters.client_protocol) {
    if (!routeProtocols.some((item) => item.value === filters.client_protocol)) throw new Error('客户端协议无效')
    params.set('client_protocol', filters.client_protocol)
  }
  if (filters.token_id) {
    if (!validObjectId(filters.token_id)) throw new Error('令牌 ID 无效')
    params.set('token_id', filters.token_id)
  }
  return params.toString()
}

export function catalogRouteLink(model: string, scope: ModelRouteScope): string {
  return scope.error || !model.trim() || !validRouteText(model, 512) ? '' : modelRouteURL({ ...scope, model })
}

const record = (value: unknown): value is Record<string, any> => Boolean(value && typeof value === 'object' && !Array.isArray(value))
const count = (value: unknown): boolean => Number.isSafeInteger(value) && Number(value) >= 0
const evidence = (value: unknown): boolean => value === undefined || (Array.isArray(value) && value.every((item) => record(item) && typeof item.source === 'string' && (item.observed_at === undefined || typeof item.observed_at === 'string')))
const statuses = ['known', 'unknown', 'unsupported', 'stale', 'conflict']

export function parseCatalogResponse(value: unknown): ModelCatalogResponse {
  const invalid = () => { throw new Error('模型资料响应不完整，请刷新或更新后端后重试') }
  if (!record(value) || value.version !== 1 || !Array.isArray(value.items) || !count(value.total) || !count(value.offset) || !count(value.limit) || value.limit < 1 || value.limit > 100 || typeof value.observed_at !== 'string' || typeof value.catalog_source !== 'string' || !Array.isArray(value.providers) || !value.providers.every((item: unknown) => typeof item === 'string')) return invalid()
  for (const item of value.items) {
    if (!record(item) || typeof item.model !== 'string' || !item.model || typeof item.canonical_model !== 'string' || !count(item.alias_count) || !count(item.configured_channels) || !count(item.enabled_channels) || !Array.isArray(item.sources) || !evidence(item.sources) || (item.aliases !== undefined && (!Array.isArray(item.aliases) || !item.aliases.every((alias: unknown) => typeof alias === 'string'))) || !record(item.provider) || typeof item.provider.value !== 'string' || !statuses.includes(item.provider.status) || !evidence(item.provider.evidence) || !record(item.capabilities) || !record(item.pricing)) return invalid()
    for (const [key, kind] of Object.entries({ input_modalities: 'array', output_modalities: 'array', context_tokens: 'number', max_output_tokens: 'number', tools: 'boolean', structured_output: 'boolean', reasoning: 'boolean', translation_thinking: 'boolean' })) {
      const field = item.capabilities[key]
      if (!record(field) || !statuses.includes(field.status) || !evidence(field.evidence)) return invalid()
      if (kind === 'array' ? field.value !== null && (!Array.isArray(field.value) || !field.value.every((entry: unknown) => typeof entry === 'string')) : typeof field.value !== kind) return invalid()
    }
    const pricing = item.pricing
    if (!statuses.includes(pricing.status) || !['token', 'call', 'mixed', 'unknown'].includes(pricing.kind) || !evidence(pricing.sources) || (pricing.currency !== undefined && typeof pricing.currency !== 'string')) return invalid()
    for (const key of ['input_price', 'output_price', 'cache_read_price', 'cache_write_price', 'per_call_price']) {
      if (pricing[key] !== null && (typeof pricing[key] !== 'number' || !Number.isFinite(pricing[key]) || pricing[key] < 0)) return invalid()
    }
    if (pricing.tiers !== null && (!Array.isArray(pricing.tiers) || !pricing.tiers.every((tier: unknown) => record(tier) && count(tier.max_input_tokens) && typeof tier.input_price === 'number' && tier.input_price >= 0 && typeof tier.output_price === 'number' && tier.output_price >= 0 && (tier.cache_read_price === null || typeof tier.cache_read_price === 'number' && tier.cache_read_price >= 0)))) return invalid()
    if (item.override !== undefined && (!record(item.override) || !Number.isSafeInteger(item.override.revision) || item.override.revision < 1 || !Array.isArray(item.override.fields) || item.override.fields.length === 0 || new Set(item.override.fields).size !== item.override.fields.length || !item.override.fields.every((name: unknown) => ['provider', 'input_modalities', 'output_modalities', 'context_tokens', 'max_output_tokens', 'tools', 'structured_output', 'reasoning', 'pricing'].includes(String(name))) || typeof item.override.updated_at !== 'string' || !Number.isFinite(Date.parse(item.override.updated_at)))) return invalid()
  }
  if (value.scope !== undefined && (!record(value.scope) || typeof value.scope.model !== 'string' || typeof value.scope.client_protocol !== 'string' || !record(value.scope.token) || typeof value.scope.token.admission !== 'string' || !Array.isArray(value.scope.token.reasons) || !record(value.scope.policy) || !count(value.scope.policy.candidate_count) || !count(value.scope.policy.attemptable_count) || !Array.isArray(value.scope.warnings))) return invalid()
  return value as unknown as ModelCatalogResponse
}
