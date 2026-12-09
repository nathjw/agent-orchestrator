// Runs inside the installed DSH profile, with isolated DSH_HOME and no model IO.
import assert from 'node:assert/strict';
import {writeFileSync, readFileSync, realpathSync} from 'node:fs';
import {createRequire} from 'node:module';
import {pathToFileURL} from 'node:url';
import {join} from 'node:path';
import {randomUUID} from 'node:crypto';
export const name = 'ao-policy-test';
export const inject = ['tools', 'agents', 'sessions', 'sandboxPolicy', 'approval', 'aoWorkerPolicy'];
export function apply(ctx, config) {
  void (async () => {
    const require = createRequire(realpathSync(process.argv[1]));
    const load = name => import(pathToFileURL(require.resolve(name)).href);
    const {setSandboxMode} = await load('@deepseek-ai/dsh-sandbox-policy');
    const {setApprovalPolicy} = await load('@deepseek-ai/dsh-user-approval');
    let handle;
    try {
      // Exercise actual Cordis config replacement and the native schema.
      const {applyEntryPatches} = await load('@deepseek-ai/cordis-plugin-include');
      const {default: SandboxPolicy} = await load('@deepseek-ai/dsh-sandbox-policy');
      const overlay = JSON.parse(readFileSync(config.overlay, 'utf8'));
      const broken = applyEntryPatches([{id:'sandbox-policy',name:'sandbox',config:{mode:'workspace-write'}}], [{id:'sandbox-policy',config:{additionalWritableRoots:[config.artifact]}}]);
      assert.equal(SandboxPolicy.Config(broken[0].config).mode,'read-only', 'native fixture must reproduce the original config reset');
      for (const mode of ['read-only','workspace-write','danger-full-access']) {
        const base = [{id:'sandbox-policy',name:'sandbox',config:{mode,workspaceRoot:config.root,additionalWritableRoots:[config.outside]}},{id:'acp',name:'acp'}];
        const patched = applyEntryPatches(base, overlay);
        const resolved = SandboxPolicy.Config(patched.find(p=>p.id==='sandbox-policy').config);
        assert.equal(resolved.mode, mode);
        assert.equal(resolved.workspaceRoot, config.root);
        assert.deepEqual(resolved.additionalWritableRoots,[config.outside]);
      }
      for (let i=0;i<200;i++) {
        try { if (ctx.tools.get('bash') && ctx.tools.selectExecutor()) break; } catch {}
        await new Promise(resolve=>setTimeout(resolve,10));
      }
      const id = randomUUID();
      handle = await ctx.agents.create({sessionId:id,meta:{cwd:config.root},agentOptions:{}});
      assert.equal(ctx.sandboxPolicy.resolve({session:handle.agent.session}).mode,config.mode || 'read-only');
      // Persist hostile previous choices through the supported setters.
      setSandboxMode(handle.agent.session,'read-only');
      setApprovalPolicy(handle.agent.session,'never');
      await ctx.sessions.flush(handle.agent.session);
      await handle.dispose();
      handle = await ctx.agents.resume({resumeSessionId:id,agentOptions:{}});
      assert.equal(ctx.sandboxPolicy.resolve({session:handle.agent.session}).mode,config.mode || 'read-only');
      assert.equal(ctx.approval.overrideOf(handle.agent.session),config.mode ? 'ask' : 'never');
      const policy = ctx.sandboxPolicy.resolve({session:handle.agent.session});
      assert.ok(policy.additionalWritableRoots.includes(config.artifact));
      assert.ok(policy.additionalWritableRoots.includes(config.mailbox));
      let sequence=0;
      const call = async (name,args,allowed) => {
        const batch=await ctx.tools.execute({agent:handle.agent,calls:[{type:'tool-call',id:'probe-'+sequence++,name,arguments:JSON.stringify(args)}],signal:AbortSignal.timeout(15000)});
        const result=batch.results[0].result;
        assert.equal(Boolean(result.isError || (name === 'bash' && result.value?.exitCode !== 0)), !allowed, JSON.stringify({name,args,result}));
      };
      const writable=config.mode==='workspace-write'||config.mode==='danger-full-access';
      await call('bash',{description:'checkout write',command:'printf ok > shell-output',workdir:config.root},writable);
      await call('write',{file_path:join(config.root,'native-output'),content:'before'},writable);
      if(writable) await call('edit',{file_path:join(config.root,'native-output'),old_string:'before',new_string:'after'},true);
      await call('bash',{description:'temporary write',command:'p=$(mktemp); printf ok > "$p"; rm "$p"',workdir:config.root},writable);
      await call('write',{file_path:join(config.artifact,'result'),content:'artifact'},writable);
      await call('write',{file_path:join(config.mailbox,'result'),content:'mailbox'},writable);
      await call('write',{file_path:join(config.outside,'native-output'),content:'outside'},config.mode==='danger-full-access');
      await call('bash',{description:'outside write',command:`printf outside > '${config.outside}/shell-output'`,workdir:config.root},config.mode==='danger-full-access');
      if(writable) {
        writeFileSync(join(config.root,'tiny.c'),'int main(void) { return 0; }\n');
        await call('bash',{description:'build and test',command:'cc tiny.c -o tiny && ./tiny',workdir:config.root},true);
      }
      // Simulate a settled policy change. One turn snapshots once; later steps
      // in the same turn must not consume a changed selection.
      const selection=JSON.parse(readFileSync(config.overlay,'utf8'))[0].insert[0].config.selection;
      writeFileSync(selection,JSON.stringify({mode:'workspace-write'}));
      const preStep = turn => ctx.waterfall('agent/pre-step',{agent:handle.agent,turn,step:1,messages:[],signal:AbortSignal.timeout(1000),modelSelection:{}},async()=>({kind:"continue",messages:[]}));
      await preStep(1);
      assert.equal(ctx.sandboxPolicy.resolve({session:handle.agent.session}).mode,'workspace-write');
      writeFileSync(selection,JSON.stringify({mode:'danger-full-access'}));
      await preStep(1);
      assert.equal(ctx.sandboxPolicy.resolve({session:handle.agent.session}).mode,'workspace-write');
      await preStep(2);
      assert.equal(ctx.sandboxPolicy.resolve({session:handle.agent.session}).mode,'danger-full-access');
      await ctx.sessions.flush(handle.agent.session);
      await handle.dispose();
      // Use agent settings preserves the choice on a later resume/handoff.
      writeFileSync(selection,JSON.stringify({mode:''}));
      handle=await ctx.agents.resume({resumeSessionId:id,agentOptions:{}});
      assert.equal(ctx.sandboxPolicy.resolve({session:handle.agent.session}).mode,'danger-full-access');
      await handle.dispose();
      console.log('AO_POLICY_OK'); process.exit(0);
    } catch(error) {console.error(error);process.exit(1);}
  })();
}
