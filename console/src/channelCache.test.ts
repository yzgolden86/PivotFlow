import test from 'node:test'
import assert from 'node:assert/strict'
import { getChannels, invalidateChannels, peekChannels } from './api.ts'
const filters = { search: '', status: 'all', source: 'all', sort: 'priority', limit: 50, offset: 0 }
async function withTransport(run: (pending: Array<(value: Response) => void>) => Promise<void>) {
  const originalFetch = globalThis.fetch
  const originalStorage = Object.getOwnPropertyDescriptor(globalThis, 'localStorage')
  const pending: Array<(value: Response) => void> = []
  Object.defineProperty(globalThis, 'localStorage', { configurable: true, value: { getItem: (key: string) => key === 'pivotflow_token' ? 'synthetic-only' : null } })
  globalThis.fetch = () => new Promise<Response>((resolve) => pending.push(resolve))
  invalidateChannels()
  try { await run(pending) }
  finally {
    for (const resolve of pending) resolve(reply(9))
    await new Promise<void>((resolve) => setImmediate(resolve))
    invalidateChannels(); globalThis.fetch = originalFetch
    if (originalStorage) Object.defineProperty(globalThis, 'localStorage', originalStorage)
    else Reflect.deleteProperty(globalThis, 'localStorage')
  }
}
function reply(id: number) { return new Response(JSON.stringify({ success: true, data: [{ id, models: [] }], count: 1 }), { status: 200 }) }
test('forced reads replace unresolved requests rather than inheriting a hang', async () => {
  await withTransport(async (pending) => {
    const old = getChannels(filters)
    const fresh = getChannels(filters, undefined, { force: true })
    assert.equal(pending.length, 2)
    pending[1](reply(2)); assert.equal((await fresh).data[0].id, 2)
    pending[0](reply(1)); await old
  })
})
test('a replaced request arriving last cannot roll the cache back', async () => {
  await withTransport(async (pending) => {
    const old = getChannels(filters)
    const fresh = getChannels(filters, undefined, { force: true })
    assert.equal(pending.length, 2)
    pending[1](reply(2)); await fresh
    pending[0](reply(1)); await old
    assert.equal(peekChannels(filters)?.data[0].id, 2)
  })
})
