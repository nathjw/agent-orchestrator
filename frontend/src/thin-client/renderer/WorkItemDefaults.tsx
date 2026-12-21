import { type ReactNode, useCallback, useEffect, useRef, useState } from "react";
import { hashKey, useQuery, useQueryClient } from "@tanstack/react-query";
import type { ProjectSettingsSaveState } from "../../renderer/components/ProjectSettingsForm";
import { InheritReviewerDefaults, type PresetSelection } from "../../renderer/components/settings/ProjectAgentRoleControls";
import { Button } from "../../renderer/components/ui/button";
import { useHostConnection } from "../../renderer/hooks/useHostConnection";
import { loadProjectAgentDefaults } from "../../renderer/hooks/useAgentReadinessQuery";
import { useSettings } from "../../renderer/hooks/useSettings";
import { clientForHost } from "../../renderer/lib/host-clients";
import { apiErrorException } from "../../renderer/lib/api-error-exception";
import { defaultsConfig, emptyProjectDefaults, readProjectDefaults, resolveRemoteModels } from "./project-defaults";
import { normalizeWorkItemSettings, readWorkItemDefaults, saveWorkItemDefaults } from "./work-item-defaults";
import { WorkItemSettingsFields, type WorkItemSettings } from "./WorkItemSettingsFields";

/** Host templates live on this desktop. Project copies live on the owning daemon. */
export function WorkItemDefaults({hostId,hostLabel,projectId,onSaveState}: {
 hostId:string;hostLabel?:string;projectId?:string;onSaveState:(state:ProjectSettingsSaveState)=>void;
}) {
 const cache=useQueryClient();
 const connection=useHostConnection(hostId);
 const connected=Boolean(connection.baseUrl);
 const {settings}=useSettings(hostId,connected);
 const queryKey=["thin-work-item-defaults",hostId,projectId??null];
 const query=useQuery({
  queryKey,enabled:connected&&Boolean(settings),retry:false,
  queryFn:async()=>{
   if(projectId){
    const {data,error}=await clientForHost(hostId).GET("/api/v1/projects/{projectId}/work-queue",{params:{path:{projectId}}});
    if(error||!data)throw apiErrorException(error,"Could not load work item defaults.");
    return data.defaults;
   }
   const saved=readWorkItemDefaults(hostId);if(saved)return saved;
   const ranked=await loadProjectAgentDefaults(cache,hostId);
   const config=defaultsConfig(readProjectDefaults(hostId)??{...emptyProjectDefaults,workerAgent:ranked.workerAgent,reviewerHarness:ranked.reviewerAgent});
   return {
    lead:{...config.worker,agentConfig:{...config.worker?.agentConfig,permissions:config.worker?.agentConfig?.permissions??"auto"}},
    reviewer:config.reviewers?.[0]??{harness:ranked.reviewerAgent},
    taskAgents:structuredClone(settings?.generalAgents??[]),autoReview:true,autoMerge:true,mode:settings?.defaultSessionMode??"chat",
   } satisfies WorkItemSettings;
  },
 });
 const unavailable = !connected ? <p role="alert">Connect to this host to edit defaults.</p>
  : !settings ? <p>Loading host settings…</p>
  : query.error ? <p role="alert">{query.error.message}</p> : null;
 // Host drafts belong to the open dialog. Keep their state mounted even when
 // the connection drops and the host-dependent fields have to come down.
 // A project PUT replaces the entire defaults object. Don't let users edit
 // a stale cache entry while the initial refetch is still outstanding.
 const refreshing = query.isFetching && !query.isFetchedAfterMount;
 const initial = projectId && (unavailable || refreshing) ? undefined : query.data;
 useEffect(()=>{if(!initial)onSaveState({phase:"idle"});},[initial,onSaveState]);
 const save=async(value:WorkItemSettings)=>{
 value=normalizeWorkItemSettings(value);
  if(!projectId){saveWorkItemDefaults(hostId,value);cache.setQueryData(queryKey,value);return value;}
  const client=clientForHost(hostId);
  const current=await client.GET("/api/v1/projects/{id}",{params:{path:{id:projectId}}});
  if(current.error||!current.data||"resolveError" in current.data.project)throw apiErrorException(current.error,"Could not read project configuration.");
  const resolved=await resolveRemoteModels(hostId,{workQueueDefaults:value});
  const config={...current.data.project.config,...resolved};
  const result=await client.PUT("/api/v1/projects/{id}/config",{params:{path:{id:projectId}},body:{config}});
  if(result.error)throw apiErrorException(result.error);
  cache.setQueryData(queryKey,config.workQueueDefaults);
  await Promise.all([
   cache.invalidateQueries({queryKey:["project",hostId,projectId]}),
   cache.invalidateQueries({queryKey:["project-config",hostId,projectId]}),
   cache.invalidateQueries({queryKey:["project-work-queue",hostId,projectId]}),
  ]);
  return config.workQueueDefaults!;
 };
 return <div className={projectId ? "settings-dialog-body mx-auto flex w-full max-w-5xl flex-col gap-5 p-6" : "flex flex-col gap-5"}>
  {projectId ? (
   <div>
    <h1 className="text-xl font-semibold">Work item defaults</h1>
    <p className="mt-2 text-sm text-muted-foreground">Initial settings for new work items in this project. Saved items and open drafts keep their settings.</p>
   </div>
  ) : (
   <p className="text-sm text-muted-foreground">Copied into new projects created from this desktop on {hostLabel ?? hostId}. Existing projects keep their defaults.</p>
  )}
  {initial ? (
   <DefaultsForm projectId={projectId} key={`${hostId}/${projectId??"host"}`} initial={initial}
    hostId={hostId} save={save} onSaveState={onSaveState} unavailable={unavailable} />
  ) : unavailable ?? <p>Loading work item defaults…</p>}
 </div>;
}

