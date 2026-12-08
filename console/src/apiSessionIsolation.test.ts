import test from 'node:test'
import assert from 'node:assert/strict'
import { apiRequest } from './api.ts'

async function transport(run: (values: Map<string,string>, reply: (value: Response) => void, redirects: string[]) => Promise<void>) {
  const originalFetch = globalThis.fetch
  const storageDescriptor = Object.getOwnPropertyDescriptor(globalThis, 'localStorage')
  const windowDescriptor = Object.getOwnPropertyDescriptor(globalThis, 'window')
  const values = new Map([['pivotflow_token','old-synthetic-session'],['pivotflow_token_expiry',String(Date.now()+60000)],['pivotflow_web_role','admin']])
  const redirects: string[] = []
  let reply!: (value: Response) => void
  Object.defineProperty(globalThis, 'localStorage', { configurable:true, value:{getItem:(key:string)=>values.get(key)??null,removeItem:(key:string)=>values.delete(key)} })
  Object.defineProperty(globalThis, 'window', { configurable:true, value:{location:{pathname:'/web/console/',search:'',hash:'#/connect',replace:(value:string)=>redirects.push(value)}} })
  globalThis.fetch = async () => new Promise<Response>((resolve)=>{reply=resolve})
  try { await run(values, (value)=>reply(value), redirects) }
  finally {
    globalThis.fetch = originalFetch
    if(storageDescriptor) Object.defineProperty(globalThis,'localStorage',storageDescriptor);else Reflect.deleteProperty(globalThis,'localStorage')
    if(windowDescriptor) Object.defineProperty(globalThis,'window',windowDescriptor);else Reflect.deleteProperty(globalThis,'window')
  }
}

test('late 401 for the old session cannot erase or redirect a newer browser login',async()=>{
  await transport(async(values,reply,redirects)=>{
    const request=apiRequest('/admin/synthetic-read');const rejected=assert.rejects(request)
    values.set('pivotflow_token','new-synthetic-session')
    reply(new Response('expired',{status:401}));await rejected
    assert.equal(values.get('pivotflow_token'),'new-synthetic-session')
    assert.equal(values.get('pivotflow_web_role'),'admin')
    assert.deepEqual(redirects,[])
  })
})

test('late successful data for an old browser identity is not published under a newer session',async()=>{
  await transport(async(values,reply,redirects)=>{
    const request=apiRequest('/admin/synthetic-read')
    values.set('pivotflow_token','new-synthetic-session')
    reply(Response.json({success:true,data:{private_value:'old-identity-only'}}))
    await assert.rejects(request,/会话已变化/u)
    assert.deepEqual(redirects,[])
  })
})

test('explicit 401 for the unchanged current session still clears and redirects',async()=>{
  await transport(async(values,reply,redirects)=>{
    const request=apiRequest('/admin/synthetic-read');const rejected=assert.rejects(request,/登录状态已失效/u)
    reply(new Response('expired',{status:401}));await rejected
    assert.equal(values.has('pivotflow_token'),false)
    assert.equal(values.has('pivotflow_web_role'),false)
    assert.equal(redirects.length,1)
  })
})
