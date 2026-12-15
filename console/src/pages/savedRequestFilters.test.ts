import assert from 'node:assert/strict'
import test from 'node:test'
import type { RequestHistoryScope } from './requestHistory.ts'
import {
  SavedRequestFiltersStore,
  savedRequestFilterScope,
  savedRequestFilterSummary,
  type SavedRequestFilter,
} from './savedRequestFilters.ts'

class MemoryStorage {
  value = new Map<string, string>()
  getItem(key: string) { return this.value.get(key) ?? null }
  setItem(key: string, value: string) { this.value.set(key, value) }
}

const scope: RequestHistoryScope = {
  range: 'this_week',
  authTokenId: '42',
  model: 'group/model-a',
  clientProtocol: 'anthropic',
  outcome: 'error',
  upstreamFailuresOnly: true,
  search: 'private search text',
  page: 7,
  error: '',
}

test('saved filters persist only non-secret structured fields and apply as page one', () => {
  const storage = new MemoryStorage()
  const store = new SavedRequestFiltersStore(storage)
  const saved = store.save('  失败排查  ', scope)
  assert.equal(saved.error, undefined)
  assert.equal(saved.filters.length, 1)
  assert.equal(saved.filters[0].name, '失败排查')
  assert.deepEqual(savedRequestFilterScope(saved.filters[0]), {
    range: 'this_week',
    authTokenId: '42',
    model: 'group/model-a',
    clientProtocol: 'anthropic',
    outcome: 'error',
    upstreamFailuresOnly: true,
    search: '',
    page: 1,
    error: '',
  })
  const persisted = [...storage.value.values()][0]
  assert.ok(!persisted.includes('private search text'))
  assert.ok(!persisted.includes('"search"'))
  assert.match(savedRequestFilterSummary(saved.filters[0]), /本周.*失败.*包含失败尝试.*group\/model-a.*Anthropic.*令牌 #42/)
  assert.deepEqual(new SavedRequestFiltersStore(storage).read(), saved.filters)
})

test('saving the same name replaces its scope without growing the list', () => {
  const store = new SavedRequestFiltersStore(new MemoryStorage())
  const first = store.save('日常', scope)
  const second = store.save('日常', { ...scope, range: 'today', outcome: 'success', search: 'different' })
  assert.equal(second.filters.length, 1)
  assert.equal(second.filters[0].id, first.filters[0].id)
  assert.equal(second.filters[0].range, 'today')
  assert.equal(second.filters[0].outcome, 'success')
})

test('saved filter count and names stay bounded', () => {
  const store = new SavedRequestFiltersStore(new MemoryStorage())
  for (let index = 0; index < 8; index += 1) assert.equal(store.save(`筛选 ${index}`, scope).error, undefined)
  assert.match(store.save('第九个', scope).error || '', /最多保存 8 个/)
  assert.match(store.save('', scope).error || '', /1–40/)
  assert.match(store.save('x'.repeat(41), scope).error || '', /1–40/)
  assert.match(store.save('bad\nname', scope).error || '', /1–40/)
  assert.equal(store.save('筛选 3', scope).filters.length, 8)
})

test('corrupt envelope and invalid entries are ignored without throwing', () => {
  const storage = new MemoryStorage()
  storage.setItem('pivotflow.saved-request-filters.v1', '{broken')
  assert.deepEqual(new SavedRequestFiltersStore(storage).read(), [])

  const valid = (id: string, name: string): SavedRequestFilter => ({
    id, name, range: 'today', authTokenId: '', model: '', clientProtocol: '', outcome: '', upstreamFailuresOnly: false,
  })
  storage.setItem('pivotflow.saved-request-filters.v1', JSON.stringify({
    version: 1,
    filters: [
      valid('sf_valid', '有效'),
      { ...valid('sf_dup', '重复一'), id: 'sf_valid' },
      { ...valid('sf_bad', '坏字段'), clientProtocol: 'unknown' },
      { ...valid('sf_secret', '搜索'), search: 'must not survive' },
      valid('sf_second', '第二'),
    ],
  }))
  const filters = new SavedRequestFiltersStore(storage).read()
  assert.deepEqual(filters.map((filter) => filter.id), ['sf_valid', 'sf_second'])
  assert.ok(!('search' in filters[0]))
})

test('unavailable or unwritable storage never breaks the page', () => {
  const denied = {
    getItem() { throw new Error('denied') },
    setItem() { throw new Error('full') },
  }
  const store = new SavedRequestFiltersStore(denied)
  assert.deepEqual(store.read(), [])
  assert.match(store.save('保留在页面', scope).error || '', /未能保存/)
  assert.deepEqual(store.remove('sf_missing'), { filters: [] })
})

test('remove only deletes the requested saved filter', () => {
  const store = new SavedRequestFiltersStore(new MemoryStorage())
  const first = store.save('一', scope).filter!
  store.save('二', scope)
  const removed = store.remove(first.id)
  assert.deepEqual(removed.filters.map((filter) => filter.name), ['二'])
})
