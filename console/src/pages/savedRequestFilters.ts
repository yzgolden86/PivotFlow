import type { RequestHistoryScope } from './requestHistory.ts'
import { routeProtocols, validObjectId, validRouteText } from './modelRoutes.ts'

export interface SavedRequestFilter {
  id: string
  name: string
  range: RequestHistoryScope['range']
  authTokenId: string
  model: string
  clientProtocol: string
  outcome: RequestHistoryScope['outcome']
  upstreamFailuresOnly: boolean
}

export interface SavedRequestFilterMutation {
  filters: SavedRequestFilter[]
  filter?: SavedRequestFilter
  error?: string
}

type StoragePort = Pick<Storage, 'getItem' | 'setItem'>

const STORAGE_KEY = ['pivotflow', 'saved-request-filters', 'v1'].join('.')
const STORAGE_VERSION = 1
const MAX_SAVED_FILTERS = 8
const MAX_FILTER_NAME = 40
const MAX_FILTER_ID = 64
const ID_PATTERN = /^[A-Za-z0-9_-]{1,64}$/u
const FILTER_FIELDS = new Set(['id', 'name', 'range', 'authTokenId', 'model', 'clientProtocol', 'outcome', 'upstreamFailuresOnly'])

const defaults: SavedRequestFilter[] = []

function text(value: unknown, maximum: number): string {
  return typeof value === 'string' && validRouteText(value, maximum) ? value : ''
}

function safeName(value: unknown): string {
  if (typeof value !== 'string') return ''
  const name = value.trim()
  return name && validRouteText(name, MAX_FILTER_NAME) ? name : ''
}

function safeFilter(value: unknown): SavedRequestFilter | null {
  if (!value || typeof value !== 'object' || Array.isArray(value)) return null
  const raw = value as Record<string, unknown>
  if (Object.keys(raw).some((key) => !FILTER_FIELDS.has(key))) return null
  const id = typeof raw.id === 'string' && raw.id.length <= MAX_FILTER_ID && ID_PATTERN.test(raw.id) ? raw.id : ''
  const name = safeName(raw.name)
  const range = raw.range === 'this_week' || raw.range === 'this_month' ? raw.range : raw.range === 'today' ? 'today' : ''
  const authTokenId = typeof raw.authTokenId === 'string' && (raw.authTokenId === '' || validObjectId(raw.authTokenId)) ? raw.authTokenId : null
  const model = text(raw.model, 191)
  const clientProtocol = typeof raw.clientProtocol === 'string' && (raw.clientProtocol === '' || routeProtocols.some((item) => item.value === raw.clientProtocol)) ? raw.clientProtocol : null
  const outcome = raw.outcome === 'success' || raw.outcome === 'error' || raw.outcome === 'canceled' || raw.outcome === '' ? raw.outcome : null
  if (!id || !name || !range || authTokenId === null || model !== raw.model || clientProtocol === null || outcome === null || typeof raw.upstreamFailuresOnly !== 'boolean') return null
  return {
    id,
    name,
    range,
    authTokenId,
    model,
    clientProtocol,
    outcome,
    upstreamFailuresOnly: raw.upstreamFailuresOnly,
  }
}

function safeFilters(value: unknown): SavedRequestFilter[] {
  if (!value || typeof value !== 'object' || Array.isArray(value)) return [...defaults]
  const envelope = value as Record<string, unknown>
  if (envelope.version !== STORAGE_VERSION || !Array.isArray(envelope.filters)) return [...defaults]
  const filters: SavedRequestFilter[] = []
  const ids = new Set<string>()
  for (const item of envelope.filters) {
    const filter = safeFilter(item)
    if (!filter || ids.has(filter.id)) continue
    ids.add(filter.id)
    filters.push(filter)
    if (filters.length >= MAX_SAVED_FILTERS) break
  }
  return filters
}

