import test from 'node:test'
import assert from 'node:assert/strict'
import { boundedOAuthRead, mergeOAuthModelDraft } from './channelOAuthDraft.ts'

const base=[{model:'old'}]
const latest=[{model:'old'},{model:'new'}]
test('untouched model draft adopts the reconciled catalogue without needing to reset other form fields',()=>{
 const result=mergeOAuthModelDraft(base,[{model:'old',disabled:false}],new Set([0]),latest)
 assert.equal(result.conflict,false);assert.deepEqual(result.models,[{model:'old'},{model:'new'}]);assert.deepEqual([...result.selected],[0,1])
})
test('manual model changes and a changed server catalogue require an explicit choice',()=>{
 const result=mergeOAuthModelDraft(base,[{model:'old',redirect_model:'my-upstream'}],new Set([0]),latest)
 assert.equal(result.conflict,true);assert.deepEqual(result.models,[{model:'old',redirect_model:'my-upstream'}])
})
test('a manual checkbox restriction is a real draft edit',()=>{
 const result=mergeOAuthModelDraft(latest,latest,new Set([0]),[{model:'old'},{model:'new'},{model:'more'}])
 assert.equal(result.conflict,true)
})
test('an unchanged server preserves the current custom draft',()=>{
 const result=mergeOAuthModelDraft(base,[{model:'mine'}],new Set([0]),base)
 assert.equal(result.conflict,false);assert.deepEqual(result.models,[{model:'mine'}])
})
test('configuration read deadline rejects even when abort does not settle transport',async(t)=>{
 t.mock.timers.enable({apis:['setTimeout']})
 const request=boundedOAuthRead(()=>new Promise(()=>{}))
 const rejected=assert.rejects(request,/超时/u)
 t.mock.timers.tick(12000);await rejected
})
test('cancelled configuration read cannot publish a late transport result',async()=>{
 const controller=new AbortController()
 let finish!:(value:string)=>void
 const request=boundedOAuthRead(()=>new Promise<string>((resolve)=>{finish=resolve}),controller.signal)
 await Promise.resolve()
 const rejected=assert.rejects(request,{name:'AbortError'})
 controller.abort();await rejected;finish('late configuration')
})
