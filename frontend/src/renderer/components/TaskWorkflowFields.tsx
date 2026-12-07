import { useTranslation } from "react-i18next";
import { taskTypeLabels, useTaskTypes, changeWorkflow, type WorkflowDraft, type TaskType } from "../hooks/useTaskTypes";

export function TaskWorkflowFields({value,onChange,hostId,disabled=false,allowReview=true}: {
 value:WorkflowDraft;onChange:(value:WorkflowDraft)=>void;hostId?:string;disabled?:boolean;allowReview?:boolean;
}) {
 const {t}=useTranslation();
 const types=useTaskTypes(hostId);
 const selected=value.taskType??"implementation";
 const supported=selected==="implementation" || types.data?.some(option=>option.type===selected);
 return <fieldset disabled={disabled} className="flex w-full flex-wrap items-start gap-3 text-sm">
  <label className="flex items-center gap-2">{t("taskWorkflow.type")}<select aria-label={t("taskWorkflow.type")} className="rounded-md border border-border bg-background px-2 py-1" value={selected} onChange={event=>onChange(changeWorkflow(event.target.value as TaskType))}>
   {Object.entries(taskTypeLabels).map(([type])=><option key={type} value={type} disabled={type!=="implementation"&&(!types.data?.some(option=>option.type===type)||(type==="pr_review"&&!allowReview))}>{t(type === "implementation" ? "taskWorkflow.implementation" : type === "planning" ? "taskWorkflow.planning" : "taskWorkflow.prReview")}</option>)}
  </select></label>
  {(!supported||types.isError)&&<p className="text-xs text-muted-foreground" role={!supported?"alert":undefined}>{t("taskWorkflow.updateHost")}</p>}
  {!allowReview&&<p className="text-xs text-muted-foreground">{t("taskWorkflow.chooseProject")}</p>}
  {selected==="planning"&&<label className="flex items-center gap-2">{t("taskWorkflow.output")}<select aria-label={t("taskWorkflow.output")} className="rounded-md border border-border bg-background px-2 py-1" value={value.requestedOutput??""} onChange={event=>onChange({...value,requestedOutput:event.target.value as WorkflowDraft["requestedOutput"]})}>
   <option value="">{t("taskWorkflow.noPreference")}</option><option value="plan">{t("taskWorkflow.plan")}</option><option value="exploration">{t("taskWorkflow.exploration")}</option><option value="artifact">{t("taskWorkflow.artifact")}</option><option value="work_proposals">{t("taskWorkflow.proposals")}</option>
  </select></label>}
  {selected==="pr_review"&&<div className="w-full space-y-2">
   <label className="flex flex-col gap-1">{t("taskWorkflow.target")}<input aria-label={t("taskWorkflow.target")} required className="rounded-md border border-border bg-background px-3 py-2" placeholder={t("taskWorkflow.targetPlaceholder")} value={value.review?.pr??""} onChange={event=>onChange({...value,review:{publish:true,...value.review,pr:event.target.value}})}/></label>
   <p className="text-xs text-muted-foreground">{t("taskWorkflow.briefHelp")}</p>
   <label className="flex items-center gap-2"><input type="checkbox" checked={value.review?.publish??true} onChange={event=>onChange({...value,review:{pr:"",...value.review,publish:event.target.checked}})}/>{t("taskReview.publish")}</label>
   <label className="flex items-center gap-2"><input type="checkbox" checked={value.review?.autoArchiveOnMerge??true} onChange={event=>onChange({...value,review:{pr:"",publish:true,...value.review,autoArchiveOnMerge:event.target.checked}})}/>{t("taskWorkflow.archive")}</label>
  </div>}
 </fieldset>;
}
