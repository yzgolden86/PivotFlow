import assert from 'node:assert/strict'
import test from 'node:test'
import { readResourceTarget, resolveResourceTarget } from './routeNavigation.ts'
import { ResourceListNavigationStore, resourceHistoryEntry, resourceViewForNewEntry } from './resourceListNavigation.ts'

const sites = { search: '', sort: 'newest', page: 1, pageSize: 50 }
const accounts = { ...sites, siteFilter: 0, status: 'all', sortDirection: 'desc' as const }

class MemoryStorage {
  values = new Map<string, string>()
  getItem(key: string) { return this.values.get(key) ?? null }
  setItem(key: string, value: string) { this.values.set(key, value) }
}

test('resource targets reject ambiguous, malformed and unsafe IDs rather than operating on another object', () => {
  for (const id of ['', '0', '-1', '01', '0x10', '1.5', '1e2', '9007199254740992']) {
    const target = readResourceTarget(`?focus_site_id=${id}`, 'site')
    assert.equal(target.requested, true)
    assert.equal(target.id, 0)
    assert.notEqual(target.error, '')
  }
  for (const query of ['?focus_account_id=2&focus_account_id=3', '?focus_account_id=2&search=%FF', '?focus_account_id=2&site_id=1&site_id=3']) {
    assert.notEqual(readResourceTarget(query, 'account').error, '', query)
  }
  assert.equal(readResourceTarget('?focus_account_id=2000', 'account').id, 2000)
  assert.equal(readResourceTarget('?search=literal%25FF', 'site').requested, false)
})

test('off-page target is found in confirmed data and located in the complete filtered order', () => {
  const target = readResourceTarget('?focus_site_id=1', 'site')
  const result = resolveResourceTarget({ target, allIds: [1, 2, 3, 4], visibleIds: [4, 3, 2, 1], pageSize: 2, loading: false, error: '' })
  assert.equal(result.status, 'found')
  assert.equal(result.id, 1)
  assert.equal(result.page, 2)
})

test('hidden, deleted, loading and failed inventory are different target outcomes', () => {
  const target = readResourceTarget('?focus_account_id=2', 'account')
  const input = { target, allIds: [1, 2], visibleIds: [1], pageSize: 50, loading: false, error: '' }
  assert.equal(resolveResourceTarget(input).status, 'hidden')
  assert.equal(resolveResourceTarget({ ...input, allIds: [1] }).status, 'missing')
  assert.equal(resolveResourceTarget({ ...input, allIds: [], loading: true }).status, 'loading')
  assert.equal(resolveResourceTarget({ ...input, allIds: [], error: 'offline' }).status, 'unavailable')
  assert.equal(resolveResourceTarget({ ...input, allIds: [1], error: 'offline' }).status, 'unavailable')
  assert.equal(resolveResourceTarget({ ...input, target: readResourceTarget('', 'account') }).status, 'idle')
})

test('history entries retain independent views and scroll across resource navigation and reload', () => {
  const storage = new MemoryStorage()
  const store = new ResourceListNavigationStore(storage)
  store.write('sites', 'first', { view: { ...sites, search: '甲', sort: 'name', page: 2 }, scrollY: 430, handledTarget: 'site:1000' })
  store.write('sites', 'second', { view: { ...sites, search: '乙', pageSize: 100 }, scrollY: 90, handledTarget: '' })
  store.write('accounts', 'first', { view: { ...accounts, status: 'error', siteFilter: 12 }, scrollY: 80, handledTarget: '' })
  const reloaded = new ResourceListNavigationStore(storage)
  assert.deepEqual(reloaded.read('sites', 'first', sites), { view: { ...sites, search: '甲', sort: 'name', page: 2 }, scrollY: 430, handledTarget: 'site:1000' })
  assert.equal(reloaded.read('sites', 'second', sites)?.view.search, '乙')
  assert.equal(reloaded.read('accounts', 'first', accounts)?.view.siteFilter, 12)
  const read = reloaded.read('sites', 'first', sites)!
  read.view.search = 'mutation'
  assert.equal(reloaded.read('sites', 'first', sites)?.view.search, '甲')
})

