// Opt-in contract fixture: real installed persistence API, scratch sessions only.
import {readFile,realpath,mkdtemp,writeFile,rm} from 'node:fs/promises';
import {createRequire} from 'node:module';
import {pathToFileURL} from 'node:url';
import {join} from 'node:path';
import {tmpdir} from 'node:os';
import {createHash,randomUUID} from 'node:crypto';
import assert from 'node:assert/strict';
import {seedFromExport} from './transfer_seed.mjs';
import {importTransfer} from './transfer_import.mjs';
let entry=await realpath(process.argv[2]);
const wrapper=await readFile(entry,'utf8');
if(wrapper.startsWith('#!/bin/sh')) entry=wrapper.match(/^exec \S*node\s+(\S+)\s+"\$@"$/m)?.[1];
assert.ok(entry,'supported installed Node entry required');
const require=createRequire(entry), load=name=>import(pathToFileURL(require.resolve(name)).href);
const sdk=await load('@deepseek-ai/dsh-session');
const {Context}=await load('@deepseek-ai/cordis');
const persistence=await load('@deepseek-ai/dsh-session-persistence-jsonl');
const root=await mkdtemp(join(tmpdir(),'ao-transfer-crash-'));
const ctx=new Context(), fiber=ctx.plugin(persistence,{root:join(root,'sessions')});
await fiber.await();
const service=ctx.get('sessionPersistence');
try {
 const raw=Buffer.from('immutable synthetic source\n');
 const exported={version:1,harness:'claude-code',workspace:root,rawSource:raw.toString('base64'),digest:createHash('sha256').update(raw).digest('hex'),messages:[
  {id:'u',role:'user',timestamp:'2026-12-09T00:00:00Z',blocks:[{type:'text',text:'retained question'}]},
  {id:'a',role:'assistant',timestamp:'2026-12-09T00:00:01Z',blocks:[{type:'text',text:'settled answer'}]},
 ]};
 for(const point of ['created','partial','flushed','conflict']) {
  const child=randomUUID(), seed=seedFromExport(exported,child,sdk.Session,sdk.buildForkSeed,sdk.SessionSeq);
  const bundle=Buffer.from(JSON.stringify({child,export:exported}));
  const path=join(root,child+'.json'); await writeFile(path,bundle);
  const request={child,cwd:root,stagingRoot:root,bundle:path,bundleDigest:createHash('sha256').update(bundle).digest('hex')};
  const prefix=seed.events.slice(0,point==='created'?0:point==='partial'?4:seed.events.length);
  if(point==='conflict') prefix[0]={...prefix[0],time:1};
  const writer=await service.create(seed.header,{inheritedEventCount:seed.inheritedEventCount});
  if(point!=='created') { await writer.append(prefix); await writer.flush(); }
  await writer.close();
  const location=service.locate(seed.header);
  const before=point==='partial'?await readFile(location.path):undefined;
  if(point==='partial') {
   await assert.rejects(importTransfer(request,service,sdk),/corrupt|end-seed/);
   assert.deepEqual(await readFile(location.path),before);
   console.log('native incomplete child refused without mutation'); continue;
  }
  if(point==='conflict') await assert.rejects(importTransfer(request,service,sdk),/left untouched/);
  else {
   const first=await importTransfer(request,service,sdk);
   assert.deepEqual(await importTransfer(request,service,sdk),first);
  }
  const reader=await service.open(child,'read');
  const saved=await reader.read(); await reader.close();
  assert.deepEqual(saved.events,point==='conflict'?prefix:seed.events);
  assert.deepEqual(await readFile(path),bundle);
  console.log('native retry boundary passed: '+point);
 }
} finally {await fiber.dispose(); await rm(root,{recursive:true,force:true});}
