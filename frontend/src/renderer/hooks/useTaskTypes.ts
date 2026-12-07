import { appI18n } from "../i18n";
import { useQuery } from "@tanstack/react-query";
import { clientForSessionHost } from "../lib/host-clients";
import type { components } from "../../api/schema";

export type TaskType = NonNullable<components["schemas"]["SpawnSessionRequest"]["taskType"]>;
export type WorkflowDraft = Pick<components["schemas"]["SpawnSessionRequest"], "taskType" | "requestedOutput" | "review">;
export const taskTypeLabels: Record<TaskType, string> = { get implementation() {return appI18n.t("taskWorkflow.implementation");}, get planning() {return appI18n.t("taskWorkflow.planning");}, get pr_review() {return appI18n.t("taskWorkflow.prReview");} };
export function useTaskTypes(hostId?: string, enabled = true) {
 return useQuery({queryKey:["task-types", hostId], enabled, retry:false, queryFn:async()=>{
  const {data,error} = await clientForSessionHost(hostId).GET("/api/v1/task-types");
  if(error || !data?.types) throw new Error("Update this host’s daemon to create Planning or PR Review tasks.");
  return data.types;
 }});
}
export function workflowFields(value: WorkflowDraft): WorkflowDraft {
 const taskType = value.taskType ?? "implementation";
 if(taskType === "implementation") return {};
 if(taskType === "planning") return {taskType, ...(value.requestedOutput ? {requestedOutput:value.requestedOutput}: {})};
 return {taskType, review:value.review};
}
export function workflowValid(value: WorkflowDraft) {
 return value.taskType !== "pr_review" || Boolean(value.review?.pr.trim());
}
export function changeWorkflow(taskType: TaskType): WorkflowDraft {
 return {taskType,requestedOutput:undefined,review:taskType === "pr_review" ? {pr:"",publish:true,autoArchiveOnMerge:true}:undefined};
}