// The daemon omits false flags. Compare the same normalized values on load,
// after edits and after a successful save, regardless of property order.
function defaultsKey(value: WorkItemSettings) {
 return hashKey([{ ...normalizeWorkItemSettings(value), useMemories: Boolean(value.useMemories) }]);
}

function DefaultsForm({initial,hostId,projectId,save,onSaveState,unavailable}: {
 unavailable:ReactNode;
 initial:WorkItemSettings;hostId:string;projectId?:string;save:(value:WorkItemSettings)=>Promise<WorkItemSettings>;onSaveState:(state:ProjectSettingsSaveState)=>void;
}) {
 const [draft,setDraft]=useState(()=>structuredClone(initial));
 const [saved,setSaved]=useState(()=>defaultsKey(initial));
 // The daemon requires a concrete lead model. Keep the picker's inherited
 // selection separate from edits until there is a real change to persist.
 const [leadDefault, setLeadDefault] = useState<{ agent?: string; selection: PresetSelection }>();
 const lead = draft.lead;
 const onLeadDefault = useCallback((selection: PresetSelection | undefined) => {
  setLeadDefault(selection ? {agent:lead.agent, selection} : undefined);
 }, [lead.agent]);
 const inherited = leadDefault?.agent === lead.agent && !lead.agentConfig?.model && !lead.agentConfig?.mode
  ? leadDefault?.selection : undefined;
 const [valid,setValid]=useState(false);
 const [saving,setSaving]=useState(false);
 const [failure, setFailure] = useState<{ draft: WorkItemSettings; message: string }>();
 // An older request may fail after the user has already edited the next draft.
 const error = failure?.draft === draft ? failure.message : "";
 const form=useRef<HTMLFormElement>(null);
 const dirty=defaultsKey(draft)!==saved;
 // Adopt background refreshes only while the form is clean.
 useEffect(()=>{
  if(dirty||saving)return;
  const next=defaultsKey(initial);
  if(next===saved)return;
  setDraft(structuredClone(initial));setSaved(next);
 },[initial,dirty,saving,saved]);
 const unsaveable = !valid || Boolean(unavailable);
 // Use the same submit path for autosave, navigation and explicit retries.
 useEffect(() => {
  if (!projectId || !dirty || unsaveable || saving || error) return;
  const timeout = window.setTimeout(() => form.current?.requestSubmit(), 650);
  return () => window.clearTimeout(timeout);
 }, [projectId, draft, dirty, unsaveable, saving, error]);
 useEffect(() => onSaveState({
  phase: saving ? "saving" : error ? "failed" : !dirty ? "saved" : unsaveable ? "idle" : "pending",
  dirty, requestPending: saving, unsaveable, error, retry: () => form.current?.requestSubmit(),
 }), [dirty, saving, error, unsaveable, onSaveState]);
 if (unavailable) return unavailable;
 const fields = <WorkItemSettingsFields projectId={projectId} settings={draft} hostId={hostId}
  onLeadDefault={projectId ? onLeadDefault : undefined} hasLeadDefault={Boolean(inherited)}
  onValidityChange={setValid} setSettings={setDraft} />;
 return <form ref={form} id="project-settings-form" className="space-y-5" onSubmit={async event=>{
  event.preventDefault();
  if (saving || unsaveable || !dirty) return;
  setSaving(true);
  setFailure(undefined);
  try {
   const next = await save(inherited
    ? { ...draft, lead: { ...lead, agentConfig: { ...lead.agentConfig, ...inherited } } }
    : draft);
   setDraft(current => current === draft ? next : current);
   setSaved(defaultsKey(next));
  } catch (cause) {
   setFailure({ draft, message: cause instanceof Error ? cause.message : "Could not save work item defaults." });
  } finally {
   setSaving(false);
  }
 }}>
  <fieldset disabled={!projectId && saving} className="space-y-5 disabled:opacity-75">
   {projectId ? <InheritReviewerDefaults value={true}>{fields}</InheritReviewerDefaults> : fields}
  </fieldset>
  {!projectId && <>
   {error&&<p role="alert" className="text-sm text-destructive">{error}</p>}
   <div className="flex items-center justify-end gap-3">{!dirty&&!saving&&!error&&<span role="status" className="text-sm text-muted-foreground">Saved</span>}<Button type="submit" disabled={saving||!valid||!dirty}>{saving?"Saving…":"Save defaults"}</Button></div>
  </>}
 </form>;
}
