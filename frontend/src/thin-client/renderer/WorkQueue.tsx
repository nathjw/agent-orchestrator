import { WorkflowEnding } from "../../renderer/components/WorkflowEnding";
import { useWorkflowRun } from "../../renderer/hooks/useTaskWorkflow";
import { projectRun } from "../../renderer/lib/workflow-run";
import { PageTopbar, PageTopbarTitle } from "../../renderer/components/PageTopbar";
import { TaskGroupPicker, type GroupRef } from "../../renderer/components/TaskGroups";
import { InheritReviewerDefaults } from "../../renderer/components/settings/ProjectAgentRoleControls";
import { TaskWorkflowFields } from "../../renderer/components/TaskWorkflowFields";
import { SettingsSection } from "../../renderer/components/settings/SettingsSection";
import { TaskTypeBadge } from "../../renderer/components/TaskTypeBadge";
import { normalizeWorkItemSettings } from "./work-item-defaults";
import { TaskCostLimitSummary } from "../../renderer/components/TaskCostLimit";
import { createContext, useContext, useCallback, useEffect, useRef, useState } from "react";
import { useQuery, useQueryClient } from "@tanstack/react-query";
import { Link } from "@tanstack/react-router";
import type { components } from "../../api/schema";
import { useHostConnection } from "../../renderer/hooks/useHostConnection";
import { useBackNavigation } from "../../renderer/lib/back-navigation";
import { clientForSessionHost } from "../../renderer/lib/host-clients";
import { modelIdLabel } from "../../renderer/lib/model-labels";
import { agentLabel } from "../../renderer/lib/agent-options";
import { AgentAvatar } from "../../renderer/components/AgentAvatar";
import { Button } from "../../renderer/components/ui/button";
import { CommandBar, CommandDialog, commandInputClassName } from "../../renderer/components/ui/command";
import { Input } from "../../renderer/components/ui/input";
import { DropdownMenu, DropdownMenuContent, DropdownMenuItem, DropdownMenuTrigger } from "../../renderer/components/ui/dropdown-menu";
import { ArrowDown, ArrowUp, ChevronRight, CircleCheck, Clock, Columns2, GitMerge, LoaderCircle, MoreVertical, Pause, Play, Plus, RefreshCw, Search, ShieldCheck, Trash2, X } from "../../renderer/components/app-icons";

import { useFileAttachments, purgeFileAttachments, type FileAttachment } from "../../renderer/hooks/useFileAttachments";
import { AttachmentFileText, AttachmentThumbnail } from "../../renderer/components/chat/StagedAttachmentItems";
import { Paperclip } from "lucide-react";
import { WorkItemSettingsFields } from "./WorkItemSettingsFields";
import { useWorkQueueDraftStore, workQueueDraftKey, type WorkQueueDraft } from "./work-queue-drafts";

type Item = components["schemas"]["WorkQueueItem"];
type Summary = components["schemas"]["WorkQueueItemSummary"];
type Category = NonNullable<Item["category"]>;
const categoryLabels: Record<Category,string> = {feature:"Feature",bug:"Bug",chore:"Chore",other:"Other"};
const categoryColors: Record<Category,string> = {feature:"bg-primary/10 text-primary",bug:"bg-destructive/10 text-destructive",chore:"bg-amber-500/10 text-amber-600 dark:text-amber-400",other:"bg-muted text-muted-foreground"};
type Settings = components["schemas"]["WorkQueueSettings"];
const attachmentKey=(host:string,project:string,request:string)=>JSON.stringify(["queue",host,project,request]);
type Lane = components["schemas"]["WorkQueueLane"];
type LaneEditorState = {id?: string; name: string; maxConcurrency: string; originalName?: string; originalMaxConcurrency?: number};
export const workQueueKey = (host: string, project: string) => ["project-work-queue", host, project] as const;
export function workQueuePhase(item: Summary, running: boolean) {
 if (item.cancelRequested && item.state !== "completed") return "Cancelling";
 if (item.outcome === "cancelled") return "Cancelled";
 if (item.error) return "Needs attention";
 if (item.state === "completed" && item.workflowRef) return "Queue received the result";
 if (item.state === "completed") return item.taskType === "planning" ? "Plan accepted" : item.taskType === "pr_review" ? "Review completed" : item.autoMerge ? "Merged" : "Ready to merge";
 if (item.state === "pending") return item.draft ? "Draft" : item.dependencies?.some(dependency=>dependency.state!=="completed"||dependency.outcome!=="completed") ? "Waiting for dependencies" : "Pending";
 if (!running && item.phase !== "paused") return "Stopping";
 return ({starting:"Starting",running:"Working",paused:"Paused",stopping:"Stopping",blocked:"Needs attention"} as Record<string,string>)[item.phase] ?? item.phase;
}
export function orderedQueueItems(items: Summary[], lane: string) {
 return items.filter(item => item.laneId === lane).sort((a,b) => Number(b.state === "in_progress") - Number(a.state === "in_progress") || a.position - b.position || a.id.localeCompare(b.id));
}
function laneConcurrencyValid(value: string) {
 const parsed=Number(value);
 return Number.isInteger(parsed)&&parsed>=1&&parsed<=100;
}
function definedConcurrency(value: string) {
 return laneConcurrencyValid(value)?value:"1–100";
}

/** All scheduling and process control belongs to the connected daemon. */
type OpenSession = (id: string) => void;
const QueueNavigation = createContext<OpenSession | undefined>(undefined);

function QueueSessionLink({ hostId, projectId, sessionId, children, className, title }: {
 hostId: string; projectId: string; sessionId: string; children: React.ReactNode; className: string; title?: string;
}) {
 const open = useContext(QueueNavigation);
 return open ? <button type="button" title={title} className={className} onClick={() => open(sessionId)}>{children}</button> :
  <Link to="/host/$hostId/project/$projectId/session/$sessionId" params={{hostId,projectId,sessionId}} search={{}} title={title} className={className}>{children}</Link>;
}

