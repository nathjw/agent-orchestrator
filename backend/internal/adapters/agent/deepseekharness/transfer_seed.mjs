// Narrow Claude -> DSH format-4 mapping. The installed Session validates the
// event vocabulary; empty streams follow DSH's own native importer convention.
import { createHash } from 'node:crypto';
import { isDeepStrictEqual } from 'node:util';

export function seedFromExport(bundle, child, Session, buildForkSeed, SessionSeq) {
  if (bundle.version !== 1 || bundle.harness !== 'claude-code' || !bundle.messages?.length) throw new Error('unsupported conversation export');
  const raw = Buffer.from(bundle.rawSource, 'base64');
  if (createHash('sha256').update(raw).digest('hex') !== bundle.digest) throw new Error('source bundle digest mismatch');
  const events = [], messages = [], calls = new Map();
  let turn = 0, step = 0, open = false, time = 0, assistantInStep = false;
  const id = key => createHash('sha256').update(`${child}\0${key}`).digest('hex');
  const add = (type, data, surface = false, extra = {}) => {
    const event = { type, seq: events.length, time, data, ...(surface ? {surfaceOp:'append'} : {}), ...extra };
    events.push(event); return event.seq;
  };
  const close = () => {
    if (!open) return;
    if (calls.size) throw new Error('incomplete historical tool exchange');
    add('step/end', {turn, step}); add('turn/end', {turn, reason:{kind:'completed'}}); open = false;
  };
  const append = (type, message, extra = {}) => {
    messages.push(message);
    return add(type, type === 'user/message' ? message : {turn, step, message, ...extra}, true);
  };
  for (const [index, m] of bundle.messages.entries()) {
    const timestamp = Date.parse(m.timestamp);
    if (!Number.isSafeInteger(timestamp) || timestamp < 0) throw new Error('invalid source time');
    time = Math.max(time, timestamp);
    if (m.role === 'user') {
      const results = m.blocks.filter(b => b.type === 'tool_result');
      if (!results.length) {
        close(); turn++; step=1; open=true; assistantInStep=false;
        add('turn/start',{turn}); add('step/start',{turn,step});
        if (turn===1) add('system/message',{turn,step,message:{id:id('system'),role:'system',content:[],source:{kind:'system-prompt'}}},true);
      } else if (!open) throw new Error('orphan tool result');
      // Keep block order, splitting only where DSH requires first-class tool roles.
      let text=[];
      const flush=()=>{ if(text.length) { append('user/message',{id:id(`${index}:user:${messages.length}`),role:'user',source:{kind:'user'},content:text}); text=[]; } };
      for (const b of m.blocks) {
        if (b.type === 'text') { text.push({type:'text',text:b.text ?? ''}); continue; }
        if (b.type !== 'tool_result') throw new Error('unsupported user block');
        flush();
        if (!calls.has(b.id)) throw new Error('unpaired tool result');
        const message={id:id(`${index}:tool:${b.id}`),role:'tool',source:{kind:'tool',callId:b.id},toolCallId:b.id,isError:!!b.isError,content:b.content ?? [{type:'text',text:b.text ?? ''}]};
        messages.push(message);
        add('tool/result',{turn,step,message},true,{sourceEventSeqs:[calls.get(b.id)]});
        calls.delete(b.id);
      }
      flush();
    } else if (m.role === 'assistant') {
      if (!open || calls.size) throw new Error('assistant without completed input');
      if (assistantInStep) { add('step/end',{turn,step}); step++; add('step/start',{turn,step}); }
      const content=m.blocks.map(b=>{
        if(b.type==='text') return {type:'text',text:b.text ?? ''};
        if(b.type==='tool_use') return {type:'tool-call',id:b.id,name:b.name,arguments:JSON.stringify(b.input)};
        throw new Error('unsupported assistant block');
      });
      append('assistant/message',{id:id(`${index}:assistant`),role:'assistant',source:{kind:'model',provider:'claude-code',model:m.model || 'claude-native'},content},{stream:[]});
      assistantInStep=true;
      for(const b of content) if(b.type==='tool-call') {
        if(calls.has(b.id)) throw new Error('duplicate tool id');
        calls.set(b.id,add('tool/call',{turn,step,callId:b.id,name:b.name,arguments:b.arguments}));
      }
    } else throw new Error('unsupported role');
  }
  close();
  const header={version:4,id:child,createdAt:events[0].time,cwd:bundle.workspace,isSeeded:true,delegationDepth:0};
  const seed=buildForkSeed(events,SessionSeq(events.length-1));
  const session=Session.create(child,seed,header,events.length);
  if(!isDeepStrictEqual(session.deriveMessages(),messages)) throw new Error('native seed projection changed imported messages');
  return {header,events:seed,inheritedEventCount:events.length,messages};
}
