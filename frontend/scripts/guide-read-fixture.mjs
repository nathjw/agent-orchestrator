import { join } from "node:path";

export const guideReadFocus = process.env.AO_THIN_SMOKE_GUIDES_ONLY === "1";
const baseline = process.env.AO_THIN_SMOKE_GUIDES_BASELINE === "1";
let status = "completed";

export function guideReadConversation() {
 const turnId = "guide-turn", createdAt = "2026-12-01T00:00:00Z";
 const running = status === "running";
 return {
  conversationId: "guide-conversation", sessionId: "smoke-session", harness: "codex", mode: "chat", controller: running ? "busy" : "ready", latestSequence: 5, activeBranchId: "root",
  turns: [{ id: turnId, state: running ? "running" : "completed", requestedAt: createdAt, startedAt: createdAt, ...(!running && {completedAt:"2026-12-01T00:00:05Z"}) }],
  messages: [
   {id:"guide-prompt",turnId,role:"user",origin:"human",text:"Read the relevant guide before continuing the task.",sequence:1,createdAt},
   ...(!running ? [{id:"guide-answer",turnId,role:"assistant",text:status === "failed" ? "The guide request failed; I will use the installed reference." : "I have read the coordination guidance and can continue.",sequence:5,createdAt}] : []),
  ],
  activities:[
   {id:"routine",turnId,sequence:2,activityKind:"command",status:"completed",summary:"Read notes",detail:{command:"cat notes.md"},createdAt,revision:0},
   {id:"guide-read",turnId,sequence:3,activityKind:"command",status,summary:"ao guide coordination",detail:{command:"ao guide coordination",...(running ? {} : status === "failed" ? {exitCode:1,output:"Guide unavailable: fixture connection closed"} : {exitCode:0,output:"Orchestrator guide: Coordination\nRevision: fixture-revision\n\nRead only the relevant guide. Respect task authority and explicit stops."})},createdAt,revision:0},
  ],
  settings:{model:"fixture-model",approvalMode:"bypass-permissions",reasoningEffort:"low"},
 };
}

export async function verifyGuideReads({app,page,expect,evidence}) {
 await app.evaluate(({BrowserWindow}) => BrowserWindow.getAllWindows()[0].setSize(1600,1000));
 await page.evaluate(() => {window.location.hash="/host/smoke-asb/project/smoke-project/session/smoke-session";});
 for (const phase of ["completed","running","failed"]) {
  status=phase;
  await page.reload();
  await expect(page.getByText("Read the relevant guide before continuing the task.",{exact:true})).toBeVisible();
  const row=page.locator('[data-chat-activity-id="guide-read"]');
  if (phase === "completed") {
   const worked=page.getByRole("button",{name:/Worked for/});
   await expect(worked).toHaveAttribute("aria-expanded","false");
   if (baseline) await expect(row).toHaveCount(0);
   else await expect(row.getByText("Read Orchestrator guide",{exact:true})).toBeVisible();
   await page.screenshot({path:join(evidence,`guide-${baseline?"before":"after"}-${phase}.png`)});
   if (baseline) {
    await worked.click();
    await page.getByRole("button",{name:/Ran .*tool calls/}).click();
   }
   await row.getByRole("button").first().click();
   await expect(row.getByText(/Revision: fixture-revision/)).toBeVisible();
   await page.screenshot({path:join(evidence,`guide-${baseline?"before":"after"}-expanded.png`)});
  } else {
   if (!baseline) await expect(page.getByText(phase === "running" ? "Reading Orchestrator guide" : "Read Orchestrator guide",{exact:true}).first()).toBeVisible();
   if (phase === "failed") await expect(page.getByText("exit 1",{exact:true})).toBeVisible();
   await page.screenshot({path:join(evidence,`guide-${baseline?"before":"after"}-${phase}.png`)});
  }
 }
}