export function WorkQueue({hostId, projectId, initialItemId, onOpenSession, embedded = false}: {embedded?: boolean; hostId: string; projectId: string; initialItemId?: string; onOpenSession?: OpenSession}) {
 const connection = useHostConnection(hostId);
 const client = () => clientForSessionHost(hostId);
 const cache = useQueryClient();
 const [actionBusy, setBusy] = useState(false);
 const [actionError, setError] = useState("");
 const [completedOpen,setCompletedOpen] = useState(false);
 const [completedSearch,setCompletedSearch] = useState("");
 const completedButton = useRef<HTMLButtonElement>(null);
 const draftKey = workQueueDraftKey(hostId,projectId);
 // A linked item opens over the project's queue. Only the full queue
 // resumes an existing draft. An embedded queue can edit one it starts.
 const projectDraft = useWorkQueueDraftStore(state=>state.drafts[draftKey]);
 const [startedHere, setStartedHere] = useState<string>();
 const draft = !embedded || projectDraft?.requestId === startedHere ? projectDraft : undefined;
 const otherDraft = !!projectDraft && !draft;
 const {setDraft,updateDraft,setSubmission,clearDraft} = useWorkQueueDraftStore.getState();
 const updateEditorDraft=useCallback((update:(draft:WorkQueueDraft)=>WorkQueueDraft)=>updateDraft(draftKey,update),[draftKey,updateDraft]);
 const busy = actionBusy || Boolean(draft?.submitting);
 const error = actionError || draft?.error || "";
 const [itemEditor, setEditor] = useState<{item: Item; laneId: string} | null>(null);
 const editor = itemEditor ?? (draft ? {laneId:draft.laneId,item:undefined} : null);
 const [laneEditor, setLaneEditor] = useState<LaneEditorState | null>(null);
 const [confirmation, setConfirmation] = useState<{title: string; description: string; action: () => Promise<unknown>} | null>(null);
 useBackNavigation(completedOpen&&!editor&&!confirmation,()=>{if(!busy)setCompletedOpen(false);},40);
 useBackNavigation(Boolean(laneEditor),()=>{if(!busy)setLaneEditor(null);},50);
 useBackNavigation(Boolean(confirmation),()=>{if(!busy)setConfirmation(null);},60);
 const query = useQuery({queryKey:workQueueKey(hostId,projectId),enabled:Boolean(connection.baseUrl),retry:false,queryFn:async()=>{
  const {data,error} = await client().GET("/api/v1/projects/{projectId}/work-queue",{params:{path:{projectId}}});
  if (error) throw new Error(error.message ?? "Unable to load the work queue.");
  return data!;
 }});
 const requestedItem = useRef<string | undefined>(undefined);
 useEffect(()=>{
  if(!initialItemId || !connection.baseUrl || requestedItem.current === initialItemId) return;
  requestedItem.current = initialItemId;
  let active = true;
  void clientForSessionHost(hostId).GET("/api/v1/projects/{projectId}/work-queue/items/{itemId}",{params:{path:{projectId,itemId:initialItemId}}}).then(({data,error})=>{
   if(!active)return;
   if(error)setError(error.message ?? "Unable to open proposal");
   else if(data)setEditor({item:data.item,laneId:data.item.laneId});
  }).catch(error=>{if(active)setError(String(error));});
  return ()=>{active=false;requestedItem.current=undefined;};
 },[initialItemId,hostId,projectId,connection.baseUrl]);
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
 const setLanePaused = (lane: Lane) => run(()=>client().PUT("/api/v1/projects/{projectId}/work-queue/lanes/{laneId}/paused",{params:{path:{...path,laneId:lane.id}},body:{paused:!lane.paused}}));
 const openItem = (id: string) => run(async()=>{
  const result = await client().GET("/api/v1/projects/{projectId}/work-queue/items/{itemId}",{params:{path:{...path,itemId:id}}});
  if(result.error) return result;setEditor({item:result.data!.item,laneId:result.data!.item.laneId});return result;
 });
 const toggleDraft = (item: Summary) => run(async()=>{
  const result = await client().GET("/api/v1/projects/{projectId}/work-queue/items/{itemId}",{params:{path:{...path,itemId:item.id}}});
  if(result.error)return result;
  const saved=result.data!.item;
  const updated = await client().PUT("/api/v1/projects/{projectId}/work-queue/items/{itemId}",{params:{path:{...path,itemId:item.id}},body:{title:saved.title,prompt:saved.prompt,laneId:saved.laneId,...(saved.parallelisable?{parallelisable:true}:{}),settings:saved.settings,draft:!item.draft,revision:item.revision}});
  if(item.draft && updated.error?.code==="WORKFLOW_PUBLISHER_REQUIRED"){
   setEditor({item:{...saved,draft:false},laneId:saved.laneId});
   return;
  }
  return updated;
 });
 const move = (item: Summary,laneId: string,beforeId?: string) => run(()=>client().POST("/api/v1/projects/{projectId}/work-queue/items/{itemId}/move",{params:{path:{...path,itemId:item.id}},body:{revision:item.revision,laneId,beforeId}}));
 const queueTitle = <PageTopbarTitle as="h1" icon={<Columns2 className="size-4 shrink-0"/>}>Work queue</PageTopbarTitle>;
 if (!data) return <>
  <PageTopbar lead={queueTitle}/>
  <div className="p-6 text-sm text-muted-foreground">{query.error?<div role="alert" className="space-y-3"><p>{query.error.message}</p><Button variant="quiet" onClick={()=>void query.refetch()}>Try again</Button></div>:"Loading work queue…"}</div>
 </>;
 const openNewItem = (laneId: string) => {
  if (useWorkQueueDraftStore.getState().drafts[draftKey]) return;
  const requestId = crypto.randomUUID();
  setStartedHere(requestId);
  setDraft(draftKey,{requestId,title:"",category:"other",prompt:"",parallelisable:false,isDraft:false,laneId,settings:structuredClone({...data.defaults,autoMerge:Boolean(data.defaults.autoMerge)})});
 };
 const saveLane = (editor: LaneEditorState) => run(async()=>{
  const maxConcurrency=Number(editor.maxConcurrency);
  if(editor.id){
   const saved=data!.lanes.find(lane=>lane.id===editor.id);
   if(!saved)return {error:{message:"Lane not found. Refresh and try again."}};
   if(editor.name.trim()!==editor.originalName){
    const result=await client().PUT("/api/v1/projects/{projectId}/work-queue/lanes/{laneId}",{params:{path:{...path,laneId:editor.id}},body:{name:editor.name}});
    if(result.error)return result;
   }
   if(maxConcurrency!==editor.originalMaxConcurrency){
    const result=await client().PUT("/api/v1/projects/{projectId}/work-queue/lanes/{laneId}/concurrency",{params:{path:{...path,laneId:editor.id}},body:{maxConcurrency}});
    if(result.error)return result;
   }
   return {data:{ok:true}};
  }
  return client().POST("/api/v1/projects/{projectId}/work-queue/lanes",{params:{path},body:{name:editor.name,maxConcurrency}});
 },()=>setLaneEditor(null));
 const closeEditor = () => {if(busy)return;if(!editor?.item && draft)clearDraft(draftKey,draft.requestId);setEditor(null);setError("");};
 const active = data.items.filter(item=>item.state==="in_progress");
 const completed = data.items.filter(item=>item.state==="completed").sort((a,b)=>(b.completedAt??b.updatedAt).localeCompare(a.completedAt??a.updatedAt)||a.id.localeCompare(b.id));
 const completedMatches = completed.filter(item=>[item.title,item.promptPreview,item.leadSessionId,item.raisedByAgent?.name].some(text=>text?.toLowerCase().includes(completedSearch.trim().toLowerCase())));
 const completedVisible = completedOpen&&!editor&&!confirmation;
 return <QueueNavigation.Provider value={onOpenSession}><section className="flex min-h-0 flex-1 flex-col" aria-label="Project work queue">
  {/* The floating title bar is transparent. Only the active view should paint or receive focus. */}
  <div hidden={Boolean(editor)} className="flex min-h-0 flex-1 flex-col">
  <PageTopbar
   lead={<>{queueTitle}<span className={`shrink-0 rounded-full px-2 py-0.5 text-xs ${data.queue.running?"bg-primary/10 text-primary":"bg-muted text-muted-foreground"}`}>{data.queue.running?"Running":"Stopped"}</span></>}
   actions={<>
    <Button title="Add lane" aria-label="Lane" variant="quiet" size="sm" disabled={busy||data.lanes.length>=16} onClick={()=>setLaneEditor({name:`Lane ${data.lanes.length+1}`,maxConcurrency:"2"})}><Columns2/><span className="@max-[32rem]:hidden">Lane</span></Button>
    <Button title={data.queue.running?"Stop queue":"Start queue"} aria-label={data.queue.running?"Stop queue":"Start queue"} variant="secondary" size="sm" disabled={busy} onClick={()=>data.queue.running&&active.length?setConfirmation({title:"Stop work queue?",description:"Running leads, task agents and reviewers in this queue will stop. Starting the queue resumes their work. History and worktrees are retained.",action:()=>setRunning(false)}):void run(()=>setRunning(!data.queue.running))}>{data.queue.running?<Pause/>:<Play/>}<span className="@max-[32rem]:hidden">{data.queue.running?"Stop queue":"Start queue"}</span></Button>
    <Button size="sm" disabled={busy || otherDraft} onClick={()=>openNewItem(data.lanes[0].id)}><Plus/>Work item</Button>
   </>}
  />
  {otherDraft && <p className="mx-6 mt-4 text-xs text-muted-foreground">A draft is open in the project queue. Finish it there before adding another work item.</p>}
  {!editor&&!laneEditor&&!confirmation&&!completedVisible&&(error||data.queue.error)&&<div role="alert" className="mx-6 mt-4 flex items-start justify-between gap-4 rounded-lg bg-destructive/10 p-3 text-sm text-destructive"><div><p>{error||data.queue.error}</p>{data.queue.error&&<Button variant="quiet" size="sm" disabled={busy} onClick={()=>void run(()=>setRunning(data.queue.running))}><RefreshCw/>Retry queue</Button>}</div>{error&&<button aria-label="Dismiss error" onClick={()=>setError("")}><X className="size-4"/></button>}</div>}
  <div className="flex-1 overflow-auto p-6">
   <div className="mb-4 flex flex-wrap items-center gap-x-4 gap-y-2 text-xs text-muted-foreground"><span>{data.items.filter(item=>item.state==="pending"&&!item.draft).length} pending</span><span>{data.items.filter(item=>item.draft).length} draft</span><span>{active.length} in progress</span><span>Lanes run in parallel. Each lane runs up to its max concurrency (default 2); unflagged items wait unless an active item is parallelisable.</span><span className="flex items-center gap-1"><CircleCheck className="size-3.5"/>Planning waits for accepted results; PR Review waits for review completion. Implementation follows PR readiness and merge settings.</span></div>
   <div className="grid min-w-fit grid-flow-col auto-cols-[minmax(300px,1fr)] items-start gap-4" style={{gridTemplateColumns:`repeat(${data.lanes.length}, minmax(300px, 1fr))`}}>
    {data.lanes.map(lane=>{
     const live=orderedQueueItems(data.items,lane.id).filter(item=>item.state!=="completed");
     return <section key={lane.id} aria-label={lane.name} className="min-w-0 rounded-xl bg-muted/25 p-3">
      <div className="mb-3 flex items-center gap-2 px-1"><h2 className="min-w-0 flex-1 truncate text-sm font-medium">{lane.name}</h2>{lane.paused&&<span className="rounded-full bg-muted px-2 py-0.5 text-xs text-muted-foreground" title="New work waits until this lane is resumed. Running tasks continue.">Paused</span>}<span className="text-xs text-muted-foreground" title="Maximum concurrent items in this lane">max {lane.maxConcurrency??2}</span><span className="text-xs text-muted-foreground">{live.length}</span><DropdownMenu><DropdownMenuTrigger asChild><Button variant="quiet" size="icon-sm" disabled={busy} aria-label={`${lane.name} options`}><MoreVertical/></Button></DropdownMenuTrigger><DropdownMenuContent align="end"><DropdownMenuItem disabled={busy} onSelect={()=>void setLanePaused(lane)}>{lane.paused?<Play/>:<Pause/>}{lane.paused?"Resume lane":"Pause lane"}</DropdownMenuItem><DropdownMenuItem onSelect={()=>setLaneEditor({id:lane.id,name:lane.name,originalName:lane.name,maxConcurrency:String(lane.maxConcurrency??2),originalMaxConcurrency:lane.maxConcurrency??2})}>Edit lane</DropdownMenuItem><DropdownMenuItem disabled={live.length>0||data.lanes.length===1} onSelect={()=>setConfirmation({title:`Delete ${lane.name}?`,description:"This empty lane will be removed.",action:()=>client().DELETE("/api/v1/projects/{projectId}/work-queue/lanes/{laneId}",{params:{path:{...path,laneId:lane.id}}})})}>Delete empty lane</DropdownMenuItem></DropdownMenuContent></DropdownMenu></div>
      <div className="space-y-2">{live.map((item,index)=><QueueCard key={item.id} item={item} running={data.queue.running} busy={busy} hostId={hostId} projectId={projectId} lanes={data.lanes} onToggleDraft={()=>void toggleDraft(item)} onOpen={()=>void openItem(item.id)} onMove={(target)=>void move(item,target)} onUp={index>0&&live[index-1].state==="pending"?()=>void move(item,lane.id,live[index-1].id):undefined} onDown={index<live.length-1?()=>void move(item,lane.id,live[index+2]?.id):undefined}
       onRetry={()=>void run(()=>client().POST("/api/v1/projects/{projectId}/work-queue/items/{itemId}/retry",{params:{path:{...path,itemId:item.id}},body:{revision:item.revision}}))}
       onRemove={()=>setConfirmation(item.state==="pending"?{title:"Delete work item?",description:"This pending prompt will be removed from the queue.",action:()=>client().DELETE("/api/v1/projects/{projectId}/work-queue/items/{itemId}",{params:{path:{...path,itemId:item.id},query:{revision:item.revision}}})}:{title:"Cancel this work item?",description:"Its lead, task agents and reviewer will stop. The next pending item can start once shutdown is confirmed. History is retained.",action:()=>client().POST("/api/v1/projects/{projectId}/work-queue/items/{itemId}/cancel",{params:{path:{...path,itemId:item.id}},body:{revision:item.revision}})})}/>)}
       {!live.length&&<p className="px-2 py-6 text-center text-xs text-muted-foreground">No pending work</p>}
       <Button variant="quiet" size="sm" className="w-full justify-start text-muted-foreground" disabled={busy || otherDraft} onClick={()=>openNewItem(lane.id)}><Plus/>Add work</Button>
      </div>

     </section>;
    })}
   </div>
   {data.hasMore&&<p className="mt-4 text-xs text-muted-foreground">Showing the latest 1,000 items. Pending and in-progress work is shown first.</p>}
  </div>
  <div className="flex shrink-0 items-center border-t border-border p-1"><Button ref={completedButton} aria-haspopup="dialog" aria-label={`Completed items, ${completed.length}${data.hasMore?" or more":""}`} className="h-7.5 gap-1 px-2 text-xs" size="none" variant="quiet" onClick={()=>{setCompletedSearch("");setCompletedOpen(true);}}><CircleCheck className="size-icon-sm" aria-hidden="true"/>Completed items<span className="tabular-nums text-passive">{completed.length}{data.hasMore?"+":""}</span></Button></div>
  </div>
  <CommandDialog plain open={completedVisible} onOpenChange={open=>{if(!busy)setCompletedOpen(open);}} title="Completed items" description="Search completed work items and open their saved details or tasks." className="top-[6vh]! w-[min(1200px,calc(100vw-4rem))]!" contentProps={{onCloseAutoFocus:event=>{event.preventDefault();if(!editor&&!confirmation)completedButton.current?.focus();}}}>
   <CommandBar><Search className="size-icon-base shrink-0 text-muted-foreground" aria-hidden="true"/><input autoFocus aria-label="Search completed items" placeholder="Search completed items" className={commandInputClassName} value={completedSearch} onChange={event=>setCompletedSearch(event.target.value)}/><Button variant="quiet" size="icon-sm" aria-label="Close completed items" disabled={busy} onClick={()=>setCompletedOpen(false)}><X/></Button></CommandBar>
   <div className="max-h-[75vh] overflow-y-auto p-4">
    {error&&<p role="alert" className="mb-4 text-sm text-destructive">{error}</p>}
    <div className="grid grid-cols-[repeat(auto-fit,minmax(260px,1fr))] gap-3">{completedMatches.map(item=><QueueCard key={item.id} item={item} running={data.queue.running} busy={busy} hostId={hostId} projectId={projectId} lanes={[]} onOpen={()=>void openItem(item.id)} onCancelFollowup={item.canCancelFollowup?()=>setConfirmation({title:"Cancel this follow-up?",description:"Its lead, task agents and reviewer will stop. The previous successful outcome and task history will be retained. If stopping failed, this tries again.",action:()=>client().POST("/api/v1/projects/{projectId}/work-queue/items/{itemId}/cancel",{params:{path:{...path,itemId:item.id}},body:{revision:item.revision}})}):undefined}/>)}</div>
    {!completedMatches.length&&<p className="p-8 text-center text-sm text-muted-foreground">{completedSearch.trim()?"No matching completed items":"No completed items"}</p>}
    {data.hasMore&&<p className="mt-4 text-xs text-muted-foreground">Only the latest completed items are shown. Pending and in-progress work takes priority in the 1,000-item limit.</p>}
   </div>
  </CommandDialog>
  {laneEditor&&<div role="dialog" aria-modal="true" aria-label={laneEditor.id?"Edit lane":"New lane"} className="absolute inset-0 z-20 flex items-center justify-center bg-background/90 p-6"><form className="w-full max-w-md rounded-xl border border-border bg-surface p-5 shadow-lg" onSubmit={event=>{event.preventDefault();if(!busy)void saveLane(laneEditor);}}><h2 className="mb-4 font-medium">{laneEditor.id?"Edit lane":"New lane"}</h2><div className="space-y-3"><label className="block space-y-1 text-sm"><span>Lane name</span><Input aria-label="Lane name" autoFocus maxLength={60} value={laneEditor.name} onChange={e=>setLaneEditor({...laneEditor,name:e.target.value})}/></label><label className="block space-y-1 text-sm"><span>Max concurrency</span><Input aria-label="Max concurrency" type="number" min={1} max={100} value={laneEditor.maxConcurrency} onChange={e=>setLaneEditor({...laneEditor,maxConcurrency:e.target.value})}/></label><p className="text-xs text-muted-foreground">Up to {definedConcurrency(laneEditor.maxConcurrency)} items can run at once in this lane. Parallelisable items may overlap other work up to this limit.</p></div><div className="mt-4 flex justify-end gap-2"><Button type="button" variant="quiet" onClick={()=>setLaneEditor(null)}>Cancel</Button><Button disabled={busy||!laneEditor.name.trim()||!laneConcurrencyValid(laneEditor.maxConcurrency)}>Save</Button></div>{error&&<p role="alert" className="mt-3 text-sm text-destructive">{error}</p>}</form></div>}
  {confirmation&&<div className="absolute inset-0 z-30 flex items-center justify-center bg-background/90 p-6" role="alertdialog" aria-modal="true" aria-label={confirmation.title}><div className="max-w-md rounded-xl border border-border bg-surface p-5 shadow-lg"><h2 className="font-medium">{confirmation.title}</h2><p className="mt-2 text-sm text-muted-foreground">{confirmation.description}</p><div className="mt-5 flex justify-end gap-2"><Button variant="quiet" disabled={busy} onClick={()=>setConfirmation(null)}>Keep working</Button><Button disabled={busy} onClick={()=>void run(confirmation.action,()=>setConfirmation(null))}>Confirm</Button></div>{error&&<p role="alert" className="mt-3 text-sm text-destructive">{error}</p>}</div></div>}
  {editor&&<WorkQueueEditor key={editor.item?.id??draft?.requestId} items={data.items} hasMore={data.hasMore} draft={draft} onDraftChange={updateEditorDraft} initial={editor.item} laneId={editor.laneId} lanes={data.lanes} defaults={data.defaults} hostId={hostId} projectId={projectId} busy={busy} error={error} onClose={closeEditor} onSave={(title,prompt,laneId,settings,clientRequestId,isDraft,parallelisable,category,dependencyIds,taskGroup,files)=>void run(async()=>{
   return editor.item?client().PUT("/api/v1/projects/{projectId}/work-queue/items/{itemId}",{params:{path:{...path,itemId:editor.item.id}},headers:files?.length?{"X-AO-Attachment-Upload":"1"}:undefined,body:{taskGroup,dependencyIds,category,attachments:files,title:title||undefined,prompt,laneId,parallelisable,settings,draft:isDraft,revision:editor.item.revision}}):client().POST("/api/v1/projects/{projectId}/work-queue/items",{params:{path},headers:files?.length?{"X-AO-Attachment-Upload":"1"}:undefined,body:{taskGroup,dependencyIds,category,attachments:files,title,prompt,laneId,parallelisable,settings,clientRequestId,draft:isDraft}});
  },()=>{purgeFileAttachments(attachmentKey(hostId,projectId,clientRequestId));if(!editor.item)clearDraft(draftKey,clientRequestId);setEditor(null);},editor.item?undefined:clientRequestId)}/>}
 </section></QueueNavigation.Provider>;
}

