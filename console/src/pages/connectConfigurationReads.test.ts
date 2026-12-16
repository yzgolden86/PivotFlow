import test from 'node:test'
import assert from 'node:assert/strict'
import { getSiteInventory, getChannels, invalidateSiteInventory, invalidateChannels, peekSiteInventory, peekChannels } from '../api.ts'

type Pending = { signal?: AbortSignal; url: string; reply: (response: Response) => void }
const filters = { status: 'enabled', limit: 1000, offset: 0 }
const readConnectInventory = (signal: AbortSignal) => getSiteInventory(signal, { isolated: true })
const readConnectChannels = (signal: AbortSignal) => getChannels(filters, signal, { isolated: true })
const inventory = (id: number) => new Response(JSON.stringify({ success: true, data: { sites: [{ id }], accounts: [] } }))
const channels = (id: number) => new Response(JSON.stringify({ success: true, data: [{ id, models: null }], count: 1, enabled_count: 1 }))

async function transport(run: (pending: Pending[]) => Promise<void>) {
  const originalFetch = globalThis.fetch
  const originalStorage = Object.getOwnPropertyDescriptor(globalThis, 'localStorage')
  const pending: Pending[] = []
  Object.defineProperty(globalThis, 'localStorage', { configurable: true, value: { getItem: (key: string) => key === 'pivotflow_token' ? 'synthetic-owned-read-only' : null } })
  globalThis.fetch = (url, init) => new Promise<Response>((resolve, reject) => {
    const signal = init?.signal ?? undefined
    pending.push({ url: String(url), signal, reply: resolve })
    const abort = () => reject(new DOMException('Aborted', 'AbortError'))
    if (signal?.aborted) abort(); else signal?.addEventListener('abort', abort, { once: true })
  })
  invalidateSiteInventory(); invalidateChannels()
  try { await run(pending) }
  finally {
    for (const request of pending) request.reply(request.url.includes('/channels') ? channels(9) : inventory(9))
    await new Promise<void>((resolve) => setImmediate(resolve))
    invalidateSiteInventory(); invalidateChannels(); globalThis.fetch = originalFetch
    if (originalStorage) Object.defineProperty(globalThis, 'localStorage', originalStorage); else Reflect.deleteProperty(globalThis, 'localStorage')
  }
}

test('optional inventory gets a fresh owned snapshot without cancelling or replacing another owner', async () => {
  await transport(async (pending) => {
    const other = getSiteInventory(); void other.catch(() => undefined)
    const controller = new AbortController()
    const guide = readConnectInventory(controller.signal); void guide.catch(() => undefined)
    assert.equal(pending.length, 2)
    assert.equal(pending[0].signal?.aborted, false, 'opening guide cancelled another inventory owner')
    pending[1].reply(inventory(2)); assert.equal((await guide).sites[0].id, 2)
    assert.equal(peekSiteInventory(), undefined, 'owned snapshot must not publish into shared cache')
    pending[0].reply(inventory(1)); assert.equal((await other).sites[0].id, 1)
    assert.equal(peekSiteInventory()?.sites[0].id, 1)
  })
})

test('optional channel cancellation aborts its real transport while preserving another consumer', async () => {
  await transport(async (pending) => {
    const other = getChannels(filters); void other.catch(() => undefined)
    const controller = new AbortController()
    const guide = readConnectChannels(controller.signal)
    const rejected = assert.rejects(guide, { name: 'AbortError' })
    controller.abort(); await rejected
    assert.equal(pending[1].signal?.aborted, true, 'cancelled observation left channel transport running')
    assert.notEqual(pending[0].signal?.aborted, true)
    pending[0].reply(channels(1)); assert.equal((await other).data[0].id, 1)
    assert.equal(peekChannels(filters)?.data[0].id, 1)
  })
})

test('owned channel retry is fresh and its late cancelled response cannot replace a shared cache', async () => {
  await transport(async (pending) => {
    const shared = getChannels(filters); pending[0].reply(channels(1)); await shared
    const oldController = new AbortController()
    const old = readConnectChannels(oldController.signal)
    const rejected = assert.rejects(old, { name: 'AbortError' })
    oldController.abort(); await rejected
    const fresh = readConnectChannels(new AbortController().signal)
    assert.equal(pending.length, 3)
    pending[2].reply(channels(3)); const result = await fresh
    assert.deepEqual(result.data[0].models, [])
    assert.equal(result.count, 1)
    assert.equal(result.enabled_count, 1)
    pending[1].reply(channels(2))
    await new Promise<void>((resolve) => setImmediate(resolve))
    assert.equal(peekChannels(filters)?.data[0].id, 1)
  })
})

test('owned inventory legacy fallback propagates cancellation into nested transports', async () => {
  await transport(async (pending) => {
    const controller = new AbortController()
    const read = readConnectInventory(controller.signal)
    const rejected = assert.rejects(read, { name: 'AbortError' })
    pending[0].reply(new Response(JSON.stringify({ success: false, error: 'not_found' }), { status: 404 }))
    await new Promise<void>((resolve) => setImmediate(resolve))
    pending[1].reply(new Response(JSON.stringify({ success: true, data: [{ id: 8 }] })))
    await new Promise<void>((resolve) => setImmediate(resolve))
    assert.match(pending[2].url, /\/admin\/sites\/8\/accounts$/u)
    controller.abort(); await rejected
    assert.equal(pending[2].signal?.aborted, true)
    assert.equal(peekSiteInventory(), undefined)
  })
})
