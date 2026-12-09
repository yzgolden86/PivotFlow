import test from 'node:test'
import assert from 'node:assert/strict'
import { parseOAuthRecovery, oauthRecoveryFailure } from './channelOAuthRecovery.ts'

test('durable known pending permits storage recovery and disables a new exchange', () => {
  assert.deepEqual(parseOAuthRecovery({credential_state:'save_pending',credential_saved:false,can_refresh:false,can_recover:true}),{kind:'save_pending',saved:false,canRefresh:false,canRecover:true})
})
test('unknown result exposes no exchange or candidate-recovery permission', () => {
  assert.deepEqual(parseOAuthRecovery({credential_state:'unknown',credential_saved:false,can_refresh:false,can_recover:false}),{kind:'unknown',saved:false,canRefresh:false,canRecover:false})
})
test('inconsistent and future status contracts fail closed instead of enabling a refresh', () => {
  for (const value of [null,[],{}, {credential_state:'ready'}, {credential_state:'future_state'}, {credential_state:'unknown',credential_saved:false,can_refresh:true,can_recover:false}]) assert.throws(()=>parseOAuthRecovery(value))
})
test('saved credential with ancillary failure keeps an actionable metadata recovery', () => {
  assert.deepEqual(oauthRecoveryFailure({data:{credential_state:'metadata_pending',credential_saved:true,access_token:'synthetic-private',message:'synthetic-private'}}),{kind:'metadata_pending',saved:true,canRefresh:false,canRecover:true})
})
test('unstructured transport failure or false success in error data is unknown and never replayed', () => {
  for (const reason of [new Error('upstream-private-material'), {data:{credential_state:'ready'}}, {data:{credential_state:'new_future_error'}}]) assert.deepEqual(oauthRecoveryFailure(reason),{kind:'unknown',saved:false,canRefresh:false,canRecover:false})
})
