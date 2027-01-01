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
  const tests = {
    sqlite: [...Array.from({ length: 9 }, (_, i) => `TestCase${i}`), 'ExampleStore', 'FuzzDecode'],
    store: ['TestA', 'TestB', 'TestC', 'TestD'],
    chat: ['TestOnly'],
  };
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
  const packages = ['./internal/storage/sqlite', './internal/storage/sqlite/store', './internal/service/chat'];
  const run = (extra = {}) => spawnSync('bash', [script, '3', ...packages], {
    encoding: 'utf8',
    env: { ...process.env, PATH: `${dir}:${process.env.PATH}`, CAPTURE: capture, PKGDIR: dir, TESTS: JSON.stringify(tests), ...extra },
  });
  assert.notEqual(run({ FAIL_LIST: '1' }).status, 0);
  assert.equal(readFileSync(capture, 'utf8'), '');
  const result = run();
  assert.equal(result.status, 0, result.stderr);
  const runs = readFileSync(capture, 'utf8').trim().split('\n').map(line => JSON.parse(line));
  const expectedGroups = { sqlite: 6, store: 3, chat: 1 };
  for (const [name, names] of Object.entries(tests)) {
    const patterns = runs.filter(run => run.name === name).map(run => new RegExp(run.run));
    assert.equal(patterns.length, expectedGroups[name], name);
    for (const pattern of patterns) {
      assert.ok(names.filter(test => pattern.test(test)).length <= Math.ceil(names.length / patterns.length), name);
    }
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
  assert.deepEqual(groups.workflow, ['./internal/service/workflow']);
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

test('release verification loads trust roots once and fails on missing roots or invalid attestations', t => {
  const release = readFileSync(new URL('../.github/workflows/releases.yml', import.meta.url), 'utf8');
  const step = release.split('name: Verify signed provenance for every release file')[1]
    .split('run: |')[1].split('\n      - name:')[0];
  const dir = mkdtempSync(join(tmpdir(), 'ao release-'));
  t.after(() => rmSync(dir, { recursive: true, force: true }));
  const names = ['first', 'two words', 'third', 'fourth', 'last'];
  mkdirSync(join(dir, 'release'));
  for (const name of names) writeFileSync(join(dir, 'release', name), '');
  writeFileSync(join(dir, 'gh'), `#!/usr/bin/env bash
if [[ $* == "attestation trusted-root" ]]; then
  echo fetch >&2
  [[ $FAIL == empty ]] && exit 0
  echo roots
  [[ $FAIL == fetch ]] && exit 1
  exit 0
fi
[[ $1 == attestation && $2 == verify ]] || exit 1
asset=$3
printf '%s\\n' "$(basename "$asset")" >> "$RUNNER_TEMP/checked"
while (( $# )) && [[ $1 != --custom-trusted-root ]]; do shift; done
[[ -f $2 && $(cat "$2") == roots ]] || exit 1
[[ $asset != "$RUNNER_TEMP/release/$FAIL" ]]
`, { mode: 0o755 });
  for (const fail of ['', 'two words', 'fetch', 'empty']) {
    writeFileSync(join(dir, 'checked'), '');
    const result = spawnSync('bash', ['-e', '-c', step], {
      env: { PATH: dir + ':' + process.env.PATH, RUNNER_TEMP: dir, FAIL: fail },
      encoding: 'utf8',
    });
    assert.equal(result.stderr.trim(), 'fetch');
    assert.equal(result.status === 0, !fail, result.stderr);
    const checked = readFileSync(join(dir, 'checked'), 'utf8').split('\n').filter(Boolean);
    assert.deepEqual(checked.sort(), ['fetch', 'empty'].includes(fail) ? [] : [...names].sort());
  }
});

test('Android SDK setup retries a broken system image archive only once', t => {
  const step = workflow.split('name: Install Android SDK packages')[1].split('run: |')[1].split('\n      - ')[0];
  const dir = mkdtempSync(join(tmpdir(), 'ao-sdk-install-'));
  t.after(() => rmSync(dir, { recursive: true, force: true }));
  const bin = join(dir, 'cmdline-tools/latest/bin');
  mkdirSync(bin, { recursive: true });
  writeFileSync(join(bin, 'sdkmanager'), `#!/usr/bin/env bash
set -eu
echo "$*" >> "$RUNNER_TEMP/calls"
case "$FAIL" in
  none) exit 0 ;;
  once) [[ $(wc -l < "$RUNNER_TEMP/calls") -eq 1 ]] || exit 0 ;;
  other) echo 'SDK license not accepted' >&2; exit 1 ;;
esac
echo 'Warning: An error occurred while preparing SDK package Google APIs Intel x86_64 Atom System Image: Error on ZipFile unknown archive.' >&2
exit 1
`, { mode: 0o755 });
  const packages = 'platforms;android-36 build-tools;35.0.0 platform-tools emulator system-images;android-35;google_apis;x86_64';
  for (const [fail, attempts, success] of [['none', 1, true], ['once', 2, true], ['always', 2, false], ['other', 1, false]]) {
    writeFileSync(join(dir, 'calls'), '');
    const result = spawnSync('bash', ['-e', '-c', step], {
      env: { PATH: process.env.PATH, ANDROID_HOME: dir, RUNNER_TEMP: dir, FAIL: fail },
      encoding: 'utf8', timeout: 5000,
    });
    assert.equal(result.status === 0, success, fail + ': ' + result.stdout + result.stderr);
    assert.deepEqual(readFileSync(join(dir, 'calls'), 'utf8').trim().split('\n'), Array(attempts).fill(packages));
  }
});

test('Android builds overlap the emulator and a failed build stops before device tests', t => {
  const sdk = mkdtempSync(join(tmpdir(), 'ao-sdk-'));
  t.after(() => rmSync(sdk, { recursive: true, force: true }));
  const tool = (path, body) => {
    const file = join(sdk, path);
    mkdirSync(join(file, '..'), { recursive: true });
    writeFileSync(file, '#!/usr/bin/env bash\nset -eu\n' + body, { mode: 0o755 });
  };
  tool('cmdline-tools/latest/bin/avdmanager', `
    read -r answer
    mkdir "$ANDROID_AVD_HOME/ao.avd"
    echo hw.keyboard=no > "$ANDROID_AVD_HOME/ao.avd/config.ini"
  `);
  tool('emulator/emulator', `
    echo "$ANDROID_AVD_HOME" > "$ANDROID_HOME/avd"
    exec sleep 30
  `);
  tool('platform-tools/adb', `
    case "$*" in
      devices) exit 0 ;;
      wait-for-device) echo ready ;;
      'shell getprop sys.boot_completed') echo 1 ;;
      'shell cmd activity wait-for-broadcast-idle') echo idle ;;
    esac
  `);
  tool('platform-tools/timeout', `
    case "$3" in
      smoke.sh|-u) echo "$*" ;;
      *) shift; exec "$@" ;;
    esac
  `);
  const script = fileURLToPath(new URL('../android/emulator-smoke.sh', import.meta.url));
  for (const status of [0, 7]) {
    writeFileSync(join(sdk, 'avd'), '');
    const result = spawnSync('bash', [script, 'adaptive', 'bash', '-ec', `
      test "$PWD" = "$ANDROID_HOME"
      for i in {1..100}; do test -s avd && break; sleep 0.01; done
      test -s avd
      echo building
      exit ${status}
    `], { cwd: sdk, env: { ...process.env, ANDROID_HOME: sdk }, encoding: 'utf8', timeout: 5000 });
    assert.equal(result.status, status, result.stderr);
    assert.equal(result.stdout, status ? 'building\n' :
      'building\nready\nidle\n120 bash smoke.sh --offline-only\n600 python3 -u pairing-smoke.py --adaptive\n');
    const avd = readFileSync(join(sdk, 'avd'), 'utf8').trim();
    assert.throws(() => readFileSync(avd), { code: 'ENOENT' });
  }
});

test('signing depends on the isolated APK and publishing still requires all platforms', () => {
  const release = readFileSync(new URL('../.github/workflows/releases.yml', import.meta.url), 'utf8');
  const sign = release.split('\n  sign:\n')[1].split('\n  publish:\n')[0];
  assert.match(sign, /needs: \[prepare, android\]/);
  assert.match(sign, /needs\.android\.outputs\.unsigned_sha256/);
  assert.match(release.split('\n  publish:\n')[1], /needs: \[prepare, build, android, sign\]/);
  const filter = release.match(/archives=\$\(jq -ce '([^']+)'/)[1];
  for (const targets of ['all', 'no-macos']) {
    const matrix = spawnSync('python3', ['scripts/release.py', 'matrix', '--targets', targets, '--tag', 'v1.2.3'],
      { encoding: 'utf8' });
    assert.equal(matrix.status, 0, matrix.stderr);
    const result = spawnSync('jq', ['-nce', '--argjson', 'matrix', matrix.stdout, '$matrix | ' + filter],
      { encoding: 'utf8', timeout: 5000 });
    assert.equal(result.status, 0, result.stderr);
    const jobs = JSON.parse(result.stdout).include;
    assert.equal(jobs.length, targets === 'all' ? 7 : 5);
    assert.deepEqual(jobs, JSON.parse(matrix.stdout).include.filter(job => job.target !== 'android'));
  }
});
