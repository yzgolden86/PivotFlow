import assert from 'node:assert/strict'
import test from 'node:test'
import { refreshedBalanceHistory } from './balanceHistorySnapshot.ts'

const earlier = { day: '2026-11-27', currency: 'USD', balance: 100, accounts: 1, updated_at: 1, daily_delta: 5, comparison_status: 'complete' as const }
const current = { ...earlier, day: '2026-11-28', updated_at: 2, daily_delta: 3 }

test('a partial or failed store read retains the previously confirmed calendar and amounts', () => {
  const previous = { balance_history: [earlier, current], balance_as_of_day: '2026-11-28' }
  for (const balance_history_status of ['partial_history', 'unavailable'] as const) {
    const refreshed = refreshedBalanceHistory(previous, { balance_history: [], balance_as_of_day: '2026-11-29', balance_history_status })
    assert.deepEqual(refreshed.balance_history, [earlier, current])
    assert.equal(refreshed.balance_as_of_day, '2026-11-28')
    assert.equal(refreshed.balance_history_status, balance_history_status)
  }
  const recovered = refreshedBalanceHistory(previous, { balance_history: [current], balance_as_of_day: '2026-11-29', balance_history_status: 'ready' })
  assert.deepEqual(recovered.balance_history, [current])
  assert.equal(recovered.balance_as_of_day, '2026-11-29')
})

test('recovery can initialize a missing snapshot with partial history without inventing earlier data', () => {
  const next = { balance_history: [current], balance_as_of_day: '2026-11-28', balance_history_status: 'partial_history' as const }
  const recovered = refreshedBalanceHistory(undefined, next)
  assert.deepEqual(recovered.balance_history, [current])
  assert.equal(recovered.balance_history_status, 'partial_history')
})

test('a failed empty first read does not block later partial recovery', () => {
  const unavailable = refreshedBalanceHistory(undefined, { balance_history: [], balance_as_of_day: '2026-11-27', balance_history_status: 'unavailable' })
  const recovered = refreshedBalanceHistory(unavailable, { balance_history: [current], balance_as_of_day: '2026-11-28', balance_history_status: 'partial_history' })
  assert.deepEqual(recovered.balance_history, [current])
  assert.equal(recovered.balance_as_of_day, '2026-11-28')
})
