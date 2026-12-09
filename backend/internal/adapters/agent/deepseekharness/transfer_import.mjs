import {readFile, realpath, stat} from 'node:fs/promises';
import {relative, isAbsolute, sep} from 'node:path';
import {createHash} from 'node:crypto';
import {isDeepStrictEqual} from 'node:util';
import {seedFromExport} from './transfer_seed.mjs';

export async function importTransfer(request, service, sdk) {
  const root=await realpath(request.stagingRoot), file=await realpath(request.bundle);
  const rel=relative(root,file);
  if(!rel || isAbsolute(rel) || rel==='..' || rel.startsWith('..'+sep)) throw new Error('transfer bundle escaped staging root');
  const info=await stat(file);
  if(!info.isFile() || info.size>384*1024*1024) throw new Error('transfer bundle exceeds resource limit');
  const raw=await readFile(file);
  if(createHash('sha256').update(raw).digest('hex')!==request.bundleDigest) throw new Error('transfer bundle changed');
  const bundle=JSON.parse(raw);
  if(bundle.child!==request.child || bundle.export.workspace!==request.cwd) throw new Error('transfer ownership mismatch');
  const seed=seedFromExport(bundle.export,request.child,sdk.Session,sdk.buildForkSeed,sdk.SessionSeq);
  // The first append atomically publishes the whole seed through native
  // persistence. Retry accepts an identical complete child; a partial or
  // foreign log is refused, never repaired by rewriting provider files.
  let handle;
  if(await service.stat(request.child)) {
    const inspected=await service.open(request.child,'read');
    if(!inspected) throw new Error('existing transfer is unavailable');
    try {
      const existing=await inspected.read();
      if(!isDeepStrictEqual(inspected.header,seed.header) || inspected.inheritedEventCount!==seed.inheritedEventCount || !isDeepStrictEqual(existing.events,seed.events)) throw new Error('existing target differs from this operation; left untouched');
    } finally {await inspected.close();}
  } else {
    handle=await service.create(seed.header,{inheritedEventCount:seed.inheritedEventCount});
    try { await handle.append(seed.events); await handle.flush(); }
    finally { await handle.close(); }
  }
  const saved=await service.open(request.child,'read');
  if(!saved) throw new Error('saved transfer disappeared');
  try {
    const snapshot=await saved.read();
    const restored=sdk.Session.create(request.child,snapshot.events,saved.header,saved.inheritedEventCount);
    if(!isDeepStrictEqual(snapshot.events,seed.events) || !isDeepStrictEqual(restored.deriveMessages(),seed.messages)) throw new Error('transfer reload verification failed');
  } finally { await saved.close(); }
  return {child:request.child,events:seed.events.length,messages:seed.messages.length,projectionDigest:createHash('sha256').update(JSON.stringify(seed.messages)).digest('hex')};
}
