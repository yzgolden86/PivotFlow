import test from 'node:test'
import assert from 'node:assert/strict'
import { apiMutation } from './api.ts'

test('refresh failure preserves HTTP status and recovery data for a safe actionable UI', async () => {
 const fetchBefore=globalThis.fetch
 const storageBefore=Object.getOwnPropertyDescriptor(globalThis,'localStorage')
 Object.defineProperty(globalThis,'localStorage',{configurable:true,value:{getItem:(key:string)=>key==='pivotflow_token'?'synthetic-oauth-session':null}})
 globalThis.fetch=async()=>Response.json({success:false,error:'synthetic recovery failure',data:{credential_state:'save_pending',credential_saved:false}},{status:503})
 try {
  const error=await apiMutation('/admin/channels/1/codex-credential/refresh',{recover_only:true}).then(()=>null,reason=>reason as Error & {status?:number;data?:unknown})
  assert.equal(error?.status,503)
  assert.deepEqual(error?.data,{credential_state:'save_pending',credential_saved:false})
 } finally {
  globalThis.fetch=fetchBefore
  if(storageBefore) Object.defineProperty(globalThis,'localStorage',storageBefore);else Reflect.deleteProperty(globalThis,'localStorage')
 }
})
