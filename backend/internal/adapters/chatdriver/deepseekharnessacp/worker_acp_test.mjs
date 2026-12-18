import { test } from 'node:test';
import assert from 'node:assert/strict';
import { setImmediate } from 'node:timers/promises';
import { workerStream } from './worker_acp.mjs';

function fixture(compactNow, manualCompaction = true) {
  const handlers = new Map();
  const output = [];
  let input;
  const ctx = {
    compaction: { compactNow }, tokenMeter: { measure: () => ({ totalTokens: 123 }) },
    on: (name, handler) => handlers.set(name, handler), effect: () => {},
  };
  const stream = workerStream(ctx, {
    readable: new ReadableStream({ start(controller) { input = controller; } }),
    writable: new WritableStream({ write(message) { output.push(message); } }),
  }, input => ({ ...input, id: 'guidance', role: 'user' }), manualCompaction);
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
  const steered = [];
  agent.steer = message => steered.push(message);
  const start = async () => {
    send('session/prompt', { sessionId: 'native', prompt: [{ type: 'text', text: 'begin' }] });
    assert.equal((await reader.read()).value.method, 'session/prompt');
    agent.status = 'running';
    const abort = new AbortController();
    await handlers.get('agent/pre-step')({ agent, signal: abort.signal }, () => Promise.resolve());
    return abort;
  };
  const steer = async (extra = [], sessionId = 'native') => {
    const before = output.length;
    send('_session/steering', { sessionId, prompt: [{ type: 'text', text: 'change' }, ...extra] }, 3);
    await setImmediate();
    assert.equal(output.length, before + 1);
    assert.equal(output.at(-1).id, 3);
    return output.at(-1).result.outcome;
  };
  return { output, reader, writer, send, agent, handlers, activate, compact, start, steer, steered, close: () => reader.cancel() };
}

test('steering negotiation preserves native metadata and capabilities', async () => {
  const f = fixture(async () => {});
  f.send('initialize', {}, 0);
  assert.equal((await f.reader.read()).value.method, 'initialize');
  await f.writer.write({ id: 0, result: { _meta: { native: true }, protocolVersion: 1 } });
  assert.deepEqual(f.output[0].result, { _meta: { native: true, steering: { supported: true } }, protocolVersion: 1 });
  await f.close();
});

for (const method of ['session/new', 'session/resume']) test(`steer only the open native turn on ${method}`, async () => {
  const f = fixture(async () => {});
  await f.activate(method);
  assert.equal(await f.steer(), 'promptRequired');
  await f.start();
  assert.equal(await f.steer([], 'other'), 'failed');
  assert.equal(await f.steer([{ type: 'image' }]), 'failed');
  assert.equal(await f.steer([{ type: 'resource_link', name: 'a', uri: 'file:///a' }]), 'injected');
  assert.deepEqual(f.steered, [{
    id: 'guidance', role: 'user', source: { kind: 'user' },
    content: [{ type: 'text', text: 'change\n[resource_link name="a" uri="file:///a"]\n' }],
  }]);
  f.handlers.get('session/event')(f.agent.session, { type: 'turn/end' });
  assert.equal(await f.steer(), 'promptRequired');
  assert.equal(f.steered.length, 1);
  await f.close();
});

test('strict transfer can steer without enabling manual compaction', async () => {
  const f = fixture(undefined, false);
  await f.activate('session/resume');
  assert.equal(f.output.length, 1);
  assert.equal(f.output[0].id, 1);
  await f.start();
  assert.equal(await f.steer(), 'injected');
  await f.close();
});

test('aborted, cancelled and closed prompts cannot wake another native turn', async () => {
  const f = fixture(async () => {});
  await f.activate();
  (await f.start()).abort();
  assert.equal(await f.steer(), 'failed');
  f.send('session/cancel', { sessionId: 'native' });
  await f.reader.read();
  assert.equal(await f.steer(), 'promptRequired');
  await f.start();
  f.send('$/cancel_request', { requestId: 2 }, 4);
  await f.reader.read();
  assert.equal(await f.steer(), 'promptRequired');
  await f.start();
  f.send('session/close', { sessionId: 'native' });
  await f.reader.read();
  assert.equal(await f.steer(), 'failed');
  assert.equal(f.steered.length, 0);
  await f.close();
});

test('native refusal is reported and only unclaimed guidance is removed on idle', async () => {
  const f = fixture(async () => {});
  await f.activate();
  await f.start();
  const removed = [];
  f.agent.inbox = { remove: id => removed.push(id) };
  assert.equal(await f.steer(), 'injected');
  f.handlers.get('agent/inbox/claimed')({ agent: f.agent, message: f.steered[0] });
  f.handlers.get('agent/status')({ agent: f.agent, status: 'idle' });
  assert.deepEqual(removed, []);
  assert.equal(await f.steer(), 'injected');
  f.agent.steer = () => { throw new Error('rejected'); };
  assert.equal(await f.steer(), 'failed');
  f.handlers.get('agent/status')({ agent: f.agent, status: 'idle' });
  assert.deepEqual(removed, ['guidance']);
  await f.close();
});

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
  assert.equal(await f.steer(), 'failed');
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