function queueAgentSummary(harness: string | undefined, config?: components["schemas"]["AgentConfig"]) {
 const model = config?.model ? modelIdLabel(config.model) : config?.mode;
 return [harness && agentLabel(harness),model,config?.effort].filter(Boolean).join(" · ");
}

function QueueCard({item,running,busy,hostId,projectId,lanes,onOpen,onToggleDraft,onMove,onUp,onDown,onRetry,onRemove,onCancelFollowup}: {item: Summary; running: boolean; busy: boolean; hostId: string;projectId: string;lanes: Lane[];onOpen:()=>void;onToggleDraft?:()=>void;onMove?:(lane:string)=>void;onUp?:()=>void;onDown?:()=>void;onRetry?:()=>void;onRemove?:()=>void;onCancelFollowup?:()=>void}) {
 const category=item.category??"other";
 const active=item.state==="in_progress";
 const inspect=!!item.workflowRef && !!item.leadSessionId && (active || !!item.canCancelFollowup);
 const {query,connected}=useWorkflowRun(item.leadSessionId ?? "",hostId,inspect);
 const run=inspect && query.data?.currentEpoch && query.data.item===item.id ? query.data : undefined;
 const headline=run && projectRun(run,!connected || query.isError || !query.isFetchedAfterMount).headline;
 const phase=workQueuePhase(item,running);
 const label=headline && phase==="Working" ? headline.title : phase;
 const leadSummary=queueAgentSummary(item.lead.agent??"",item.lead.agentConfig);
 const reviewers=[item.reviewer,...item.additionalReviewers??[]].filter(reviewer=>reviewer?.harness);
 const reviewerSummary=reviewers.map(reviewer=>queueAgentSummary(reviewer.harness??"",reviewer.agentConfig)).join("; ");
 return <article className={`rounded-lg border bg-background p-3 ${item.error?"border-destructive/35":active?"border-primary/25":"border-border/45"}`}>
  <div className="mb-2 flex items-center gap-2 text-xs text-muted-foreground">{active&&["Starting","Working","Stopping","Cancelling"].includes(label)?<LoaderCircle className="size-3.5 animate-spin"/>:item.state==="completed"?<CircleCheck className="size-3.5"/>:label==="Paused"?<Pause className="size-3.5"/>:<Clock className="size-3.5"/>}<span className={item.error?"text-destructive":""}>{label}</span><span className={`rounded px-1.5 py-0.5 text-[11px] font-medium ${categoryColors[category]}`} aria-label={`Category: ${categoryLabels[category]}`}>{categoryLabels[category]}</span><span className="flex-1"/>
   {onRemove&&<DropdownMenu><DropdownMenuTrigger asChild><Button size="icon-sm" variant="quiet" disabled={busy} aria-label={`Work item options: ${(item.title||item.promptPreview).slice(0,50)}`}><MoreVertical/></Button></DropdownMenuTrigger><DropdownMenuContent align="end"><DropdownMenuItem onSelect={onOpen}>{item.state==="pending"?"Edit work item":"View saved prompt"}</DropdownMenuItem>{item.state==="pending"&&<>{onToggleDraft&&<DropdownMenuItem onSelect={onToggleDraft}>{item.draft?"Mark as pending":"Mark as draft"}</DropdownMenuItem>}<DropdownMenuItem disabled={!onUp} onSelect={onUp}><ArrowUp/>Move up</DropdownMenuItem><DropdownMenuItem disabled={!onDown} onSelect={onDown}><ArrowDown/>Move down</DropdownMenuItem>{lanes.filter(lane=>lane.id!==item.laneId).map(lane=><DropdownMenuItem key={lane.id} onSelect={()=>onMove?.(lane.id)}>Move to {lane.name}</DropdownMenuItem>)}</>}{item.error&&onRetry&&(item.state==="pending"||Boolean(item.leadSessionId)||item.phase==="stopping")&&<DropdownMenuItem onSelect={onRetry}><RefreshCw/>Retry</DropdownMenuItem>}<DropdownMenuItem onSelect={onRemove}><Trash2/>{item.state==="pending"?"Delete":"Cancel work"}</DropdownMenuItem></DropdownMenuContent></DropdownMenu>}
  </div>
  <button type="button" className="w-full break-words text-left text-sm leading-relaxed hover:text-primary" onClick={onOpen}>{item.title?<><span className="mb-1 block font-medium">{item.title}</span>{" "}<span className="line-clamp-4 text-muted-foreground">{item.promptPreview}</span></>:<span className="line-clamp-4">{item.promptPreview}</span>}</button>
  <div className="mt-1 flex flex-wrap items-center gap-1.5"><TaskTypeBadge type={item.taskType}/>{item.parallelisable&&<span className="rounded bg-primary/10 px-1.5 py-0.5 text-[11px] font-medium text-primary" title="Can run alongside other work in this lane, up to the lane’s max concurrency.">Parallelisable</span>}</div>
  {headline && <div className="mt-2 text-xs" role="status">
   {label!==headline.title && <strong>{headline.title} · </strong>}
   {run.exit ? <WorkflowEnding reason={headline.reason} guidance={headline.guidance}/> : headline.reason} {headline.next}
  </div>}
  <QueueRelations dependencies={item.dependencies} dependents={item.dependents}/>
  <RaisedByAgent agent={item.raisedByAgent} hostId={hostId} projectId={projectId}/>
  <div className="mt-2 space-y-1 text-xs text-muted-foreground">
   <div className="flex min-w-0 items-center gap-1.5" title={`Lead: ${leadSummary}`}><AgentAvatar provider={item.lead.agent??""} className="size-3.5 shrink-0"/><span className="truncate">{queueAgentSummary(item.lead.agent??"",{...item.lead.agentConfig,effort:undefined})}</span>{item.lead.agentConfig?.effort&&<span className="shrink-0"> · {item.lead.agentConfig.effort}</span>}</div>
   {(item.autoReview||item.taskType==="pr_review")&&reviewers.length>0&&<div className="flex flex-wrap items-center gap-x-2 gap-y-1" title={`Reviewers (primary first): ${reviewerSummary}`}>
    <span className="font-medium">Review:</span>
    {reviewers.map((reviewer,index)=><span key={index} className="inline-flex min-w-0 max-w-full items-center gap-1" title={queueAgentSummary(reviewer.harness,reviewer.agentConfig)}>
     <AgentAvatar provider={reviewer.harness} className="size-3.5 shrink-0"/>
     <span className="min-w-0 break-words">{queueAgentSummary(undefined,reviewer.agentConfig)}</span>
    </span>)}
   </div>}
   {!run && (item.autoReview||item.autoMerge)&&<div className="flex items-center gap-3 whitespace-nowrap">
    {item.autoReview&&<span className="inline-flex items-center gap-1" title="Saved Auto Review setting for this work item."><ShieldCheck className="size-3.5 shrink-0"/>Auto review</span>}
    {item.autoMerge&&<span className="inline-flex items-center gap-1" title="Saved Auto Merge setting for this work item."><GitMerge className="size-3.5 shrink-0"/>Auto merge</span>}
   </div>}
   <div className="flex items-center gap-1.5"><TaskCostLimitSummary value={item.maxCostUsd}/></div>
  </div>
  {item.error&&<p className="mt-2 break-words text-xs text-destructive">{item.error}</p>}
  {onCancelFollowup&&<Button variant="secondary" size="sm" className="mt-3" disabled={busy} onClick={onCancelFollowup}>Cancel follow-up</Button>}
  {item.leadSessionId&&<QueueSessionLink hostId={hostId} projectId={projectId} sessionId={item.leadSessionId} className="mt-3 inline-flex items-center gap-1 text-xs text-primary hover:underline">Open task<ChevronRight className="size-3"/></QueueSessionLink>}
 </article>;
}

