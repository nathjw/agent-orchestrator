import { useQuery } from "@tanstack/react-query";
import { clientForSessionHost } from "../lib/host-clients";
import type { components } from "../../api/schema";

export type TaskType = NonNullable<components["schemas"]["SpawnSessionRequest"]["taskType"]>;
export type WorkflowDraft = Pick<components["schemas"]["SpawnSessionRequest"], "taskType" | "workflowRef" | "requestedOutput" | "review">;
export const taskTypeLabels: Record<TaskType, string> = { get implementation() {return "Implementation";}, get planning() {return "Planning";}, get pr_review() {return "PR Review";} };
export function useTaskTypes(hostId?: string, enabled = true) {
 return useQuery({queryKey:["task-types", hostId], enabled, retry:false, queryFn:async()=>{
  const {data,error} = await clientForSessionHost(hostId).GET("/api/v1/task-types");
  if(error || !data?.types) throw new Error("Could not load task types.");
  return data.types;
 }});
}
export function workflowSupported(value: WorkflowDraft, types?: components["schemas"]["DomainTaskTypeOption"][]) {
 return !value.workflowRef || Boolean(types?.some(option => option.type === "implementation" && option.workflowRefs?.includes(value.workflowRef!)));
}
export function workflowFields(value: WorkflowDraft): WorkflowDraft {
 const taskType = value.taskType ?? "implementation";
 if(taskType === "implementation") return value.workflowRef ? {workflowRef:value.workflowRef} : {};
 if(taskType === "planning") return {taskType, ...(value.requestedOutput ? {requestedOutput:value.requestedOutput}: {})};
 return {taskType, review:value.review};
}
export function workflowValid(value: WorkflowDraft) {
 return value.taskType !== "pr_review" || Boolean(value.review?.pr.trim());
}
export function changeWorkflow(taskType: TaskType): WorkflowDraft {
 return {taskType,workflowRef:undefined,requestedOutput:undefined,review:taskType === "pr_review" ? {pr:"",publish:true,autoArchiveOnMerge:true}:undefined};
}
