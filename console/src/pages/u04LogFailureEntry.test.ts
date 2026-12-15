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
  const mobile = presentation.slice(presentation.indexOf('@media (max-width: 620px)'))
  assert.match(mobile, /\.request-filter-bar > select\[data-primary-filter="true"\]/)
  assert.match(mobile, /\.request-filter-bar \[data-advanced-filter="true"\]/)
  assert.match(view, /aria-label="最终结果" data-primary-filter="true"/)
  assert.match(view, /aria-label="上游尝试状态" data-primary-filter="true"/)
  assert.match(mobile, /\.request-filter-bar \.request-search/)
  assert.match(mobile, /\.request-filter-bar \.request-filter-count/)
  assert.match(logs, /filter-bar filter-bar--wide/)
})
