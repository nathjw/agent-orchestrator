// Keep the installed ACP implementation for ordinary traffic. Only AO's exact
// manual-compaction command is handled here, against the same live native agent.
import { realpathSync } from 'node:fs';
import { createRequire } from 'node:module';
import { pathToFileURL } from 'node:url';
import { Readable, Writable } from 'node:stream';

export const name = 'ao-acp-compaction';
export const inject = ['agents', 'llm', 'sessionPersistence', 'sessions', 'compaction', 'tokenMeter'];

export function compactionStream(ctx, stream) {
  const compaction = ctx.compaction;
  const meter = ctx.tokenMeter;
  if (typeof compaction?.compactNow !== 'function') throw new Error('DSH requires native manual compaction');
  const agents = new Map();
  const owned = new Set();
  const opening = new Map();
  const active = new Map();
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
    agents.delete(agent.session.id);
    owned.delete(agent.session.id);
  });
  const stop = () => { for (const abort of active.values()) abort.abort(); };
  ctx.effect(() => stop, 'ao.compaction');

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
              if (method === 'session/new' || method === 'session/resume') opening.set(id, { method, sessionId: params.sessionId });
              if (method === 'session/cancel' || method === 'session/close') active.get(params.sessionId)?.abort();
              if (method === 'session/close') owned.delete(params.sessionId);
              if (method === 'session/prompt' && params.prompt?.length === 1 && params.prompt[0].type === 'text' && params.prompt[0].text === '/compact') {
                // Do not block the input pump: cancellation must still arrive.
                void compact(message).catch(error => { stop(); controller.error(error); });
              } else controller.enqueue(message);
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
        const request = opening.get(message.id);
        if (request) {
          opening.delete(message.id);
          if (message.result) {
            const sessionId = request.method === 'session/new' ? message.result.sessionId : request.sessionId;
            if (agents.has(sessionId)) {
              owned.add(sessionId);
              // Announce before the activation response so the daemon's initial
              // capabilities already include the command, including cold resume.
              await update(sessionId, { sessionUpdate: 'available_commands_update', availableCommands: [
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
  const { ndJsonStream } = await load('@agentclientprotocol/sdk');
  const stream = ndJsonStream(Writable.toWeb(process.stdout), Readable.toWeb(process.stdin));
  const { interpolate } = await load('@deepseek-ai/cordis-plugin-loader');
  const entry = ctx.fiber.entry.parent.tree.store.acp;
  if (!entry || entry.options.disabled !== true) throw new Error('DSH native ACP must be replaced exactly once');
  const nativeConfig = native.Config(interpolate(entry.ctx, entry.options.config ?? {}));
  native.apply(ctx, { ...nativeConfig, stream: compactionStream(ctx, stream) });
}
