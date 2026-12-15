import assert from 'node:assert/strict'
import { test } from 'node:test'
import { readFileSync } from 'node:fs'
import { createRequire } from 'node:module'
import vm from 'node:vm'
import ts from 'typescript'
import { createElement } from 'react'
import { renderToStaticMarkup } from 'react-dom/server'
import { AccountCapabilityReader } from './accountCapabilityReader.ts'
import type { AccountCapabilityReadState } from './accountCapabilityReader.ts'
import type { SiteAccountCapabilities } from '../types.ts'
import { getSiteAccountCapabilities } from '../api.ts'

const require = createRequire(import.meta.url)

function snapshot(accountId = 7): SiteAccountCapabilities {
  return {
    account_id: accountId,
    site_id: 3,
    provider_id: 'sub2api',
    generated_at: 1797000000000,
    activation: 'enabled',
    capabilities: {
      models: { state: 'supported', source: 'adapter_declaration' },
      balance: { state: 'supported', source: 'adapter_declaration' },
      announcements: { state: 'supported', source: 'adapter_declaration' },
      server_checkin: { state: 'unknown', source: 'unknown' },
      browser_checkin: { state: 'requires_browser', source: 'site_observation', observed_at: 1796999000000 },
      credential_refresh: { state: 'supported', source: 'local_credential' },
    },
    credential: { state: 'configured', expiry_state: 'unknown' },
    recovery: { action: 'exchange_unknown', error_code: 'exchange_unknown' },
  }
}

function component(): Record<string, any> {
  const source = readFileSync(new URL('AccountCapabilities.tsx', import.meta.url), 'utf8')
  const compiled = ts.transpileModule(source, {
    compilerOptions: { module: ts.ModuleKind.CommonJS, jsx: ts.JsxEmit.ReactJSX, target: ts.ScriptTarget.ES2022 },
  }).outputText
  const module = { exports: {} }
  const load = (name: string): any => {
    if (!name.startsWith('.')) return require(name)
    if (name.endsWith('.css')) return {}
    return {}
  }
  vm.runInNewContext(`(function(require,module,exports){${compiled}\n})`, { console })(load, module, module.exports)
  return module.exports
}

function render(state: AccountCapabilityReadState): string {
  return renderToStaticMarkup(createElement(component().AccountCapabilitiesContent, { state, retry() {} }))
}

function deferred<T>() {
  let resolve!: (value: T) => void
  let reject!: (reason?: unknown) => void
  const promise = new Promise<T>((accept, decline) => { resolve = accept; reject = decline })
  return { promise, resolve, reject }
}

const flush = async () => { await Promise.resolve(); await Promise.resolve() }

test('L01 actual capability panel labels declarations, observations and unsafe exchange recovery', () => {
  const html = render({ accountId: 7, status: 'ready', data: snapshot() })
  for (const text of ['账号能力与恢复', '模型读取', '余额读取', '公告读取', '服务端签到', '浏览器签到', '凭证续期', '适配器声明', '站点观察', '本地凭据', '未知', '需要浏览器', '兑换结果未知', '不要重复兑换', '可尝试']) {
    assert.ok(html.includes(text), `rendered capability panel missing ${text}`)
  }
  assert.ok(!html.includes('private-secret'))
  assert.ok(!html.includes('已确认授权'))
  assert.ok(!html.includes('<input'))
})

test('L01 actual panel explains pending saves and preserves manual disabled state', () => {
  const data = snapshot()
  data.activation = 'account_disabled'
  data.recovery = { action: 'save_pending' }
  const html = render({ accountId: 7, status: 'ready', data })
  for (const text of ['账号已停用', '只重试保存', '无需再次兑换']) assert.ok(html.includes(text), text)
})

test('L01 local loading and errors remain bounded and expose retry without a blocking form', () => {
  const loading = render({ accountId: 7, status: 'loading' })
  assert.ok(loading.includes('读取账号能力'))
  const failed = render({ accountId: 7, status: 'error', error: 'unavailable' })
  assert.ok(failed.includes('重试'))
  assert.ok(failed.includes('仍可手工更新凭证'))
  assert.ok(!failed.includes('private database error'))
  assert.ok(!failed.includes('disabled=""'))
})

