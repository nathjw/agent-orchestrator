import { join } from "node:path";
import assert from "node:assert/strict";

export const memoryReadFocus = process.env.AO_THIN_SMOKE_MEMORY_READS_ONLY === "1";
const patterns = process.env.AO_THIN_SMOKE_MEMORY_READ_PATTERNS === "1";
const writes = process.env.AO_THIN_SMOKE_MEMORY_WRITES === "1";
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
 if(patterns){
  const read=snapshot.activities[1];
  read.activityKind="mcp_tool";
  read.summary="Bash";
  read.detail={input:{type:"tool_use",name:"Bash",input:{command:"cd /fixture/memories; for f in user-preferences project-conventions; do echo \"=== $f\"; sed -n '/^---$/,/^---$/!p' $f.md; done",description:"Read convention memories"}},output:read.detail.output};
 }
 if(writes){
  const source=snapshot.activities[1];
  source.detail={command:"python3 - <<'PY'\nfrom pathlib import Path\nroot=Path('/fixture/memories')\n(root/'user-preferences.md').write_text('Prefer focused tests.')\np=root/'MEMORY.md'\ns=p.read_text()\nif 'preferences' not in s: p.write_text(s+'Preferences')\nPY",output:source.detail.output};
  source.summary="Save preferences";
  snapshot.activities.splice(1,0,
   {...source,id:"memory-create",activityKind:"file_change",detail:{files:[{path:"/fixture/memories/new-preference.md",status:"added",additions:1,deletions:0}]}},
   {...source,id:"memory-update",detail:{command:"sed -i 's/old/new/' /fixture/memories/existing-preference.md"}},
  );
  snapshot.activities.forEach((item,index)=>item.sequence=index+2);
  snapshot.messages.at(-1).sequence=6;
  snapshot.latestSequence=6;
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
  const row=page.getByTestId(writes?"memory-write-row":"memory-read-row").last();
  if(!baseline){
   await expect(row).toBeVisible();
   await expect(row.getByRole("button").first()).toContainText(writes?(state==="running"?"Writing memory":state==="failed"?"Memory write failed":"Wrote memory"):(state==="running"?"Reading memory":state==="failed"?"Memory read failed":"Read memory"));
   assert.equal(fileReads,0,"file contents fetched before expansion");
   if(patterns) await expect(row.getByRole("button").first()).toContainText("user-preferences.md, project-conventions.md");
   if(writes){
    await expect(page.getByTestId("memory-write-row")).toHaveCount(3);
    if(state==="completed"){
     await expect(page.getByRole("button",{name:"Created memory new-preference.md"})).toBeVisible();
     await expect(page.getByRole("button",{name:"Updated memory existing-preference.md"})).toBeVisible();
    }
   }
  }
  await page.screenshot({path:join(evidence,`memory-${writes?"write":"read"}-${side}-${state}.png`)});
  if(state==="completed"||state==="unavailable"){
   if(baseline){
    await page.getByRole("button",{name:/Worked for/}).click();
    const group = page.getByRole("button",{name:/Explored|tool calls|Read 2 files/});
    if (await group.count()) await group.first().click();
    if(writes){
     const nested=page.getByRole("button",{name:/^Ran 2 tool calls/});
     if(await nested.count()) await nested.click();
    }
    await page.locator('[data-chat-activity-id="memory-read"]').getByRole("button").first().click();
   }else{
    await row.getByRole("button").first().click();
    if(state==="completed"){
     await expect(row.getByRole("status").first()).toBeVisible();
     await page.screenshot({path:join(evidence,`memory-${writes?"write":"read"}-${side}-loading.png`)});
    }
    if(state==="unavailable")await expect(row.getByRole("alert").first()).toBeVisible();
    else await expect(row.getByText(/This section comes from the full saved file/).first()).toBeVisible();
    assert.ok(fileReads>0);
   }
   await page.screenshot({path:join(evidence,`memory-${writes?"write":"read"}-${side}-${state}-expanded.png`)});
   if(state==="completed"&&!baseline&&!markdownBaseline&&!writes){
    await expect(row.getByRole("heading",{name:"User preferences"}).first()).toBeVisible();
    await expect(row.getByText("focused tests",{exact:true}).first()).toBeVisible();
    await expect(row.getByText(/metadata:/)).toHaveCount(0);
    const toggle=row.getByRole("button",{name:"Raw Markdown"}).first();
    await toggle.focus();
    await page.keyboard.press("Space");
    await expect(toggle).toHaveAttribute("aria-pressed","true");
    await expect(row.locator("pre")).toHaveText(memoryContent);
    await page.screenshot({path:join(evidence,"memory-read-after-raw.png")});
    await page.keyboard.press("Space");
    await expect(row.getByRole("heading",{name:"User preferences"}).first()).toBeVisible();
    assert.equal(fileReads,patterns?2:1,"view toggle refetched the saved file");
   }
  }
 }
}
