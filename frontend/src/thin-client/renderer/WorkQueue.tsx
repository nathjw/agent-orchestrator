import { AdditionalReviewersEditor } from "./AdditionalReviewersEditor";
import { useCallback, useState } from "react";
import { useQuery, useQueryClient } from "@tanstack/react-query";
import { Link } from "@tanstack/react-router";
import type { components } from "../../api/schema";
import { useHostConnection } from "../../renderer/hooks/useHostConnection";
import { useAgentReadinessQuery } from "../../renderer/hooks/useAgentReadinessQuery";
import { clientForSessionHost } from "../../renderer/lib/host-clients";
import { isLaunchableAgent } from "../../renderer/lib/agent-select-options";
import { agentLabel } from "../../renderer/lib/agent-options";
import { KNOWN_REVIEWER_HARNESS_IDS } from "../../renderer/lib/reviewer-harnesses";
import { AgentAvatar } from "../../renderer/components/AgentAvatar";
import { RequiredAgentField } from "../../renderer/components/CreateProjectAgentSheet";
import { GeneralAgentPresetsEditor } from "../../renderer/components/GeneralAgentPresetsEditor";
import { AgentModelField } from "../../renderer/components/settings/ProjectAgentRoleControls";
import { ProjectRolePermissions } from "../../renderer/components/settings/ProjectRolePermissions";
import { Button } from "../../renderer/components/ui/button";
import { Input } from "../../renderer/components/ui/input";
import { DropdownMenu, DropdownMenuContent, DropdownMenuItem, DropdownMenuTrigger } from "../../renderer/components/ui/dropdown-menu";
import { ArrowDown, ArrowUp, ChevronRight, CircleCheck, Clock, Columns2, GitMerge, LoaderCircle, MoreVertical, Pause, Play, Plus, RefreshCw, ShieldCheck, Trash2, X } from "../../renderer/components/app-icons";

import { useWorkQueueDraftStore, workQueueDraftKey, type WorkQueueDraft } from "./work-queue-drafts";

type Item = components["schemas"]["WorkQueueItem"];
type Summary = components["schemas"]["WorkQueueItemSummary"];
type Settings = components["schemas"]["WorkQueueSettings"];
type Lane = components["schemas"]["WorkQueueLane"];
export const workQueueKey = (host: string, project: string) => ["project-work-queue", host, project] as const;
export function workQueuePhase(item: Summary, running: boolean) {
 if (item.cancelRequested && item.state !== "completed") return "Cancelling";
 if (item.outcome === "cancelled") return "Cancelled";
 if (item.error) return "Needs attention";
 if (item.state === "completed") return item.autoMerge ? "Merged" : "Ready to merge";
 if (item.state === "pending") return item.draft ? "Draft" : "Pending";
 if (!running && item.phase !== "paused") return "Stopping";
 return ({starting:"Starting",running:"Working",paused:"Paused",stopping:"Stopping",blocked:"Needs attention"} as Record<string,string>)[item.phase] ?? item.phase;
}
export function orderedQueueItems(items: Summary[], lane: string) {
 return items.filter(item => item.laneId === lane).sort((a,b) => Number(b.state === "in_progress") - Number(a.state === "in_progress") || a.position - b.position || a.id.localeCompare(b.id));
}

