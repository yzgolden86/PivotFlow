import test from 'node:test'
import assert from 'node:assert/strict'
import { endWebSession } from './sessionActions.ts'

type Fetcher = typeof fetch
async function browser(fetcher:Fetcher, run:(values:Map<string,string>)=>Promise<void>, denied?:'read'|'remove') {
  const descriptor=Object.getOwnPropertyDescriptor(globalThis,'localStorage')
  const originalFetch=globalThis.fetch
  const values=new Map([['pivotflow_token','old-synthetic-session'],['pivotflow_token_expiry','2000000000000'],['pivotflow_web_role','admin']])
  Object.defineProperty(globalThis,'localStorage',{configurable:true,value:{getItem:(key:string)=>{if(denied==='read')throw Error('blocked');return values.get(key)??null},removeItem:(key:string)=>{if(denied==='remove')throw Error('blocked');values.delete(key)}}})
  globalThis.fetch=fetcher
  try{await run(values)}finally{globalThis.fetch=originalFetch;if(descriptor)Object.defineProperty(globalThis,'localStorage',descriptor);else Reflect.deleteProperty(globalThis,'localStorage')}
}
const confirmed=()=>Response.json({success:true,data:{revoked:true}})

for(const kind of ['current','all-admin'] as const) {
  test(`${kind} clears the captured local session only after server durable confirmation`,async()=>{
    const requests:Array<{path:string,init?:RequestInit}>=[]
    await browser(async(path,init)=>{requests.push({path:String(path),init});return confirmed()},async(values)=>{
      assert.equal(await endWebSession(kind),'ended')
      assert.equal(values.has('pivotflow_token'),false)
      assert.equal(values.has('pivotflow_token_expiry'),false)
      assert.equal(values.has('pivotflow_web_role'),false)
      assert.equal(requests.length,1)
      assert.equal(requests[0].path,kind==='current'?'/logout':'/admin/sessions/revoke-all')
      assert.equal(requests[0].init?.method,'POST')
      assert.deepEqual(requests[0].init?.headers,{Authorization:'Bearer old-synthetic-session'})
    })
  })
}

for(const [label,response] of [
  ['503',()=>Response.json({success:false,error:'database unavailable'},{status:503})],
  ['malformed',()=>new Response('not JSON')],
  ['unconfirmed',()=>Response.json({success:true,data:{message:'just an unverified message'}})],
] as const) {
  test(`logout ${label} preserves retryable identity`,async()=>{
    await browser(async()=>response(),async(values)=>{
      await assert.rejects(endWebSession('current'),/退出未完成/u)
      assert.equal(values.get('pivotflow_token'),'old-synthetic-session')
      assert.equal(values.get('pivotflow_web_role'),'admin')
    })
  })
}

test('late successful logout of an older session leaves the new browser identity intact',async()=>{
  let reply!:(response:Response)=>void
  await browser(async()=>new Promise<Response>((resolve)=>{reply=resolve}),async(values)=>{
    const request=endWebSession('current')
    values.set('pivotflow_token','new-synthetic-session')
    reply(confirmed())
    assert.equal(await request,'changed')
    assert.equal(values.get('pivotflow_token'),'new-synthetic-session')
    assert.equal(values.get('pivotflow_web_role'),'admin')
  })
})

test('cancelled logout observer never clears a session when an ignored-abort transport responds late',async()=>{
  let reply!:(response:Response)=>void
  await browser(async()=>new Promise<Response>((resolve)=>{reply=resolve}),async(values)=>{
    const controller=new AbortController()
    const request=endWebSession('current',controller.signal)
    const rejected=assert.rejects(request,{name:'AbortError'})
    controller.abort();await rejected
    reply(confirmed());await new Promise<void>((resolve)=>setImmediate(resolve))
    assert.equal(values.get('pivotflow_token'),'old-synthetic-session')
  })
})

test('deadline ends a hung logout without clearing or applying late success',async()=>{
  let reply!:(response:Response)=>void
  const originalTimeout=globalThis.setTimeout
  globalThis.setTimeout=((fn:()=>void,delay?:number)=>originalTimeout(fn,delay===12000?10:delay)) as typeof setTimeout
  try{
    await browser(async()=>new Promise<Response>((resolve)=>{reply=resolve}),async(values)=>{
      await assert.rejects(endWebSession('current'),/退出未完成.*结果未确认/u)
      reply(confirmed());await new Promise<void>((resolve)=>setImmediate(resolve))
      assert.equal(values.get('pivotflow_token'),'old-synthetic-session')
    })
  }finally{globalThis.setTimeout=originalTimeout}
})

test('denied session reads are explicit and never send an unidentified revoke',async()=>{
  let writes=0
  await browser(async()=>{writes++;return confirmed()},async()=>{
    await assert.rejects(endWebSession('current'),/站点存储/u)
    assert.equal(writes,0)
  },'read')
})

test('confirmed server logout with denied local cleanup exposes a recoverable storage error',async()=>{
  await browser(async()=>confirmed(),async(values)=>{
    await assert.rejects(endWebSession('current'),/服务器已确认退出.*站点存储/u)
    assert.equal(values.get('pivotflow_token'),'old-synthetic-session')
  },'remove')
})
