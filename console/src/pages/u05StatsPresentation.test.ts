import assert from 'node:assert/strict'
import { test } from 'node:test'
import { readFileSync } from 'node:fs'

const stats = readFileSync(new URL('StatsPage.tsx', import.meta.url), 'utf8')
const css = readFileSync(new URL('statsPresentation.css', import.meta.url), 'utf8')
const chart = readFileSync(new URL('balanceHistoryChart.ts', import.meta.url), 'utf8')
const notice = readFileSync(new URL('balanceHistoryNotice.test.ts', import.meta.url), 'utf8')

test('U05 balances use two aligned independent currency axes without conversion', () => {
  assert.match(stats, /balance-history-overlay-layout/)
  assert.match(stats, /'左轴' : '右轴'/)
  assert.match(stats, /data-side=\{index === 0 \? 'left' : 'right'\}/)
  assert.match(chart, /selectBalanceCurrencies/)
  assert.match(stats, /不换算、不相加|不换算，不相加/)
})

test('U05 seven and fourteen day switches use the same balance calendar semantics', () => {
  assert.match(stats, /\[7, 14\] as const/)
  assert.match(stats, /changeDays\(value\)/)
  assert.match(chart, /BalanceHistoryDays = 7 \| 14/)
  assert.match(stats, /balanceHistoryOverlay\(points, days, asOfDay\)/)
})

test('U05 missing and partial balance samples never become fake zero values', () => {
  assert.match(stats, /displayDelta = \(value: number \| null, currency: string\) => value == null \? '—'/)
  assert.match(chart, /Never substitute the scheduled slot/)
  assert.match(notice, /partial_history|缺失|部分/)
})

test('U05 pie and list distributions share one bounded dataset and inline help', () => {
  assert.match(stats, /view === 'pie' \? <DistributionPie total=\{total\} items=\{items\} mode=\{mode\} \/> : <DistributionList items=\{items\} mode=\{mode\} \/>/)
  assert.match(css, /stats-distribution-legend \{[^}]*max-height: 206px;[^}]*overflow-y: auto/)
  assert.match(css, /stats-distribution > article > header \.help-tip/)
})

test('U05 dashboard modules commit together after synchronized core reads', () => {
  assert.match(stats, /const coreLoading = statsRead\.loading \|\| dashboardRead\.loading \|\| trend\.loading/)
  assert.match(stats, /if \(coreLoading\) return/)
  assert.match(stats, /setDisplayed\(\(current\) => \{/)
  assert.match(stats, /stats-core-sync-status/)
  assert.match(css, /stats-core-content\.is-syncing::before/)
})
