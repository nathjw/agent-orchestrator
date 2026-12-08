import { join } from "node:path";
import assert from "node:assert/strict";

export function taskHoldFixture() {
 let lifecycle = "open", revision = 1;
 const at = "2026-12-07T10:00:00Z";
 const base = {projectId:"smoke-project",harness:"codex",kind:"worker",taskType:"implementation",mode:"chat",status:"exited",kanbanColumn:"building",displayStatus:"Exited",statusReadiness:"ready",activity:{state:"exited"},createdAt:at,updatedAt:at,prs:[],artifactFiles:[]};
 const sessions = () => [
  {...base,id:"smoke-session",displayName:"Revisit dashboard",taskLifecycle:lifecycle},
  {...base,id:"done-task",displayName:"Finished cleanup",taskLifecycle:"completed"},
 ];
 const task = () => ({taskId:"smoke-session",lifecycle,epoch:1,revision,updatedAt:at,reviewAutoArchiveOnMerge:false,outputReady:false});
 return {async handle(req,path,send) {
  if(req.headers.authorization!=="Bearer aod_smoke-device")return false;
  if(path==="/api/v1/sessions" && req.method==="GET"){send({sessions:sessions()});return true;}
  if(path==="/api/v1/sessions/smoke-session" && req.method==="GET"){send({session:sessions()[0]});return true;}
  if(path==="/api/v1/sessions/smoke-session/workflow") {
   if(req.method==="POST") {
    let raw="";for await(const chunk of req)raw+=chunk;
    const body=JSON.parse(raw);
    assert.equal(body.expectedRevision,revision);
    assert.ok(body.requestId);
    assert.ok(["hold","release_hold"].includes(body.command));
    lifecycle=body.command==="hold"?"on_hold":"open";revision++;
   }
   send({task:task()});return true;
  }
  return false;
 }};
}

export async function verifyTaskHold({page,expect,evidence,requests,baseline}) {
 const capture=name=>page.screenshot({path:join(evidence,`task-hold-${baseline?"before":"after"}-${name}.png`)});
 await page.evaluate(()=>{window.location.hash="/host/smoke-asb/project/smoke-project";});
 await expect(page.getByTestId("board")).toBeVisible();
 const row=()=>page.getByRole("button",{name:"Revisit dashboard",exact:true}).first();
 await expect(row()).toBeVisible();
 await expect(page.getByRole("button",{name:"Completed (1)",exact:true})).toBeVisible();
 await capture("active");
 await row().click({button:"right"});
 if(baseline){await capture("menu");await page.keyboard.press("Escape");return;}
 await expect(page.getByRole("menuitem",{name:/Put on hold/})).toBeVisible();
 await capture("menu");
 await page.getByRole("menuitem",{name:/Put on hold/}).click();
 await expect(page.getByRole("button",{name:"On hold (1)",exact:true})).toBeVisible();
 await expect(page.getByRole("button",{name:"On hold (1)",exact:true})).toHaveAttribute("aria-expanded","false");
 await capture("collapsed");
 await page.getByRole("button",{name:"On hold (1)",exact:true}).click();
 await capture("expanded");
 await row().click();
 await expect(page.getByText("On hold. Use Move to active in the task menu to continue.",{exact:true})).toBeVisible();
 await expect(page.getByRole("button",{name:"Resume agent",exact:true})).toHaveCount(0);
 await capture("history");
 await row().click({button:"right"});
 await expect(page.getByRole("menuitem",{name:/Move to active/})).toBeVisible();
 await capture("release-menu");
 await page.getByRole("menuitem",{name:/Move to active/}).click();
 await expect(page.getByRole("button",{name:"On hold (1)",exact:true})).toHaveCount(0);
 await capture("released");
 assert.equal(requests.filter(([method,path])=>method==="POST"&&/resume-agent$/.test(path)).length,0,"Holding, viewing and releasing must never launch agents");
 assert.equal(requests.filter(([method,path])=>method==="POST"&&/workflow$/.test(path)).length,2);
}