/** All scheduling and process control belongs to the connected daemon. */
export function WorkQueue({hostId, projectId}: {hostId: string; projectId: string}) {
 const connection = useHostConnection(hostId);
 const client = () => clientForSessionHost(hostId);
 const cache = useQueryClient();
 const [actionBusy, setBusy] = useState(false);
 const [actionError, setError] = useState("");
 const draftKey = workQueueDraftKey(hostId,projectId);
 const draft = useWorkQueueDraftStore(state=>state.drafts[draftKey]);
 const {setDraft,updateDraft,setSubmission,clearDraft} = useWorkQueueDraftStore.getState();
 const busy = actionBusy || Boolean(draft?.submitting);
 const error = actionError || draft?.error || "";
 const [itemEditor, setEditor] = useState<{item: Item; laneId: string} | null>(null);
 const editor = itemEditor ?? (draft ? {laneId:draft.laneId,item:undefined} : null);
 const [laneEditor, setLaneEditor] = useState<{id?: string; name: string} | null>(null);
 const [confirmation, setConfirmation] = useState<{title: string; description: string; action: () => Promise<unknown>} | null>(null);
 const query = useQuery({queryKey:workQueueKey(hostId,projectId),enabled:Boolean(connection.baseUrl),retry:false,queryFn:async()=>{
  const {data,error,response} = await client().GET("/api/v1/projects/{projectId}/work-queue",{params:{path:{projectId}}});
  if (error) throw new Error(response.status===404||response.status===501?"Update this host’s daemon to use work queues.":error.message ?? "Unable to load the work queue.");
  return data!;
 }});
 const data = query.data;
 const run = async (action: () => Promise<unknown>, after?: () => void, draftRequestId?: string) => {
  setBusy(true);setError("");
  if(draftRequestId)setSubmission(draftKey,draftRequestId,true);
  let submissionError="";
  try {
   const result = await action() as {error?: {message?: string}} | undefined;
   if(result?.error)throw new Error(result.error.message ?? "The queue could not be updated.");
   await cache.invalidateQueries({queryKey:workQueueKey(hostId,projectId)});after?.();
  }catch(cause){
   submissionError=cause instanceof Error?cause.message:"The queue could not be updated.";setError(submissionError);
  }finally{
   if(draftRequestId)setSubmission(draftKey,draftRequestId,false,submissionError);
   setBusy(false);
  }
 };
 const path = {projectId};
 const setRunning = (running: boolean) => client().PUT("/api/v1/projects/{projectId}/work-queue",{params:{path},body:{running,revision:data!.queue.revision}});
 const openItem = (id: string) => run(async()=>{
  const result = await client().GET("/api/v1/projects/{projectId}/work-queue/items/{itemId}",{params:{path:{...path,itemId:id}}});
  if(result.error) return result;setEditor({item:result.data!.item,laneId:result.data!.item.laneId});return result;
 });
 const toggleDraft = (item: Summary) => run(async()=>{
  const result = await client().GET("/api/v1/projects/{projectId}/work-queue/items/{itemId}",{params:{path:{...path,itemId:item.id}}});
  if(result.error)return result;
  const saved=result.data!.item;
  return client().PUT("/api/v1/projects/{projectId}/work-queue/items/{itemId}",{params:{path:{...path,itemId:item.id}},body:{title:saved.title,prompt:saved.prompt,laneId:saved.laneId,settings:saved.settings,draft:!item.draft,revision:item.revision}});
 });
 const move = (item: Summary,laneId: string,beforeId?: string) => run(()=>client().POST("/api/v1/projects/{projectId}/work-queue/items/{itemId}/move",{params:{path:{...path,itemId:item.id}},body:{revision:item.revision,laneId,beforeId}}));
 if (!data) return <div className="p-8 text-sm text-muted-foreground">{query.error?<div role="alert" className="space-y-3"><p>{query.error.message}</p><Button variant="quiet" onClick={()=>void query.refetch()}>Try again</Button></div>:"Loading work queue…"}</div>;
 const openNewItem = (laneId: string) => setDraft(draftKey,{requestId:crypto.randomUUID(),title:"",prompt:"",isDraft:false,laneId,settings:structuredClone({...data.defaults,autoReview:true,autoMerge:data.autoMergeSupported})});
 const closeEditor = () => {if(busy)return;if(!editor?.item)clearDraft(draftKey);setEditor(null);setError("");};
 const active = data.items.filter(item=>item.state==="in_progress");
 return <section className="flex min-h-0 flex-1 flex-col" aria-label="Project work queue">
  <header className="flex shrink-0 flex-wrap items-center justify-between gap-4 border-b border-border/50 px-6 py-4">
   <div><h1 className="flex items-center gap-2 text-base font-medium"><Columns2 className="size-4 text-muted-foreground"/>Work queue<span className={`ml-1 rounded-full px-2 py-0.5 text-xs ${data.queue.running?"bg-primary/10 text-primary":"bg-muted text-muted-foreground"}`}>{data.queue.running?"Running":"Stopped"}</span></h1><p className="mt-1 text-xs text-muted-foreground">One task at a time in each lane. Lanes run in parallel.</p></div>
   <div className="flex items-center gap-2"><Button variant="quiet" size="sm" disabled={busy||data.lanes.length>=16} onClick={()=>setLaneEditor({name:`Lane ${data.lanes.length+1}`})}><Plus/>Lane</Button>
    <Button variant="secondary" size="sm" disabled={busy} onClick={()=>data.queue.running&&active.length?setConfirmation({title:"Stop work queue?",description:"Running leads, task agents and reviewers in this queue will stop. Starting the queue resumes their work. History and worktrees are retained.",action:()=>setRunning(false)}):void run(()=>setRunning(!data.queue.running))}>{data.queue.running?<Pause/>:<Play/>}{data.queue.running?"Stop queue":"Start queue"}</Button>
    <Button size="sm" disabled={busy} onClick={()=>openNewItem(data.lanes[0].id)}><Plus/>Work item</Button></div>
  </header>
  {!editor&&!laneEditor&&!confirmation&&(error||data.queue.error)&&<div role="alert" className="mx-6 mt-4 flex items-start justify-between gap-4 rounded-lg bg-destructive/10 p-3 text-sm text-destructive"><div><p>{error||data.queue.error}</p>{data.queue.error&&<Button variant="quiet" size="sm" disabled={busy} onClick={()=>void run(()=>setRunning(data.queue.running))}><RefreshCw/>Retry queue</Button>}</div>{error&&<button aria-label="Dismiss error" onClick={()=>setError("")}><X className="size-4"/></button>}</div>}
  <div className="flex-1 overflow-auto p-6">
   <div className="mb-4 flex flex-wrap items-center gap-4 text-xs text-muted-foreground"><span>{data.items.filter(item=>item.state==="pending"&&!item.draft).length} pending</span><span>{data.items.filter(item=>item.draft).length} draft</span><span>{active.length} in progress</span><span className="flex items-center gap-1"><CircleCheck className="size-3.5"/>Lanes advance when ready to merge. Auto merge waits until merged.</span></div>
   <div className="grid min-w-fit grid-flow-col auto-cols-[minmax(300px,1fr)] items-start gap-4" style={{gridTemplateColumns:`repeat(${data.lanes.length}, minmax(300px, 1fr))`}}>
    {data.lanes.map(lane=>{
     const items=orderedQueueItems(data.items,lane.id);const live=items.filter(item=>item.state!=="completed");const completed=items.filter(item=>item.state==="completed").reverse();
     return <section key={lane.id} aria-label={lane.name} className="min-w-0 rounded-xl bg-muted/25 p-3">
      <div className="mb-3 flex items-center gap-2 px-1"><h2 className="min-w-0 flex-1 truncate text-sm font-medium">{lane.name}</h2><span className="text-xs text-muted-foreground">{live.length}</span><DropdownMenu><DropdownMenuTrigger asChild><Button variant="quiet" size="icon-sm" aria-label={`${lane.name} options`}><MoreVertical/></Button></DropdownMenuTrigger><DropdownMenuContent align="end"><DropdownMenuItem onSelect={()=>setLaneEditor({id:lane.id,name:lane.name})}>Rename lane</DropdownMenuItem><DropdownMenuItem disabled={items.length>0||data.lanes.length===1} onSelect={()=>setConfirmation({title:`Delete ${lane.name}?`,description:"This empty lane will be removed.",action:()=>client().DELETE("/api/v1/projects/{projectId}/work-queue/lanes/{laneId}",{params:{path:{...path,laneId:lane.id}}})})}>Delete empty lane</DropdownMenuItem></DropdownMenuContent></DropdownMenu></div>
      <div className="space-y-2">{live.map((item,index)=><QueueCard key={item.id} item={item} running={data.queue.running} busy={busy} hostId={hostId} projectId={projectId} lanes={data.lanes} onToggleDraft={data.draftSupported?()=>void toggleDraft(item):undefined} onOpen={()=>void openItem(item.id)} onMove={(target)=>void move(item,target)} onUp={index>0&&live[index-1].state==="pending"?()=>void move(item,lane.id,live[index-1].id):undefined} onDown={index<live.length-1?()=>void move(item,lane.id,live[index+2]?.id):undefined}
       onRetry={()=>void run(()=>client().POST("/api/v1/projects/{projectId}/work-queue/items/{itemId}/retry",{params:{path:{...path,itemId:item.id}},body:{revision:item.revision}}))}
       onRemove={()=>setConfirmation(item.state==="pending"?{title:"Delete work item?",description:"This pending prompt will be removed from the queue.",action:()=>client().DELETE("/api/v1/projects/{projectId}/work-queue/items/{itemId}",{params:{path:{...path,itemId:item.id},query:{revision:item.revision}}})}:{title:"Cancel this work item?",description:"Its lead, task agents and reviewer will stop. The next pending item can start once shutdown is confirmed. History is retained.",action:()=>client().POST("/api/v1/projects/{projectId}/work-queue/items/{itemId}/cancel",{params:{path:{...path,itemId:item.id}},body:{revision:item.revision}})})}/>)}
       {!live.length&&<p className="px-2 py-6 text-center text-xs text-muted-foreground">No pending work</p>}
       <Button variant="quiet" size="sm" className="w-full justify-start text-muted-foreground" disabled={busy} onClick={()=>openNewItem(lane.id)}><Plus/>Add work</Button>
      </div>
      {completed.length>0&&<details className="mt-4 border-t border-border/40 pt-3"><summary className="cursor-pointer text-xs text-muted-foreground">Completed · {completed.length}</summary><div className="mt-3 space-y-2">{completed.map(item=><QueueCard key={item.id} item={item} running={data.queue.running} busy={busy} hostId={hostId} projectId={projectId} lanes={[]} onOpen={()=>void openItem(item.id)}/>)}</div></details>}
     </section>;
    })}
   </div>
   {data.hasMore&&<p className="mt-4 text-xs text-muted-foreground">Showing the latest 1,000 items. Pending and in-progress work is shown first.</p>}
  </div>
  {laneEditor&&<div role="dialog" aria-modal="true" aria-label={laneEditor.id?"Rename lane":"New lane"} className="absolute inset-0 z-20 flex items-center justify-center bg-background/90 p-6"><form className="w-full max-w-md rounded-xl border border-border bg-background p-5 shadow-lg" onSubmit={event=>{event.preventDefault();void run(()=>laneEditor.id?client().PUT("/api/v1/projects/{projectId}/work-queue/lanes/{laneId}",{params:{path:{...path,laneId:laneEditor.id}},body:{name:laneEditor.name}}):client().POST("/api/v1/projects/{projectId}/work-queue/lanes",{params:{path},body:{name:laneEditor.name}}),()=>setLaneEditor(null));}}><h2 className="mb-4 font-medium">{laneEditor.id?"Rename lane":"New lane"}</h2><Input aria-label="Lane name" autoFocus maxLength={60} value={laneEditor.name} onChange={e=>setLaneEditor({...laneEditor,name:e.target.value})}/><div className="mt-4 flex justify-end gap-2"><Button type="button" variant="quiet" onClick={()=>setLaneEditor(null)}>Cancel</Button><Button disabled={busy||!laneEditor.name.trim()}>Save</Button></div>{error&&<p role="alert" className="mt-3 text-sm text-destructive">{error}</p>}</form></div>}
  {confirmation&&<div className="absolute inset-0 z-30 flex items-center justify-center bg-background/90 p-6" role="alertdialog" aria-modal="true" aria-label={confirmation.title}><div className="max-w-md rounded-xl border border-border bg-background p-5 shadow-lg"><h2 className="font-medium">{confirmation.title}</h2><p className="mt-2 text-sm text-muted-foreground">{confirmation.description}</p><div className="mt-5 flex justify-end gap-2"><Button variant="quiet" disabled={busy} onClick={()=>setConfirmation(null)}>Keep working</Button><Button disabled={busy} onClick={()=>void run(confirmation.action,()=>setConfirmation(null))}>Confirm</Button></div>{error&&<p role="alert" className="mt-3 text-sm text-destructive">{error}</p>}</div></div>}
  {editor&&<WorkQueueEditor key={editor.item?.id??draft?.requestId} draft={draft} onDraftChange={update=>updateDraft(draftKey,update)} initial={editor.item} laneId={editor.laneId} lanes={data.lanes} defaults={data.defaults} autoMergeSupported={data.autoMergeSupported} draftSupported={Boolean(data.draftSupported)} hostId={hostId} projectId={projectId} busy={busy} error={error} onClose={closeEditor} onSave={(title,prompt,laneId,settings,clientRequestId,isDraft)=>void run(()=>editor.item?client().PUT("/api/v1/projects/{projectId}/work-queue/items/{itemId}",{params:{path:{...path,itemId:editor.item.id}},body:{title:title||undefined,prompt,laneId,settings,draft:data.draftSupported?isDraft:undefined,revision:editor.item.revision}}):client().POST("/api/v1/projects/{projectId}/work-queue/items",{params:{path},body:{title:title||undefined,prompt,laneId,settings,clientRequestId,draft:data.draftSupported?isDraft:undefined}}),()=>{if(!editor.item)clearDraft(draftKey,clientRequestId);setEditor(null);},editor.item?undefined:clientRequestId)}/>}
 </section>;
}

