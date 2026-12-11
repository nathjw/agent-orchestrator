// AO owns this root agent's standing instructions. Register them with DSH's
// native system-prompt assembly so compaction cannot turn them into a summary.
import { readFileSync } from 'node:fs';

export const name = 'ao-standing-instructions';
export const inject = ['systemPrompt'];

export function apply(ctx, config) {
  if (typeof ctx.systemPrompt.section !== 'function') throw new Error('DSH requires native system-prompt sections');
  const text = readFileSync(config.promptFile, 'utf8');
  ctx.on('agent/created', ({ agent }) => {
    // Native subagents own their instructions. AO task agents launch independent
    // root providers, including when they share a checkout with another task.
    if (agent.session.header.origin === 'subagent') return;
    agent.ctx.systemPrompt.section({
      name: 'ao:standing-instructions',
      order: 10300,
      text,
      interpolate: false,
    });
  });
  // The worker-policy startup barrier also gates ACP, reviewer and transfer
  // entry points; none may create an agent before this listener is installed.
  ctx.provide('aoStandingInstructions', { ready: true });
}
