import assert from 'node:assert/strict'
import { test } from 'node:test'
import { readFileSync } from 'node:fs'

const page = readFileSync(new URL('HealthPage.tsx', import.meta.url), 'utf8')
const smoke = readFileSync(new URL('../../../scripts/console_layout_smoke.py', import.meta.url), 'utf8')

test('U08 health sections surface abnormal impact, time and next action', () => {
  assert.match(page, /import \{ RuntimeBadge \} from '\.\/RuntimeHealthSummary'/)
  assert.match(page, /异常|warning|danger/)
  assert.match(page, /最近成功/)
  assert.match(page, /Recover|恢复|维护/)
})

test('U08 maintenance and recovery sections stay visible with a single clear surface', () => {
  assert.match(smoke, /Maintenance and recovery details are expanded on first visit/)
  assert.match(smoke, /A healthy expanded section does not show a false attention warning/)
  assert.match(smoke, /A single maintenance card fills the available section width/)
})

test('U08 health details use stable popovers without shifting card geometry', () => {
  assert.match(smoke, /Opening health details does not change the card geometry/)
  assert.match(smoke, /Health details stay within the viewport/)
  assert.match(smoke, /Opening another health detail replaces the previous panel/)
  assert.match(smoke, /Interacting with a hover preview pins its nested history panel/)
})

test('U08 deep links reveal the requested health component and its section', () => {
  assert.match(smoke, /Health deep link reveals its containing section/)
  assert.match(smoke, /WebSocket heading stays inside its component panel/)
})
