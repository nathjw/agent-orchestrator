import { useQuery } from "@tanstack/react-query";
import { useSettings } from "../../renderer/hooks/useSettings";
import { clientForHost } from "../../renderer/lib/host-clients";
import { MemoryOptIn, ConfigMemoryOptIn } from "../../renderer/components/MemoryOptIn";
import { ProjectAgentRow } from "../../renderer/components/settings/ProjectAgentRow";
import { SettingsRow } from "../../renderer/components/settings/SettingsRow";
import { SettingsSection } from "../../renderer/components/settings/SettingsSection";
import { ChevronRight } from "../../renderer/components/app-icons";
import { TaskWorkflowFields } from "../../renderer/components/TaskWorkflowFields";
import { useTaskTypes, workflowValid, workflowSupported } from "../../renderer/hooks/useTaskTypes";
import { TaskCostLimitField } from "../../renderer/components/TaskCostLimit";
import { AdditionalReviewersEditor } from "./AdditionalReviewersEditor";
import { type ReactNode, useCallback, useId, useEffect, useState } from "react";
import type { components } from "../../api/schema";
import { useAgentReadinessQuery } from "../../renderer/hooks/useAgentReadinessQuery";
import { isLaunchableAgent } from "../../renderer/lib/agent-select-options";
import { KNOWN_REVIEWER_HARNESS_IDS } from "../../renderer/lib/reviewer-harnesses";
import { RequiredAgentField } from "../../renderer/components/CreateProjectAgentSheet";
import { GeneralAgentPresetsEditor } from "../../renderer/components/GeneralAgentPresetsEditor";
import { AgentModelField, type PresetSelection } from "../../renderer/components/settings/ProjectAgentRoleControls";
import { ProjectRolePermissions } from "../../renderer/components/settings/ProjectRolePermissions";
export type WorkItemSettings = components["schemas"]["WorkQueueSettings"];
type Settings = WorkItemSettings;

type LeadDefault = (selection: PresetSelection | undefined) => void;

