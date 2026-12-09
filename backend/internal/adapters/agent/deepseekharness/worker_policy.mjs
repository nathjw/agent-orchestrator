// Launch-scoped DSH integration. Native policy setters own persisted events;
// AO's selection file only carries the next turn's supervisor choice.
import { readFileSync, realpathSync } from 'node:fs';
import { createRequire } from 'node:module';
import { pathToFileURL } from 'node:url';
export const name = 'ao-worker-policy';
export const inject = ['sandboxPolicy', 'approval'];

export function installPolicy(ctx, config, setSandboxMode, setApprovalPolicy) {
  if (typeof ctx.sandboxPolicy.registerWritableRoot !== 'function') throw new Error('DSH requires session writable-root registration');
  const turns = new WeakMap();
  const grants = new WeakMap();
  const applySelection = agent => {
    const { mode } = JSON.parse(readFileSync(config.selection, 'utf8'));
    if (!['', 'read-only', 'workspace-write', 'danger-full-access'].includes(mode)) throw new Error('Invalid AO DSH policy selection');
    // Empty means Use agent settings, including saved native overrides.
    if (mode) {
      if (ctx.sandboxPolicy.resolve({session: agent.session}).mode !== mode) setSandboxMode(agent.session, mode);
      if ((ctx.approval.overrideOf(agent.session) ?? ctx.approval.config.policy) !== 'ask') setApprovalPolicy(agent.session, 'ask');
    }
  };
  ctx.on('agent/created', ({agent}) => {
    // Native delegated agents own their policy; AO task agents are independent
    // ACP roots, even when they share their parent's checkout.
    if (agent.session.header.origin === 'subagent') return;
    grants.set(agent, config.additionalWritableRoots.map(root => ctx.sandboxPolicy.registerWritableRoot(agent.session, root)));
    applySelection(agent);
  });
  ctx.on('agent/pre-step', async ({agent, turn}, next) => {
    if (grants.has(agent) && turns.get(agent) !== turn) {
      applySelection(agent);
      turns.set(agent, turn);
    }
    return next();
  });
  ctx.on('agent/disposed', ({agent}) => {
    for (const dispose of grants.get(agent) ?? []) dispose();
    grants.delete(agent);
  });
}

export async function apply(ctx, config) {
  const require = createRequire(realpathSync(process.argv[1]));
  const load = name => import(pathToFileURL(require.resolve(name)).href);
  const {setSandboxMode} = await load('@deepseek-ai/dsh-sandbox-policy');
  const {setApprovalPolicy} = await load('@deepseek-ai/dsh-user-approval');
  if (typeof setSandboxMode !== 'function' || typeof setApprovalPolicy !== 'function') throw new Error('DSH requires native session policy setters');
  installPolicy(ctx, config, setSandboxMode, setApprovalPolicy);
  ctx.provide('aoWorkerPolicy', {ready: true});
}
