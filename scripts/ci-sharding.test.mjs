import assert from 'node:assert/strict';
import { spawnSync } from 'node:child_process';
import { chmodSync, mkdirSync, mkdtempSync, readFileSync, rmSync, writeFileSync } from 'node:fs';
import { tmpdir } from 'node:os';
import { join } from 'node:path';
import { fileURLToPath } from 'node:url';
import test from 'node:test';
import { checkFiles } from '../.github/scripts/frontend-tests.mjs';
import { partition } from '../.github/scripts/go-tests.mjs';

const workflow = readFileSync(new URL('../.github/workflows/pr.yml', import.meta.url), 'utf8');

test('go-test-parallel.sh runs every test of every package exactly once', t => {
  const dir = mkdtempSync(join(tmpdir(), 'ao-go-parallel-'));
  t.after(() => rmSync(dir, { recursive: true, force: true }));
  const capture = join(dir, 'runs.jsonl');
  writeFileSync(capture, '');
  const tests = { sqlite: [...Array.from({ length: 9 }, (_, i) => `TestCase${i}`), 'ExampleStore', 'FuzzDecode'], chat: ['TestOnly'] };
  const fakeTest = join(dir, 'fake-test');
  writeFileSync(fakeTest, `#!/usr/bin/env node
const fs = require('node:fs');
const path = require('node:path');
const name = path.basename(process.argv[1], '.test');
const args = process.argv.slice(2);
if (args[0] === '-test.list') {
  process.stdout.write([...JSON.parse(process.env.TESTS)[name], 'BenchmarkIgnored'].join('\\n') + '\\n');
  if (process.env.FAIL_LIST) process.exitCode = 1;
} else {
  fs.appendFileSync(process.env.CAPTURE, JSON.stringify({ name, run: args[args.indexOf('-test.run') + 1] }) + '\\n');
}
`);
  writeFileSync(join(dir, 'go'), `#!/usr/bin/env node
const fs = require('node:fs');
const path = require('node:path');
const args = process.argv.slice(2);
if (args[0] === 'list') {
  process.stdout.write(process.env.PKGDIR + '\\n');
} else {
  if (!args.includes('-race')) process.exit(2);
  const out = args[args.indexOf('-o') + 1];
  for (const pkg of args.filter(arg => arg.startsWith('./'))) {
    const bin = path.join(out, path.basename(pkg) + '.test');
    fs.copyFileSync(${JSON.stringify(fakeTest)}, bin);
    fs.chmodSync(bin, 0o755);
  }
}
`);
  chmodSync(join(dir, 'go'), 0o755);
  const script = fileURLToPath(new URL('../.github/scripts/go-test-parallel.sh', import.meta.url));
  const run = (extra = {}) => spawnSync('bash', [script, '3', './internal/storage/sqlite', './internal/service/chat'], {
    encoding: 'utf8',
    env: { ...process.env, PATH: `${dir}:${process.env.PATH}`, CAPTURE: capture, PKGDIR: dir, TESTS: JSON.stringify(tests), ...extra },
  });
  assert.notEqual(run({ FAIL_LIST: '1' }).status, 0);
  assert.equal(readFileSync(capture, 'utf8'), '');
  const result = run();
  assert.equal(result.status, 0, result.stderr);
  const runs = readFileSync(capture, 'utf8').trim().split('\n').map(line => JSON.parse(line));
  for (const [name, names] of Object.entries(tests)) {
    const patterns = runs.filter(run => run.name === name).map(run => new RegExp(run.run));
    for (const test of [...names, 'BenchmarkIgnored']) {
      assert.equal(patterns.filter(pattern => pattern.test(test)).length, test.startsWith('Benchmark') ? 0 : 1, `${name} ${test}`);
    }
  }
});

