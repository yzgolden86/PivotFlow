import assert from 'node:assert/strict'
import test from 'node:test'
import { balanceDiagnosticSummary } from './balanceDiagnostics.ts'

test('diagnostic summary explains plan, coverage and failure reasons without raw identities', () => {
  const summary = balanceDiagnosticSummary({
    version: 'r09-balance-diagnostics-1',
    generated_at: 1796928000000,
    business_day: '2026-12-10',
    schedule: { enabled: true, time: '00:05', timezone: 'Asia/Shanghai', interval_minutes: 60 },
    history_status: 'ready',
    field_semantics: {},
    history: [{
      day: '2026-12-10', currency: 'USD', balance: 105, daily_delta: 5,
      accounts: 3, known_accounts: 2, compared_accounts: 2, stale_accounts: 0,
      successful_observations: 3, failed_observations: 1, unknown_observations: 0,
      account_set_hash: 'abc', observed_set_hash: 'def',
      error_codes: [{ code: 'timeout', count: 1 }],
      first_collected_at: 1796880000000, latest_collected_at: 1796928000000,
      comparison_status: 'partial', change_basis: 'first_sample',
    }],
  })
  assert.match(summary.schedule, /每小时/)
  assert.match(summary.status, /可解释/)
  assert.match(summary.coverage, /2\/3/)
  assert.match(summary.failures, /timeout/)
  assert.doesNotMatch(JSON.stringify(summary), /site_account_id|base_url|credential/)
})

test('diagnostic summary does not turn a failed read into zero or empty history', () => {
  const summary = balanceDiagnosticSummary({
    version: 'r09-balance-diagnostics-1',
    generated_at: 1796928000000,
    business_day: '2026-12-10',
    schedule: { enabled: true, time: '00:05', timezone: 'Asia/Shanghai', interval_minutes: 60 },
    history_status: 'unavailable',
    field_semantics: {},
    history: [],
  })
  assert.match(summary.status, /无法读取/)
  assert.doesNotMatch(summary.status, /^零|没有变化/)
})
