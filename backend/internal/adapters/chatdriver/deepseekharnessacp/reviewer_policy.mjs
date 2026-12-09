// Native DSH guard: checked by the tool pipeline before dispatch, including
// ordinary bash calls that never ask ACP for permission. No package imports:
// the daemon can materialize this module beside its launch-scoped policy.
export const name = 'ao-reviewer-policy';
export const inject = ['tools'];

export const gitPrefix = 'git --no-pager -c core.fsmonitor=false -c core.hooksPath=/dev/null -c log.showSignature=false -c diff.submodule=short ';
const readTools = new Set(['read', 'read_image', 'glob', 'grep']);
const operand = /^[A-Za-z0-9_./:@^~]+$/;

export function inspectionCommand(command) {
  if (command.startsWith(gitPrefix)) {
    const [verb, ...args] = command.slice(gitPrefix.length).split(' ');
    if (verb === 'status') return args.join(' ') === '--short';
    if (verb === 'rev-parse') return args.join(' ') === '--verify HEAD';
    if (!['diff', 'show', 'log'].includes(verb) || args[0] !== '--no-ext-diff' || args[1] !== '--no-textconv') return false;
    return args.slice(2).every(arg => operand.test(arg) || ['--', '--stat', '--name-only', '--name-status', '--oneline'].includes(arg) || /^-U[0-9]+$/.test(arg));
  }
  // These built-in gh commands only read the explicitly named pull request.
  // No API override, jq program, shell expansion, pager, or chained command.
  return /^gh pr (?:diff|checks) https:\/\/github\.com\/[A-Za-z0-9_.-]+\/[A-Za-z0-9_.-]+\/pull\/[0-9]+(?: --(?:name-only|patch))?$/.test(command) ||
    /^gh pr view https:\/\/github\.com\/[A-Za-z0-9_.-]+\/[A-Za-z0-9_.-]+\/pull\/[0-9]+(?: --json [A-Za-z,]+)?$/.test(command);
}

export function commandAllowed(command, config) {
  if (typeof command !== 'string' || !/^[A-Za-z0-9_-]+(?:\.[A-Za-z0-9_-]+)*$/.test(config.workerID ?? '')) return false;
  command = command.trim();
  if (command === `ao review ls ${config.workerID} --json` || inspectionCommand(command)) return true;
  // Reuse the canonical Go command grammar; only the named-group spelling
  // differs between Go and ECMAScript regular expressions.
  const match = new RegExp(config.submitPattern.replace('(?P<session>', '(?<session>')).exec(command);
  return Boolean(match && (!match.groups?.session || match.groups.session === config.workerID));
}

export function apply(ctx, config) {
  // Fail closed on an incompatible installation, before publishing readiness.
  if (typeof ctx.tools.guard !== 'function') throw new Error('DeepSeek reviewer requires native tool guards');
  ctx.tools.guard(exec => {
    if (readTools.has(exec.name)) return;
    if (exec.name === 'bash' && commandAllowed(exec.arguments?.command, config)) return;
    return {reason:'Orchestrator read-only reviewer policy denied this tool call before execution',info:{code:'AO_REVIEWER_COMMAND_DENIED'}};
  });
  ctx.provide('aoReviewerPolicy', {ready:true});
}
