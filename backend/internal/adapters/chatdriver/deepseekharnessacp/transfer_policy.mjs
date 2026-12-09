// Strict transfer is checked at the actual agent-loop -> LLM boundary. Imported
// records remain history, while this process supplies current instructions/tools.
import {readFileSync,realpathSync} from 'node:fs';
import {createRequire} from 'node:module';
import {pathToFileURL} from 'node:url';
import {dirname,join} from 'node:path';
import {createHash} from 'node:crypto';
import {isDeepStrictEqual} from 'node:util';
export const name='ao-conversation-transfer';
export const inject=['llm','sessions','tools'];

export function verifyRequest(options, expected, route, capacity, reserve) {
  if(options.provider!==route[0] || options.model!==route[1]) throw new Error('Full transfer refused: selected model route changed');
  const indices=[];
  for(const wanted of expected) {
    const matches=options.messages.map((m,i)=>m.id===wanted.id?i:-1).filter(i=>i>=0);
    if(matches.length!==1 || !isDeepStrictEqual(options.messages[matches[0]],wanted)) throw new Error('Full transfer refused: imported content was omitted, duplicated or changed before dispatch');
    indices.push(matches[0]);
  }
  if(indices.some((n,i)=>i>0 && n!==indices[i-1]+1)) throw new Error('Full transfer refused: imported message ordering changed');
  // Deliberately conservative UTF-8-byte estimate, including current system
  // messages and tool definitions. This is not an exact tokenizer count.
  const estimated=Buffer.byteLength(JSON.stringify({messages:options.messages,tools:options.tools??[]}),'utf8')+options.messages.length*32+4096;
  if(!Number.isSafeInteger(capacity) || capacity<=0 || !Number.isSafeInteger(reserve) || reserve<=0 || estimated+reserve>capacity) throw new Error('Full transfer refused: unknown or insufficient context capacity (conservative byte estimate plus output reserve)');
  return estimated;
}

export async function apply(ctx, config) {
  const {seedFromExport}=await import('./transfer_seed.mjs');
  const raw=readFileSync(config.bundle);
  if(createHash('sha256').update(raw).digest('hex')!==config.bundleDigest) throw new Error('Full transfer manifest changed');
  const bundle=JSON.parse(raw);
  const route=JSON.parse(bundle.model);
  if(!Array.isArray(route) || route.length!==2 || !route.every(x=>typeof x==='string'&&x)) throw new Error('Full transfer requires an explicit configured model route');
  const binary=realpathSync(process.argv[1]);
  const pkg=JSON.parse(readFileSync(join(dirname(dirname(binary)),'package.json'),'utf8'));
  if(pkg.name!=='@deepseek-ai/dsh' || pkg.version!=='0.2.2-rc.5') throw new Error('Full transfer requires validated DSH 0.2.2-rc.5');
  const require=createRequire(binary);
  const sdk=await import(pathToFileURL(require.resolve('@deepseek-ai/dsh-session')).href);
  if(sdk.SESSION_FORMAT_VERSION!==4) throw new Error('Unsupported DSH transfer format');
  const seed=seedFromExport(bundle.export,bundle.child,sdk.Session,sdk.buildForkSeed,sdk.SessionSeq);
  // Capability/capacity preflight prepares a call, but never dispatches it.
  const prepared=await ctx.llm.prepareCall({provider:route[0],model:route[1]});
  verifyRequest({...prepared.config,messages:seed.messages},seed.messages,route,prepared.context?.contextWindow,prepared.config.maxTokens);
  const ids=new Set(seed.messages.filter(m=>m.role==='assistant').flatMap(m=>m.content.filter(b=>b.type==='tool-call').map(b=>b.id)));
  ctx.tools.guard(exec=>exec.agent?.session.id===bundle.child && ids.has(exec.callId)?{reason:'Imported historical tool calls cannot execute',info:{code:'AO_TRANSFER_HISTORICAL_TOOL'}}:undefined);
  ctx.on('llm/stream',createTransferRequestGuard(ctx,bundle.child,seed.messages,route));
  ctx.provide('aoConversationTransfer',{ready:true});
}

// The LLM service is shared with native child agents. Their authorization and
// model policy belong to DSH; this transfer binds only its parent session.
export function createTransferRequestGuard(ctx, sessionId, messages, route) {
  return (options,next)=>{
    if(options.sessionId!==sessionId) return next();
    return (async function*(){
      const resolved=await ctx.llm.prepareCall({provider:options.provider,model:options.model,maxTokens:options.maxTokens,reasoningEffort:options.reasoningEffort},options.signal);
      verifyRequest(options,messages,route,resolved.context?.contextWindow,resolved.config.maxTokens);
      yield* next();
    })();
  };
}
