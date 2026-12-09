import {test} from 'node:test';
import assert from 'node:assert/strict';
import {verifyRequest,createTransferRequestGuard} from './transfer_policy.mjs';
const expected=[{id:'early',role:'user',source:{kind:'user'},content:[{type:'text',text:'early '+ 'middle '.repeat(10000)+' late'}]}, {id:'result',role:'tool',source:{kind:'tool',callId:'call'},toolCallId:'call',content:[{type:'text',text:'tool-result '+ 'retained '.repeat(2000)}]}];
const request=()=>({provider:'local',model:'selected',messages:[{id:'system',role:'system',content:[{type:'text',text:'current instructions'}]},...structuredClone(expected),{id:'new',role:'user',content:[{type:'text',text:'followup once'}]}],tools:[{name:'current-tool',parameters:{type:'object'}}]});
test('exact imported content and current prompt/tools fit',()=>assert.ok(verifyRequest(request(),expected,['local','selected'],1047552,2048)>80000));
for(const [name,mutate] of [
 ['pruned result',r=>{r.messages[2].content[0].text='shortened';}],
 ['missing early text',r=>{r.messages.splice(1,1);}],
 ['duplicate history',r=>{r.messages.push(structuredClone(expected[0]));}],
 ['reordered history',r=>{[r.messages[1],r.messages[2]]=[r.messages[2],r.messages[1]];}],
 ['different route',r=>{r.provider='cloud-fallback';}],
]) test(`refuse ${name} before dispatch`,()=>{const r=request();mutate(r);assert.throws(()=>verifyRequest(r,expected,['local','selected'],1047552,2048),/Full transfer refused/);});
for(const capacity of [undefined,0,4096]) test(`refuse unknown/small capacity ${capacity}`,()=>assert.throws(()=>verifyRequest(request(),expected,['local','selected'],capacity,2048),/context capacity/));
test('current tools and instructions count toward budget',()=>{const r=request();r.tools=[{name:'large',description:'x'.repeat(1047552)}];assert.throws(()=>verifyRequest(r,expected,['local','selected'],1047552,2048),/context capacity/);});

test('native child dispatch is independent, while subsequent parent calls remain strict',async()=>{
 let prepared=0,dispatched=0;
 const guard=createTransferRequestGuard({llm:{prepareCall:async()=>{prepared++;return {context:{contextWindow:1047552},config:{maxTokens:2048}};}}},'parent',expected,['local','selected']);
 const next=async function*(){dispatched++;yield 'sent';};
 const consume=async stream=>{for await(const _ of stream) { /* consume adapter output */ }};
 await consume(guard({sessionId:'native-child',provider:'child-route',model:'child-model',messages:[]},next));
 assert.equal(prepared,0); assert.equal(dispatched,1);
 await consume(guard({...request(),sessionId:'parent'},next));
 assert.equal(dispatched,2);
 for(const change of [r=>{r.messages.splice(1,1);},r=>{r.model='changed';}]) {
  const parent={...request(),sessionId:'parent'};change(parent);
  await assert.rejects(consume(guard(parent,next)),/Full transfer refused/);
 }
 assert.equal(dispatched,2);
});
