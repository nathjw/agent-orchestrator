import type { WorkItemSettings } from "./WorkItemSettingsFields";
import { AGENT_OPTIONS } from "../../renderer/lib/agent-options";
import { KNOWN_REVIEWER_HARNESS_IDS } from "../../renderer/lib/reviewer-harnesses";

const key = (hostId: string) => `ao.thin.work-item-defaults.${hostId}`;
const object = (value: unknown): value is Record<string, unknown> => Boolean(value) && typeof value === "object" && !Array.isArray(value);
const knownAgent = (value: unknown) => AGENT_OPTIONS.some(agent => agent === value);
const config = (value: unknown) => object(value) && Object.values(value).every(entry => typeof entry === "string" && entry.length <= 512) && (!value.permissions || ["default", "auto", "accept-edits", "bypass-permissions"].includes(String(value.permissions)));

export function readWorkItemDefaults(hostId: string): WorkItemSettings | undefined {
 try {
  const value = JSON.parse(localStorage.getItem(key(hostId)) ?? "null");
  if (!object(value) || !object(value.lead) || !knownAgent(value.lead.agent) || !config(value.lead.agentConfig)) return;
  if (!object(value.reviewer) || (!KNOWN_REVIEWER_HARNESS_IDS.has(String(value.reviewer.harness)) && (value.autoReview || value.reviewer.harness !== "")) || (value.reviewer.agentConfig !== undefined && !config(value.reviewer.agentConfig))) return;
  if (value.additionalReviewers !== undefined && (!Array.isArray(value.additionalReviewers) || value.additionalReviewers.length > 8 || !value.additionalReviewers.every(reviewer => object(reviewer) && KNOWN_REVIEWER_HARNESS_IDS.has(String(reviewer.harness)) && (reviewer.agentConfig === undefined || config(reviewer.agentConfig))))) return;
  if (!["chat", "tui"].includes(String(value.mode)) || typeof value.autoReview !== "boolean" || typeof value.autoMerge !== "boolean") return;
  if (!Array.isArray(value.taskAgents) || value.taskAgents.length > 100 || !value.taskAgents.every(preset => object(preset) && typeof preset.name === "string" && preset.name.length <= 100 && knownAgent(preset.harness) && config(preset.agentConfig))) return;
  if(value.workflowRef!==undefined && (typeof value.workflowRef!=="string"||!(/^[a-zA-Z][a-zA-Z0-9_.-]{0,100}@[1-9][0-9]{0,8}$/).test(value.workflowRef))) return;
  if(value.taskType!==undefined && !["implementation","planning","pr_review"].includes(String(value.taskType))) return;
  if(value.requestedOutput!==undefined && !["","plan","artifact","exploration","work_proposals"].includes(String(value.requestedOutput))) return;
  if(value.review!==undefined && (!object(value.review) || typeof value.review.pr!=="string" || typeof value.review.publish!=="boolean" || (value.review.autoArchiveOnMerge!==undefined && typeof value.review.autoArchiveOnMerge!=="boolean"))) return;
  return normalizeWorkItemSettings({...(value as unknown as WorkItemSettings),workflowPublisher:undefined,workflowPanelKey:undefined});
 } catch { return; }
}

export function saveWorkItemDefaults(hostId: string, settings: WorkItemSettings) {
 localStorage.setItem(key(hostId), JSON.stringify(normalizeWorkItemSettings({...settings,workflowPublisher:undefined,workflowPanelKey:undefined})));
}

/** Remove settings that cannot apply to this saved workflow before persistence. */
export function normalizeWorkItemSettings(settings:WorkItemSettings):WorkItemSettings {
 const type=settings.taskType??"implementation";
 return {...settings,workflowSnapshot:undefined,workflowPanelKey:type==="implementation"&&settings.autoReview&&settings.workflowRef?settings.workflowPanelKey:undefined,workflowPublisher:type==="implementation"&&settings.autoReview?settings.workflowPublisher:undefined,workflowRef:type!=="pr_review"?settings.workflowRef:undefined,requestedOutput:type==="planning"?settings.requestedOutput:undefined,review:type==="pr_review"?settings.review:undefined,autoReview:type==="implementation"&&settings.autoReview,autoMerge:type==="implementation"&&Boolean(settings.autoMerge)};
}
