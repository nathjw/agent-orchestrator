import { join } from "node:path";

export const chatTimelineFocus = process.env.AO_THIN_SMOKE_CHAT_TIMELINE_ONLY === "1";
const baseline = process.env.AO_THIN_SMOKE_CHAT_TIMELINE_BASELINE === "1";

export function chatTimelineConversation() {
 const turnId = "timeline-turn", createdAt = "2026-12-11T00:00:00Z";
 const row = (id, sequence, activityKind, summary, detail = {}) => ({id, turnId, sequence, activityKind, summary, detail, status:"completed", createdAt, revision:0});
 return {
  conversationId:"timeline-conversation", sessionId:"smoke-session", harness:"codex", mode:"chat", controller:"ready", latestSequence:9, activeBranchId:"root",
  turns:[{id:turnId,state:"completed",requestedAt:createdAt,startedAt:createdAt,completedAt:"2026-12-11T00:01:00Z"}],
  messages:[
   {id:"prompt",turnId,role:"user",origin:"human",text:"Check the project guidance and memories, then review the timeline.",sequence:1,createdAt},
   {id:"answer",turnId,role:"assistant",text:"The review is complete. Expanded work should preserve the order of events.",sequence:9,createdAt},
  ],
  activities:[
   row("thought-before",2,"reasoning","First check the project guidance.",{text:"First check the project guidance."}),
   row("ao-request",3,"command","ao guide review",{command:"ao guide review",output:"Orchestrator guide: Review\nRevision: fixture-revision\nKeep timeline events in recorded order."}),
   row("thought-middle",4,"reasoning","Now check the saved UI preferences.",{text:"Now check the saved UI preferences."}),
   row("memory",5,"command","Read UI preferences",{command:"cat /fixture/memories/user-preferences.md"}),
   row("routine",6,"command","git status --short",{command:"git status --short",output:"Clean checkout"}),
   row("compaction",7,"system","Compacted conversation history",{event:"compaction",tokensReclaimed:11018,tokensAfter:4632,contextWindow:258400}),
   row("thought-after",8,"reasoning","The timeline is ready to review.",{text:"The timeline is ready to review."}),
  ],
  settings:{model:"fixture-model",approvalMode:"bypass-permissions",reasoningEffort:"low"},
 };
}

export async function verifyChatTimeline({app,page,expect,evidence}) {
 await app.evaluate(({BrowserWindow}) => BrowserWindow.getAllWindows()[0].setSize(1600,1000));
 await page.evaluate(() => {window.location.hash="/host/smoke-asb/project/smoke-project/session/smoke-session";});
 const worked=page.getByRole("button",{name:/Worked for/});
 await expect(worked).toHaveAttribute("aria-expanded","false");
 const ao=page.locator('[data-chat-activity-id="ao-request"]');
 await expect(ao).toBeVisible();
 await expect(page.getByTestId("memory-read-row")).toBeVisible();
 await expect(page.getByText("The conversation history was compacted")).toBeVisible();
 await expect(page.locator('[data-chat-activity-id="routine"]')).toHaveCount(0);
 const capture = state => page.screenshot({path:join(evidence,`timeline-${baseline?"before":"after"}-${state}.png`)});
 await capture("collapsed");
 await worked.focus();
 await page.keyboard.press("Enter");
 await expect(worked).toHaveAttribute("aria-expanded","true");
 await expect(page.locator("summary").filter({hasText:/^Thought$/})).toHaveCount(3);
 if (!baseline) {
  const rows=[page.locator("summary").filter({hasText:/^Thought$/}).nth(0),ao,page.locator("summary").filter({hasText:/^Thought$/}).nth(1),page.getByTestId("memory-read-row"),page.locator('[data-chat-activity-id="routine"]'),page.getByText("The conversation history was compacted"),page.locator("summary").filter({hasText:/^Thought$/}).nth(2)];
  const tops=await Promise.all(rows.map(async row=>(await row.boundingBox()).y));
  expect(tops).toEqual([...tops].sort((a,b)=>a-b));
 }
 await capture("expanded");
 await ao.getByRole("button").first().click();
 await expect(ao.getByText(/Revision: fixture-revision/)).toBeVisible();
 await worked.focus();
 await page.keyboard.press("Space");
 await expect(worked).toHaveAttribute("aria-expanded","false");
 await expect(ao.getByText(/Revision: fixture-revision/)).toBeVisible();
 await page.keyboard.press("Enter");
 await expect(ao.getByText(/Revision: fixture-revision/)).toBeVisible();
 await capture("details");
}