function dependencyStatus(item: {state:string;outcome?:string;draft?:boolean}) {
 return item.outcome==="cancelled"?"Cancelled":item.state==="completed"&&item.outcome==="completed"?"Completed":item.draft?"Draft":item.state==="in_progress"?"In progress":"Pending";
}
function QueueRelations({dependencies,dependents,showEmpty=false}: {dependencies?:Item["dependencies"];dependents?:Item["dependents"];showEmpty?:boolean}) {
 return <>{dependencies&&dependencies.length>0&&<p className="mt-2 text-xs text-muted-foreground"><span className="font-medium">Depends on: </span>{dependencies.map(item=>`${item.title||item.id} (${dependencyStatus(item)})`).join(", ")}</p>}{(showEmpty||Boolean(dependents?.length))&&<p className="mt-2 text-xs text-muted-foreground"><span className="font-medium">Required by: </span>{dependents?.length?dependents.map(item=>`${item.title||item.id} (${dependencyStatus(item)})`).join(", "):"No other work items"}</p>}</>;
}

function RaisedByAgent({agent,hostId,projectId}: {agent?:Item["raisedByAgent"];hostId:string;projectId:string}) {
 if(!agent)return null;
 return <p className="mt-2 text-xs text-muted-foreground">🤖 Raised by agent · <QueueSessionLink hostId={hostId} projectId={projectId} sessionId={agent.sessionId} className="text-primary hover:underline" title="Open agent transcript">{agent.name||agent.sessionId}</QueueSessionLink></p>;
}

