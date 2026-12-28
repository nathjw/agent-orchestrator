import assert from 'node:assert/strict';
import { execFileSync } from 'node:child_process';
import { relative } from 'node:path';

// Run from backend. Keep the slow CLI and workflow packages on different runners.
export function partition(packages) {
  const groups = {
    storage: ['./internal/storage/sqlite', './internal/storage/sqlite/store'],
    sessions: ['./internal/service/chat', './internal/session_manager'],
    controllers: ['./internal/httpd/controllers'],
    workflow: ['./internal/service/workflow'],
    services: [],
    remaining: [],
  };
  const special = new Set(Object.values(groups).flat());
  for (const pkg of packages) {
    if (special.has(pkg)) continue;
    const service = pkg.startsWith('./internal/service/') ||
      pkg.startsWith('./internal/adapters/chatdriver/') || pkg === './internal/agentcli';
    groups[service ? 'services' : 'remaining'].push(pkg);
  }
  const assigned = Object.values(groups).flat();
  assert.equal(new Set(assigned).size, assigned.length, 'duplicate Go package');
  assert.deepEqual(assigned.sort(), [...packages].sort(), 'Go package inventory mismatch');
  return groups;
}

if (import.meta.main) {
  const dirs = execFileSync('go', ['list', '-f', '{{.Dir}}', './...'], { encoding: 'utf8' });
  const groups = partition(dirs.trimEnd().split('\n').map(dir => './' + relative(process.cwd(), dir)));
  const group = process.argv[2];
  const packages = groups[group];
  assert.ok(packages?.length, 'empty or unknown Go test group');
  console.log(group, packages);
  const run = (command, ...args) => execFileSync(command, args, { stdio: 'inherit' });
  const test = (...flags) => run('go', 'test', '-race', '-count=1', '-timeout=10m', ...flags, ...packages);
  if (group === 'storage' || group === 'sessions' || group === 'workflow') {
    run('../.github/scripts/go-test-parallel.sh', '4', ...packages);
  } else if (group === 'controllers') {
    // The guard has a 100 ms DB admission limit. Run it alone on this runner.
    const guard = '^TestTaskCostLimitGuardAllowsRecoveryOnly$';
    test('-run', guard);
    test('-skip', guard);
  } else {
    test();
  }
}
