import assert from 'node:assert/strict'
import { test } from 'node:test'
import type { CatalogField, ModelCatalogPricing, ModelCatalogResponse } from '../types.ts'
import { catalogBooleanLabel, catalogCountLabel, catalogPriceLabel, catalogQuery, catalogRouteLink, catalogTime, parseCatalogResponse } from './modelCatalogPresentation.ts'
import { getModelCatalog } from '../api.ts'

const field = (status: CatalogField<boolean>['status'], value = false): CatalogField<boolean> => ({ status, value })
const price = (status: ModelCatalogPricing['status'], value: number | null): ModelCatalogPricing => ({
  status, kind: 'token', currency: 'USD', input_price: value, output_price: value,
  cache_read_price: null, cache_write_price: null, per_call_price: null, tiers: [],
})

test('L03 unknown and old capabilities do not become current support', () => {
  assert.equal(catalogBooleanLabel(field('unknown')), '未知')
  assert.equal(catalogBooleanLabel(field('known', true)), '已知支持')
  assert.equal(catalogBooleanLabel(field('unsupported')), '明确不支持')
  assert.equal(catalogBooleanLabel(field('stale', true)), '旧值：支持')
  assert.equal(catalogBooleanLabel(field('stale')), '旧值：不支持')
  assert.equal(catalogBooleanLabel(field('conflict', true)), '来源冲突')
  assert.equal(catalogCountLabel({ status: 'unknown', value: 0 }), '未知')
  assert.equal(catalogCountLabel({ status: 'stale', value: 128000 }), '128,000（旧值）')
})

test('L03 unknown prices stay unknown and tiny positive prices never round to zero', () => {
  assert.equal(catalogPriceLabel(price('unknown', null), 'input_price'), '未知')
  assert.equal(catalogPriceLabel(price('unknown', 0), 'input_price'), '未知')
  assert.equal(catalogPriceLabel(price('known', 0), 'input_price'), 'USD 0')
  assert.equal(catalogPriceLabel(price('known', 0.0000001), 'input_price'), 'USD 1e-7')
  assert.equal(catalogPriceLabel(price('stale', 1.25), 'input_price'), 'USD 1.25（旧值）')
  assert.equal(catalogPriceLabel(price('known', 1), 'cache_read_price'), '未知')
  assert.equal(catalogPriceLabel(price('conflict', 1), 'input_price'), '来源冲突')
  assert.equal(catalogPriceLabel(price('known', NaN), 'input_price'), '未知')
  assert.equal(catalogPriceLabel(price('known', -1), 'input_price'), '未知')
  assert.equal(catalogTime('0001-01-01T00:00:00Z'), '时间未知')
  assert.equal(catalogTime('malformed'), '时间未知')
})

test('L03 catalog query preserves exact variants and bounded independent filters', () => {
  assert.equal(catalogQuery({ model: 'vendor/model+fast & image', client_protocol: 'gemini', token_id: '7', limit: 1 }),
    'limit=1&offset=0&model=vendor%2Fmodel%2Bfast+%26+image&client_protocol=gemini&token_id=7')
  assert.equal(catalogQuery({ search: 'model-mini', provider: 'openai', capability: 'tools', pricing_status: 'known', source: 'models.dev', free_only: true, offset: 50 }),
    'limit=50&offset=50&search=model-mini&provider=openai&pricing_status=known&capability=tools&source=models.dev&free_only=true')
  assert.equal(catalogQuery({ source: 'manual_override' }), 'limit=50&offset=0&source=manual_override')
  for (const filters of [{ token_id: '7' }, { model: 'one', token_id: '0' }, { model: 'one', token_id: '9007199254740992' }, { model: 'one', client_protocol: 'other' }, { capability: 'guess' }, { pricing_status: 'free' }, { source: 'guess' }, { limit: 101 }, { offset: -1 }, { search: 'bad\u0000' }]) {
    assert.throws(() => catalogQuery(filters))
  }
})

test('L03 route links use the row exact name and retain explicit protocol and token', () => {
  assert.equal(catalogRouteLink('model-mini', { model: 'model', clientProtocol: 'codex', tokenId: '9' }), '/routing?client_protocol=codex&model=model-mini&token_id=9')
  assert.equal(catalogRouteLink('model', { model: '', clientProtocol: 'openai', tokenId: '0', error: 'invalid' }), '')
})

test('L03 incomplete catalog responses fail locally instead of inventing facts', () => {
  const empty: ModelCatalogResponse = { version: 1, items: [], total: 0, offset: 0, limit: 50, observed_at: '2026-12-12T00:00:00Z', catalog_source: 'embedded', providers: [] }
  assert.deepEqual(parseCatalogResponse(empty), empty)
  for (const invalid of [null, {}, { ...empty, version: 2 }, { ...empty, items: [{}] }, { ...empty, total: -1 }, { ...empty, providers: null }]) {
    assert.throws(() => parseCatalogResponse(invalid))
  }
})

test('L03 catalog API sends one cancellable GET with no mutation or probe', async () => {
  const originalFetch = globalThis.fetch
  const storage = Object.getOwnPropertyDescriptor(globalThis, 'localStorage')
  Object.defineProperty(globalThis, 'localStorage', { configurable: true, value: { getItem: () => 'synthetic-admin-session' } })
  const calls: Array<{ path: string; init?: RequestInit }> = []
  const controller = new AbortController()
  globalThis.fetch = async (input, init) => {
    calls.push({ path: String(input), init })
    return Response.json({ success: true, data: { version: 1, items: [], total: 0, offset: 0, limit: 50, observed_at: '2026-12-12T00:00:00Z', catalog_source: 'cache', providers: [] } })
  }
  try {
    await getModelCatalog({ model: 'model-mini', client_protocol: 'openai', token_id: '7' }, controller.signal)
    assert.equal(calls.length, 1)
    assert.equal(calls[0].path, '/admin/model-catalog?limit=50&offset=0&model=model-mini&client_protocol=openai&token_id=7')
    assert.equal(calls[0].init?.method ?? 'GET', 'GET')
    assert.equal(calls[0].init?.body, undefined)
    assert.equal(calls[0].init?.signal, controller.signal)
  } finally {
    globalThis.fetch = originalFetch
    if (storage) Object.defineProperty(globalThis, 'localStorage', storage)
    else Reflect.deleteProperty(globalThis, 'localStorage')
  }
})
