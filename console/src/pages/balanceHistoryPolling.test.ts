import assert from 'node:assert/strict'
import test from 'node:test'
import { startBalanceHistoryPolling } from './balanceHistoryPolling.ts'

function environment() {
  let now = 0
  let id = 0
  const callbacks = new Map<number, { at: number; run: () => void }>()
  const listeners = new Set<() => void>()
  const visibility = { hidden: false, addEventListener: (_: string, fn: () => void) => { listeners.add(fn) }, removeEventListener: (_: string, fn: () => void) => { listeners.delete(fn) } }
  const timers = {
    setTimeout: (run: () => void, delay: number) => { const next = ++id; callbacks.set(next, { at: now + delay, run }); return next },
    clearTimeout: (key: number) => { callbacks.delete(key) },
  }
  const advance = (ms: number) => {
    const until = now + ms
    while (true) {
      const next = [...callbacks].filter(([, entry]) => entry.at <= until).sort((a, b) => a[1].at - b[1].at)[0]
      if (!next) break
      callbacks.delete(next[0]); now = next[1].at; next[1].run()
    }
    now = until
  }
  return { visibility, timers, advance, show: () => { visibility.hidden = false; listeners.forEach((fn) => fn()) }, pending: () => callbacks.size, listeners }
}

const settle = async () => { await Promise.resolve(); await Promise.resolve(); await Promise.resolve() }

test('open stats refreshes balance on a visible minute and on return, without repeated hidden requests', async () => {
  const env = environment()
  let reads = 0
  const results: number[] = []
  const poll = startBalanceHistoryPolling(async () => ++reads, (value) => results.push(value), () => {}, env)
  assert.equal(reads, 0, 'the page already owns the initial request')
  env.advance(60_000); await settle()
  assert.deepEqual(results, [1])
  env.visibility.hidden = true
  env.advance(120_000); await settle()
  assert.equal(reads, 1)
  env.show(); await settle()
  assert.deepEqual(results, [1, 2])
  poll.stop()
  assert.equal(env.pending(), 0)
  assert.equal(env.listeners.size, 0)
})

test('timeouts end a stalled read and a late response cannot replace a newer balance', async () => {
  const env = environment()
  const pending: { signal: AbortSignal; resolve: (value: number) => void }[] = []
  const values: number[] = []
  const errors: string[] = []
  const poll = startBalanceHistoryPolling((signal) => new Promise<number>((resolve) => pending.push({ signal, resolve })), (value) => values.push(value), (error) => errors.push(error), env)
  poll.refresh(); poll.refresh()
  assert.equal(pending.length, 1, 'no overlapping read')
  env.advance(12_000)
  assert.equal(pending[0].signal.aborted, true)
  assert.equal(errors.length, 1)
  poll.refresh()
  pending[1].resolve(2); await settle()
  pending[0].resolve(1); await settle()
  assert.deepEqual(values, [2])
  poll.stop()
})

test('stopping cancels in-flight work and rejects post-unmount results', async () => {
  const env = environment()
  let resolve!: (value: number) => void
  let signal!: AbortSignal
  const values: number[] = []
  const poll = startBalanceHistoryPolling((input) => { signal = input; return new Promise<number>((done) => { resolve = done }) }, (value) => values.push(value), () => {}, env)
  poll.refresh(); poll.stop(); resolve(7); await settle()
  assert.equal(signal.aborted, true)
  assert.deepEqual(values, [])
  assert.equal(env.pending(), 0)
})

test('manual refresh supersedes both old polling errors and old polling successes', async () => {
  const env = environment()
  let version = 1
  let resolve!: (value: number) => void
  const values: number[] = [], errors: string[] = []
  const poll = startBalanceHistoryPolling(() => new Promise<number>((done) => { resolve = done }), (value) => values.push(value), (message) => errors.push(message), { ...env, version: () => version })
  poll.refresh(); version++
  env.advance(12_000)
  assert.deepEqual(errors, [], 'old timeout must not mark a newer manual snapshot as failed')
  resolve(1); await settle()
  assert.deepEqual(values, [])
  poll.refresh(); resolve(2); await settle()
  assert.deepEqual(values, [2])
  poll.stop()
})

// Overlapping a foreground read could publish old balance over its result.
test('visible polling waits for a foreground read and resumes without overlapping it', async () => {
  const env = environment()
  let busy = true, reads = 0
  const values: number[] = []
  const poll = startBalanceHistoryPolling(async () => ++reads, (value) => values.push(value), () => {}, { ...env, canRead: () => !busy })
  env.show(); env.advance(60_000); await settle()
  assert.equal(reads, 0)
  busy = false
  env.show(); await settle()
  assert.deepEqual(values, [1])
  poll.stop()
  assert.equal(env.pending(), 0)
})
