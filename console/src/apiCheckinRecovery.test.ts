import assert from 'node:assert/strict'
import { test } from 'node:test'
import { recoverCheckinAttempt } from './api.ts'

test('check-in recovery sends the exact attempt generation without starting a task', async () => {
  const originalFetch = globalThis.fetch
  const storage = Object.getOwnPropertyDescriptor(globalThis, 'localStorage')
  Object.defineProperty(globalThis, 'localStorage', {
    configurable: true,
    value: { getItem: (key: string) => key === 'pivotflow_token' ? 'synthetic-recovery-session' : null },
  })
  let requested = ''
  let init: RequestInit | undefined
  globalThis.fetch = async (input, options) => {
    requested = String(input)
    init = options
    return Response.json({ success: true, data: { status: 'already_checked', source: 'operator' } })
  }
  try {
    const result = await recoverCheckinAttempt(9, {
      attempt_id: 41,
      attempt_no: 2,
      action: 'confirm_checked',
      confirmed: true,
    })
    assert.equal(requested, '/admin/site-accounts/9/checkin-recovery')
    assert.equal(init?.method, 'POST')
    assert.deepEqual(JSON.parse(String(init?.body)), {
      attempt_id: 41,
      attempt_no: 2,
      action: 'confirm_checked',
      confirmed: true,
    })
    assert.equal(result.status, 'already_checked')
  } finally {
    globalThis.fetch = originalFetch
    if (storage) Object.defineProperty(globalThis, 'localStorage', storage)
    else Reflect.deleteProperty(globalThis, 'localStorage')
  }
})
