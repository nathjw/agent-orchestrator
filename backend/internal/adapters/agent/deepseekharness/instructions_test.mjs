import assert from 'node:assert/strict';
import { test } from 'node:test';
import { mkdtempSync, writeFileSync, rmSync } from 'node:fs';
import { tmpdir } from 'node:os';
import { join } from 'node:path';
import { apply } from './instructions.mjs';

test('root scope gets literal instructions; native subagents and other scopes do not', () => {
  const dir = mkdtempSync(join(tmpdir(), 'ao-instructions-'));
  try {
    const promptFile = join(dir, 'system.md');
    const text = 'Keep {{literal}} and 日本語 exactly.';
    writeFileSync(promptFile, text);
    let created, ready;
    apply({systemPrompt: {section() {throw new Error('must not register globally');}},
      on(name, listener) {assert.equal(name, 'agent/created'); created = listener;},
      provide(name, value) {assert.equal(name, 'aoStandingInstructions'); ready = value.ready;},
    }, {promptFile});
    assert.equal(ready, true);
    const root = [];
    created({agent: {session: {header: {origin: 'root'}}, ctx: {systemPrompt: {section(value) {root.push(value);}}}}});
    assert.deepEqual(root, [{name: 'ao:standing-instructions', order: 10300, text, interpolate: false}]);
    created({agent: {session: {header: {origin: 'subagent'}}, ctx: {systemPrompt: {section() {throw new Error('leaked to child');}}}}});
  } finally {rmSync(dir, {recursive: true, force: true});}
});