test('L01 account switch cancels previous read and discards late responses', async () => {
  const requests: Array<{ accountId: number; signal: AbortSignal; result: ReturnType<typeof deferred<SiteAccountCapabilities>> }> = []
  const states: AccountCapabilityReadState[] = []
  const reader = new AccountCapabilityReader((accountId, signal) => {
    const result = deferred<SiteAccountCapabilities>()
    requests.push({ accountId, signal, result })
    return result.promise
  }, (state) => states.push(state))
  try {
    reader.load(7)
    reader.load(8)
    assert.equal(requests[0].signal.aborted, true)
    requests[0].result.resolve(snapshot(7))
    await flush()
    assert.ok(!states.some((state) => state.status === 'ready' && state.accountId === 7))
    requests[1].result.resolve(snapshot(8))
    await flush()
    assert.deepEqual(states.at(-1), { accountId: 8, status: 'ready', data: snapshot(8) })
  } finally { reader.dispose() }
})

test('L01 request times out at eight seconds even if the transport ignores cancellation', async (context) => {
  context.mock.timers.enable({ apis: ['setTimeout'] })
  const states: AccountCapabilityReadState[] = []
  const response = deferred<SiteAccountCapabilities>()
  let signal: AbortSignal | undefined
  const reader = new AccountCapabilityReader((_accountId, nextSignal) => { signal = nextSignal; return response.promise }, (state) => states.push(state))
  try {
    reader.load(7)
    context.mock.timers.tick(7999)
    assert.equal(states.at(-1)?.status, 'loading')
    context.mock.timers.tick(1)
    assert.deepEqual(states.at(-1), { accountId: 7, status: 'error', error: 'timeout' })
    assert.equal(signal?.aborted, true)
    response.resolve(snapshot())
    await flush()
    assert.equal(states.at(-1)?.status, 'error')
  } finally { reader.dispose() }
})

test('L01 disposal ignores late reads and a failed local request can be retried', async () => {
  const states: AccountCapabilityReadState[] = []
  const first = deferred<SiteAccountCapabilities>()
  const second = deferred<SiteAccountCapabilities>()
  let request = 0
  const reader = new AccountCapabilityReader(() => (++request === 1 ? first.promise : second.promise), (state) => states.push(state))
  reader.load(7)
  first.reject(new Error('private database error'))
  await flush()
  assert.deepEqual(states.at(-1), { accountId: 7, status: 'error', error: 'unavailable' })
  reader.load(7)
  const countBeforeDispose = states.length
  reader.dispose()
  second.resolve(snapshot())
  await flush()
  assert.equal(states.length, countBeforeDispose)
  assert.ok(!JSON.stringify(states).includes('private database error'))
})

test('L01 capability API reads exactly one account with GET and forwards cancellation', async () => {
  const originalFetch = globalThis.fetch
  const storage = Object.getOwnPropertyDescriptor(globalThis, 'localStorage')
  Object.defineProperty(globalThis, 'localStorage', { configurable: true, value: { getItem: () => 'synthetic-admin-session' } })
  const calls: Array<{ path: string; init?: RequestInit }> = []
  const controller = new AbortController()
  globalThis.fetch = async (input, init) => {
    calls.push({ path: String(input), init })
    return Response.json({ success: true, data: snapshot() })
  }
  try {
    assert.equal((await getSiteAccountCapabilities(7, controller.signal)).account_id, 7)
    assert.equal(calls.length, 1)
    assert.equal(calls[0].path, '/admin/site-accounts/7/capabilities')
    assert.equal(calls[0].init?.method ?? 'GET', 'GET')
    assert.equal(calls[0].init?.body, undefined)
    assert.equal(calls[0].init?.signal, controller.signal)
  } finally {
    globalThis.fetch = originalFetch
    if (storage) Object.defineProperty(globalThis, 'localStorage', storage)
    else Reflect.deleteProperty(globalThis, 'localStorage')
  }
})

test('L01 incomplete successful responses stay in the local error panel', async () => {
  const without = (key: string) => {
    const value = structuredClone(snapshot()) as unknown as Record<string, unknown>
    delete value[key]
    return value
  }
  const missingCapability = snapshot()
  Reflect.deleteProperty(missingCapability.capabilities, 'balance')
  const invalidState = snapshot()
  Reflect.set(invalidState.capabilities.models, 'state', 'healthy')
  const invalidSource = snapshot()
  Reflect.set(invalidSource.capabilities.models, 'source', 'private database error')
  const values: unknown[] = [undefined, null, {}, without('credential'), without('recovery'), without('activation'), without('capabilities'), missingCapability, invalidState, invalidSource,
    { ...snapshot(), activation: 'missing' }, { ...snapshot(), credential: { state: 'configured' } },
    { ...snapshot(), recovery: { action: 'retry_exchange' } }]
  for (const value of values) {
    const states: AccountCapabilityReadState[] = []
    const reader = new AccountCapabilityReader(async () => value as SiteAccountCapabilities, (state) => states.push(state))
    try {
      reader.load(7)
      await flush()
      assert.deepEqual(states.at(-1), { accountId: 7, status: 'error', error: 'unavailable' })
      assert.doesNotThrow(() => render(states.at(-1)!))
      assert.ok(render(states.at(-1)!).includes('仍可手工更新凭证'))
    } finally { reader.dispose() }
  }
})

