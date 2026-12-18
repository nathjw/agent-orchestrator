// Keep the installed ACP implementation for ordinary traffic. Steering and
// manual compaction operate on the same live native agent as session/prompt.
import { realpathSync } from 'node:fs';
import { createRequire } from 'node:module';
import { pathToFileURL } from 'node:url';
import { Readable, Writable } from 'node:stream';

export const name = 'ao-worker-acp';
export const inject = ['agents', 'llm', 'sessionPersistence', 'sessions', 'compaction', 'tokenMeter'];

// Match DSH ACP's text and resource_link rendering. Images require separate
// attachment admission and must never be silently stripped from a steer.
function steeringText(prompt) {
  if (!Array.isArray(prompt)) return;
  let text = '';
  for (const block of prompt) {
    if (block?.type === 'text' && typeof block.text === 'string') text += block.text;
    else if (block?.type === 'resource_link' && typeof block.name === 'string' && typeof block.uri === 'string') {
      text += `\n[resource_link name=${JSON.stringify(block.name)} uri=${JSON.stringify(block.uri)}]\n`;
    } else return;
  }
  if (text.trim()) return text;
}

export function workerStream(ctx, stream, createUserMessage, manualCompaction) {
  const compaction = ctx.compaction;
  const meter = ctx.tokenMeter;
  if (manualCompaction && typeof compaction?.compactNow !== 'function') throw new Error('DSH requires native manual compaction');
  const agents = new Map();
  const owned = new Set();
  const requests = new Map();
  const active = new Map();
  const prompts = new Map();
  const pending = new WeakMap();
  const writer = stream.writable.getWriter();
  const reader = stream.readable.getReader();
  const send = message => writer.write(message);
  const update = (sessionId, value) => send({ jsonrpc: '2.0', method: 'session/update', params: { sessionId, update: value } });
  const fail = (id, message) => send({ jsonrpc: '2.0', id, error: { code: -32603, message } });
  ctx.on('agent/created', ({ agent }) => {
    if (agent.session.header.origin !== 'subagent') agents.set(agent.session.id, agent);
  });
  ctx.on('agent/disposed', ({ agent }) => {
    if (agents.get(agent.session.id) !== agent) return;
    active.get(agent.session.id)?.abort();
    prompts.delete(agent.session.id);
    agents.delete(agent.session.id);
    owned.delete(agent.session.id);
  });
  const stop = () => { for (const abort of active.values()) abort.abort(); };
  ctx.effect(() => stop, 'ao.worker-acp');

  // An ACP request can outlive the native turn while DSH flushes its output.
  // Agent.steer wakes an idle or aborted driver, so require a live step signal
  // from this exact prompt and invalidate it at the native turn boundary.
  ctx.on('agent/pre-step', ({ agent, signal }, next) => {
    const prompt = prompts.get(agent.session.id);
    if (prompt?.agent === agent) prompt.signal = signal;
    return next();
  });
  ctx.on('session/event', (session, event) => {
    if (event.type === 'turn/end' && prompts.get(session.id)?.agent.session === session) prompts.delete(session.id);
  });
  ctx.on('agent/inbox/claimed', ({ agent, message }) => pending.get(agent)?.delete(message.id));
  ctx.on('agent/status', ({ agent, status }) => {
    // A failed step may leave unclaimed input in the durable inbox. Do not
    // carry it into the next prompt or disturb input from other producers.
    const ids = pending.get(agent);
    if (status !== 'idle' || !ids) return;
    pending.delete(agent);
    for (const id of ids) agent.inbox.remove(id);
  });

  function steer({ id, params }) {
    const sessionId = params?.sessionId;
    const reply = (outcome, reason) => send({ jsonrpc: '2.0', id, result: { outcome, reason } });
    const agent = agents.get(sessionId);
    if (!owned.has(sessionId) || !agent) return reply('failed', 'Unknown DSH ACP session');
    if (active.has(sessionId)) return reply('failed', 'Cannot steer DSH compaction');
    const prompt = prompts.get(sessionId);
    if (!prompt) return reply('promptRequired');
    if (prompt.agent !== agent || agent.status !== 'running' || !prompt.signal || prompt.signal.aborted) {
      return reply('failed', 'DSH prompt is starting or stopping');
    }
    const text = steeringText(params.prompt);
    if (!text) return reply('failed', 'DSH steering requires text and supports only text and resource links');
    if (typeof agent.steer !== 'function') return reply('failed', 'DSH agent cannot steer');
    try {
      const message = createUserMessage({ content: [{ type: 'text', text }], source: { kind: 'user' } });
      agent.steer(message);
      if (!pending.has(agent)) pending.set(agent, new Set());
      pending.get(agent).add(message.id);
    } catch (error) {
      return reply('failed', error.message ?? String(error));
    }
    return reply('injected');
  }

  async function compact(message) {
    const { sessionId } = message.params;
    const agent = agents.get(sessionId);
    if (!owned.has(sessionId) || !agent) return fail(message.id, 'Unknown DSH ACP session');
    if (active.has(sessionId)) return fail(message.id, 'DSH compaction is already running');
    const abort = new AbortController();
    active.set(sessionId, abort);
    try {
      const result = await compaction.compactNow(agent, abort.signal);
      abort.signal.throwIfAborted();
      if (result === null) return await fail(message.id, 'There is not enough older conversation history to compact.');
      // compactNow resolves after its durable checkpoint. Report the native
      // meter's current pressure, not an estimate derived from summary length.
      const size = agent.session.requestContext()?.contextWindow;
      if (size !== undefined) await update(sessionId, {
        sessionUpdate: 'usage_update', used: meter.measure(agent.session).totalTokens, size,
      });
      await update(sessionId, {
        sessionUpdate: 'agent_message_chunk', content: { type: 'text', text: 'Compacted the conversation history' },
      });
      await send({ jsonrpc: '2.0', id: message.id, result: { stopReason: 'end_turn' } });
    } catch (error) {
      if (abort.signal.aborted) await send({ jsonrpc: '2.0', id: message.id, result: { stopReason: 'cancelled' } });
      else await fail(message.id, `DSH compaction failed: ${error.message ?? String(error)}`);
    } finally {
      active.delete(sessionId);
    }
  }

  return {
    readable: new ReadableStream({
      start(controller) {
        void (async () => {
          try {
            while (true) {
              const { value: message, done } = await reader.read();
              if (done) break;
              const { method, params, id } = message;
              if (method === '_session/steering') {
                await steer(message);
                continue;
              }
              if (method === 'initialize' || method === 'session/new' || method === 'session/resume') {
                requests.set(id, { method, sessionId: params?.sessionId });
              }
              if (method === 'session/cancel' || method === 'session/close') {
                prompts.delete(params.sessionId);
                active.get(params.sessionId)?.abort();
              }
              if (method === 'session/close') owned.delete(params.sessionId);
              if (method === '$/cancel_request') {
                const request = requests.get(params.requestId);
                if (request?.method === 'session/prompt' && prompts.get(request.sessionId) === request) prompts.delete(request.sessionId);
              }
              if (method === 'session/prompt') {
                const { prompt, sessionId } = params;
                if (manualCompaction && prompt?.length === 1 && prompt[0].type === 'text' && prompt[0].text === '/compact') {
                  // Do not block the input pump: cancellation must still arrive.
                  void compact(message).catch(error => { stop(); controller.error(error); });
                  continue;
                }
                if (owned.has(sessionId) && !prompts.has(sessionId)) {
                  const request = { method, sessionId, agent: agents.get(sessionId) };
                  requests.set(id, request);
                  prompts.set(sessionId, request);
                }
              }
              controller.enqueue(message);
            }
            stop();
            controller.close();
          } catch (error) { stop(); controller.error(error); }
        })();
      },
      cancel(reason) { stop(); return reader.cancel(reason); },
    }),
    writable: new WritableStream({
      async write(message) {
        const request = !message.method && requests.get(message.id);
        if (request) {
          requests.delete(message.id);
          if (request.method === 'initialize') {
            if (message.result && typeof createUserMessage === 'function') {
              message.result._meta = { ...message.result._meta, steering: { supported: true } };
            }
          } else if (request.method === 'session/prompt') {
            if (prompts.get(request.sessionId) === request) prompts.delete(request.sessionId);
          } else if (message.result) {
            const sessionId = request.method === 'session/new' ? message.result.sessionId : request.sessionId;
            if (agents.has(sessionId)) {
              owned.add(sessionId);
              // Announce before the activation response so the daemon's initial
              // capabilities already include the command, including cold resume.
              if (manualCompaction) await update(sessionId, { sessionUpdate: 'available_commands_update', availableCommands: [
                { name: 'compact', description: 'Summarize older conversation history' },
              ] });
            }
          }
        }
        await send(message);
      },
      close() { stop(); return writer.close(); },
      abort(reason) { stop(); return writer.abort(reason); },
    }),
  };
}

export async function apply(ctx, config) {
  const require = createRequire(realpathSync(process.argv[1]));
  const load = name => import(pathToFileURL(require.resolve(name)).href);
  const native = await load('@deepseek-ai/dsh-acp');
  const { createUserMessage } = await load('@deepseek-ai/dsh-llm');
  const { ndJsonStream } = await load('@agentclientprotocol/sdk');
  const stream = ndJsonStream(Writable.toWeb(process.stdout), Readable.toWeb(process.stdin));
  const { interpolate } = await load('@deepseek-ai/cordis-plugin-loader');
  const entry = ctx.fiber.entry.parent.tree.store.acp;
  if (!entry || entry.options.disabled !== true) throw new Error('DSH native ACP must be replaced exactly once');
  const nativeConfig = native.Config(interpolate(entry.ctx, entry.options.config ?? {}));
  native.apply(ctx, { ...nativeConfig, stream: workerStream(ctx, stream, createUserMessage, config.manualCompaction) });
}
