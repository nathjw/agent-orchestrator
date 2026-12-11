import { join } from "node:path";
import assert from "node:assert/strict";

export const memoryReadFocus = process.env.AO_THIN_SMOKE_MEMORY_READS_ONLY === "1";
const dsh = process.env.AO_THIN_SMOKE_MEMORY_READS_DSH === "1";
const baseline = process.env.AO_THIN_SMOKE_MEMORY_READS_BASELINE === "1";
const markdownBaseline = process.env.AO_THIN_SMOKE_MEMORY_MARKDOWN_BASELINE === "1";
const side = baseline || markdownBaseline ? "before" : "after";
const memoryContent = "---\nname: user-preferences\ndescription: Keep changes focused and communication clear\nmetadata:\n  type: feedback\n---\n\n# User preferences\n\nPrefer **focused tests** before broader checks.\n\n- Keep changes scoped to the requested behavior.\n- Use `plain words` when explaining changes.\n\n## Communication\nExplain what changed and show the actual validation results.\nThis section comes from the full saved file, beyond the tool’s selected lines.";
let phase = "completed";
let fileReads = 0;
export function memoryReadConversation() {
 const turnId = "memory-turn", createdAt = "2026-12-01T00:00:00Z", running = phase === "running";
 const snapshot = {
  conversationId:"memory-conversation",sessionId:"smoke-session",harness:dsh?"deepseek-harness":"codex",mode:"chat",controller:running?"busy":"ready",latestSequence:5,activeBranchId:"root",
  turns:[{id:turnId,state:running?"running":"completed",requestedAt:createdAt,startedAt:createdAt,...(!running&&{completedAt:"2026-12-01T00:00:05Z"})}],
  messages:[{id:"memory-prompt",turnId,role:"user",origin:"human",text:"Check my saved preferences before updating the project.",sequence:1,createdAt},...(!running?[{id:"memory-answer",turnId,role:"assistant",text:phase==="failed"?"The memory could not be read.":"I read your saved preferences and will apply them to this change.",sequence:5,createdAt}]:[])],
  activities:[
   {id:"routine",turnId,sequence:2,activityKind:"command",status:"completed",summary:"Read notes",detail:{command:"cat notes.md"},createdAt,revision:0},
   {id:"memory-read",turnId,sequence:3,activityKind:"command",status:phase==="unavailable"?"completed":phase,summary:"Read preferences",detail:{command:"sed -n '1,20p' /fixture/memories/user-preferences.md",...(running?{}:{exitCode:phase==="failed"?1:0,output:phase==="failed"?"Permission denied":"# User preferences\nPrefer focused tests."})},createdAt,revision:0},
  ], settings:{model:"fixture-model",approvalMode:"bypass-permissions",reasoningEffort:"low"},
 };
 if(dsh){
  const read=snapshot.activities[1];
  read.activityKind="mcp_tool";
  read.summary="read";
  read.detail={toolKind:"other",input:{type:"tool-call",id:read.id,name:"read",arguments:JSON.stringify({file_path:"/fixture/memories/user-preferences.md"})},output:read.detail.output};
 }
 return snapshot;
}
export function serveMemoryReadFixture(path,send) {
 if(path.endsWith("/memory-context")){send({directory:"/fixture/memories",workspacePath:"/fixture/workspace"});return true;}
 if(path.endsWith("/memory-file")){
  fileReads++;
  if(phase==="unavailable")send({error:{code:"MEMORY_FILE_NOT_FOUND",message:"Memory file is unavailable in the configured memory folder"}},404);
  else setTimeout(() => send({path:"/fixture/memories/user-preferences.md",content:memoryContent}), 1500);
  return true;
 }
 return false;
}
export async function verifyMemoryReads({app,page,expect,evidence}) {
 await app.evaluate(({BrowserWindow})=>BrowserWindow.getAllWindows()[0].setSize(1600,1000));
 await page.evaluate(()=>{window.location.hash="/host/smoke-asb/project/smoke-project/session/smoke-session";});
 for(const state of ["completed","running","failed","unavailable"]){
  phase=state;fileReads=0;await page.reload();
  await expect(page.getByText("Check my saved preferences before updating the project.",{exact:true})).toBeVisible();
  const row=page.getByTestId("memory-read-row");
  if(!baseline){
   await expect(row).toBeVisible();
   await expect(row.getByRole("button").first()).toContainText(state==="running"?"Reading memory":state==="failed"?"Memory read failed":"Read memory");
   assert.equal(fileReads,0,"file contents fetched before expansion");
  }
  await page.screenshot({path:join(evidence,`memory-read-${side}-${state}.png`)});
  if(state==="completed"||state==="unavailable"){
   if(baseline){
    await page.getByRole("button",{name:/Worked for/}).click();
    const group = page.getByRole("button",{name:/Explored|tool calls|Read 2 files/});
    if (await group.count()) await group.first().click();
    await page.locator('[data-chat-activity-id="memory-read"]').getByRole("button").first().click();
   }else{
    await row.getByRole("button").first().click();
    if(state==="completed"){
     await expect(row.getByRole("status")).toBeVisible();
     await page.screenshot({path:join(evidence,`memory-read-${side}-loading.png`)});
    }
    if(state==="unavailable")await expect(row.getByRole("alert")).toBeVisible();
    else await expect(row.getByText(/This section comes from the full saved file/)).toBeVisible();
    assert.ok(fileReads>0);
   }
   await page.screenshot({path:join(evidence,`memory-read-${side}-${state}-expanded.png`)});
   if(state==="completed"&&!baseline&&!markdownBaseline){
    await expect(row.getByRole("heading",{name:"User preferences"})).toBeVisible();
    await expect(row.getByText("focused tests",{exact:true})).toBeVisible();
    await expect(row.getByText(/metadata:/)).toHaveCount(0);
    const toggle=row.getByRole("button",{name:"Raw Markdown"});
    await toggle.focus();
    await page.keyboard.press("Space");
    await expect(toggle).toHaveAttribute("aria-pressed","true");
    await expect(row.locator("pre")).toHaveText(memoryContent);
    await page.screenshot({path:join(evidence,"memory-read-after-raw.png")});
    await page.keyboard.press("Space");
    await expect(row.getByRole("heading",{name:"User preferences"})).toBeVisible();
    assert.equal(fileReads,1,"view toggle refetched the saved file");
   }
  }
 }
}