test('L01 transport exceptions become a bounded local failure', () => {
  const states: AccountCapabilityReadState[] = []
  const reader = new AccountCapabilityReader(() => { throw new Error('private transport error') }, (state) => states.push(state))
  try {
    assert.doesNotThrow(() => reader.load(7))
    assert.deepEqual(states.at(-1), { accountId: 7, status: 'error', error: 'unavailable' })
  } finally { reader.dispose() }
})

test('L01 native quota panel keeps original zero and negative units separate from payment and reset guesses', () => {
  for (const quantity of [0, -37]) {
    const data = Object.assign(snapshot(), {
      native_asset: { state: 'current', quantity, unit: 'quota', source: 'api_user_self.quota', protocol: 'newapi_self_quota_v1', observed_at: 1796999000000, checked_at: 1796999000000 },
      checkin_reset: { state: 'unknown', source: 'unknown', local_timezone: 'America/New_York' },
    })
    const html = render({ accountId: 7, status: 'ready', data })
    for (const text of ['原生额度', `${quantity} 额度`, '最近观察', 'New API /api/user/self', '换算与付款资产：未知', '本地签到调度时区：America/New_York', '上游实际重置时间：未知']) assert.ok(html.includes(text), text)
    for (const invented of ['USD', 'CNY', '$', '¥', '零点重置', '剩余收入']) assert.ok(!html.includes(invented), invented)
  }
})

test('L01 native quota panel exposes stale and unavailable facts and accepts legacy snapshots', () => {
  const stale = Object.assign(snapshot(), { native_asset: { state: 'stale', quantity: 0, unit: 'quota', source: 'api_user_self.quota', protocol: 'newapi_self_quota_v1', observed_at: 1796999000000, checked_at: 1797000000000 } })
  assert.ok(render({ accountId: 7, status: 'ready', data: stale }).includes('上次观察（已过期）'))
  const unavailable = Object.assign(snapshot(), { native_asset: { state: 'unavailable' } })
  assert.ok(render({ accountId: 7, status: 'ready', data: unavailable }).includes('暂时无法读取原生额度'))
  const legacy = render({ accountId: 7, status: 'ready', data: snapshot() })
  for (const text of ['原生额度：未知', '上游实际重置时间：未知', '本地签到调度时区：未知']) assert.ok(legacy.includes(text), text)
})

test('L01 optional native facts validate precision and complete provenance before becoming ready', async () => {
  const valid = { state: 'current', quantity: 0, unit: 'quota', source: 'api_user_self.quota', protocol: 'newapi_self_quota_v1', observed_at: 1796999000000, checked_at: 1796999000000 }
  const badAssets = [null, {}, { ...valid, quantity: 9007199254740992 }, { ...valid, quantity: 1.5 }, { ...valid, quantity: '0' }, { ...valid, unit: 'USD' }, { ...valid, source: 'private SQL error' }, { ...valid, protocol: 'other' }, { ...valid, observed_at: undefined }, { ...valid, checked_at: 1 }, { state: 'unknown', quantity: 0 }]
  const badResets = [null, {}, { state: 'known', source: 'unknown', local_timezone: 'UTC' }, { state: 'unknown', source: 'upstream', local_timezone: 'UTC' }, { state: 'unknown', source: 'unknown', local_timezone: 8 }]
  for (const extra of [...badAssets.map((native_asset) => ({ native_asset })), ...badResets.map((checkin_reset) => ({ checkin_reset }))]) {
    const states: AccountCapabilityReadState[] = []
    const reader = new AccountCapabilityReader(async () => Object.assign(snapshot(), extra), (state) => states.push(state))
    try {
      reader.load(7)
      await flush()
      assert.equal(states.at(-1)?.status, 'error', JSON.stringify(extra))
    } finally { reader.dispose() }
  }
  for (const data of [snapshot(), Object.assign(snapshot(), { native_asset: valid, checkin_reset: { state: 'unknown', source: 'unknown', local_timezone: 'UTC' } })]) {
    const states: AccountCapabilityReadState[] = []
    const reader = new AccountCapabilityReader(async () => data, (state) => states.push(state))
    try {
      reader.load(7)
      await flush()
      assert.equal(states.at(-1)?.status, 'ready')
    } finally { reader.dispose() }
  }
})