test('the PR matrix covers the entire Go inventory exactly once, including new packages', () => {
  const packages = [
    './internal/storage/sqlite', './internal/storage/sqlite/store', './internal/service/chat',
    './internal/session_manager', './internal/httpd/controllers', './internal/service/workflow',
    './internal/adapters/chatdriver/codexappserver', './internal/agentcli', './internal/cli',
    './new/internal/storage/sqlite', './internal/service/new',
  ];
  const groups = partition(packages);
  const matrix = workflow.match(/group: \[([^\]]+)\]/)[1].split(', ');
  assert.deepEqual(matrix.flatMap(name => groups[name]).sort(), packages.slice().sort());
  assert.deepEqual(groups.controllers, ['./internal/httpd/controllers']);
  assert.deepEqual(groups.remaining, ['./internal/cli', './new/internal/storage/sqlite']);
  assert.throws(() => partition(packages.slice(1)), /inventory mismatch/);
  assert.throws(() => partition([...packages, './internal/cli']), /duplicate/);
});

test('the frontend matrix covers every shard and rejects missing or repeated files', () => {
  const shards = workflow.match(/shard: \[([^\]]+)\]/)[1].replaceAll("'", '').split(', ');
  assert.deepEqual(shards, shards.map((_, i) => (i + 1) + '/' + shards.length));
  checkFiles(['a', 'b'], ['b', 'a']);
  assert.throws(() => checkFiles([], []), /empty/);
  assert.throws(() => checkFiles(['a', 'b'], ['a', 'a']), /duplicate/);
  assert.throws(() => checkFiles(['a', 'b'], ['a']), /inventory mismatch/);
});

test('release verification checks every path and fails if any attestation fails', t => {
  const release = readFileSync(new URL('../.github/workflows/releases.yml', import.meta.url), 'utf8');
  const step = release.split('name: Verify signed provenance for every release file')[1]
    .split('run: |')[1].split('\n      - name:')[0];
  const dir = mkdtempSync(join(tmpdir(), 'ao release-'));
  t.after(() => rmSync(dir, { recursive: true, force: true }));
  const names = ['first', 'two words', 'third', 'fourth', 'last'];
  mkdirSync(join(dir, 'release'));
  for (const name of names) writeFileSync(join(dir, 'release', name), '');
  writeFileSync(join(dir, 'gh'), `#!/usr/bin/env bash
[[ $1 == attestation && $2 == verify ]] || exit 1
printf '%s\\n' "$(basename "$3")" >> "$RUNNER_TEMP/checked"
[[ $3 != "$RUNNER_TEMP/release/$FAIL" ]]
`, { mode: 0o755 });
  for (const fail of ['', 'two words']) {
    writeFileSync(join(dir, 'checked'), '');
    const result = spawnSync('bash', ['-e', '-c', step], {
      env: { PATH: dir + ':' + process.env.PATH, RUNNER_TEMP: dir, FAIL: fail },
      encoding: 'utf8',
    });
    assert.equal(result.status === 0, !fail, result.stderr);
    assert.deepEqual(readFileSync(join(dir, 'checked'), 'utf8').trim().split('\n').sort(), [...names].sort());
  }
});

test('the Frontend aggregate fails closed on an unsuccessful Android journey', () => {
  const android = workflow.split('\n  android:\n')[1].split('\n  frontend:\n')[0];
  assert.match(android, /timeout \d+ node mobile\/workday\.mjs/);
  assert.match(android, /bash android\/emulator-smoke\.sh/);
  assert.doesNotMatch(android, /continue-on-error/);
  const aggregate = workflow.split('\n  frontend:\n')[1].split('\n  validation:\n')[0];
  assert.match(aggregate, /needs: \[.*\bandroid\b.*\]/);
  assert.match(aggregate, /if: always\(\)/);
  const checks = aggregate.split('run: |\n')[1].trim();
  for (const result of ['success', 'failure', 'skipped', 'cancelled']) {
    const script = checks.replace(/\$\{\{ needs\.([\w-]+)\.result \}\}/g,
      (_, job) => job === 'android' ? result : 'success');
    assert.equal(spawnSync('bash', ['-ec', script]).status, result === 'success' ? 0 : 1);
  }
});
