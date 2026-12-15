import assert from 'node:assert/strict'
import test from 'node:test'
import {
  parseRequestTraceExport,
  requestTraceExportFilename,
  requestTraceExportNotice,
  serializeRequestTraceExport,
} from './requestTraceExport.ts'
import type { RequestTraceExport, RequestTraceExportRow } from '../types.ts'

const row: RequestTraceExportRow = {
  request_id: 'pf_req_0123456789abcdef0123456789abcdef',
  started_at: 1_700_000_000_000,
  model: 'model-a',
  actual_model: 'model-a-2026',
  channel_id: 7,
  channel_name: 'primary',
  client_protocol: 'openai',
  transport: 'http',
  is_streaming: true,
  final_status: 200,
  outcome: 'success',
  duration: 1.25,
  wait_duration: 0.1,
  attempt_count: 2,
  upstream_attempt_count: 2,
  upstream_success_count: 1,
  timeline_truncated: false,
  cache_status: '',
  cache_reason: '',
}

const document: RequestTraceExport = {
  version: 1,
  generated_at: '2026-12-13T04:05:06.000Z',
  range: 'this_week',
  range_started_at: 1_700_000_000_000,
  range_ended_at: 1_700_000_100_000,
  filters: {
    range: 'this_week',
    outcome: 'success',
    upstream_failures_only: true,
    model: 'model-a',
    client_protocol: 'openai',
    search_applied: true,
  },
  exported: 1,
  total: 1,
  complete: true,
  truncated: false,
  rows: [row],
}

test('export parser accepts the fixed redacted schema and reports completeness', () => {
  const parsed = parseRequestTraceExport(document)
  assert.equal(parsed.rows[0].actual_model, 'model-a-2026')
  assert.equal('internal_note' in parseRequestTraceExport({
    ...document,
    rows: [{ ...row, internal_note: 'must not pass through' }],
  }).rows[0], false)
  assert.match(requestTraceExportFilename(parsed), /^pivotflow-request-traces-20261213T040506Z\.json$/)
  assert.match(requestTraceExportNotice(parsed), /1\/1.*完整结果/)
})

test('completion identifies the captured export scope instead of claiming the current filter', () => {
  const notice = requestTraceExportNotice(document)
  assert.doesNotMatch(notice, /当前筛选/)
  for (const captured of ['this_week', 'success', 'model-a', 'openai']) assert.ok(notice.includes(captured), captured)
  assert.match(notice, /上游失败/)
  assert.match(notice, /搜索/)
})

test('truncated, empty and contradictory exports are explained honestly', () => {
  const truncated = parseRequestTraceExport({ ...document, total: 5, truncated: true, complete: false })
  assert.match(requestTraceExportNotice(truncated), /1\/5.*截断.*不是完整结果/)
  assert.match(requestTraceExportNotice(parseRequestTraceExport({ ...document, exported: 0, total: 0, complete: true, rows: [] })), /0\/0/)
  assert.throws(() => parseRequestTraceExport({ ...document, truncated: true, complete: true }), /矛盾/)
  assert.throws(() => parseRequestTraceExport({ ...document, exported: 2, total: 2, rows: [row] }), /行数/)
})

test('download serialization is compact JSON without changing the document', () => {
  const serialized = serializeRequestTraceExport(document)
  assert.doesNotMatch(serialized, /\n/u)
  assert.ok(serialized.length < JSON.stringify(document, null, 2).length)
  assert.deepEqual(JSON.parse(serialized), document)
})

test('export parser rejects forbidden ownership and transport-detail fields', () => {
  for (const forbidden of [
    { auth_token_id: 42 },
    { endpoint: 'https://private.example' },
    { key_index: 1 },
    { url_index: 1 },
    { attempts: [] },
    { headers: {} },
  ]) {
    assert.throws(() => parseRequestTraceExport({ ...document, rows: [{ ...row, ...forbidden }] }), /禁止字段/)
  }
  assert.throws(() => parseRequestTraceExport({
    ...document,
    filters: { ...document.filters, auth_token_id: 42 },
  }), /未知字段/)
})
