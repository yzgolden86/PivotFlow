import assert from 'node:assert/strict'
import test from 'node:test'
import { ConnectPreferencesStore } from './connectPreferences.ts'

class MemoryStorage {
  raw: string | null = null
  getItem() { return this.raw }
  setItem(_key: string, value: string) { this.raw = value }
}

const defaults = { tokenId: 0, client: 'codex', shell: 'powershell', gatewayRoot: '', model: '' }

test('restores only valid nonsecret client choices and normalizes gateway API suffix', () => {
  const storage = new MemoryStorage()
  const store = new ConnectPreferencesStore(storage)
  const selected = { tokenId: 7002, client: 'claude' as const, shell: 'bash' as const, gatewayRoot: 'https://personal.example.invalid/gateway/v1/', model: 'a-second-model', secret: 'private-test-value', token: 'private-test-value', artifacts: ['private-test-value'] }
  store.write(selected)
  assert.deepEqual(new ConnectPreferencesStore(storage).read(), { tokenId: 7002, client: 'claude', shell: 'bash', gatewayRoot: 'https://personal.example.invalid/gateway', model: 'a-second-model' })
  assert.equal(storage.raw?.includes('private-test-value'), false)
})

test('storage rejection retains current choices in memory and returns independent values', () => {
  const store = new ConnectPreferencesStore({ getItem() { throw new Error('denied') }, setItem() { throw new Error('full') } })
  store.write({ ...defaults, client: 'gemini', shell: 'bash', tokenId: 7001, model: 'selected-model' })
  const selected = store.read()
  assert.equal(selected.tokenId, 7001)
  assert.equal(selected.client, 'gemini')
  selected.model = 'mutated'
  assert.equal(store.read().model, 'selected-model')
})

test('corrupt JSON, unsupported enums, unsafe IDs and credential-bearing gateway addresses use safe defaults', () => {
  const storage = new MemoryStorage()
  storage.raw = '{broken'
  assert.deepEqual(new ConnectPreferencesStore(storage).read(), defaults)
  storage.raw = JSON.stringify({ tokenId: -1, client: 'unknown', shell: 'cmd', gatewayRoot: 'https://username:password@example.invalid/?secret=value', model: 'bad\u0000model' })
  assert.deepEqual(new ConnectPreferencesStore(storage).read(), defaults)
  storage.raw = JSON.stringify({ tokenId: 9007199254740992, client: 'codex', shell: 'powershell', gatewayRoot: 'http://example.invalid/#private', model: 'x'.repeat(2049) })
  assert.deepEqual(new ConnectPreferencesStore(storage).read(), defaults)
})

test('saved Gemini gateway validation follows the existing remote HTTPS requirement', () => {
  const store = new ConnectPreferencesStore()
  store.write({ ...defaults, client: 'gemini', gatewayRoot: 'http://remote.example.invalid' })
  assert.equal(store.read().gatewayRoot, '')
  store.write({ ...defaults, client: 'gemini', gatewayRoot: 'http://127.0.0.1:8080/v1beta' })
  assert.equal(store.read().gatewayRoot, 'http://127.0.0.1:8080')
})
