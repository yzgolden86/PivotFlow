import type {
  RuntimeComponentId, RuntimeHealthComponent, RuntimeHealthReason, RuntimeHealthState,
  RuntimeMetrics, RuntimeOperationStats,
} from '../types.ts'

export type RuntimeComponentGroup = 'primary' | 'routine' | 'maintenance' | 'optional'
export type RuntimeAttentionSeverity = 'critical' | 'warning' | 'unknown'
export type RuntimeAttentionKind =
  | 'stale_snapshot' | 'component_fault' | 'component_warning' | 'component_unknown'
  | 'unpersisted' | 'invalid_cost' | 'write_loss'
  | 'replication_loss' | 'replica_difference' | 'recovery_failure'

export interface RuntimeAttentionItem {
  id: string
  componentId?: RuntimeComponentId
  severity: RuntimeAttentionSeverity
  kinds: RuntimeAttentionKind[]
  reason?: RuntimeHealthReason
}

export interface RuntimeComponentGroups {
  primary: RuntimeComponentId[]
  routine: RuntimeComponentId[]
  maintenance: RuntimeComponentId[]
  optional: RuntimeComponentId[]
}

export interface RuntimeHealthDistribution {
  total: number
  segments: Array<{ state: RuntimeHealthState; count: number; percent: number }>
}

export type RuntimeCapacityTone = 'normal' | 'warning' | 'critical' | 'unbounded'

export interface RuntimeCapacityMeter {
  id: string
  label: string
  value: number
  capacity: number
  unit: 'count' | 'bytes'
  tone: RuntimeCapacityTone
}

export interface RuntimeOperationBar {
  id: string
  label: string
  observed: boolean
  total: number
  succeeded: number
  failed: number
  cancelled: number
  active: number
}

const primaryComponents = new Set<RuntimeComponentId>(['billing', 'request_history'])
const maintenanceComponents = new Set<RuntimeComponentId>(['log_cleanup', 'debug_cleanup', 'startup_recovery', 'hybrid_replication'])
const severityOrder: Record<RuntimeAttentionSeverity, number> = { critical: 0, warning: 1, unknown: 2 }
const distributionOrder: RuntimeHealthState[] = ['healthy', 'working', 'idle', 'warning', 'error', 'blocked', 'unknown', 'disabled']

export function runtimeOverviewState(items: RuntimeAttentionItem[], state: RuntimeHealthState): RuntimeHealthState {
  if (items.some((item) => item.kinds.includes('stale_snapshot'))) return 'unknown'
  if (state === 'blocked') return 'blocked'
  if (items.some((item) => item.severity === 'critical')) return 'error'
  if (items.some((item) => item.severity === 'warning')) return 'warning'
  if (items.some((item) => item.severity === 'unknown')) return 'unknown'
  return state
}

export function runtimeComponentGroup(state: RuntimeHealthState, id: RuntimeComponentId): RuntimeComponentGroup {
  if (primaryComponents.has(id)) return 'primary'
  if (state === 'disabled') return 'optional'
  if (maintenanceComponents.has(id)) return 'maintenance'
  return 'routine'
}

export function groupRuntimeComponents(snapshot: RuntimeMetrics): RuntimeComponentGroups {
  const groups: RuntimeComponentGroups = { primary: [], routine: [], maintenance: [], optional: [] }
  for (const component of snapshot.health.components) {
    groups[runtimeComponentGroup(component.state, component.id)].push(component.id)
  }
  return groups
}

export function runtimeHealthDistribution(components: RuntimeHealthComponent[]): RuntimeHealthDistribution {
  const counts = new Map<RuntimeHealthState, number>()
  for (const component of components) {
    counts.set(component.state, (counts.get(component.state) ?? 0) + 1)
  }
  const total = components.length
  return {
    total,
    segments: distributionOrder.flatMap((state) => {
      const count = counts.get(state) ?? 0
      return count > 0 ? [{ state, count, percent: total > 0 ? count / total * 100 : 0 }] : []
    }),
  }
}

function runtimeCapacityTone(value: number, capacity: number): RuntimeCapacityTone {
  if (capacity <= 0) return 'unbounded'
  if (value > capacity) return 'critical'
  return value / capacity >= 0.8 ? 'warning' : 'normal'
}

export function runtimeCapacityMeters(snapshot: RuntimeMetrics): RuntimeCapacityMeter[] {
  const meters: RuntimeCapacityMeter[] = []
  const addMeter = (id: string, label: string, value: number, capacity: number, unit: RuntimeCapacityMeter['unit'] = 'count') => {
    meters.push({ id, label, value, capacity, unit, tone: runtimeCapacityTone(value, capacity) })
  }
  const addQueue = (id: string, label: string, stats: RuntimeMetrics['logs']) => {
    if (!stats.enabled) return
    addMeter(id, label, stats.queued + stats.buffered, stats.capacity)
  }

  addQueue('request_history', '请求历史写入', snapshot.request_traces)
  addQueue('logs', '上游日志写入', snapshot.logs)
  addQueue('token_stats', '失败请求统计', snapshot.token_failure_stats)

  const traceReplication = snapshot.request_traces.replication
  if (traceReplication?.enabled && traceReplication.capacity > 0) {
    addMeter('trace_replication', '请求历史同步', traceReplication.queued, traceReplication.capacity)
  }
  if (snapshot.storage.log_replication.enabled && snapshot.storage.log_replication.capacity > 0) {
    addMeter('log_replication', '日志同步', snapshot.storage.log_replication.queued, snapshot.storage.log_replication.capacity)
  }

  const websocket = snapshot.health.components.find((component) => component.id === 'websocket')
  if (websocket?.state !== 'disabled') {
    const stats = snapshot.responses_websocket
    addMeter('websocket_connections', '下游连接', stats.downstream_connections, stats.max_downstream_connections)
    addMeter('websocket_sessions', '执行会话', stats.sessions, stats.max_sessions)
    addMeter('websocket_transcript', 'Transcript 字节', stats.transcript_bytes, stats.max_transcript_bytes, 'bytes')
  }
  return meters
}

