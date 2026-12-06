import assert from 'node:assert/strict'
import { test } from 'node:test'
import { SiteTaskRunner, TaskSubmissionRejected, type TaskSnapshot } from '../siteTaskRunner.ts'
import * as observation from './siteTaskObservation.ts'

const target = { key: 'model_refresh:2:7', kind: 'model_refresh' as const, siteId: 2, accountId: 7, title: '合成账号', detail: '合成站点' }
const task = (id: string, status: TaskSnapshot['status'] = 'failed'): TaskSnapshot => ({ id, kind: target.kind, site_id: 2, site_account_id: 7, status, error: 'provider_rate_limited', created_at: 1 })
const channels = { kinds: ['model_refresh'] as const }
const accounts = { kinds: ['refresh', 'checkin', 'model_refresh'] as const, siteId: 2 }
const healthy = { error: '', errorAcknowledged: false }
class Visibility extends EventTarget { hidden = false }
function setup() {
  let starts = 0
  const runner = new SiteTaskRunner({ start: async () => ({ task_id: `st_${++starts}` }), read: async (id) => task(id), cancel: async () => ({ cancelled: false, status: 'running' }) })
  return { runner, starts: () => starts }
}

test('terminal acknowledgement survives notice remount and changes of page scope without deleting results', async () => {
  const { runner, starts } = setup()
  await runner.run([target])
  const firstView = runner.snapshot()
  assert.equal(observation.siteTaskNoticeState(firstView, channels, healthy).expanded, true)
  runner.acknowledgeResults(firstView)
  assert.equal(observation.siteTaskNoticeState(runner.snapshot(), channels, healthy).expanded, false)
  assert.equal(observation.siteTaskNoticeState(runner.snapshot(), accounts, healthy).expanded, false)
  assert.equal(observation.siteTaskNoticeState(runner.snapshot(), accounts, healthy).failed[0].taskId, 'st_1')
  assert.equal(firstView[0].resultNotice?.acknowledged, false, 'previous external-store snapshot stays immutable')
  assert.equal(starts(), 1)
})

test('discovery error acknowledgement and recovery cannot revive an acknowledged task; a new outage still notifies', async () => {
  const { runner } = setup()
  await runner.run([target])
  runner.acknowledgeResults(runner.snapshot())
  let offline = true
  const discovery = observation.createSiteTaskDiscovery(async () => { if (offline) throw new Error('offline'); return [] }, runner, new Visibility())
  const stop = discovery.mount()
  try {
    await discovery.refresh()
    assert.equal(observation.siteTaskNoticeState(runner.snapshot(), channels, discovery.snapshot()).expanded, true)
    discovery.acknowledgeError()
    assert.equal(observation.siteTaskNoticeState(runner.snapshot(), channels, discovery.snapshot()).expanded, false)
    await discovery.refresh()
    assert.equal(discovery.snapshot().errorAcknowledged, true, 'same ongoing outage stays acknowledged')
    offline = false; await discovery.refresh()
    assert.equal(observation.siteTaskNoticeState(runner.snapshot(), accounts, discovery.snapshot()).expanded, false)
    offline = true; await discovery.refresh()
    assert.equal(observation.siteTaskNoticeState(runner.snapshot(), channels, discovery.snapshot()).expanded, true)
  } finally { stop() }
})

test('new failure identity is not suppressed by acknowledgement or a stale dismiss callback', async () => {
  const { runner, starts } = setup()
  await runner.run([target]); const old = runner.snapshot()
  runner.acknowledgeResults(old)
  await runner.run([target])
  runner.acknowledgeResults(old)
  assert.equal(observation.siteTaskNoticeState(runner.snapshot(), channels, healthy).expanded, true)
  assert.notEqual(runner.snapshot()[0].resultNotice?.identity, old[0].resultNotice?.identity)
  assert.equal(starts(), 2)
})

test('ordinary failure expands for exactly seven seconds, including across remounts, then keeps details', async (t) => {
  t.mock.timers.enable({ apis: ['Date'], now: 100_000 })
  const { runner } = setup()
  await runner.run([target])
  assert.equal(runner.snapshot()[0].resultNotice?.until, 107_000)
  t.mock.timers.tick(6_999)
  assert.equal(observation.siteTaskNoticeState(runner.snapshot(), accounts, healthy).expanded, true)
  t.mock.timers.tick(1)
  const state = observation.siteTaskNoticeState(runner.snapshot(), channels, healthy)
  assert.equal(state.expanded, false)
  assert.equal(state.failed.length, 1)
  assert.equal(state.failed[0].message, 'provider_rate_limited')
})

test('dismissing terminal results never acknowledges or unlocks active or unknown identities', async () => {
  let starts = 0
  const runner = new SiteTaskRunner({ start: async () => { starts++; return { task_id: 'st_unknown' } }, read: async () => { throw new Error('offline') }, cancel: async () => ({ cancelled: false, status: 'running' }) })
  await runner.run([target])
  runner.acknowledgeResults(runner.snapshot())
  const state = observation.siteTaskNoticeState(runner.snapshot(), channels, healthy)
  assert.equal(state.expanded, true)
  assert.equal(state.unknown[0].taskId, 'st_unknown')
  assert.equal(state.unknown[0].resultNotice, undefined)
  assert.ok(observation.siteTaskBlocker(runner.snapshot(), 2, 7))
  await runner.run([target]); assert.equal(starts, 1)
  const active = { ...runner.snapshot()[0], status: 'running' as const }
  assert.equal(observation.siteTaskNoticeState([active], channels, healthy).expanded, true)
})

test('distinct pre-admission failures without server IDs each get a fresh notice identity', async () => {
  const runner = new SiteTaskRunner({ start: async () => { throw new TaskSubmissionRejected('site_task_queue_full') }, read: async (id) => task(id), cancel: async () => ({ cancelled: false, status: 'running' }) })
  await runner.run([target]); const old = runner.snapshot()
  runner.acknowledgeResults(old)
  await runner.run([target]); runner.acknowledgeResults(old)
  assert.ok(runner.snapshot()[0].resultNotice?.identity)
  assert.notEqual(runner.snapshot()[0].resultNotice?.identity, old[0].resultNotice?.identity)
  assert.equal(observation.siteTaskNoticeState(runner.snapshot(), channels, healthy).expanded, true)
})
