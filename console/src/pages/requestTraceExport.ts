import type {
  RequestOutcome,
  RequestTraceExport,
  RequestTraceExportFilters,
  RequestTraceExportRow,
} from '../types.ts'

const MAX_EXPORT_ROWS = 2000
const FORBIDDEN_ROW_FIELDS = new Set([
  'auth_token_id',
  'endpoint',
  'key_index',
  'url_index',
  'attempts',
  'attempt_summaries',
  'request_body',
  'response_body',
  'headers',
])

function record(value: unknown): value is Record<string, unknown> {
  return Boolean(value) && typeof value === 'object' && !Array.isArray(value)
}

function finiteNonNegative(value: unknown): value is number {
  return typeof value === 'number' && Number.isFinite(value) && value >= 0
}

function safeInteger(value: unknown): value is number {
  return typeof value === 'number' && Number.isSafeInteger(value) && value >= 0
}

function text(value: unknown): value is string {
  return typeof value === 'string'
}

function outcome(value: unknown): value is RequestOutcome {
  return value === 'success' || value === 'error' || value === 'canceled'
}

function stringField(record: Record<string, unknown>, key: string): string {
  const value = record[key]
  if (!text(value)) throw new Error(`导出字段 ${key} 无效`)
  return value
}

function integerField(record: Record<string, unknown>, key: string): number {
  const value = record[key]
  if (!safeInteger(value)) throw new Error(`导出字段 ${key} 无效`)
  return value
}

function numberField(record: Record<string, unknown>, key: string): number {
  const value = record[key]
  if (!finiteNonNegative(value)) throw new Error(`导出字段 ${key} 无效`)
  return value
}

function booleanField(record: Record<string, unknown>, key: string): boolean {
  const value = record[key]
  if (typeof value !== 'boolean') throw new Error(`导出字段 ${key} 无效`)
  return value
}

function parseFilters(value: unknown): RequestTraceExportFilters {
  if (!record(value)) throw new Error('导出筛选信息不完整')
  const allowed = new Set(['range', 'outcome', 'upstream_failures_only', 'model', 'client_protocol', 'search_applied'])
  if (Object.keys(value).some((key) => !allowed.has(key))) throw new Error('导出筛选包含未知字段')
  if (!text(value.range) || !text(value.model) || !text(value.client_protocol) || typeof value.upstream_failures_only !== 'boolean' || typeof value.search_applied !== 'boolean') {
    throw new Error('导出筛选字段类型无效')
  }
  const filterOutcome = value.outcome
  if (filterOutcome !== '' && !outcome(filterOutcome)) throw new Error('导出筛选结果无效')
  return {
    range: value.range as string,
    outcome: filterOutcome as RequestOutcome | '',
    upstream_failures_only: value.upstream_failures_only as boolean,
    model: value.model as string,
    client_protocol: value.client_protocol as string,
    search_applied: value.search_applied as boolean,
  }
}

function parseRow(value: unknown): RequestTraceExportRow {
  if (!record(value)) throw new Error('导出请求行不完整')
  if (Object.keys(value).some((key) => FORBIDDEN_ROW_FIELDS.has(key))) throw new Error('导出请求行包含禁止字段')
  const requestID = stringField(value, 'request_id')
  if (!/^pf_req_[0-9a-f]{32}$/u.test(requestID)) throw new Error('导出请求 ID 无效')
  if (!outcome(value.outcome)) throw new Error('导出请求状态无效')
  return {
    request_id: requestID,
    started_at: integerField(value, 'started_at'),
    model: stringField(value, 'model'),
    actual_model: stringField(value, 'actual_model'),
    channel_id: integerField(value, 'channel_id'),
    channel_name: stringField(value, 'channel_name'),
    client_protocol: stringField(value, 'client_protocol'),
    transport: stringField(value, 'transport'),
    is_streaming: booleanField(value, 'is_streaming'),
    final_status: integerField(value, 'final_status'),
    outcome: value.outcome,
    duration: numberField(value, 'duration'),
    wait_duration: numberField(value, 'wait_duration'),
    attempt_count: integerField(value, 'attempt_count'),
    upstream_attempt_count: integerField(value, 'upstream_attempt_count'),
    upstream_success_count: integerField(value, 'upstream_success_count'),
    timeline_truncated: booleanField(value, 'timeline_truncated'),
    cache_status: stringField(value, 'cache_status'),
    cache_reason: stringField(value, 'cache_reason'),
  }
}

export function parseRequestTraceExport(value: unknown): RequestTraceExport {
  if (!record(value)) throw new Error('导出响应不完整')
  if (value.version !== 1) throw new Error('导出响应版本不受支持')
  if (!text(value.generated_at) || !Number.isFinite(Date.parse(value.generated_at))) throw new Error('导出生成时间无效')
  if (!text(value.range) || !safeInteger(value.range_started_at) || !safeInteger(value.range_ended_at)) throw new Error('导出时间范围无效')
  const filters = parseFilters(value.filters)
  if (!safeInteger(value.exported) || !safeInteger(value.total) || value.exported > MAX_EXPORT_ROWS || value.exported > value.total) throw new Error('导出计数无效')
  if (typeof value.complete !== 'boolean' || typeof value.truncated !== 'boolean') throw new Error('导出完整性标记无效')
  if (value.complete === value.truncated) throw new Error('导出完整性标记矛盾')
  if (value.complete && value.exported !== value.total) throw new Error('完整导出计数不一致')
  if (!Array.isArray(value.rows) || value.rows.length !== value.exported) throw new Error('导出行数与声明不一致')
  return {
    version: 1,
    generated_at: value.generated_at,
    range: value.range,
    range_started_at: value.range_started_at,
    range_ended_at: value.range_ended_at,
    filters,
    exported: value.exported,
    total: value.total,
    complete: value.complete,
    truncated: value.truncated,
    rows: value.rows.map(parseRow),
  }
}

export function serializeRequestTraceExport(document: RequestTraceExport): string {
  return JSON.stringify(document)
}

export function requestTraceExportFilename(document: RequestTraceExport): string {
  const parsed = new Date(document.generated_at)
  return `pivotflow-request-traces-${parsed.toISOString().replace(/[-:]/g, '').replace(/\.\d{3}Z$/u, 'Z')}.json`
}

export function requestTraceExportNotice(document: RequestTraceExport): string {
  const filters = document.filters
  const scope = `导出开始时范围：${filters.range} · ${filters.outcome || '全部结果'} · ${filters.model || '全部模型'} · ${filters.client_protocol || '全部协议'}${filters.upstream_failures_only ? ' · 仅上游失败' : ''}${filters.search_applied ? ' · 已应用搜索' : ''}。`
  if (document.total === 0) return `已下载空范围导出：0/0 条，该范围没有请求记录。${scope}`
  if (!document.complete || document.truncated) {
    return `已导出 ${document.exported}/${document.total} 条；达到单次上限，下载文件已截断，不是完整结果。${scope}`
  }
  return `已导出 ${document.exported}/${document.total} 条；导出开始时的筛选范围为完整结果。${scope}`
}
