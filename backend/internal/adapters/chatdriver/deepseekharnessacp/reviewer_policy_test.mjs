import assert from 'node:assert/strict';
import {test} from 'node:test';
import {apply, commandAllowed, gitPrefix} from './reviewer_policy.mjs';

const config = {workerID:'worker-1', submitPattern:process.env.AO_TEST_SUBMIT_PATTERN};
const report = "printf '%s' '[]' | ao review submit --session worker-1 --reviews -";
const status = 'ao review ls worker-1 --json';

test('admits only fixed inspection and canonical report/status commands', () => {
  for (const command of [report, status,
    "printf '%s' '{\"body\":\"it'\\''s fine\"}' | ao review submit --session worker-1 --reviews -",
    "printf '%s' '{}' | gh api --method POST repos/owner/repo/pulls/1/reviews --input - --jq '.id'",
    gitPrefix+'status --short', gitPrefix+'rev-parse --verify HEAD',
    gitPrefix+'diff --no-ext-diff --no-textconv HEAD~1 HEAD -- src/file.go',
    gitPrefix+'show --no-ext-diff --no-textconv HEAD --stat',
    gitPrefix+'log --no-ext-diff --no-textconv HEAD --oneline',
    'gh pr view https://github.com/owner/repo/pull/1 --json title,body',
    'gh pr diff https://github.com/owner/repo/pull/1',
    'gh pr checks https://github.com/owner/repo/pull/1',
  ]) assert.equal(commandAllowed(command, config), true, command);
});

test('denies mutations, shell escapes, executable git options and wrong workers', () => {
  for (const command of [undefined, null, {}, '',
    'curl -X POST http://127.0.0.1:9999/mutate', 'node -e "fetch(url)"', 'python -c mutation',
    'gh api graphql -f query=mutation', 'gh pr merge https://github.com/owner/repo/pull/1',
    report.replace('worker-1','worker-2'), status.replace('worker-1','worker-2'),
    report+'; touch file', status+' && curl url', status+'\ncurl url',
    report.replace("'[]'", '"$(curl url)"'),
    report.replace("'[]'", "'[]'$(curl url)"),
    gitPrefix+'diff --no-ext-diff --no-textconv --output=/tmp/file',
    gitPrefix+'diff --no-ext-diff --no-textconv --ext-diff',
    gitPrefix+'show --no-ext-diff --no-textconv --textconv HEAD',
    gitPrefix+'log --no-ext-diff --no-textconv -c alias.log=evil',
    gitPrefix+'status --short > file', gitPrefix+'status --short; curl url',
    'git status', 'git diff HEAD',
    'gh pr view https://github.com/owner/repo/pull/1 --jq evil',
  ]) assert.equal(commandAllowed(command, config), false, String(command));
  assert.equal(commandAllowed(report, {...config, workerID:''}), false);
});

test('guard covers all tool dispatch and becomes ready only after registration', () => {
  let guard;
  const ctx = {
    tools:{guard(fn){guard=fn;}},
    provide(name){assert.equal(name,'aoReviewerPolicy'); assert.equal(typeof guard,'function');},
  };
  apply(ctx, config);
  assert.equal(guard({name:'bash',arguments:{command:report}}), undefined);
  assert.equal(guard({name:'bash',arguments:{command:status}}), undefined);
  for (const name of ['read','read_image','glob','grep']) assert.equal(guard({name}), undefined);
  for (const name of ['write','edit','web_fetch','mcp_server','run_code','pwsh','subagent']) {
    assert.equal(guard({name,arguments:{command:report}}).info.code,'AO_REVIEWER_COMMAND_DENIED');
  }
  assert.equal(guard({name:'bash',arguments:{command:'curl -X POST http://localhost/'}}).info.code,'AO_REVIEWER_COMMAND_DENIED');
  assert.equal(guard({name:'bash',arguments:{}}).info.code,'AO_REVIEWER_COMMAND_DENIED');
  assert.throws(() => apply({tools:{},provide(){assert.fail('must not become ready');}},config), /requires native tool guards/);
});
