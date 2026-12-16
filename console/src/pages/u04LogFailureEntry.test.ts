import assert from 'node:assert/strict'
import { test } from 'node:test'
import { readFileSync } from 'node:fs'

const view = readFileSync(new URL('RequestHistoryView.tsx', import.meta.url), 'utf8')
const presentation = readFileSync(new URL('../requestHistoryPresentation.css', import.meta.url), 'utf8')
const logs = readFileSync(new URL('LogsPage.tsx', import.meta.url), 'utf8')

test('U04 keeps outcome and recovered-failure entry in the first request toolbar row', () => {
  const toolbar = view.slice(view.indexOf('<div className="filter-bar filter-bar--wide request-filter-bar">'), view.indexOf('{tokenSnapshot.error'))
  const outcome = toolbar.indexOf('aria-label="最终结果"')
  const recovered = toolbar.indexOf('>包含失败尝试</option>')
  assert.ok(outcome >= 0, 'final outcome selector must stay in the toolbar')
  assert.ok(recovered > outcome, 'recovered-failure preset must sit next to the outcome selector')
  assert.match(toolbar, /aria-label="搜索完整请求"/)
})

test('U04 marks recovered-failure rows without calling them final failures', () => {
  assert.match(view, /request-ledger-row--retry-error/)
  assert.match(view, /requestAttemptSummary\(request\)/)
  assert.match(view, /RequestAttemptSequence summary=\{process\}/)
})

test('U04 mobile toolbar keeps primary controls above advanced filters', () => {
  const primaryRow = view.slice(
    view.indexOf('request-filter-row request-filter-row--primary'),
    view.indexOf('request-filter-row request-filter-row--exact'),
  )
  assert.match(primaryRow, /aria-label="完整请求时间范围" data-primary-filter="true"/)
  assert.match(view, /aria-label="最终结果" data-primary-filter="true"/)
  assert.match(view, /aria-label="上游尝试状态" data-primary-filter="true"/)
  assert.ok(primaryRow.indexOf('data-primary-filter="true"') < primaryRow.indexOf('data-advanced-filter="true"'))
  assert.match(primaryRow, /aria-label="搜索完整请求"/)
  assert.match(primaryRow, /request-filter-count/)
  assert.match(presentation, /\.request-filter-row\s*\{[^}]*flex-wrap:\s*wrap/)
  assert.match(logs, /filter-bar filter-bar--wide/)
})

test('U11 exact-model controls and actions share a dedicated second toolbar row', () => {
  const exactRow = view.slice(
    view.indexOf('request-filter-row request-filter-row--exact'),
    view.indexOf('{exportNotice'),
  )
  assert.match(exactRow, /aria-label="精确请求模型"/)
  assert.match(exactRow, /request-filter-actions/)
  assert.match(exactRow, /aria-label="刷新完整请求"/)
  assert.match(presentation, /\.request-filter-row--exact\s*\{[^}]*border-top:/)
  assert.match(presentation, /\.request-filter-row--exact \.request-model-controls\s*\{[^}]*min-width:\s*0/)
  assert.match(presentation, /\.request-filter-row--exact \.request-model-filter\s*\{[^}]*max-width:\s*none/)
  assert.match(presentation, /\.request-filter-actions\s*\{[^}]*margin-left:\s*auto/)
})
