export interface ResourceListView {
  search: string
  sort: string
  page: number
  pageSize: number
  status?: string
  source?: string
  siteFilter?: number
  sortDirection?: 'asc' | 'desc'
}

export interface ResourceListPosition<V extends ResourceListView = ResourceListView> {
  view: V
  scrollY: number
  handledTarget: string
  consumedIntents?: string[]
}

export function resourceViewForNewEntry<V extends ResourceListView>(
  resource: 'sites' | 'accounts' | 'channels',
  previous: V,
  defaults: V,
  queryPatch: Partial<V> = {},
): V {
  return { ...(resource === 'channels' ? defaults : previous), ...queryPatch }
}

type Resource = 'sites' | 'accounts' | 'channels'
type StoragePort = Pick<Storage, 'getItem' | 'setItem'>
const storageKey = 'pivotflow.resource-list-navigation.v1'
const sorts = new Set(['newest', 'name', 'enabled', 'health', 'priority', 'models', 'site', 'status', 'balance', 'checkin', 'automation', 'updated'])
const statuses = new Set(['all', 'enabled', 'disabled', 'cooldown', 'healthy', 'error', 'expired', 'unknown'])
const sources = new Set(['all', 'site_sync', 'manual', 'auth'])

function safeView(input: unknown): Partial<ResourceListView> {
  const raw = input && typeof input === 'object' ? input as Record<string, unknown> : {}
  const result: Partial<ResourceListView> = {}
  if (typeof raw.search === 'string' && raw.search.length <= 2000) result.search = raw.search
  if (typeof raw.sort === 'string' && sorts.has(raw.sort)) result.sort = raw.sort
  if (Number.isSafeInteger(raw.page) && Number(raw.page) > 0) result.page = Number(raw.page)
  if (raw.pageSize === 50 || raw.pageSize === 100) result.pageSize = raw.pageSize
  if (typeof raw.status === 'string' && statuses.has(raw.status)) result.status = raw.status
  if (typeof raw.source === 'string' && sources.has(raw.source)) result.source = raw.source
  if (Number.isSafeInteger(raw.siteFilter) && Number(raw.siteFilter) >= 0) result.siteFilter = Number(raw.siteFilter)
  if (raw.sortDirection === 'asc' || raw.sortDirection === 'desc') result.sortDirection = raw.sortDirection
  return result
}

function safePosition(input: unknown) {
  const raw = input && typeof input === 'object' ? input as Record<string, unknown> : {}
  const consumedIntents = Array.isArray(raw.consumedIntents) ? [...new Set(raw.consumedIntents.filter((intent): intent is string => typeof intent === 'string' && /^(channel-editor|account-credential|account-create):\d{1,16}$/.test(intent)))].slice(-8) : []
  return {
    ...(consumedIntents.length ? { consumedIntents } : {}),
    view: safeView(raw.view),
    scrollY: typeof raw.scrollY === 'number' && Number.isFinite(raw.scrollY) && raw.scrollY >= 0 ? Math.min(raw.scrollY, 10_000_000) : 0,
    handledTarget: typeof raw.handledTarget === 'string' && /^(site|account|channel):[1-9]\d*$/.test(raw.handledTarget) ? raw.handledTarget : '',
  }
}

// History entries are independent. Only the allowlisted nonsecret list view is
// serialized; a disabled/full browser store still retains the bounded memory map.
export class ResourceListNavigationStore {
  private entries = new Map<string, ReturnType<typeof safePosition>>()
  private loaded = false
  private storage?: StoragePort
  private limit: number
  constructor(storage?: StoragePort, limit = 40) { this.storage = storage; this.limit = Math.max(1, limit) }

  private load() {
    if (this.loaded) return
    this.loaded = true
    try {
      const raw: unknown = JSON.parse(this.storage?.getItem(storageKey) || '[]')
      if (!Array.isArray(raw)) return
      for (const item of raw.slice(-this.limit)) {
        if (!Array.isArray(item) || item.length !== 2 || typeof item[0] !== 'string' || !/^(sites|accounts|channels):[\w-]{1,128}$/.test(item[0])) continue
        this.entries.set(item[0], safePosition(item[1]))
      }
    } catch { /* Unavailable or corrupt storage falls back to memory. */ }
  }

  read<V extends ResourceListView>(resource: Resource, key: string, defaults: V): ResourceListPosition<V> | undefined {
    this.load()
    const entry = this.entries.get(`${resource}:${key}`)
    if (!entry) return undefined
    const view = { ...defaults }
    for (const name of Object.keys(defaults) as (keyof V)[]) {
      if (Object.prototype.hasOwnProperty.call(entry.view, name)) view[name] = entry.view[name as keyof ResourceListView] as V[keyof V]
    }
    return { view, scrollY: entry.scrollY, handledTarget: entry.handledTarget, ...(entry.consumedIntents?.length ? { consumedIntents: [...entry.consumedIntents] } : {}) }
  }

  write(resource: Resource, key: string, position: ResourceListPosition) {
    this.load()
    const entryKey = `${resource}:${key}`
    this.entries.delete(entryKey)
    this.entries.set(entryKey, safePosition(position))
    while (this.entries.size > this.limit) this.entries.delete(this.entries.keys().next().value!)
    try { this.storage?.setItem(storageKey, JSON.stringify([...this.entries])) } catch { /* Keep the memory fallback. */ }
  }
}

export function resourceHistoryEntry(history: Pick<History, 'state' | 'replaceState'>, locationKey: string, createKey: () => string): string {
  const state = history.state && typeof history.state === 'object' ? history.state as Record<string, unknown> : {}
  if (typeof state.pivotflowListEntry === 'string' && /^[\w-]{1,128}$/.test(state.pivotflowListEntry)) return state.pivotflowListEntry
  const key = createKey()
  try { history.replaceState({ ...state, pivotflowListEntry: key }, '') } catch { return locationKey }
  return key
}