function WorkQueueEditor({items,hasMore,draft,onDraftChange,initial,laneId:initialLane,lanes,defaults,hostId,projectId,busy,error,onClose,onSave}: {items:Summary[];hasMore:boolean;draft?:WorkQueueDraft;onDraftChange:(update:(draft:WorkQueueDraft)=>WorkQueueDraft)=>void;initial?:Item;laneId:string;lanes:Lane[];defaults:Settings;hostId:string;projectId:string;busy:boolean;error:string;onClose:()=>void;onSave:(title:string,prompt:string,lane:string,settings:Settings,requestId:string,isDraft:boolean,parallelisable:boolean,category:Category,dependencyIds:string[],taskGroup?:GroupRef,files?:components["schemas"]["WorkQueueItemRequest"]["attachments"])=>void}) {
 const [itemDraft,setItemDraft]=useState<WorkQueueDraft>(()=>({requestId:crypto.randomUUID(),dependencyIds:initial?.dependencyIds??[],title:initial?.title??"",category:initial?.category??"other",isDraft:Boolean(initial?.draft),prompt:initial?.prompt??"",parallelisable:initial?.parallelisable??false,attachments:initial?.attachments?.map(a=>({id:a.path,stagedPath:a.path,name:a.name,mimeType:a.mimeType,bytes:a.bytes})),laneId:initialLane,settings:structuredClone(initial?.settings??defaults)}));
 const {requestId,panelUndo,taskGroup,title="",category="other",dependencyIds=[],isDraft=false,prompt,parallelisable=false,laneId,settings}=initial?itemDraft:draft!;
 // Edits to an existing item live only in this editor. Use the same
 // dirty guard for desktop updates, reload and ordinary window close.
 const originalDraft=useRef(itemDraft);
 const edited=initial?.state==="pending" && itemDraft!==originalDraft.current;
 useEffect(()=>{
  if(!edited)return;
  const guard=(event:BeforeUnloadEvent)=>event.preventDefault();
  window.addEventListener("beforeunload",guard);
  return ()=>window.removeEventListener("beforeunload",guard);
 },[edited]);
 const setForm=initial?setItemDraft:onDraftChange;
 const setSettings=(update:Settings|((current:Settings)=>Settings))=>setForm(current=>({...current,settings:typeof update==="function"?update(current.settings):update}));
 const [editingGroup,setEditingGroup]=useState(false);
 const readOnly=Boolean(initial&&initial.state!=="pending");
 type Panel = components["schemas"]["WorkflowPanelPreview"];
 const [panel,setPanel]=useState<{valid:boolean;preview?:Panel;active?:boolean}>({valid:!settings.workflowRef});
 const validatePanel=useCallback((valid:boolean,preview?:Panel,active?:boolean)=>setPanel({valid,preview,active}),[]);
 // A saved panel keeps inherited models but loses its preview key. Protect
 // those fields even while the first preview and model catalogues race.
 const savedWorkflow=initial?.settings?.workflowRef;
 const preserveReviewers=Boolean(readOnly||panelUndo||panel.active||settings.workflowPanelKey||
  (savedWorkflow&&savedWorkflow===settings.workflowRef&&panel.active!==false));
 // The comparison follows role order, but the pickers follow current slots.
 // Surplus members can appear as a removal or move from a later position.
 const rows=panel.preview?.rows;
 const inheritedReviewers=preserveReviewers&&[settings.reviewer,...settings.additionalReviewers??[]].map((_,index)=>{
  if(!panel.active||!rows)return undefined;
  const row=rows[index];
  if(row&&row.action!=="Remove")return row.current;
  const source=rows.find(candidate=>candidate.from===index+1);
  if(source?.action==="Move")return source.required;
  return source?.action==="Remove"?source.current:undefined;
 });
 const [settingsValid,setSettingsValid]=useState(true);
 const picker=useRef<HTMLInputElement>(null);
 const onAttachmentsChange=useCallback((attachments:FileAttachment[])=>setForm(current=>({...current,attachments})),[setForm]);
 const files=useFileAttachments({initialKey:attachmentKey(hostId,projectId,requestId),initialAttachments:(initial?itemDraft:draft)?.attachments,onAttachmentsChange});
 const close=()=>{purgeFileAttachments(attachmentKey(hostId,projectId,requestId));onClose();};
 useBackNavigation(true,()=>{if(!busy)close();},50);
 const attachmentDisabled=readOnly||busy;
 const uploadFiles=(selected:Iterable<File>)=>{if(!attachmentDisabled)void files.addFiles(selected);};
 const save=()=>onSave(title.trim(),prompt,laneId,normalizeWorkItemSettings({...settings,workflowPanelKey:panel.preview?.key,workflowPublisher:isDraft?undefined:settings.workflowPublisher}),requestId,isDraft,parallelisable,category,dependencyIds,taskGroup,files.attachments.map(file=>file.stagedPath?{path:file.stagedPath}:{name:file.name,mimeType:file.mimeType,data:file.data}));
 const [dependenciesOpen,setDependenciesOpen]=useState(Boolean(dependencyIds.length||initial?.dependents?.length));
 return <div role="dialog" aria-modal="true" aria-label={initial?"Work item":"New work item"} onKeyDown={event=>{if(event.key==="Escape"&&!busy)close();}} className="@container flex min-h-0 min-w-0 flex-1 flex-col">
  <PageTopbar
   lead={<PageTopbarTitle as="h1" icon={<Columns2 aria-hidden="true" className="size-4 shrink-0"/>}>
    {initial?readOnly?"Saved work item":"Edit work item":"New work item"}
   </PageTopbarTitle>}
   actions={<Button variant="quiet" size="icon-sm" aria-label="Close work item" disabled={busy} onClick={close}><X/></Button>}
  />
  <div className="min-h-0 flex-1 overflow-auto p-5 @min-[56rem]:p-6">
   <div className="mx-auto grid w-full max-w-6xl min-w-0 grid-cols-1 gap-6 @min-[56rem]:grid-cols-[minmax(0,1fr)_24rem] @min-[64rem]:gap-8">
    <div className="min-w-0 space-y-5">
     <RaisedByAgent agent={initial?.raisedByAgent} hostId={hostId} projectId={projectId}/>
     <TaskWorkflowFields hostId={hostId} projectId={projectId} draft={isDraft} readOnly={readOnly} queueAutoMerge={Boolean(settings.autoMerge)}
      formId={requestId} files={{promptProvided:!!prompt.trim(),ids:files.attachments.filter(file=>file.bytes>0&&(file.stagedPath||file.data)).map(file=>file.id),pending:files.preparing,attach:()=>picker.current?.click()}}
      onValidityChange={validatePanel} lead={JSON.stringify(settings.lead)} undo={panelUndo}
      review={{worker:settings.lead.agent,autoReview:settings.autoReview,reviewers:[settings.reviewer,...(settings.additionalReviewers??[])]}}
      value={{taskType:settings.taskType,workflowRef:settings.workflowRef,workflowPublisher:settings.workflowPublisher,
       workflowPanelKey:settings.workflowPanelKey,review:settings.review,requestedOutput:settings.requestedOutput}}
      disabled={readOnly||busy} onChange={(value,reviewers,undo)=>setForm(current=>({
       ...current,panelUndo:undo,settings:{
        ...current.settings,...value,workflowSnapshot:undefined,
        ...(reviewers?{reviewer:reviewers[0]!,additionalReviewers:reviewers.length>1?reviewers.slice(1):undefined}:{}),
        ...(value.taskType!==current.settings.taskType?{autoReview:false,autoMerge:false}:{})
       }
      }))}/>
   <label className="block space-y-2 text-sm"><span className="flex items-center justify-between font-medium">Title<span className="text-xs font-normal text-muted-foreground">{initial?"Optional":"Required"}</span></span><Input aria-label="Work item title" required={!initial} autoFocus={!readOnly} readOnly={readOnly} disabled={busy} maxLength={120} value={title} onChange={event=>{const title=event.target.value;setForm(current=>({...current,title}));}} placeholder="A short name for this work item"/></label>
     <section aria-label="Work brief" className="space-y-2">
      <div className="flex items-center justify-between"><label htmlFor="work-item-prompt" className="text-sm font-medium">{settings.taskType==="pr_review"?"Review brief":"Brief"}</label><span className="text-xs text-muted-foreground">Required</span></div>
   <div onDragOver={event=>{if(!attachmentDisabled&&event.dataTransfer.types.includes("Files"))event.preventDefault();}} onDrop={event=>{if(event.dataTransfer.files.length){event.preventDefault();uploadFiles(Array.from(event.dataTransfer.files));}}} className="overflow-hidden rounded-xl border border-border bg-background focus-within:border-ring/50 focus-within:ring-2 focus-within:ring-ring/10">
   <textarea id="work-item-prompt" onPaste={event=>{const selected=Array.from(event.clipboardData.files);if(selected.length&&!attachmentDisabled){event.preventDefault();uploadFiles(selected);}}} aria-label="Work item prompt" readOnly={readOnly||busy} value={prompt} maxLength={102400} onChange={event=>{const prompt=event.target.value;setForm(current=>({...current,prompt}));}} placeholder="Describe the change or issue to work on…" className="block min-h-40 h-[24vh] w-full resize-y bg-transparent p-4 text-sm leading-relaxed outline-none"/>
   <div className="flex flex-wrap items-center gap-2 px-3 empty:hidden">
    {files.attachments.map(file=><div key={file.id} className="flex max-w-full items-center gap-2 rounded-md border border-border px-2 py-1.5 text-xs">
     {file.dataUrl&&<AttachmentThumbnail src={file.dataUrl} name={file.name}/>}
     <AttachmentFileText name={file.name} bytes={file.bytes}/>
     {!readOnly&&<Button type="button" variant="quiet" size="icon-sm" aria-label={`Remove ${file.name}`} disabled={busy} onClick={()=>files.remove(file.id)}><X/></Button>}
    </div>)}
    {files.pendingAttachments.map(file=><div key={file.id} className="flex items-center gap-2 text-xs text-muted-foreground"><LoaderCircle className="size-3 animate-spin"/>{file.name}<Button variant="quiet" size="icon-sm" aria-label={`Cancel ${file.name}`} onClick={()=>files.cancelPending(file.id)}><X/></Button></div>)}
   </div>
   {!readOnly&&<><input ref={picker} type="file" multiple hidden aria-label="Work item attachments" disabled={attachmentDisabled} onChange={event=>{uploadFiles(Array.from(event.target.files??[]));event.target.value="";}}/><div className="flex flex-wrap items-center gap-x-3 gap-y-1 border-t border-border/50 bg-muted/20 px-3 py-2"><Button type="button" variant="quiet" size="sm" disabled={attachmentDisabled} onClick={()=>picker.current?.click()}><Paperclip/>Attach files</Button><p className="text-xs text-muted-foreground">Drop or paste up to 8 files · 50 MB each · 100 MB total</p></div></>}
   {files.error&&<p role="alert" className="px-4 pb-3 text-sm text-destructive">{files.error}</p>}
   </div>
     </section>
     <fieldset disabled={readOnly||busy} className="min-w-0 space-y-4 disabled:opacity-75">
      <SettingsSection title="Queue placement" grouped>
    <div className="settings-content-row flex flex-wrap items-center justify-between gap-4 text-sm"><label className="flex min-w-0 flex-1 items-center justify-between gap-3">Lane<select aria-label="Work item lane" className="min-w-0 max-w-[70%] rounded-md border border-border bg-background px-3 py-1.5" value={laneId} onChange={event=>{const laneId=event.target.value;setForm(current=>({...current,laneId}));}}>{initial?.state==="completed"?<option value={laneId}>Completed</option>:lanes.map(lane=><option key={lane.id} value={lane.id}>{lane.name}</option>)}</select></label></div>
   <TaskGroupPicker className="settings-content-row [&_label]:justify-between [&_label]:text-sm [&_label]:text-foreground" hostId={hostId} projectId={projectId} savedId={initial?.taskGroupId} value={taskGroup} disabled={readOnly||busy} onEditing={setEditingGroup} onChange={group=>setForm(current=>({...current,taskGroup:group}))}/>
   <div className="settings-content-row space-y-2"><label className="flex items-center justify-between gap-3 text-sm">Category<select aria-label="Work item category" className="rounded-md border border-border bg-background px-3 py-1.5" disabled={readOnly||busy} value={category} onChange={event=>{const category=event.target.value as Category;setForm(current=>({...current,category}));}}>{Object.entries(categoryLabels).map(([value,label])=><option key={value} value={value}>{label}</option>)}</select></label></div>
    <div className="settings-content-row"><label className="flex items-center gap-2 text-sm font-medium"><input type="checkbox" className="size-4 accent-primary" checked={isDraft} onChange={event=>{const isDraft=event.target.checked;setForm(current=>({...current,isDraft,settings:{...current.settings,workflowPublisher:undefined,workflowSnapshot:undefined}}));}}/>Draft</label><p className="mt-1 text-xs text-muted-foreground">Draft items stay editable and won’t start while the queue is running.</p></div>
    <div className="settings-content-row"><label className="flex items-center gap-2 text-sm font-medium"><input type="checkbox" className="size-4 accent-primary" checked={parallelisable} onChange={event=>{const parallelisable=event.target.checked;setForm(current=>({...current,parallelisable}));}}/>Parallelisable</label><p className="mt-1 text-xs text-muted-foreground">Can run alongside other items in this lane, up to the lane’s max concurrency. An active parallelisable item also lets any other item start.</p></div>
      </SettingsSection>
    <details className="group rounded-xl border border-border/60" open={dependenciesOpen} onToggle={event=>setDependenciesOpen(event.currentTarget.open)}>
     <summary className="flex cursor-pointer list-none items-center gap-2 rounded-xl px-4 py-3 text-sm font-medium focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-ring/50 [&::-webkit-details-marker]:hidden"><ChevronRight aria-hidden="true" className="size-4 text-muted-foreground transition-transform group-open:rotate-90"/>Dependencies<span className="ml-auto text-xs font-normal text-muted-foreground">{dependencyIds.length?`${dependencyIds.length} required`:"Optional"}</span></summary>
     <section aria-label="Dependencies" className="space-y-3 px-4 pb-4 text-sm">
     <h4 className="font-medium">Depends on</h4>
     <p className="text-xs text-muted-foreground">This item waits until every dependency is completed. Dependencies can be in any lane. Cancelled work does not count as completed.</p>
     {dependencyIds.length===0&&<p className="text-xs text-muted-foreground">No dependencies</p>}
     <ul className="space-y-2">{dependencyIds.map(id=>{const item=items.find(item=>item.id===id)??initial?.dependencies?.find(item=>item.id===id);return <li key={id} className="flex items-center gap-2"><span className="min-w-0 flex-1 break-words">{item?.title||id} · {item?dependencyStatus(item):"Unavailable"}</span>{!readOnly&&<Button type="button" size="sm" variant="quiet" disabled={busy} aria-label={`Remove dependency ${item?.title||id}`} onClick={()=>setForm(current=>({...current,dependencyIds:(current.dependencyIds??[]).filter(value=>value!==id)}))}>Remove</Button>}</li>;})}</ul>
     {!readOnly&&<label className="block space-y-2"><span>Add dependency</span><select aria-label="Add dependency" value="" disabled={busy} className="w-full rounded-md border border-border bg-background px-3 py-1.5" onChange={event=>{const id=event.target.value;if(id)setForm(current=>({...current,dependencyIds:[...current.dependencyIds??[],id]}));}}><option value="">Choose a work item from any lane…</option>{items.filter(item=>item.id!==initial?.id&&!dependencyIds.includes(item.id)).map(item=><option key={item.id} value={item.id}>{item.title||item.promptPreview||item.id} · {lanes.find(lane=>lane.id===item.laneId)?.name??"Completed"} · {dependencyStatus(item)}</option>)}</select></label>}
     {hasMore&&!readOnly&&<p className="text-xs text-muted-foreground">The queue shows its most recent 1,000 items. Existing dependencies outside this list are retained.</p>}
     <QueueRelations dependents={initial?.dependents} showEmpty/>
    </section></details>
     </fieldset>
    </div>
    <aside aria-label="Execution settings" className="min-w-0 space-y-5">
     <fieldset disabled={readOnly||busy} className="min-w-0 space-y-5 disabled:opacity-75">
      <InheritReviewerDefaults value={inheritedReviewers}>
      <WorkItemSettingsFields projectId={projectId} settings={settings} setSettings={setSettings} hostId={hostId} onValidityChange={setSettingsValid}/>
      </InheritReviewerDefaults>
     </fieldset>
    </aside>
   </div>
  </div>
  <footer className="shrink-0 border-t border-border/60 px-5 py-3 @min-[56rem]:px-6">
   <div className="mx-auto max-w-6xl space-y-3">
    {error&&<p role="alert" className="rounded-lg bg-destructive/10 p-3 text-sm text-destructive">{error}</p>}
    <div className="flex flex-wrap items-center justify-between gap-3">
     <p className="min-w-0 flex-1 basis-48 text-xs leading-relaxed text-muted-foreground">{readOnly?"These launch settings are retained with the work item.":isDraft?"Drafts stay editable and won’t start until marked as pending.":"Starts when the queue is running, lane capacity allows it and dependencies are complete."}</p>
     <div className="ml-auto flex shrink-0 gap-2"><Button variant="quiet" disabled={busy} onClick={close}>{readOnly?"Close":"Cancel"}</Button>{!readOnly&&<Button disabled={busy||editingGroup||files.preparing||(!initial&&!title.trim())||(!prompt.trim()&&!(isDraft&&settings.workflowRef))||!settingsValid||!panel.valid} onClick={save}>{busy?<LoaderCircle className="animate-spin"/>:<Plus/>}{initial?"Save changes":isDraft?"Save draft":"Add to queue"}</Button>}</div>
    </div>
   </div>
  </footer>
 </div>;
}
