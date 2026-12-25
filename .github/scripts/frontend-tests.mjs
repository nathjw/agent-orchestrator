import assert from 'node:assert/strict';
import { execFileSync } from 'node:child_process';
import { readFileSync } from 'node:fs';
import { join } from 'node:path';

export function checkFiles(expected, actual) {
  assert.ok(expected.length, 'empty Vitest inventory');
  assert.equal(new Set(actual).size, actual.length, 'duplicate Vitest file');
  assert.deepEqual([...actual].sort(), [...expected].sort(), 'Vitest file inventory mismatch');
}

if (import.meta.main) {
  const shard = process.argv[2];
  const count = Number(shard.split('/')[1]);
  const list = (...args) => JSON.parse(execFileSync(process.execPath, [
    '../node_modules/vitest/vitest.mjs', 'list', '--config', 'vite.thin.test.config.ts',
    '--filesOnly', '--json', ...args,
  ], { cwd: 'frontend', encoding: 'utf8' })).map(entry => entry.file);

  // Discovery takes less than a second. Check the union before running this shard,
  // then compare its actual JSON reporter output with its own discovery result.
  const shards = Array.from({ length: count }, (_, i) => list('--shard=' + (i + 1) + '/' + count));
  checkFiles(list(), shards.flat());
  const report = join(process.env.RUNNER_TEMP, 'vitest.json');
  execFileSync('npm', ['--prefix', 'frontend', 'test', '--', '--shard=' + shard,
    '--reporter=default', '--reporter=json', '--outputFile.json=' + report], { stdio: 'inherit' });
  const results = JSON.parse(readFileSync(report, 'utf8')).testResults;
  checkFiles(shards[Number(shard.split('/')[0]) - 1], results.map(test => test.name));
}