function newFilterId(): string {
  const random = Math.random().toString(36).slice(2, 12)
  return `sf_${Date.now().toString(36)}_${random}`
}

function scopeFields(scope: RequestHistoryScope): Omit<SavedRequestFilter, 'id' | 'name'> {
  return {
    range: scope.range,
    authTokenId: scope.authTokenId,
    model: scope.model,
    clientProtocol: scope.clientProtocol,
    outcome: scope.outcome,
    upstreamFailuresOnly: scope.upstreamFailuresOnly === true,
  }
}

export function savedRequestFilterScope(filter: SavedRequestFilter): Partial<RequestHistoryScope> {
  return {
    range: filter.range,
    authTokenId: filter.authTokenId,
    model: filter.model,
    clientProtocol: filter.clientProtocol,
    outcome: filter.outcome,
    upstreamFailuresOnly: filter.upstreamFailuresOnly,
    search: '',
    page: 1,
    error: '',
  }
}

export function savedRequestFilterSummary(filter: SavedRequestFilter): string {
  const range = filter.range === 'this_week' ? '本周' : filter.range === 'this_month' ? '本月' : '今日'
  const outcome = filter.outcome === 'success' ? '成功' : filter.outcome === 'error' ? '失败' : filter.outcome === 'canceled' ? '已取消' : '全部结果'
  const parts = [range, outcome]
  if (filter.upstreamFailuresOnly) parts.push('包含失败尝试')
  if (filter.model) parts.push(`模型 ${filter.model}`)
  if (filter.clientProtocol) parts.push(routeProtocols.find((item) => item.value === filter.clientProtocol)?.label || filter.clientProtocol)
  if (filter.authTokenId) parts.push(`令牌 #${filter.authTokenId}`)
  return parts.join(' · ')
}

export class SavedRequestFiltersStore {
  private storage?: StoragePort

  constructor(storage?: StoragePort) {
    if (storage) {
      this.storage = storage
      return
    }
    try {
      this.storage = globalThis.localStorage
    } catch {
      this.storage = undefined
    }
  }

  read(): SavedRequestFilter[] {
    try {
      const raw = this.storage?.getItem(STORAGE_KEY)
      return raw ? safeFilters(JSON.parse(raw)) : [...defaults]
    } catch {
      return [...defaults]
    }
  }

  save(name: string, scope: RequestHistoryScope): SavedRequestFilterMutation {
    const filters = this.read()
    const safe = safeName(name)
    if (!safe) return { filters, error: `筛选名称需为 1–${MAX_FILTER_NAME} 个字符，且不能包含控制字符。` }
    if (scope.error) return { filters, error: '当前筛选范围无效，请先修正后再保存。' }
    const fields = scopeFields(scope)
    const conflict = filters.find((filter) => filter.name === safe)
    if (!conflict && filters.length >= MAX_SAVED_FILTERS) return { filters, error: `最多保存 ${MAX_SAVED_FILTERS} 个筛选，请先删除不再使用的项。` }
    const filter: SavedRequestFilter = {
      id: conflict?.id || newFilterId(),
      name: safe,
      ...fields,
    }
    const next = conflict
      ? filters.map((item) => item.id === conflict.id ? filter : item)
      : [...filters, filter]
    if (!this.write(next)) return { filters, error: '浏览器未能保存筛选，当前页面仍可使用此范围。' }
    return { filters: next, filter }
  }

  remove(id: string): SavedRequestFilterMutation {
    const filters = this.read()
    const next = filters.filter((filter) => filter.id !== id)
    if (next.length === filters.length) return { filters }
    if (!this.write(next)) return { filters, error: '浏览器未能删除筛选，请稍后重试。' }
    return { filters: next }
  }

  private write(filters: SavedRequestFilter[]): boolean {
    try {
      this.storage?.setItem(STORAGE_KEY, JSON.stringify({ version: STORAGE_VERSION, filters }))
      return Boolean(this.storage)
    } catch {
      return false
    }
  }
}
