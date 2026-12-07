import { afterEach, expect, it } from "vitest";
import { readWorkItemDefaults, saveWorkItemDefaults, normalizeWorkItemSettings } from "./work-item-defaults";
import type { WorkItemSettings } from "./WorkItemSettingsFields";
const defaults:WorkItemSettings={lead:{agent:"codex",agentConfig:{model:"model",permissions:"auto"}},reviewer:{harness:"codex"},taskAgents:[],mode:"chat",autoReview:true,autoMerge:true};
afterEach(()=>localStorage.clear());
it("normalizes type-specific defaults and keeps host copies separate",()=>{
 saveWorkItemDefaults("one",{...defaults,taskType:"planning",requestedOutput:"plan",review:{pr:"7",publish:true}});
 expect(readWorkItemDefaults("one")).toMatchObject({taskType:"planning",requestedOutput:"plan",autoReview:false,autoMerge:false});
 expect(readWorkItemDefaults("one")?.review).toBeUndefined();
 expect(readWorkItemDefaults("two")).toBeUndefined();
 const review=normalizeWorkItemSettings({...defaults,taskType:"pr_review",requestedOutput:"plan",review:{pr:"7",publish:false,autoArchiveOnMerge:false}});
 expect(review.requestedOutput).toBeUndefined();expect(review.autoReview).toBe(false);expect(review.autoMerge).toBe(false);
 expect(review.review?.autoArchiveOnMerge).toBe(false);
});
it("rejects unknown types and malformed saved review targets",()=>{
 for(const extra of [{taskType:"unknown"},{taskType:"pr_review",review:{pr:7,publish:true}},{taskType:"pr_review",review:{pr:"7",publish:"true"}}]){
  localStorage.setItem("ao.thin.work-item-defaults.one",JSON.stringify({...defaults,...extra}));
  expect(readWorkItemDefaults("one")).toBeUndefined();
 }
});
