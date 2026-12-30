import assert from 'node:assert/strict'
import { readFileSync } from 'node:fs'
import { test } from 'node:test'
import {
  firstAttemptRate,
  formatQualityLatency,
  formatQualityRate,
  qualityCoverageLabel,
  qualityGroupLabel,
  qualityGroupScope,
  qualityUpstreamLogsHref,
} from './requestQuality.ts'

test('L04 quality rates stay unknown without decided samples', () => {
  assert.equal(firstAttemptRate({ first_attempt_successes: 0, first_attempt_failures: 0 } as never), null)
  assert.equal(formatQualityRate(null), '—')
  assert.equal(formatQualityRate(0.5), '50.0%')
  assert.equal(formatQualityLatency(null), '—')
  assert.equal(formatQualityLatency(0.25), '250ms')
  assert.equal(formatQualityLatency(2.345), '2.35s')
})

test('L04 quality coverage distinguishes legacy and no-sample ranges', () => {
  assert.equal(qualityCoverageLabel({ requests: 3, known_requests: 0, unknown_requests: 3 } as never), '质量样本不足 · 3 条旧记录未分类')
  assert.equal(qualityCoverageLabel({ requests: 3, known_requests: 2, unknown_requests: 1 } as never), '已知质量 2 / 3 · 1 条旧记录未分类')
  assert.equal(qualityCoverageLabel({ requests: 2, known_requests: 2, unknown_requests: 0 } as never), '已知质量 2 / 2')
})

test('L04 group labels and scope do not invent missing identities', () => {
  assert.equal(qualityGroupLabel({ model: '', client_protocol: '' } as never), '未记录模型 · 未记录协议')
  assert.deepEqual(qualityGroupScope({ model: '', client_protocol: 'openai' } as never), { clientProtocol: 'openai' })
  assert.deepEqual(qualityGroupScope({ model: 'gpt-5', client_protocol: 'openai' } as never), {
    model: 'gpt-5', clientProtocol: 'openai',
  })
})

test('L04 upstream log link preserves only the visible exact range', () => {
  assert.equal(
    qualityUpstreamLogsHref('today', 'model %', '7'),
    '#/logs?view=history&range=today&model=model+%25&auth_token_id=7',
  )
  assert.equal(qualityUpstreamLogsHref('this_week', '', ''), '#/logs?view=history&range=this_week')
})

test('L04 request history exposes independent quality loading, retry, coverage and scoped row actions', () => {
  const view = readFileSync(new URL('RequestHistoryView.tsx', import.meta.url), 'utf8')
  const api = readFileSync(new URL('../api.ts', import.meta.url), 'utf8')
  const css = readFileSync(new URL('../requestHistoryPresentation.css', import.meta.url), 'utf8')
  const panelStart = view.indexOf('function RequestQualityPanel')
  const panelEnd = view.indexOf('\nfunction QualityMetric', panelStart)
  const panel = view.slice(panelStart, panelEnd < 0 ? undefined : panelEnd)
  assert.match(api, /getRequestTraceQuality/)
  assert.match(view, /readQuality/)
  assert.match(view, /RequestQualityPanel/)
  assert.match(view, /质量样本不足/)
  assert.match(view, /旧记录/)
  assert.match(view, /上试|首试/)
  assert.match(view, /401/)
  assert.match(view, /429/)
  assert.match(view, /TTFB/)
  assert.match(view, /TTFT/)
  assert.match(view, /qualityGroupScope/)
  assert.match(view, /request-quality-toggle/)
  assert.match(view, /aria-expanded/)
  assert.doesNotMatch(panel, /aria-label="刷新请求质量"/)
  assert.match(view, /retryLabel="重试请求质量"/)
  assert.match(css, /request-quality-panel/)
  assert.match(css, /request-quality-groups/)
  assert.match(css, /request-quality-details\.is-expanded/)
  assert.match(css, /request-quality-summary/)
  assert.match(css, /@media \(max-width: 760px\)/)
})