function QueueCard({item,running,busy,hostId,projectId,lanes,onOpen,onToggleDraft,onMove,onUp,onDown,onRetry,onRemove}: {item: Summary; running: boolean; busy: boolean; hostId: string;projectId: string;lanes: Lane[];onOpen:()=>void;onToggleDraft?:()=>void;onMove?:(lane:string)=>void;onUp?:()=>void;onDown?:()=>void;onRetry?:()=>void;onRemove?:()=>void}) {
 const active=item.state==="in_progress";const label=workQueuePhase(item,running);
 return <article className={`rounded-lg border bg-background p-3 ${item.error?"border-destructive/35":active?"border-primary/25":"border-border/45"}`}>
  <div className="mb-2 flex items-center gap-2 text-xs text-muted-foreground">{active&&["Starting","Working","Stopping","Cancelling"].includes(label)?<LoaderCircle className="size-3.5 animate-spin"/>:item.state==="completed"?<CircleCheck className="size-3.5"/>:label==="Paused"?<Pause className="size-3.5"/>:<Clock className="size-3.5"/>}<span className={item.error?"text-destructive":""}>{label}</span><span className="flex-1"/>
   {onRemove&&<DropdownMenu><DropdownMenuTrigger asChild><Button size="icon-sm" variant="quiet" disabled={busy} aria-label={`Work item options: ${(item.title||item.promptPreview).slice(0,50)}`}><MoreVertical/></Button></DropdownMenuTrigger><DropdownMenuContent align="end"><DropdownMenuItem onSelect={onOpen}>{item.state==="pending"?"Edit work item":"View saved prompt"}</DropdownMenuItem>{item.state==="pending"&&<>{onToggleDraft&&<DropdownMenuItem onSelect={onToggleDraft}>{item.draft?"Mark as pending":"Mark as draft"}</DropdownMenuItem>}<DropdownMenuItem disabled={!onUp} onSelect={onUp}><ArrowUp/>Move up</DropdownMenuItem><DropdownMenuItem disabled={!onDown} onSelect={onDown}><ArrowDown/>Move down</DropdownMenuItem>{lanes.filter(lane=>lane.id!==item.laneId).map(lane=><DropdownMenuItem key={lane.id} onSelect={()=>onMove?.(lane.id)}>Move to {lane.name}</DropdownMenuItem>)}</>}{item.error&&onRetry&&(item.state==="pending"||Boolean(item.leadSessionId)||item.phase==="stopping")&&<DropdownMenuItem onSelect={onRetry}><RefreshCw/>Retry</DropdownMenuItem>}<DropdownMenuItem onSelect={onRemove}><Trash2/>{item.state==="pending"?"Delete":"Cancel work"}</DropdownMenuItem></DropdownMenuContent></DropdownMenu>}
  </div>
  <button type="button" className="w-full break-words text-left text-sm leading-relaxed hover:text-primary" onClick={onOpen}>{item.title?<><span className="mb-1 block font-medium">{item.title}</span>{" "}<span className="line-clamp-4 text-muted-foreground">{item.promptPreview}</span></>:<span className="line-clamp-4">{item.promptPreview}</span>}</button>
  <div className="mt-3 flex min-w-0 items-center gap-1.5 text-xs text-muted-foreground"><AgentAvatar provider={item.lead.agent??""} className="size-3.5"/><span className="truncate" title={item.lead.agentConfig?.model}>{agentLabel(item.lead.agent??"")}{item.lead.agentConfig?.model?` · ${item.lead.agentConfig.model}`:""}</span></div>
  {item.autoReview&&<p className="mt-2 flex items-center gap-1.5 text-xs text-muted-foreground" title="This task’s PRs will be automatically reviewed."><ShieldCheck className="size-3.5"/>Auto review</p>}
  {item.autoMerge&&<p className="mt-2 flex items-center gap-1.5 text-xs text-muted-foreground" title="This lane stays occupied until all of this task’s PRs are merged."><GitMerge className="size-3.5"/>Auto merge</p>}
  {item.error&&<p className="mt-2 break-words text-xs text-destructive">{item.error}</p>}
  {item.leadSessionId&&<Link to="/host/$hostId/project/$projectId/session/$sessionId" params={{hostId,projectId,sessionId:item.leadSessionId}} search={{}} className="mt-3 inline-flex items-center gap-1 text-xs text-primary hover:underline">Open task<ChevronRight className="size-3"/></Link>}
 </article>;
}