test('storage denial and corrupted persisted values preserve memory navigation and safe defaults', () => {
  const denied = { getItem() { throw new Error('denied') }, setItem() { throw new Error('quota') } }
  const store = new ResourceListNavigationStore(denied)
  store.write('sites', 'one', { view: { ...sites, page: 3 }, scrollY: 510, handledTarget: '' })
  assert.equal(store.read('sites', 'one', sites)?.view.page, 3)
  assert.equal(store.read('sites', 'one', sites)?.scrollY, 510)
  const corrupted = new ResourceListNavigationStore({ getItem() { return '{malformed' }, setItem() {} })
  assert.equal(corrupted.read('sites', 'one', sites), undefined)
  store.write('sites', 'invalid', { view: { ...sites, page: -2, pageSize: 0, sort: 'bad' }, scrollY: Number.NaN, handledTarget: 'bad' })
  assert.deepEqual(store.read('sites', 'invalid', sites), { view: sites, scrollY: 0, handledTarget: '' })
})

test('bounded history evicts old entries and persists only nonsecret view fields', () => {
  const storage = new MemoryStorage()
  const store = new ResourceListNavigationStore(storage, 2)
  for (const key of ['one', 'two', 'three']) {
    const view = { ...sites, credential: 'private-test-value', selected: [1], form: { password: 'private-test-value' } }
    store.write('sites', key, { view, scrollY: 0, handledTarget: '' })
  }
  assert.equal(store.read('sites', 'one', sites), undefined)
  assert.equal(new ResourceListNavigationStore(storage, 2).read('sites', 'one', sites), undefined)
  assert.notEqual(store.read('sites', 'three', sites), undefined)
  assert.equal(JSON.stringify([...storage.values.values()]).includes('private-test-value'), false)
  assert.deepEqual(store.read('sites', 'three', sites)?.view, sites)
})

test('native hash entries with the same router default key get independent stable identities without changing router state', () => {
  let state: Record<string, unknown> | null = { idx: 0, key: 'router-key', usr: { keep: true } }
  const history = { get state() { return state }, replaceState(next: Record<string, unknown>) { state = next } }
  assert.equal(resourceHistoryEntry(history, 'default', () => 'first-entry'), 'first-entry')
  assert.deepEqual(state, { idx: 0, key: 'router-key', usr: { keep: true }, pivotflowListEntry: 'first-entry' })
  assert.equal(resourceHistoryEntry(history, 'default', () => 'unused'), 'first-entry')
  state = null // Native hash navigation creates a new entry without router metadata.
  assert.equal(resourceHistoryEntry(history, 'default', () => 'second-entry'), 'second-entry')
  state = { idx: 0, pivotflowListEntry: 'first-entry' }
  assert.equal(resourceHistoryEntry(history, 'default', () => 'unused'), 'first-entry')
})

test('dismissed nonsecret opening intents persist per history entry without storing arbitrary data', () => {
  const storage = new MemoryStorage()
  const store = new ResourceListNavigationStore(storage)
  const entry = { view: accounts, scrollY: 430, handledTarget: 'account:2000', consumedIntents: ['account-credential:2000', 'account-credential:2000', 'account-create:0', 'private-test-value'] }
  store.write('accounts', 'one', entry)
  const reloaded = new ResourceListNavigationStore(storage)
  assert.deepEqual(reloaded.read('accounts', 'one', accounts), { view: accounts, scrollY: 430, handledTarget: 'account:2000', consumedIntents: ['account-credential:2000', 'account-create:0'] })
  assert.equal(JSON.stringify([...storage.values.values()]).includes('private-test-value'), false)
  assert.equal(reloaded.read('accounts', 'two', accounts), undefined)
})

test('new channel navigation starts at priority sort while preserving explicit URL filters', () => {
  const previous = { ...sites, sort: 'name', search: 'old search', status: 'disabled' }
  const defaults = { ...sites, sort: 'priority', search: '', status: 'all' }
  assert.deepEqual(resourceViewForNewEntry('channels', previous, defaults, { search: 'requested' }), {
    ...defaults,
    search: 'requested',
  })
  assert.deepEqual(resourceViewForNewEntry('channels', previous, defaults), defaults)
  assert.deepEqual(resourceViewForNewEntry('sites', previous, defaults, { search: 'requested' }), {
    ...previous,
    search: 'requested',
  })
})
