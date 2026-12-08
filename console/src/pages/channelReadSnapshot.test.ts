import test from 'node:test'
import assert from 'node:assert/strict'
import type { Channel, ChannelFilters, PaginatedResult } from '../types.ts'
import { beginChannelRead, channelReadKey, channelReadView, settleChannelRead, setChannelEnabledSnapshot, updateChannelRead } from './channelReadSnapshot.ts'
const filters: ChannelFilters = { search: '', status: 'all', source: 'all', sort: 'priority', limit: 50, offset: 0 }
const first: PaginatedResult<Channel> = { data: [{ id: 1, enabled: true } as Channel], count: 120, enabled_count: 96 }
const second: PaginatedResult<Channel> = { data: [{ id: 2, enabled: false } as Channel], count: 24, enabled_count: 96 }
const empty = { key: '', generation: 0, loading: false, error: '' }

test('all six list dimensions produce distinct exact scope identities', () => {
  for (const patch of [{ search: 'x' }, { status: 'disabled' }, { source: 'manual' }, { sort: 'name' }, { limit: 100 }, { offset: 50 }])
    assert.notEqual(channelReadKey({ ...filters, ...patch }), channelReadKey(filters))
  assert.notEqual(channelReadKey({ ...filters, search: 'a:b', source: 'c' }), channelReadKey({ ...filters, search: 'a', source: 'b:c' }))
})
test('cross-scope projection immediately hides actionable data, including on failed reads', () => {
  const state = settleChannelRead(beginChannelRead(empty, 'all', 1), 'all', 1, first)
  assert.equal(channelReadView(state, 'disabled').data, undefined)
  assert.equal(channelReadView(state, 'disabled').loading, true)
  const pending = beginChannelRead(state, 'disabled', 2)
  assert.equal(pending.data, undefined)
  assert.equal(settleChannelRead(pending, 'disabled', 2, undefined, '503').data, undefined)
})
test('same-scope refresh keeps its confirmed snapshot after failure', () => {
  const state = settleChannelRead(beginChannelRead(empty, 'all', 1), 'all', 1, first)
  const failed = settleChannelRead(beginChannelRead(state, 'all', 2), 'all', 2, undefined, '503')
  assert.equal(failed.data, first)
  assert.equal(failed.error, '503')
  assert.equal(failed.loading, false)
})
test('matching cache seeds a scope while old success/error cannot end a new read', () => {
  const state = beginChannelRead(empty, 'disabled', 3, second)
  assert.equal(state.data, second)
  assert.equal(settleChannelRead(state, 'all', 2, first), state)
  assert.equal(settleChannelRead(state, 'disabled', 2, first), state)
  assert.equal(settleChannelRead(state, 'all', 2, undefined, 'late error'), state)
  assert.equal(state.loading, true)
})
test('a mutation completing in an older scope cannot modify the current snapshot', () => {
  const state = settleChannelRead(beginChannelRead(empty, 'disabled', 2), 'disabled', 2, second)
  assert.equal(updateChannelRead(state, 'all', () => first), state)
  assert.equal(updateChannelRead(state, 'disabled', (result) => ({ ...result, count: 23 })).data?.count, 23)
})

test('an already observed enabled change is not counted twice', () => {
  const observed = { ...first, data: [{ id: 1, enabled: false } as Channel], enabled_count: 95 }
  const updated = setChannelEnabledSnapshot(observed, 1, false, 'all')
  assert.equal(updated.enabled_count, 95)
  assert.equal(updated.data[0].enabled, false)
})
test('a known status change removes only that row from an incompatible filter', () => {
  const updated = setChannelEnabledSnapshot(second, 2, true, 'disabled')
  assert.deepEqual(updated.data, [])
  assert.equal(updated.count, 23)
  assert.equal(updated.enabled_count, 97)
})
