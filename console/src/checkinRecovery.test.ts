import assert from 'node:assert/strict'
import { test } from 'node:test'
import { canForgetUnknownTask, checkinDayForTimezone, checkinRecoveryFeedback, isIdentifiedUnknownCheckin, isRecoverableUnknownCheckin } from './checkinRecovery.ts'
import type { CheckinAttempt } from './types.ts'

const unknown = {
  id: 41,
  run_id: 17,
  site_account_id: 9,
  provider_id: 'new-api-family',
  local_day: '2026-12-10',
  trigger_scope: 'daily',
  status: 'unknown',
  attempt_no: 2,
} satisfies CheckinAttempt

test('only an identified unresolved check-in offers the explicit recovery path', () => {
  assert.equal(isIdentifiedUnknownCheckin(unknown), true)
  assert.equal(isRecoverableUnknownCheckin(unknown, unknown.local_day), true)
  assert.equal(isRecoverableUnknownCheckin({ ...unknown, local_day: '2026-12-09' }, unknown.local_day), false)
  assert.equal(isIdentifiedUnknownCheckin({ ...unknown, id: 0 }), false)
  assert.equal(isIdentifiedUnknownCheckin({ ...unknown, attempt_no: 0 }), false)
  assert.equal(isIdentifiedUnknownCheckin({ ...unknown, status: 'in_flight' }), false)
  assert.equal(isIdentifiedUnknownCheckin({ ...unknown, status: 'success' }), false)
})

test('check-in day follows the account timezone and UTC+08 fallback', () => {
  const instant = new Date('2026-12-09T16:30:00Z')
  assert.equal(checkinDayForTimezone('Asia/Shanghai', instant), '2026-12-10')
  assert.equal(checkinDayForTimezone('America/Los_Angeles', instant), '2026-12-09')
  assert.equal(checkinDayForTimezone('Not/A_Timezone', instant), '2026-12-10')
})

test('recovery feedback distinguishes evidence from an unresolved read', () => {
  assert.deepEqual(checkinRecoveryFeedback({ status: 'already_checked', source: 'upstream_status' }), {
    tone: 'success',
    message: '上游已确认今日签到，原记录已安全结算',
  })
  assert.deepEqual(checkinRecoveryFeedback({ status: 'unknown' }), {
    tone: 'warning',
    message: '上游尚未确认签到；原记录保持待确认，系统不会重复签到',
  })
})

test('unknown check-ins cannot be released through the generic task forget action', () => {
  assert.equal(canForgetUnknownTask('checkin'), false)
  assert.equal(canForgetUnknownTask('refresh'), true)
})
