import { join } from "node:path";

const commandsFocus = process.env.AO_THIN_SMOKE_AO_COMMANDS_ONLY === "1";
export const guideReadFocus = commandsFocus || process.env.AO_THIN_SMOKE_GUIDES_ONLY === "1";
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
   {id:"guide-read",turnId,sequence:3,activityKind:"command",status,summary:"ao guide coordination",detail:{command:commandsFocus ? "cat notes.md && env AO_PROJECT_ID=fixture /opt/ao guide coordination --json && git status" : "ao guide coordination",...(running ? {} : status === "failed" ? {exitCode:1,output:"Guide unavailable: fixture connection closed"} : {exitCode:0,output:"Orchestrator guide: Coordination\nRevision: fixture-revision\n\nRead only the relevant guide. Respect task authority and explicit stops."})},createdAt,revision:0},
   ...(commandsFocus ? [{id:"ao-batch",turnId,sequence:4,activityKind:"mcp_tool",status,summary:"functions.exec",detail:{toolName:"functions.exec",input:'await Promise.allSettled([tools.exec_command({cmd: "ao session ls --json; ao session ls --json"}), tools.exec_command({cmd: "ao guide review --json"})]);',...(!running && {result: "Fixture batch output"})},createdAt,revision:0}] : []),
  ],
  settings:{model:"fixture-model",approvalMode:"bypass-permissions",reasoningEffort:"low"},
 };
}

export async function verifyGuideReads({app,page,expect,evidence}) {
 await app.evaluate(({BrowserWindow}) => BrowserWindow.getAllWindows()[0].setSize(1600,1000));
 await page.evaluate(() => {window.location.hash="/host/smoke-asb/project/smoke-project/session/smoke-session";});
 if (commandsFocus) return verifyAOCommands({page,expect,evidence});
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

async function verifyAOCommands({page,expect,evidence}) {
 for (const phase of ["completed","running","failed"]) {
  status=phase;
  await page.reload();
  await expect(page.getByText("Read the relevant guide before continuing the task.",{exact:true})).toBeVisible();
  const lists=page.getByRole("list",{name:"Orchestrator commands"});
  if (baseline) await expect(lists).toHaveCount(0);
  else {
   await expect(lists).toHaveCount(2);
   await expect(lists.first()).toBeVisible();
   await expect(lists.last().locator("li")).toHaveCount(3);
   await expect(lists.first()).toContainText("ao guide coordination --json");
  }
  await page.screenshot({path:join(evidence,`ao-commands-${baseline?"before":"after"}-${phase}.png`)});
  if (phase === "completed") {
   if (baseline) {
    await page.getByRole("button",{name:/Worked for/}).click();
    for (let level=0; level<3; level++) {
     if (await page.locator('[data-chat-activity-id="guide-read"]').count()) break;
     const group=page.locator('[data-turn-worked] button[aria-expanded="false"]').filter({hasText:/^(Explored|Ran|Read|Used) /}).first();
     await expect(group).toBeVisible();
     await group.click();
    }
   }
   const row=page.locator('[data-chat-activity-id="guide-read"]');
   await row.getByRole("button").first().click();
   await expect(row.getByText(/Revision: fixture-revision/)).toBeVisible();
   await page.screenshot({path:join(evidence,`ao-commands-${baseline?"before":"after"}-expanded.png`)});
  }
 }
}
