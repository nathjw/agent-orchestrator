// AO's terminal surface for DSH, whose shipped terminal profile is one-shot.
// This is an ACP client, not a shell. The native process exclusively owns the
// session until it is closed; each subsequent prompt uses that exact identity.
import { spawn } from 'node:child_process';
import { createInterface } from 'node:readline';
import { readFileSync } from 'node:fs';
import { randomUUID } from 'node:crypto';

const config = JSON.parse(readFileSync(process.argv[2], 'utf8'));
const child = spawn(config.argv[0], config.argv.slice(1), { stdio: ['pipe', 'pipe', 'inherit'] });
const lines = createInterface({ input: process.stdin, output: process.stdout, terminal: Boolean(process.stdin.isTTY) });
const incoming = createInterface({ input: child.stdout });
let next = 1, sessionID, active = false, closing = false, answer;
let turnID, finalResponse = '', interrupted = false;
let stopPromise;
const waiting = new Map(), queued = [];
const input = [];
let consume;
lines.on('line', line => { if (answer) { const done = answer; answer = undefined; done(line); } else if (consume) { const done = consume; consume = undefined; done(line); } else input.push(line); });
lines.on('close', () => { closing = true; if (consume) consume(undefined); if (answer) { const done = answer; answer = undefined; done('n'); } });
const readLine = () => input.length ? Promise.resolve(input.shift()) : closing ? Promise.resolve(undefined) : new Promise(resolve => { consume = resolve; });
function write(value) { child.stdin.write(JSON.stringify({ jsonrpc: '2.0', ...value }) + '\n'); }
function rpc(method, params) { const id = next++; return new Promise((resolve, reject) => { waiting.set(id, { resolve, reject }); write({ id, method, params }); }); }
async function hook(event, payload = {}) {
  if (!sessionID) return;
  await new Promise(resolve => {
    const h = spawn(config.ao, ['hooks', 'deepseek-harness', event], { stdio: ['pipe', 'ignore', 'ignore'] });
    const timer = setTimeout(() => h.kill(), 2000);
    h.once('error', resolve); h.once('close', () => { clearTimeout(timer); resolve(); });
    h.stdin.on('error', () => {});
    h.stdin.end(JSON.stringify({ ...payload, session_id: sessionID, launch_id: process.env.AO_RUNTIME_LAUNCH_ID, ao_coordination_protocol: 1 }) + '\n');
  });
}
incoming.on('line', line => {
  let m; try { m = JSON.parse(line); } catch { return; }
  if (m.id !== undefined && !m.method) {
    const pending = waiting.get(m.id); if (!pending) return;
    waiting.delete(m.id); m.error ? pending.reject(new Error(m.error.message || 'DSH request failed')) : pending.resolve(m.result); return;
  }
  if (m.method === 'session/update') {
    const u = m.params.update;
    if (['agent_message_chunk', 'agent_thought_chunk'].includes(u.sessionUpdate) && u.content?.type === 'text') {
      process.stdout.write(u.content.text);
      if (u.sessionUpdate === 'agent_message_chunk') finalResponse = (finalResponse + u.content.text).slice(-16384);
    } else if (u.sessionUpdate === 'tool_call') process.stdout.write(`\n[${u.title || 'Tool'}]\n`);
    else if (u.sessionUpdate === 'tool_call_update' && u.status === 'failed') process.stdout.write('\n[Tool failed]\n');
    return;
  }
  if (m.method === 'session/request_permission') {
    queued.push((async () => {
      const options = m.params.options || [];
      let selected;
      const kind = m.params.toolCall?.kind;
      if (config.permissions === 'auto' || config.permissions === 'bypass-permissions' || (config.permissions === 'accept-edits' && ['edit', 'delete', 'move'].includes(kind))) {
        selected = options.find(o => o.kind === 'allow_once');
      } else {
        await hook('permission-request');
        process.stdout.write(`\nAllow ${m.params.toolCall?.title || 'tool'}? [y/N] `);
        const choice = closing ? 'n' : await new Promise(resolve => { answer = resolve; });
        if (/^y(es)?$/i.test(choice)) selected = options.find(o => o.kind === 'allow_once');
        await hook('permission-resolved');
      }
      write({ id: m.id, result: { outcome: selected ? { outcome: 'selected', optionId: selected.optionId } : { outcome: 'cancelled' } } });
    })()); return;
  }
  if (m.id !== undefined) write({ id: m.id, error: { code: -32601, message: 'Unsupported terminal bridge client method' } });
});
child.on('error', err => { for (const p of waiting.values()) p.reject(err); waiting.clear(); lines.close(); });
child.on('exit', () => { for (const p of waiting.values()) p.reject(new Error('DSH process exited')); waiting.clear(); lines.close(); });
child.stdin.on('error', err => { for (const p of waiting.values()) p.reject(err); waiting.clear(); });
lines.on('SIGINT', () => {
  if (active) { interrupted = true; if (answer) { const done = answer; answer = undefined; done('n'); } write({ method: 'session/cancel', params: { sessionId: sessionID } }); process.stdout.write('\nCancelling…\n'); }
  else { closing = true; lines.close(); }
});
function stop() { return stopPromise ??= stopChild(); }
async function stopChild() {
  closing = true; lines.close(); if (answer) answer('n');
  const timer = setTimeout(() => child.kill('SIGKILL'), 5000);
  try { if (sessionID && child.exitCode === null) await rpc('session/close', { sessionId: sessionID }); } catch {}
  child.stdin.end();
  if (child.exitCode === null) await new Promise(resolve => child.once('exit', resolve));
  clearTimeout(timer);
}
process.once('SIGTERM', () => { void stop(); });
try {
  await rpc('initialize', { protocolVersion: 1, clientCapabilities: {}, clientInfo: { name: 'ao-dsh-terminal', version: '1' } });
  const result = await rpc(config.nativeID ? 'session/resume' : 'session/new', { sessionId: config.nativeID, cwd: process.cwd(), mcpServers: [] });
  sessionID = config.nativeID || result.sessionId;
  if (!sessionID) throw new Error('DSH returned no native identity');
  if (config.model) await rpc('session/set_config_option', { sessionId: sessionID, configId: 'model', value: config.model });
  if (config.effort) await rpc('session/set_config_option', { sessionId: sessionID, configId: 'reasoning_effort', value: config.effort });
  await hook('session-start'); await hook('ready');
  process.stdout.write('\nDSH terminal bridge · /exit to close · Ctrl-C to interrupt\n');
  let prompt = config.prompt;
  while (!closing || prompt || input.length) {
    if (!prompt) { process.stdout.write('\n> '); prompt = await readLine(); }
    if (typeof prompt === 'string' && prompt.startsWith('AO_INPUT_V1:')) {
      const encoded = prompt.slice('AO_INPUT_V1:'.length);
      if (encoded.length > 280000 || !/^[A-Za-z0-9+/]*={0,2}$/.test(encoded)) throw new Error('Invalid AO input frame');
      const decoded = Buffer.from(encoded, 'base64');
      if (decoded.toString('base64') !== encoded) throw new Error('Invalid AO input frame encoding');
      prompt = decoded.toString('utf8');
    }
    if (prompt === undefined || prompt.trim() === '/exit') break;
    if (!prompt.trim()) { prompt = ''; continue; }
    const human = prompt;
    const text = config.standing ? config.standing + '\n\n---\n\n' + prompt : prompt;
    config.standing = '';
    turnID = randomUUID(); finalResponse = ''; interrupted = false;
    active = true; await hook('user-prompt-submit', { prompt: human, turn_id: turnID });
    let outcome = 'stop';
    try {
      const result = await rpc('session/prompt', { sessionId: sessionID, prompt: [{ type: 'text', text }] });
      if (result?.stopReason === 'cancelled') interrupted = true;
    }
    catch (err) { outcome = 'stop-failure'; process.stderr.write(`\nDSH: ${err.message}\n`); }
    finally {
      active = false;
      await hook(interrupted ? 'interrupt' : outcome, { prompt: human, turn_id: turnID, last_assistant_message: finalResponse });
    }
    prompt = '';
  }
} catch (err) { process.stderr.write(`DSH terminal bridge: ${err.message}\n`); process.exitCode = 1; }
finally { await stop(); }
