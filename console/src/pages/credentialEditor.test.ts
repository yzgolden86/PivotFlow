import assert from 'node:assert/strict'
import test from 'node:test'
import { CredentialEditorVerification, credentialConflict, credentialPayload } from './credentialEditor.ts'

const payload = () => ({ credential_type: 'access_token', credential: { access_token: 'synthetic-access', refresh_token: 'synthetic-refresh', expires_at: 1234567890000 } })
const verified = { credential_type: 'access_token', credential_generation: 'synthetic-generation', routing_key_available: false, model_count: 0 }

test('save forwards generation with the exact verified payload, without changing token values', () => {
  const editor = new CredentialEditorVerification()
  const input = payload()
  const ticket = editor.begin(7, input)
  assert.equal(editor.accept(ticket, verified), true)
  const patch = editor.patch(7, payload())
  assert.deepEqual(patch, { ...payload(), credential_generation: verified.credential_generation })
  input.credential.access_token = 'synthetic-changed'
  assert.equal(editor.patch(7, input), null)
  assert.equal(editor.patch(8, payload()), null)
})

test('input change invalidates both saved verification and a late response', () => {
  const editor = new CredentialEditorVerification()
  const old = editor.begin(7, payload())
  editor.invalidate()
  assert.equal(editor.accept(old, verified), false)
  assert.equal(editor.patch(7, payload()), null)
  const current = editor.begin(7, payload())
  assert.equal(editor.accept(current, verified), true)
  editor.invalidate()
  assert.equal(editor.patch(7, payload()), null)
})

test('opening another account or verifying again rejects an earlier success/error/finally', () => {
  const editor = new CredentialEditorVerification()
  const first = editor.begin(7, payload())
  const second = editor.begin(8, payload())
  assert.equal(editor.isCurrent(first), false)
  assert.equal(editor.accept(first, verified), false)
  assert.equal(editor.accept(second, verified), true)
  assert.equal(editor.patch(7, payload()), null)
  editor.invalidate()
  assert.equal(editor.isCurrent(second), false)
})

test('409 credential conflict requires new verification and missing generation cannot save', () => {
  const editor = new CredentialEditorVerification()
  const ticket = editor.begin(7, payload())
  assert.equal(editor.accept(ticket, verified), true)
  assert.equal(credentialConflict(new Error('credential_conflict')), true)
  assert.equal(credentialConflict(new Error('credential_conflict: changed')), true)
  assert.equal(credentialConflict(new Error('rate_limited')), false)
  editor.invalidate()
  assert.equal(editor.patch(7, payload()), null)
  const next = editor.begin(7, payload())
  assert.equal(editor.accept(next, { ...verified, credential_generation: '' }), false)
  assert.equal(editor.patch(7, payload()), null)
})

test('Sub2API payload includes refresh and numeric expiry, blank expiry clears a stale timestamp', () => {
  const form = { credential_type: 'access_token' as const, credential: 'synthetic-access', username: '', password: '', user_id: 0, refresh_token: ' synthetic-refresh ', expires_at: '1234567890000' }
  assert.deepEqual(credentialPayload(form, 'sub2api'), payload().credential)
  assert.deepEqual(credentialPayload({ ...form, expires_at: '' }, 'sub2api'), { access_token: 'synthetic-access', refresh_token: 'synthetic-refresh' })
})
