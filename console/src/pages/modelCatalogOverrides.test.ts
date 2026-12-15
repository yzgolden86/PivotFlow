import assert from 'node:assert/strict'
import { test } from 'node:test'
import { catalogOverrideNumber, catalogOverrideRequest, parseCatalogOverrideRecord } from './modelCatalogOverrides.ts'
import * as overrides from './modelCatalogOverrides.ts'
import type { CatalogOverrideFields } from '../types.ts'
import { catalogSourceLabel, parseCatalogResponse } from './modelCatalogPresentation.ts'

test('override request preserves omitted inheritance, explicit unknown, and zero reference prices', () => {
  const request = catalogOverrideRequest('gpt-5.4-mini', 8, {
    tools: { status: 'unknown', value: false },
    pricing: { status: 'known', kind: 'token', currency: 'USD', input_price: 0, output_price: 0.0000001 },
  }, 'manual verification')
  assert.deepEqual(request, {
    model: 'gpt-5.4-mini', expected_revision: 8,
    fields: { tools: { status: 'unknown', value: false }, pricing: { status: 'known', kind: 'token', currency: 'USD', input_price: 0, output_price: 0.0000001 } },
    note: 'manual verification',
  })
  assert.equal(request.fields.reasoning, undefined)
})

test('override request refuses wildcard identities and unsafe revisions', () => {
  assert.throws(() => catalogOverrideRequest('gpt-*', 0, {}, ''), /完整且有效/)
  assert.throws(() => catalogOverrideRequest('model', -1, {}, ''), /版本无效/)
})

test('override price parsing retains free prices and rejects invalid values', () => {
  assert.equal(catalogOverrideNumber('0'), 0)
  assert.equal(catalogOverrideNumber('0.0000001'), 0.0000001)
  assert.equal(catalogOverrideNumber(''), undefined)
  assert.throws(() => catalogOverrideNumber('Infinity'), /有限/)
  assert.throws(() => catalogOverrideNumber('-0.1'), /不小于零/)
})

test('manual override source is filterable and malformed summaries fail closed', () => {
  assert.equal(catalogSourceLabel('manual_override'), '人工元数据覆盖')
  const empty = { version: 1, items: [], total: 0, offset: 0, limit: 50, observed_at: '2026-12-12T00:00:00Z', catalog_source: 'cache', providers: [] }
  assert.throws(() => parseCatalogResponse({ ...empty, items: [{
    model: 'broken', canonical_model: 'broken', alias_count: 0, configured_channels: 0, enabled_channels: 0, sources: [],
    provider: { value: '', status: 'unknown' },
    capabilities: Object.fromEntries(['input_modalities', 'output_modalities', 'context_tokens', 'max_output_tokens', 'tools', 'structured_output', 'reasoning', 'translation_thinking'].map((key) => [key, { value: null, status: 'unknown' }])),
    pricing: { status: 'unknown', kind: 'unknown', input_price: null, output_price: null, cache_read_price: null, cache_write_price: null, per_call_price: null, tiers: null },
    override: { revision: 1, fields: 'malformed', updated_at: '' },
  }] }))
})

test('override API records validate revision, history, and explicit field shapes', () => {
  const empty = { version: 1, model: 'model-exact', revision: 0, fields: {}, history: [] }
  assert.deepEqual(parseCatalogOverrideRecord(empty, 'model-exact'), empty)
  const saved = { version: 1, model: 'model-exact', revision: 2, updated_at: '2026-12-12T00:00:00Z', fields: { tools: { status: 'known', value: true } }, history: [{ revision: 1, updated_at: '2026-12-11T00:00:00Z', previous: {} }] }
  assert.deepEqual(parseCatalogOverrideRecord(saved, 'model-exact'), saved)
  for (const invalid of [
    { ...empty, revision: Number.MAX_SAFE_INTEGER + 1 },
    { ...empty, model: 'other' },
    { ...empty, fields: { context_tokens: { status: 'known', value: 0 } } },
    { ...empty, fields: { pricing: { status: 'known', kind: 'token', currency: 'USD', input_price: 0, output_price: 0, tiers: [{ max_input_tokens: 10 }] } } },
    { ...saved, history: [{ ...saved.history[0], revision: 2 }] },
  ]) assert.throws(() => parseCatalogOverrideRecord(invalid, 'model-exact'))
})

test('legacy null modalities normalize to empty arrays in the record and all ten history entries', () => {
  for (const status of ['unknown', 'unsupported']) {
    const fields = { input_modalities: { status, value: null }, output_modalities: { status, value: null } }
    const raw = { version: 1, model: 'model-exact', revision: 11, updated_at: '2026-12-14T00:00:00Z', fields,
      history: Array.from({ length: 10 }, (_, index) => ({ revision: index + 1, updated_at: '2026-12-13T00:00:00Z', previous: fields })) }
    const parsed = parseCatalogOverrideRecord(raw, 'model-exact')
    for (const normalized of [parsed.fields, ...parsed.history.map((entry) => entry.previous)]) {
      assert.deepEqual(normalized.input_modalities, { status, value: [] })
      assert.deepEqual(normalized.output_modalities, { status, value: [] })
    }
    assert.equal(raw.fields.input_modalities.value, null)
    assert.throws(() => parseCatalogOverrideRecord({ ...raw, fields: { input_modalities: { status: 'known', value: null } } }, 'model-exact'))
  }
})

test('three-way reconciliation keeps unrelated remote fields and exposes competing edits and notes', () => {
  assert.equal(typeof overrides.mergeCatalogOverrideDraft, 'function')
  const base = { fields: { tools: { status: 'unknown', value: false } }, note: 'base' } as { fields: CatalogOverrideFields; note: string }
  const local = { fields: { tools: { status: 'known', value: true } }, note: 'mine' } as typeof base
  const remote = { fields: { tools: { status: 'unsupported', value: false }, reasoning: { status: 'known', value: true } }, note: 'theirs' } as typeof base
  const merged = overrides.mergeCatalogOverrideDraft(base, local, remote)
  assert.deepEqual(merged.fields.reasoning, { status: 'known', value: true })
  assert.deepEqual(merged.fields.tools, { status: 'known', value: true })
  assert.equal(merged.note, 'mine')
  assert.deepEqual(merged.conflicts, ['tools', 'note'])
  assert.deepEqual(merged.remoteChanges, ['tools', 'reasoning', 'note'])
  const deleted = overrides.mergeCatalogOverrideDraft(base, { fields: {}, note: 'base' }, base)
  assert.equal(deleted.fields.tools, undefined)
  assert.deepEqual(deleted.conflicts, [])
  const inherited = overrides.mergeCatalogOverrideDraft(base, base, remote)
  assert.deepEqual(inherited.fields, remote.fields)
  assert.equal(inherited.note, 'theirs')
  assert.deepEqual(inherited.conflicts, [])
})
