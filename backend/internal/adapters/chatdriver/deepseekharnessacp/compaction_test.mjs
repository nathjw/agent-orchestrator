import { test } from 'node:test';
import assert from 'node:assert/strict';
import { setImmediate } from 'node:timers/promises';
import { compactionStream } from './compaction.mjs';

function fixture(compactNow) {
  const handlers = new Map();
  const output = [];
  let input;
  const ctx = {
    compaction: { compactNow }, tokenMeter: { measure: () => ({ totalTokens: 123 }) },
    on: (name, handler) => handlers.set(name, handler), effect: () => {},
  };
  const stream = compactionStream(ctx, {
    readable: new ReadableStream({ start(controller) { input = controller; } }),
    writable: new WritableStream({ write(message) { output.push(message); } }),
  });
  const reader = stream.readable.getReader(), writer = stream.writable.getWriter();
  const send = (method, params, id = 2) => input.enqueue({ jsonrpc: '2.0', id, method, params });
  const agent = { session: { id: 'native', header: {}, requestContext: () => ({ contextWindow: 1000 }) } };
  const activate = async (method = 'session/new') => {
    send(method, { sessionId: 'native' }, 1);
    assert.equal((await reader.read()).value.method, method);
    handlers.get('agent/created')({ agent });
    await writer.write({ jsonrpc: '2.0', id: 1, result: method === 'session/new' ? { sessionId: 'native' } : {} });
  };
  const compact = (id = 2, sessionId = 'native') => send('session/prompt', { sessionId, prompt: [{ type: 'text', text: '/compact' }] }, id);
  return { output, reader, writer, send, agent, handlers, activate, compact, close: () => reader.cancel() };
}

for (const method of ['session/new', 'session/resume']) test(`native compaction is advertised and durable before success on ${method}`, async () => {
  let finish;
  const f = fixture(async (agent) => { assert.equal(agent, f.agent); await new Promise(resolve => { finish = resolve; }); return { compactionId: 'one' }; });
  await f.activate(method);
  assert.equal(f.output[0].params.update.availableCommands[0].name, 'compact');
  assert.equal(f.output[1].id, 1);
  f.compact();
  await setImmediate();
  assert.equal(f.output.length, 2);
  finish();
  await setImmediate();
  assert.equal(f.output[2].params.update.used, 123);
  assert.equal(f.output[3].params.update.sessionUpdate, 'agent_message_chunk');
  assert.equal(f.output[4].result.stopReason, 'end_turn');
  await f.close();
});

test('cancellation reaches native compaction while the request is pending', async () => {
  const f = fixture((_agent, signal) => new Promise((_, reject) => signal.addEventListener('abort', () => reject(signal.reason))));
  await f.activate();
  f.compact();
  f.send('session/cancel', { sessionId: 'native' });
  assert.equal((await f.reader.read()).value.method, 'session/cancel');
  await setImmediate();
  assert.equal(f.output.at(-1).result.stopReason, 'cancelled');
  assert.equal(f.output.filter(m => m.params?.update?.sessionUpdate === 'agent_message_chunk').length, 0);
  await f.close();
});

for (const [name, action, expected] of [
  ['no useful history', async () => null, /not enough older/],
  ['native failure', async () => { throw new Error('summary failed'); }, /summary failed/],
]) test(name, async () => {
  const f = fixture(action);
  await f.activate(); f.compact(); await setImmediate();
  assert.match(f.output.at(-1).error.message, expected);
  assert.equal(f.output.filter(m => m.result?.stopReason === 'end_turn').length, 0);
  await f.close();
});

test('reject unknown sessions and duplicate compaction without touching other agents', async () => {
  let calls = 0, finish;
  const f = fixture(async () => { calls++; await new Promise(resolve => { finish = resolve; }); return {}; });
  await f.activate();
  f.compact(3, 'other'); await setImmediate();
  assert.match(f.output.at(-1).error.message, /Unknown/); assert.equal(calls, 0);
  f.compact(); f.compact(4); await setImmediate();
  assert.match(f.output.at(-1).error.message, /already running/); assert.equal(calls, 1);
  finish(); await setImmediate(); await f.close();
});

test('ordinary prompts pass unchanged and a closed session cannot compact', async () => {
  const f = fixture(() => { throw new Error('must not be called'); });
  await f.activate();
  const params = { sessionId: 'native', prompt: [{ type: 'text', text: '/compact explain this word' }] };
  f.send('session/prompt', params);
  assert.deepEqual((await f.reader.read()).value.params, params);
  f.send('session/close', { sessionId: 'native' }); await f.reader.read();
  f.compact(); await setImmediate(); assert.match(f.output.at(-1).error.message, /Unknown/);
  await f.close();
});
