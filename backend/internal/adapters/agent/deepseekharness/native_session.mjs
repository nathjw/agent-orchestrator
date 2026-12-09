// Uses the installed provider's persistence API: no JSONL/zstd rewriting and no
// full profile boot (which would mount models, network services or telemetry).
import { createRequire } from 'node:module';
import { pathToFileURL } from 'node:url';
import { realpathSync, readFileSync } from 'node:fs';
import { dirname, join } from 'node:path';
import { importTransfer } from './transfer_import.mjs';
import { createHash } from 'node:crypto';

let input = '';
for await (const chunk of process.stdin) {
  input += chunk;
  if (input.length > 65536) throw new Error('native request too large');
}
const request = JSON.parse(input);
const require = createRequire(realpathSync(request.binary));
const load = name => import(pathToFileURL(require.resolve(name)).href);
const { Context } = await load('@deepseek-ai/cordis');
const persistence = await load('@deepseek-ai/dsh-session-persistence-jsonl');
const sdk = await load('@deepseek-ai/dsh-session');
const { buildForkSeed, SessionSeq, Session } = sdk;
if ((request.operation === 'import' || request.operation === 'transfer-check')) {
  const pkg = JSON.parse(readFileSync(join(dirname(dirname(realpathSync(request.binary))), 'package.json'), 'utf8'));
  if (pkg.name !== '@deepseek-ai/dsh' || pkg.version !== '0.2.2-rc.5' || sdk.SESSION_FORMAT_VERSION !== 4) throw new Error('full transfer requires validated DSH 0.2.2-rc.5 / format 4');
}
const ctx = new Context();
const fiber = ctx.plugin(persistence, { root: request.home + '/sessions' });
await fiber.await();
const service = ctx.get('sessionPersistence');
const digest = events => createHash('sha256').update(JSON.stringify(events)).digest('hex');
async function read(id) {
  const handle = await service.open(id, 'read');
  if (!handle) throw new Error('native session missing');
  try { return { header: handle.header, inheritedEventCount: handle.inheritedEventCount, ...(await handle.read()) }; }
  finally { await handle.close(); }
}
function validate(snapshot, id, cwd) {
  const h = snapshot.header;
  if (h.id !== id || h.cwd !== cwd || h.origin === 'subagent' || h.agentPreset || h.parentSession || h.delegationDepth !== 0) {
    throw new Error('native session identity, workspace or root-agent ownership mismatch');
  }
  snapshot.events.forEach((event, i) => {
    if (event.seq !== i) throw new Error('noncontiguous native history');
  });
  if (snapshot.events.some(event => event.type === 'agent-preset/selected')) throw new Error('custom agent preset cannot migrate');
}
try {
  if (request.operation === 'transfer-check') {
    if (typeof Session?.create !== 'function' || typeof buildForkSeed !== 'function' || typeof service.create !== 'function') throw new Error('required native transfer APIs unavailable');
    console.log(JSON.stringify({ready:true}));
  } else if (request.operation === 'import') {
    console.log(JSON.stringify(await importTransfer(request, service, sdk)));
  } else {
  const source = await read(request.id);
  validate(source, request.id, request.cwd);
  if (request.operation === 'read') {
    let projection, projectionWarning;
    try {
      const session = Session.create(source.header.id, source.events, source.header, source.inheritedEventCount);
      projection = { messages: session.deriveMessages(), header: session.requestHeader(), context: session.requestContext() };
    } catch { projectionWarning = 'The installed harness could not project this recorded context.'; }
    console.log(JSON.stringify({ ...source, projection, projectionWarning }));
  } else if (request.operation === 'fork') {
    if (!source.events.length || request.cut) throw new Error('only current native context can be forked');
    let open = false;
    for (const event of source.events) {
      if (event.type === 'turn/start') open = true;
      else if (event.type === 'turn/end') open = false;
    }
    if (open) throw new Error('source native turn is still open');
    const seed = buildForkSeed(source.events, SessionSeq(source.events.length - 1));
    // DSH projects cwd-change events after header.cwd. Rebind the effective
    // directory with a child-owned event, preserving inherited evidence.
    const time = source.events.at(-1).time;
    seed.push({ type: 'working-directory/change', seq: seed.length, time, data: { cwd: request.target } });
    if (await service.stat(request.child)) {
      const existing = await read(request.child);
      validate(existing, request.child, request.target);
      if (existing.inheritedEventCount !== source.events.length || digest(existing.events) !== digest(seed)) {
        throw new Error('existing fork differs from selected source; left untouched');
      }
    } else {
      const handle = await service.create({ version: source.header.version, id: request.child,
        createdAt: time, cwd: request.target, isSeeded: true, delegationDepth: 0 },
      { inheritedEventCount: source.events.length });
      try { await handle.append(seed); await handle.flush(); }
      finally { await handle.close(); }
      const saved = await read(request.child);
      validate(saved, request.child, request.target);
      if (digest(saved.events) !== digest(seed)) throw new Error('native fork verification failed');
    }
    console.log(JSON.stringify({ child: request.child }));
  } else throw new Error('unknown native session operation');
  }
} finally { await fiber.dispose(); }
