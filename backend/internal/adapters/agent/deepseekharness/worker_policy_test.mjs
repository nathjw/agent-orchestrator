import {test} from 'node:test';
import assert from 'node:assert/strict';
import {mkdtempSync,writeFileSync,rmSync} from 'node:fs';
import {tmpdir} from 'node:os';
import {join} from 'node:path';
import {installPolicy} from './worker_policy.mjs';

test('policy preserves native defaults, scopes roots, and snapshots changes once per turn', async()=>{
 const root=mkdtempSync(join(tmpdir(),'ao-policy-'));
 try {
  const selection=join(root,'selection.json');
  const choose=mode=>writeFileSync(selection,JSON.stringify({mode}));
  choose('');
  const hooks={}, grants=new Map(), modes=new WeakMap(), approvals=new WeakMap();
  const ctx={on:(name,handler)=>{hooks[name]=handler;},sandboxPolicy:{resolve:({session})=>({mode:modes.get(session)??'read-only'}),registerWritableRoot:(session,dir)=>{grants.set(session,dir);return()=>grants.delete(session);}},approval:{config:{policy:'never'},overrideOf:session=>approvals.get(session)}};
  installPolicy(ctx,{selection,additionalWritableRoots:['artifact']},(session,mode)=>modes.set(session,mode),(session,policy)=>approvals.set(session,policy));
  const agent={session:{header:{}}}, child={session:{header:{origin:'subagent'}}};
  hooks['agent/created']({agent}); hooks['agent/created']({agent:child});
  assert.equal(grants.get(agent.session),'artifact'); assert.equal(grants.has(child.session),false);
  assert.equal(modes.has(agent.session),false);assert.equal(approvals.has(agent.session),false);
  const step=turn=>hooks['agent/pre-step']({agent,turn},async()=>42);
  choose('workspace-write');assert.equal(await step(1),42);
  assert.equal(modes.get(agent.session),'workspace-write'); assert.equal(approvals.get(agent.session),'ask');
  choose('danger-full-access');await step(1);assert.equal(modes.get(agent.session),'workspace-write');
  await step(2);assert.equal(modes.get(agent.session),'danger-full-access');
  choose('');await step(3);assert.equal(modes.get(agent.session),'danger-full-access');
  choose('bogus');await assert.rejects(step(4),/Invalid AO DSH/);
  hooks['agent/disposed']({agent});assert.equal(grants.size,0);
 } finally {rmSync(root,{recursive:true,force:true});}
});
