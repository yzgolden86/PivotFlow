import assert from 'node:assert/strict'
import test from 'node:test'
import { createReadRefreshGate } from './checkinReadLifecycle.ts'

test('a completed account task cannot start page reads after unmount and StrictMode remount restores them', () => {
  const gate = createReadRefreshGate()
  let reads = 0
  const cleanup = gate.mount()
  cleanup()
  assert.equal(gate.refresh(() => { reads++ }), false)
  assert.equal(reads, 0)
  const remount = gate.mount()
  assert.equal(gate.refresh(() => { reads++ }), true)
  assert.equal(reads, 1)
  remount()
  assert.equal(gate.refresh(() => { reads++ }), false)
  assert.equal(reads, 1)
})
