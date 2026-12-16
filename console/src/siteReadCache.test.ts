import test from 'node:test'
import assert from 'node:assert/strict'
import { getSiteInventory, getCheckinAttemptsBatch, invalidateSiteInventory, invalidateCheckinAttempts, isAbortError, peekSiteInventory, peekCheckinAttempts } from './api.ts'

type PendingFetch = { reply: (response: Response) => void; reject: (reason: unknown) => void; signal?: AbortSignal; url: string }

async function transport(run: (pending: PendingFetch[]) => Promise<void>) {
  const fetch = globalThis.fetch
  const storage = Object.getOwnPropertyDescriptor(globalThis, 'localStorage')
  const pending: PendingFetch[] = []
  Object.defineProperty(globalThis, 'localStorage', { configurable: true, value: { getItem: (key: string) => key === 'pivotflow_token' ? 'synthetic-read-only' : null } })
  globalThis.fetch = (input, init) => new Promise<Response>((resolve, reject) => {
    const request = { reply: resolve, reject, signal: init?.signal ?? undefined, url: String(input) }
    pending.push(request)
    const aborted = () => reject(new DOMException('signal is aborted without reason', 'AbortError'))
    if (request.signal?.aborted) aborted()
    else request.signal?.addEventListener('abort', aborted, { once: true })
  })
  invalidateSiteInventory(); invalidateCheckinAttempts()
  try { await run(pending) }
  finally {
    for (const request of pending) request.reply(inventory(9))
    await new Promise<void>((resolve) => setImmediate(resolve))
    invalidateSiteInventory(); invalidateCheckinAttempts(); globalThis.fetch = fetch
    if (storage) Object.defineProperty(globalThis, 'localStorage', storage)
    else Reflect.deleteProperty(globalThis, 'localStorage')
  }
}
const response = (data: unknown) => new Response(JSON.stringify({ success: true, data }), { status: 200 })
const inventory = (id: number) => response({ sites: [{ id, name: `synthetic-site-${id}`, base_url: 'https://site.example.invalid', enabled: true, platform: 'new-api', timezone: 'Asia/Shanghai', created_at: 1, updated_at: 1 }], accounts: [] })
const attempts = (id: number) => response([{ id, run_id: id, site_account_id: 2000, provider_id: 'new-api', local_day: '2026-12-07', trigger_scope: 'manual', status: 'success', attempt_no: 1 }])

test('inventory force retry replaces a hung read and late results cannot roll cache back', async () => {
  await transport(async (pending) => {
    const old = getSiteInventory()
    const fresh = getSiteInventory(undefined, { force: true })
    assert.equal(pending.length, 2)
    assert.equal(pending[0].signal?.aborted, true)
    const oldRejected = assert.rejects(old, (reason: unknown) => {
      assert.equal(isAbortError(reason), true)
      assert.equal((reason as Error).name, 'AbortError')
      assert.equal((reason as Error).message, '请求已取消')
      return true
    })
    pending[1].reply(inventory(2)); await fresh
    pending[0].reply(inventory(1)); await oldRejected
    assert.equal(peekSiteInventory()?.sites[0].id, 2)
  })
})
test('history force retry replaces a hung read and late results cannot roll cache back', async () => {
  await transport(async (pending) => {
    const old = getCheckinAttemptsBatch(100)
    const fresh = getCheckinAttemptsBatch(100, undefined, { force: true })
    assert.equal(pending.length, 2)
    assert.equal(pending[0].signal?.aborted, true)
    const oldRejected = assert.rejects(old, { name: 'AbortError' })
    pending[1].reply(attempts(2)); await fresh
    pending[0].reply(attempts(1)); await oldRejected
    assert.equal(peekCheckinAttempts(100)?.[0].id, 2)
  })
})
test('invalidating history during a read prevents its late cache write and cleanup of its replacement', async () => {
  await transport(async (pending) => {
    const old = getCheckinAttemptsBatch(100)
    invalidateCheckinAttempts()
    const fresh = getCheckinAttemptsBatch(100)
    assert.equal(pending[0].signal?.aborted, true)
    const oldRejected = assert.rejects(old, { name: 'AbortError' })
    pending[0].reply(attempts(1)); await oldRejected
    assert.equal(peekCheckinAttempts(100), undefined)
    const shared = getCheckinAttemptsBatch(100)
    assert.equal(pending.length, 2, 'late cleanup must not delete the current in-flight identity')
    pending[1].reply(attempts(2)); await fresh; await shared
    assert.equal(peekCheckinAttempts(100)?.[0].id, 2)
  })
})
test('cancelling one inventory observer does not cancel another observer or publish its failure as empty data', async () => {
  await transport(async (pending) => {
    const controller = new AbortController()
    const cancelled = getSiteInventory(controller.signal)
    const other = getSiteInventory()
    const rejection = assert.rejects(cancelled, { name: 'AbortError' })
    controller.abort(); await rejection
    assert.equal(pending.length, 1)
    assert.equal(pending[0].signal?.aborted, false, 'another observer still owns the shared read')
    pending[0].reply(inventory(2)); assert.equal((await other).sites[0].id, 2)
  })
})

test('cancelling the final inventory observer aborts its underlying transport', async () => {
  await transport(async (pending) => {
    const controller = new AbortController()
    const cancelled = getSiteInventory(controller.signal)
    const rejection = assert.rejects(cancelled, { name: 'AbortError' })
    controller.abort()
    await rejection
    assert.equal(pending.length, 1)
    assert.equal(pending[0].signal?.aborted, true)
  })
})


test('legacy check-in history fallback propagates cancellation to nested transports', async () => {
  await transport(async (pending) => {
    const controller = new AbortController()
    const cancelled = getCheckinAttemptsBatch(100, controller.signal)
    const rejection = assert.rejects(cancelled, { name: 'AbortError' })
    pending[0].reply(new Response(JSON.stringify({ success: false, error: 'not_found' }), { status: 404 }))
    await new Promise<void>((resolve) => setImmediate(resolve))
    assert.equal(pending.length, 2)
    pending[1].reply(response({ sites: [], accounts: [{ id: 2000 }] }))
    await new Promise<void>((resolve) => setImmediate(resolve))
    assert.equal(pending.length, 3)
    assert.match(pending[2].url, /\/admin\/site-accounts\/2000\/checkin-runs/u)
    controller.abort()
    await rejection
    assert.equal(pending[0].signal?.aborted, true)
    assert.equal(pending[1].signal?.aborted, false, 'completed inventory transport is already settled')
    assert.equal(pending[2].signal?.aborted, true)
  })
})




test('a timed-out inventory observer aborts its transport before a force retry starts', async () => {
  await transport(async (pending) => {
    const controller = new AbortController()
    const old = getSiteInventory(controller.signal)
    const rejected = assert.rejects(old, { name: 'AbortError' })
    controller.abort()
    await rejected
    assert.equal(pending[0].signal?.aborted, true)
    const fresh = getSiteInventory(undefined, { force: true })
    assert.equal(pending.length, 2)
    pending[1].reply(inventory(2))
    await fresh
    pending[0].reply(inventory(1))
    assert.equal(peekSiteInventory()?.sites[0].id, 2)
  })
})
