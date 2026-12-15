import assert from 'node:assert/strict'
import test from 'node:test'
import { channelConflictFieldLabels, parseChannelConfigConflict, parseSettingRevisionConflict } from './configConflict.ts'

const revision = 'a'.repeat(64)

test('channel conflict parsing keeps only revision metadata and safe field categories', () => {
  const parsed = parseChannelConfigConflict({
    current_revision: 7,
    current_updated_at: '2026-12-13T03:00:00Z',
    changed_fields: ['name', 'models', 'keys'],
    api_key: 'must not survive',
  })
  assert.deepEqual(parsed, {
    current_revision: 7,
    current_updated_at: '2026-12-13T03:00:00Z',
    changed_fields: ['name', 'models', 'keys'],
  })
  assert.deepEqual(channelConflictFieldLabels(parsed!.changed_fields), ['渠道名称', '模型映射', 'API Key'])
})

test('channel conflict parsing rejects malformed or stale-unsafe payloads', () => {
  assert.equal(parseChannelConfigConflict(null), null)
  assert.equal(parseChannelConfigConflict({ current_revision: 0, changed_fields: [] }), null)
  assert.equal(parseChannelConfigConflict({ current_revision: 2, changed_fields: ['name', 'name'] }), null)
  assert.equal(parseChannelConfigConflict({ current_revision: 2, current_updated_at: 'not-a-time', changed_fields: [] }), null)
})

test('setting conflict parsing accepts only changed revision hashes', () => {
  const parsed = parseSettingRevisionConflict({
    changed_keys: ['model_alias_groups'],
    current_revisions: { model_alias_groups: revision },
    values: { model_alias_groups: 'must not survive' },
  })
  assert.deepEqual(parsed, {
    changed_keys: ['model_alias_groups'],
    current_revisions: { model_alias_groups: revision },
  })
  assert.equal(parseSettingRevisionConflict({ changed_keys: ['x'], current_revisions: { x: 'old' } }), null)
  assert.equal(parseSettingRevisionConflict({ changed_keys: [], current_revisions: {} }), null)
})
