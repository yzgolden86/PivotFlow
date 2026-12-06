import { test } from 'node:test'
import assert from 'node:assert/strict'
import { verifyAdminSession } from './sessionBootstrap.ts'

for (const phase of ['headers', 'body']) {
  test(`session verification deadline covers pending ${phase} without clearing credentials`, async () => {
    let observedSignal: AbortSignal | null | undefined
    const transport: typeof fetch = async (_url, options) => {
      observedSignal = options?.signal
      if (phase === 'headers') return new Promise<Response>(() => {})
      return { status: 200, ok: true, json: () => new Promise(() => {}) } as Response
    }
    const result = await verifyAdminSession('synthetic-session', transport, 10)
    assert.equal(result.kind, 'retry')
    assert.equal(observedSignal?.aborted, true)
  })
}

test('unrecognized role is retryable rather than interpreted as proof of invalid auth', async () => {
  const result = await verifyAdminSession('synthetic-session', async () => Response.json({ success: true, data: { role: 'unexpected' } }))
  assert.equal(result.kind, 'retry')
})
