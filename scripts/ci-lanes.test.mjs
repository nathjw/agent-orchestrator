import assert from 'node:assert/strict';
import { readFileSync } from 'node:fs';
import test from 'node:test';

import { LANES, outputs, pickLanes } from './ci-lanes.mjs';

const pr = (paths, extra = {}) => ({
  event: 'pull_request',
  files: paths.map(path => (typeof path === 'string' ? { status: 'modified', filename: path } : path)),
  ...extra,
});
const everyLane = Object.keys(LANES);

test('a push to main runs every lane in full', () => {
  assert.deepEqual(pickLanes({ event: 'push' }), { lanes: Object.keys(LANES), full: true, vitest: 'all' });
});

test('draft PRs run selected lanes while stacked PRs wait for main', () => {
  const none = { lanes: [], full: false, vitest: '' };
  assert.deepEqual(pickLanes(pr(['backend/a.go'], { draft: true })).lanes, ['go', 'cli-e2e']);
  assert.deepEqual(pickLanes(pr(['backend/a.go'], { draft: true, labels: ['ci:full'] })), { lanes: everyLane, full: true, vitest: 'all' });
  assert.deepEqual(pickLanes(pr(['backend/a.go'], { base: 'feat/parent' })), none);
});

test('a docs-only PR runs no lanes', () => {
  assert.deepEqual(pickLanes(pr(['README.md', 'docs/ci.md', 'AGENTS.md'])).lanes, []);
});

test('drafts and stacked PRs from forks', () => {
  assert.deepEqual(pickLanes(pr(['backend/a.go'], { draft: true, base: 'feat/parent', fork: true })).lanes, []);
  assert.throws(() => pickLanes(pr(['backend/a.go'], { base: 'feat/parent', fork: true })), /target main and push again/);
  assert.deepEqual(pickLanes(pr(['backend/a.go'], { fork: true })).lanes, ['go', 'cli-e2e']);
});

test('a renderer change runs the frontend lane, with related vitest files and the Electron boundary', () => {
  const pick = pickLanes(pr(['frontend/src/renderer/a.ts', 'frontend/src/renderer/a.test.ts']));
  assert.deepEqual(pick.lanes, ['frontend', 'boundary']);
  assert.equal(pick.vitest, 'src/renderer/a.ts src/renderer/a.test.ts');
});

test('an httpd change runs Go, CLI E2E and the Electron boundary', () => {
  assert.deepEqual(pickLanes(pr(['backend/internal/httpd/server.go'])).lanes, ['go', 'cli-e2e', 'boundary']);
});

test('files backend tests and Go CI read from outside backend/ run the Go lane', () => {
  assert.deepEqual(pickLanes(pr(['contracts/session-start-interface.json'])).lanes, ['go']);
  assert.deepEqual(pickLanes(pr(['go.work'])).lanes, ['go']);
  assert.deepEqual(pickLanes(pr(['.github/scripts/go-test-parallel.sh'])).lanes, ['go', 'config']);
});

test('packages/shared reaches the frontend, with all vitest files', () => {
  const pick = pickLanes(pr(['packages/shared/theme/palette.ts']));
  assert.deepEqual(pick.lanes, ['frontend', 'boundary']);
  assert.equal(pick.vitest, 'all');
});

test('a workflow edit runs every lane', () => {
  const pick = pickLanes(pr(['.github/workflows/ci.yml']));
  assert.deepEqual(pick.lanes, everyLane);
  assert.equal(pick.vitest, 'all');
});

test('a rename counts its old path', () => {
  assert.deepEqual(pickLanes(pr([{ status: 'renamed', filename: 'docs/a.go', previous_filename: 'backend/a.go' }])).lanes, ['go', 'cli-e2e']);
});

test('a truncated file list runs every lane', () => {
  const files = Array.from({ length: 3000 }, (_, i) => `docs/${i}.md`);
  assert.deepEqual(pickLanes(pr(files)).lanes, everyLane);
});

test('vitest runs all files when related selection cannot be trusted', () => {
  assert.equal(pickLanes(pr(['frontend/src/renderer/test/setup.ts'])).vitest, 'all');
  assert.equal(pickLanes(pr(['frontend/package.json'])).vitest, 'all');
  assert.equal(pickLanes(pr(['frontend/src/renderer/my file.ts'])).vitest, 'all');
  assert.equal(pickLanes(pr([{ status: 'removed', filename: 'frontend/src/renderer/a.ts' }])).vitest, 'all');
});

test('outputs are one GitHub output line each', () => {
  const text = outputs(pickLanes(pr(['packages/product-ui/src/index.ts'])));
  assert.equal(text, 'lanes=["frontend","boundary","product-ui"]\nfrontend=true\nfull=false\nvitest=all\n');
});

test('every lane is used by a workflow', () => {
  const workflows = ['ci.yml', 'frontend.yml'].map(name => readFileSync(new URL(`../.github/workflows/${name}`, import.meta.url), 'utf8')).join('\n');
  for (const lane of Object.keys(LANES)) {
    assert.ok(workflows.includes(`'${lane}')`), `no workflow job runs lane ${lane}`);
  }
});

test('every always-run vitest file exists', () => {
  const list = readFileSync(new URL('../frontend/scripts/ci-vitest-always-run.txt', import.meta.url), 'utf8').split('\n').filter(Boolean);
  assert.ok(list.length > 0);
  for (const path of list) {
    assert.doesNotThrow(() => readFileSync(new URL(`../frontend/${path}`, import.meta.url)), `missing ${path}`);
  }
});

 test('daemon runtime inputs keep their patch and packaging checks', () => {
  for (const filename of ['scripts/runtime/build-acp-runtime.mjs', 'runtime/acp/package-lock.json']) {
    const pick = pickLanes(pr([filename]));
    assert.deepEqual(pick.lanes, ['frontend', 'config']);
    assert.equal(pick.vitest, 'all');
  }
 });

test("workspace manifests select all consumers", () => {
  for (const file of ["package.json", "package-lock.json"]) {
    const result = pickLanes(pr([file]));
    assert.deepEqual(result.lanes, everyLane);
    assert.equal(result.vitest, "all");
  }
});