export function runtimeOperationBars(snapshot: RuntimeMetrics): RuntimeOperationBar[] {
  const sources: Array<{ id: string; label: string; stats: RuntimeOperationStats }> = []
  if (snapshot.billing.enabled) sources.push({ id: 'billing_settlement', label: '主库结算', stats: snapshot.billing.settlement })
  if (snapshot.request_traces.enabled) sources.push({ id: 'request_history', label: '请求历史写入', stats: snapshot.request_traces.operation })
  if (snapshot.logs.enabled) sources.push({ id: 'logs', label: '上游日志写入', stats: snapshot.logs.operation })
  if (snapshot.token_failure_stats.enabled) sources.push({ id: 'token_stats', label: '失败请求统计', stats: snapshot.token_failure_stats.operation })
  return sources.map(({ id, label, stats }) => {
    const resolved = stats.succeeded + stats.failed + stats.cancelled
    const total = Math.max(stats.attempts, resolved, stats.active)
    return {
      id, label, observed: total > 0, total,
      succeeded: stats.succeeded, failed: stats.failed, cancelled: stats.cancelled, active: stats.active,
    }
  })
}

function severityForState(state: RuntimeHealthState): RuntimeAttentionSeverity | null {
  if (state === 'blocked' || state === 'error') return 'critical'
  if (state === 'warning') return 'warning'
  if (state === 'unknown') return 'unknown'
  return null
}

function kindForState(state: RuntimeHealthState): RuntimeAttentionKind | null {
  if (state === 'blocked' || state === 'error') return 'component_fault'
  if (state === 'warning') return 'component_warning'
  if (state === 'unknown') return 'component_unknown'
  return null
}

function higherSeverity(current: RuntimeAttentionSeverity, next: RuntimeAttentionSeverity): RuntimeAttentionSeverity {
  return severityOrder[next] < severityOrder[current] ? next : current
}

export function runtimeAttentionItems(snapshot: RuntimeMetrics, freshness: 'current' | 'paused' | 'stale' | 'unavailable'): RuntimeAttentionItem[] {
  const items = new Map<string, RuntimeAttentionItem>()
  const add = (
    componentId: RuntimeComponentId | undefined,
    severity: RuntimeAttentionSeverity,
    kind: RuntimeAttentionKind,
    reason?: RuntimeHealthReason,
  ) => {
    const id = componentId ? `component:${componentId}` : 'snapshot:stale'
    const current = items.get(id)
    if (current) {
      current.severity = higherSeverity(current.severity, severity)
      if (!current.kinds.includes(kind)) current.kinds.push(kind)
      if (!current.reason && reason) current.reason = reason
      return
    }
    items.set(id, { id, componentId, severity, kinds: [kind], reason })
  }

  if (freshness === 'stale' || freshness === 'unavailable') {
    add(undefined, 'unknown', 'stale_snapshot')
  } else {
    for (const component of snapshot.health.components) {
      const severity = severityForState(component.state)
      const kind = kindForState(component.state)
      if (severity && kind) add(component.id, severity, kind, component.reason)
    }
  }

  if (snapshot.billing.unpersisted > 0) add('billing', 'critical', 'unpersisted')
  if (snapshot.billing.invalid_cost_events > 0) add('billing', 'warning', 'invalid_cost')

  const queues: Array<[RuntimeComponentId, typeof snapshot.request_traces]> = [
    ['request_history', snapshot.request_traces],
    ['logs', snapshot.logs],
    ['token_stats', snapshot.token_failure_stats],
  ]
  for (const [id, stats] of queues) {
    if (stats.write_failed > 0 || stats.dropped > 0) add(id, 'warning', 'write_loss')
  }

  if (snapshot.storage.log_replication.failed > 0 || snapshot.storage.log_replication.dropped > 0) {
    add('log_replication', 'warning', 'replication_loss')
  }
  if (snapshot.request_traces.replication
    && (snapshot.request_traces.replication.failed > 0 || snapshot.request_traces.replication.dropped > 0)) {
    add('trace_replication', 'warning', 'replication_loss')
  }
  if (snapshot.storage.cache_may_be_stale) add('cache_sync', 'warning', 'replica_difference')

  if (snapshot.storage.startup_recovery) {
    const recovery = snapshot.storage.startup_recovery
    if (recovery.configurations.failed + recovery.logs.failed + recovery.request_traces.failed > 0) {
      add('startup_recovery', 'warning', 'recovery_failure')
    }
  }

  return [...items.values()]
}