export function WorkItemSettingsFields({onLeadDefault,hasLeadDefault,settings,setSettings,hostId,onValidityChange,projectId,defaultsLayout=false}: {
 defaultsLayout?:boolean;
 onLeadDefault?:LeadDefault; hasLeadDefault?:boolean; projectId?:string; settings:Settings;setSettings:(update:(current:Settings)=>Settings)=>void;hostId:string;onValidityChange:(valid:boolean)=>void;
}) {
 const {settings:hostSettings}=useSettings(hostId);
 const project=useQuery({queryKey:["project",hostId,projectId],enabled:Boolean(projectId),queryFn:async()=>{const {data,error}=await clientForHost(hostId).GET("/api/v1/projects/{id}",{params:{path:{id:projectId!}}});if(error)throw error;if(data?.status!=="ok" || "resolveError" in data.project)throw new Error("Could not load project settings");return data.project;}});
 const memoryDirectory=projectId && !project.data ? undefined : project.data?.config?.memoryDirectory || hostSettings?.memoryDirectory;
 const types=useTaskTypes(hostId,true,projectId);
 const type=settings.taskType??"implementation";
 const eligibility=types.data?.find(option=>option.type===type)?.eligibility;
 const implementation=type==="implementation";
 const review=Boolean(eligibility?.requestedPrReview);
 const [additionalOpen,setAdditionalOpen]=useState(Boolean(settings.additionalReviewers?.length));
 const [costValid,setCostValid]=useState(true);
 const [additionalValid,setAdditionalValid]=useState(true);
 const [leadValid,setLeadValid]=useState(true);const [reviewerValid,setReviewerValid]=useState(true);const [presetsValid,setPresetsValid]=useState(true);
 const [deliveryValid,setDeliveryValid]=useState(true);
 const valid=deliveryValid&&workflowValid(settings)&&workflowSupported(settings, types.data)&&(implementation||Boolean(eligibility))&&costValid&&leadValid&&presetsValid&&(!(implementation&&settings.autoReview||review)||additionalValid&&reviewerValid)&&Boolean(settings.lead.agent)&&Boolean(hasLeadDefault||settings.lead.agentConfig?.model||settings.lead.agentConfig?.mode);
 useEffect(()=>onValidityChange(valid),[valid,onValidityChange]);
 const patch=(change:Partial<Settings>)=>setSettings(current=>({...current,...change}));
 const leadMemories = <MemoryOptIn value={Boolean(settings.useMemories)} onChange={value=>patch({useMemories:value})} harness={settings.lead.agent??""} directory={memoryDirectory}/>;
 const workflow = <TaskWorkflowFields defaultsOnly queueAutoMerge={Boolean(settings.autoMerge)} onValidityChange={setDeliveryValid} hostId={hostId} projectId={projectId} review={{worker:settings.lead.agent,autoReview:settings.autoReview,reviewers:[settings.reviewer,...(settings.additionalReviewers??[])]}} value={settings} onChange={value=>setSettings(current=>({...current,...value,workflowSnapshot:undefined,...(value.taskType!==current.taskType ? {autoReview:false,autoMerge:false} : {})}))}/>;
 return <>
 {defaultsLayout && (
  <SettingsSection title="Task defaults" description={projectId ? "Applies to new work items. Saved items and open drafts keep their settings." : undefined} grouped>
   <div className="settings-content-row">{workflow}</div>
  </SettingsSection>
 )}
 <SettingsSection title={defaultsLayout ? "Execution" : "Lead agent"} grouped>
  <QueueRole defaultsLayout={defaultsLayout} role="worker" leadMemories={leadMemories} label="Lead" onPresetDefault={onLeadDefault} value={{harness:settings.lead.agent??"",agentConfig:settings.lead.agentConfig??{}}} hostId={hostId} onValidityChange={setLeadValid} onChange={update=>setSettings(current=>{
   const lead=update({harness:current.lead.agent??"",agentConfig:current.lead.agentConfig});
   return {...current,useMemories:lead.harness==="claude-code"?false:current.useMemories,lead:{agent:lead.harness,agentConfig:lead.agentConfig}};
  })}/>
  <label className="settings-content-row flex items-center justify-between gap-3 text-sm">Interface<select aria-label="Lead interface" className="rounded-md border border-border bg-background px-3 py-1.5" value={settings.mode} onChange={event=>patch({mode:event.target.value as Settings["mode"]})}><option value="chat">Chat UI</option><option value="tui">Terminal UI</option></select></label>
  {!defaultsLayout && <div className="settings-content-row">{leadMemories}</div>}
  <div className="settings-content-row project-cost-limit"><TaskCostLimitField inline={defaultsLayout} value={settings.maxCostUsd} onChange={value=>patch({maxCostUsd:value ?? undefined})} onValidityChange={setCostValid}/></div>
 </SettingsSection>
 <details className={defaultsLayout ? "group rounded-md bg-card" : "group rounded-xl border border-border/60"}>
  <summary className="flex cursor-pointer list-none items-center gap-2 rounded-xl px-4 py-3 text-sm font-medium focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-ring/50 [&::-webkit-details-marker]:hidden"><ChevronRight aria-hidden="true" className="size-4 text-muted-foreground transition-transform group-open:rotate-90"/>Task agents<span className="ml-auto text-xs font-normal text-muted-foreground">{settings.taskAgents.length} {settings.taskAgents.length === 1 ? "profile" : "profiles"}</span></summary>
  <div className="p-4 pt-1"><GeneralAgentPresetsEditor title="Task agents" description="Available by name to this lead and its agent tabs. Agents are started when requested." value={settings.taskAgents} scope="global" hostId={hostId} memoryDirectory={memoryDirectory} onValidityChange={setPresetsValid} onChange={next=>setSettings(current=>({...current,taskAgents:(typeof next==="function"?next(current.taskAgents):next)??[]}))}/></div>
 </details>
 {(implementation||review)&&<SettingsSection key={settings.workflowPanelKey} title={review?"Reviewers":"Review & merge"} grouped>
  {implementation ? (
   <ReviewOption defaultsLayout={defaultsLayout} label="Automatic review" description="Review the lead’s PR before advancing the lane."
    checked={settings.autoReview} onChange={autoReview => patch({autoReview,workflowPublisher:undefined})} />
  ) : (
   <div className="settings-content-row">
    <p className="text-sm font-medium">Requested automatic review</p>
    <p className="mt-1 text-xs leading-relaxed text-muted-foreground">Review the saved target once and keep tracking it after completion.</p>
   </div>
  )}
  {(settings.autoReview||review)&&<>
   <QueueRole defaultsLayout={defaultsLayout} role="reviewer" label="Reviewer" value={settings.reviewer} hostId={hostId} memoryDirectory={memoryDirectory} onValidityChange={setReviewerValid} onChange={update=>setSettings(current=>({...current,reviewer:update(current.reviewer)}))}/>
   <details className="group" open={additionalOpen} onToggle={event=>setAdditionalOpen(event.currentTarget.open)}>
    <summary className="settings-content-row flex cursor-pointer list-none items-center gap-2 text-sm focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-inset focus-visible:ring-ring/50 [&::-webkit-details-marker]:hidden"><ChevronRight aria-hidden="true" className="size-4 text-muted-foreground transition-transform group-open:rotate-90"/>Additional reviewers<span className="ml-auto text-xs text-muted-foreground">{settings.additionalReviewers?.length||"Optional"}</span></summary>
    <AdditionalReviewersEditor value={settings.additionalReviewers??[]} hostId={hostId} memoryDirectory={memoryDirectory} onValidityChange={setAdditionalValid} onChange={update=>setSettings(current=>{const additionalReviewers=update(current.additionalReviewers??[]);return {...current,additionalReviewers:additionalReviewers.length?additionalReviewers:undefined};})}/>
   </details>
  </>}
  {implementation && (
   <ReviewOption defaultsLayout={defaultsLayout} label="Auto merge" description="Squash merge when ready. Keep this lane occupied until all PRs are merged."
    checked={Boolean(settings.autoMerge)} onChange={autoMerge => patch({autoMerge})} />
  )}
 </SettingsSection>}
 </>;
}