function WorkQueueEditor({draft,onDraftChange,initial,laneId:initialLane,lanes,defaults,autoMergeSupported,draftSupported,hostId,projectId,busy,error,onClose,onSave}: {draft?:WorkQueueDraft;onDraftChange:(update:(draft:WorkQueueDraft)=>WorkQueueDraft)=>void;initial?:Item;laneId:string;lanes:Lane[];defaults:Settings;autoMergeSupported:boolean;draftSupported:boolean;hostId:string;projectId:string;busy:boolean;error:string;onClose:()=>void;onSave:(title:string,prompt:string,lane:string,settings:Settings,requestId:string,isDraft:boolean)=>void}) {
 const [itemDraft,setItemDraft]=useState<WorkQueueDraft>(()=>({requestId:crypto.randomUUID(),title:initial?.title??"",isDraft:Boolean(initial?.draft),prompt:initial?.prompt??"",laneId:initialLane,settings:structuredClone(initial?.settings??defaults)}));
 const {requestId,title="",isDraft=false,prompt,laneId,settings}=initial?itemDraft:draft!;
 const setForm=initial?setItemDraft:onDraftChange;
 const setSettings=(update:Settings|((current:Settings)=>Settings))=>setForm(current=>({...current,settings:typeof update==="function"?update(current.settings):update}));
 const [additionalValid,setAdditionalValid]=useState(true);
 const [leadValid,setLeadValid]=useState(true);const [reviewerValid,setReviewerValid]=useState(true);const [presetsValid,setPresetsValid]=useState(true);
 const readOnly=Boolean(initial&&initial.state!=="pending");
 const patch=(change:Partial<Settings>)=>setSettings(current=>({...current,...change}));
 return <div role="dialog" aria-modal="true" aria-label={initial?"Work item":"New work item"} onKeyDown={event=>{if(event.key==="Escape"&&!busy)onClose();}} className="absolute inset-0 z-20 flex flex-col bg-background">
  <div className="flex shrink-0 items-center justify-between border-b border-border/50 px-6 py-3"><h2 className="text-sm font-medium">{initial?readOnly?"Saved work item":"Edit work item":"New work item"}</h2><Button variant="quiet" size="icon-sm" aria-label="Close work item" disabled={busy} onClick={onClose}><X/></Button></div>
  <div className="min-h-0 flex-1 overflow-auto px-6 py-8"><div className="mx-auto w-full max-w-(--ao-chat-max-width) space-y-6">
   <div><h3 className="text-xl font-medium">What do you want to work on?</h3><p className="mt-2 text-sm text-muted-foreground">{isDraft?"Drafts stay saved until you mark them as pending.":"The orchestrator starts a new lead with this prompt when its lane is free."}</p></div>
   <label className="block space-y-2 text-sm"><span>Title <span className="text-muted-foreground">(optional)</span></span><Input aria-label="Work item title" autoFocus={!readOnly} readOnly={readOnly} disabled={busy} maxLength={120} value={title} onChange={event=>{const title=event.target.value;setForm(current=>({...current,title}));}} placeholder="A short name for this work item"/></label>
   <textarea aria-label="Work item prompt" readOnly={readOnly||busy} value={prompt} maxLength={102400} onChange={event=>{const prompt=event.target.value;setForm(current=>({...current,prompt}));}} placeholder="Describe the change or issue to work on…" className="min-h-44 w-full resize-y rounded-xl border border-border bg-muted/15 p-4 text-sm leading-relaxed outline-none focus:border-primary/40"/>
   <fieldset disabled={readOnly||busy} className="space-y-5 disabled:opacity-75">
    <div className="rounded-xl bg-muted/20 p-4"><label className="flex items-center gap-2 text-sm font-medium"><input type="checkbox" checked={isDraft} disabled={!draftSupported} onChange={event=>{const isDraft=event.target.checked;setForm(current=>({...current,isDraft}));}}/>Draft</label><p className="mt-1 text-xs text-muted-foreground">{draftSupported?"Draft items stay editable and won’t start while the queue is running.":"Update this host’s daemon to save draft items."}</p></div>
    <div className="flex flex-wrap items-center gap-5 text-sm"><label className="flex items-center gap-2">Lane<select aria-label="Work item lane" className="rounded-md border border-border bg-background px-3 py-1.5" value={laneId} onChange={event=>{const laneId=event.target.value;setForm(current=>({...current,laneId}));}}>{lanes.map(lane=><option key={lane.id} value={lane.id}>{lane.name}</option>)}</select></label><label className="flex items-center gap-2">Interface<select aria-label="Lead interface" className="rounded-md border border-border bg-background px-3 py-1.5" value={settings.mode} onChange={event=>patch({mode:event.target.value as Settings["mode"]})}><option value="chat">Chat UI</option><option value="tui">Terminal UI</option></select></label></div>
    <div className="rounded-xl bg-muted/20 p-4"><QueueRole role="worker" label="Lead" value={{harness:settings.lead.agent??"",agentConfig:settings.lead.agentConfig??{}}} hostId={hostId} projectId={projectId} onValidityChange={setLeadValid} onChange={update=>setSettings(current=>{
     const lead=update({harness:current.lead.agent??"",agentConfig:current.lead.agentConfig});
     return {...current,lead:{agent:lead.harness,agentConfig:lead.agentConfig}};
    })}/></div>
    <details className="rounded-xl bg-muted/20 p-4"><summary className="cursor-pointer text-sm font-medium">Task agents <span className="font-normal text-muted-foreground">· {settings.taskAgents.length} named profiles</span></summary><div className="mt-4"><GeneralAgentPresetsEditor title="Task agents" description="Available by name to this lead and its agent tabs. Agents are started when requested." value={settings.taskAgents} scope="global" hostId={hostId} onValidityChange={setPresetsValid} onChange={next=>setSettings(current=>({...current,taskAgents:(typeof next==="function"?next(current.taskAgents):next)??[]}))}/></div></details>
    <div className="rounded-xl bg-muted/20 p-4"><label className="flex items-center gap-2 text-sm font-medium"><input type="checkbox" checked={settings.autoReview} onChange={event=>patch({autoReview:event.target.checked})}/>Automatic review</label><p className="mt-1 text-xs text-muted-foreground">Review the lead’s PR before advancing the lane.</p>{settings.autoReview&&<div className="mt-4"><QueueRole role="reviewer" label="Reviewer" value={settings.reviewer} hostId={hostId} projectId={projectId} onValidityChange={setReviewerValid} onChange={update=>setSettings(current=>({...current,reviewer:update(current.reviewer)}))}/><AdditionalReviewersEditor value={settings.additionalReviewers??[]} hostId={hostId} projectId={projectId} onValidityChange={setAdditionalValid} onChange={update=>setSettings(current=>({...current,additionalReviewers:update(current.additionalReviewers??[])}))}/></div>}</div>
    <div className="rounded-xl bg-muted/20 p-4"><label className="flex items-center gap-2 text-sm font-medium"><input type="checkbox" checked={Boolean(settings.autoMerge)} disabled={!autoMergeSupported} onChange={event=>patch({autoMerge:event.target.checked})}/>Auto merge</label><p className="mt-1 text-xs text-muted-foreground">{autoMergeSupported?"Squash merge when ready. Keep this lane occupied until all PRs are merged.":"Update this host’s daemon to enable automatic merging."}</p></div>
   </fieldset>
   {error&&<p role="alert" className="rounded-lg bg-destructive/10 p-3 text-sm text-destructive">{error}</p>}
   <div className="flex items-center justify-between gap-4"><p className="text-xs text-muted-foreground">{readOnly?"These launch settings are retained with the work item.":"Settings are saved with this item. Later project changes won’t alter it."}</p><div className="flex shrink-0 gap-2"><Button variant="quiet" disabled={busy} onClick={onClose}>{readOnly?"Close":"Cancel"}</Button>{!readOnly&&<Button disabled={busy||(isDraft&&!draftSupported)||!prompt.trim()||!leadValid||!presetsValid||(settings.autoReview&&(!reviewerValid||!additionalValid))||!settings.lead.agent||(!settings.lead.agentConfig?.model&&!settings.lead.agentConfig?.mode)} onClick={()=>onSave(title.trim(),prompt,laneId,settings,requestId,isDraft)}>{busy?<LoaderCircle className="animate-spin"/>:<Plus/>}{initial?"Save changes":isDraft?"Save draft":"Add to queue"}</Button>}</div></div>
  </div></div>
 </div>;
}
function QueueRole({role,label,value,hostId,projectId,onChange,onValidityChange}: {role:"worker"|"reviewer";label:string;value:Settings["reviewer"];hostId:string;projectId:string;onChange:(update:(current:Settings["reviewer"])=>Settings["reviewer"])=>void;onValidityChange:(value:boolean)=>void}) {
 const agents=useAgentReadinessQuery(true,hostId);const config=value.agentConfig??{};const harness=value.harness??"";
 // Model selection also clears mode and may apply an effort default in the same
 // React batch. Merge each callback into current state instead of the render snapshot.
 const patchConfig=(change:Partial<NonNullable<typeof config>>)=>onChange(current=>({...current,agentConfig:{...current.agentConfig,...change}}));
 const valid=useCallback((next:boolean)=>onValidityChange(next),[onValidityChange]);
 return <div className="space-y-3"><p className="text-sm font-medium">{label}</p><div className="flex flex-wrap items-center gap-2"><RequiredAgentField id={`queue-${role}`} label={`${label} harness`} value={harness} placeholder="Choose harness" variant="settings-control" agents={agents.data?.agents.filter(agent=>isLaunchableAgent(agent)&&(role!=="reviewer"||KNOWN_REVIEWER_HARNESS_IDS.has(agent.id)))} hostId={hostId} onChange={next=>onChange(current=>({harness:next,agentConfig:{permissions:current.agentConfig?.permissions??"auto"}}))}/><AgentModelField role={role} roleLabel={label} agentId={harness} projectId={projectId} hostId={hostId} model={config.model??""} mode={config.mode??""} effort={config.effort??""} keepDefaultSelection onModelChange={model=>patchConfig({model})} onModeChange={mode=>patchConfig({mode})} onEffortChange={effort=>patchConfig({effort})} onValidityChange={valid}/></div><div className="flex items-center justify-between gap-4 text-sm text-muted-foreground"><span>Approval</span><ProjectRolePermissions role={role} label={`${label} approval`} agent={harness} value={config.permissions??"auto"} onChange={permissions=>patchConfig({permissions})}/></div></div>;
}