function ReviewOption({ defaultsLayout, label, description, checked, onChange }: {
 defaultsLayout: boolean;
 label: string;
 description: string;
 checked: boolean;
 onChange: (checked: boolean) => void;
}) {
 const id = useId();
 const checkbox = <input id={id} className="size-4 accent-primary" aria-label={label} type="checkbox" checked={checked} onChange={event => onChange(event.target.checked)} />;
 if (defaultsLayout) {
  return <SettingsRow label={<label htmlFor={id}>{label}</label>} description={description}>{checkbox}</SettingsRow>;
 }
 return <div className="settings-content-row">
  <label className="flex items-center gap-2 text-sm font-medium">{checkbox}{label}</label>
  <p className="mt-1 text-xs leading-relaxed text-muted-foreground">{description}</p>
 </div>;
}

export function QueueRole({
 role, label, value, hostId, memoryDirectory, onChange, onValidityChange, onPresetDefault,
 compact = false, defaultsLayout = false, leadMemories,
}: {
 leadMemories?: ReactNode;
 defaultsLayout?: boolean;
 onPresetDefault?: LeadDefault;
 memoryDirectory?: string;
 compact?: boolean;
 role: "worker" | "reviewer";
 label: string;
 value: Settings["reviewer"];
 hostId: string;
 onChange: (update: (current: Settings["reviewer"]) => Settings["reviewer"]) => void;
 onValidityChange: (value: boolean) => void;
}) {
 const agents=useAgentReadinessQuery(true,hostId);const config=value.agentConfig??{};const harness=value.harness??"";
 // Model selection also clears mode and may apply an effort default in the same
 // React batch. Merge each callback into current state instead of the render snapshot.
 const patchConfig=(change:Partial<NonNullable<typeof config>>)=>onChange(current=>({...current,agentConfig:{...current.agentConfig,...change}}));
 const valid=useCallback((next:boolean)=>onValidityChange(next),[onValidityChange]);
 const triggerVariant = compact ? "ghost" : undefined;
 const defaultApproval = role === "reviewer" && harness === "deepseek-harness" ? "" : "auto";
 const pickers = <>
  <RequiredAgentField
   id={`queue-${role}`} label={`${label} harness`} value={harness} placeholder="Choose harness"
   variant="settings-control" triggerVariant={triggerVariant} hostId={hostId}
   agents={agents.data?.agents.filter(agent => isLaunchableAgent(agent) && (role !== "reviewer" || KNOWN_REVIEWER_HARNESS_IDS.has(agent.id)))}
   onChange={next => onChange(current => ({
    harness: next,
    agentConfig: {
     useMemories: current.agentConfig?.useMemories,
     permissions: current.agentConfig?.permissions ?? (role === "reviewer" && next === "deepseek-harness" ? undefined : "auto"),
    },
   }))}
  />
  <AgentModelField
   onPresetDefault={onPresetDefault} triggerVariant={triggerVariant} role={role} roleLabel={label}
   agentId={harness} hostId={hostId} model={config.model ?? ""} mode={config.mode ?? ""} effort={config.effort ?? ""}
   keepDefaultSelection onModelChange={model => patchConfig({model})} onModeChange={mode => patchConfig({mode})}
   onEffortChange={effort => patchConfig({effort})} onValidityChange={valid}
  />
 </>;
 const approval = <ProjectRolePermissions
  triggerVariant={triggerVariant} role={role} label={`${label} approval`} agent={harness}
  value={config.permissions ?? defaultApproval} onChange={permissions => patchConfig({permissions})}
 />;
 const memories = role === "reviewer" && <ConfigMemoryOptIn
  hostId={hostId} directory={memoryDirectory} harness={harness}
  value={config.useMemories} onChange={useMemories => patchConfig({useMemories})}
 />;
 if (defaultsLayout) {
  return <ProjectAgentRow label={label} approval={approval} memories={memories || leadMemories}>{pickers}</ProjectAgentRow>;
 }
 const controls = <div className={compact ? "flex min-w-0 flex-wrap items-center gap-x-3 gap-y-2 text-xs text-muted-foreground" : "space-y-3"}>
  <p className={compact ? "shrink-0" : "text-sm font-medium"}>{label}</p>
  <div className="flex min-w-0 flex-wrap items-center gap-2">{pickers}</div>
  <div className={compact ? "flex min-w-0 items-center gap-1" : "flex items-center justify-between gap-4 text-sm text-muted-foreground"}>
   <span>Approval</span>{approval}
  </div>
  {memories}
 </div>;
 return compact ? controls : <div className="settings-content-row">{controls}</div>;
}
