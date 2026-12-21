import { join } from "node:path";
import assert from "node:assert/strict";
const policy = { taskId: "smoke-session", enabled: false, revision: 0, owner: "task", state: "off", reason: "Daemon Auto Merge is off" };
export async function handleTaskAutoMergeFixture(req, path, send) {
 if (!path.endsWith("/auto-merge")) return false;
 if (req.method === "PUT") {
  let body="";for await(const chunk of req) body+=chunk;
  const input=JSON.parse(body);assert.equal(input.revision,policy.revision);
  policy.enabled=input.enabled;policy.revision++;policy.state=input.enabled?"pending":"off";policy.reason=input.enabled?"Waiting for current-head review and passing checks":"Daemon Auto Merge is off";
 }
 send(policy);return true;
}
export async function verifyTaskAutoMerge({page,expect,evidence,baseline}) {
 const inspectorBaseline = process.env.AO_THIN_SMOKE_TASK_AUTO_MERGE_INSPECTOR_BASELINE === "1";
 const shot=name=>page.screenshot({path:join(evidence,`auto-merge-${baseline || inspectorBaseline?"before":"after"}-${name}.png`)});
 await page.getByRole("button",{name:"New general session on ASB smoke",exact:true}).click();
 await expect(page.getByRole("combobox",{name:"Message the agent",exact:true})).toBeVisible();
 if(!baseline && !inspectorBaseline) await page.getByRole("button",{name:"Options",exact:true}).click();
 const checkbox=page.getByRole("checkbox",{name:"Auto Merge PRs",exact:true});
 if(!baseline){await expect(checkbox).not.toBeChecked();await checkbox.scrollIntoViewIfNeeded();}
 await shot("creation-off");
 if(!baseline){
  const info=page.getByRole("button",{name:"About Auto Merge PRs",exact:true});
  await expect(page.getByText(/Merge current and future PRs attached/)).not.toBeVisible();
  await info.click();
  const help=page.getByRole("dialog",{name:"Auto Merge PRs",exact:true});
  await expect(help).toContainText("Separate from GitHub auto-merge");
  await expect(checkbox).not.toBeChecked();await shot("creation-info");
  await page.keyboard.press("Escape");await expect(help).not.toBeVisible();
  await checkbox.check();await shot("creation-on");
 }
 await page.evaluate(()=>{window.location.hash="/host/smoke-asb/project/smoke-project/session/smoke-session";});
 await expect(page.getByRole("combobox",{name:"Message the agent",exact:true})).toBeVisible();
 const open=page.getByRole("button",{name:"Open inspector panel",exact:true});if(await open.count())await open.click();
 const control=page.getByRole(inspectorBaseline?"checkbox":"switch",{name:"Auto Merge PRs",exact:true});
 if(!baseline){await expect(control).not.toBeChecked();await control.scrollIntoViewIfNeeded();}
 if(!baseline){
  const cost=page.getByText("Maximum task cost (USD)",{exact:true}).first();
  await expect(cost).toBeVisible();
  const costBox=await cost.boundingBox();const mergeBox=await control.boundingBox();
  assert.ok(costBox && mergeBox && costBox.y < mergeBox.y,"Auto Merge PRs must follow Maximum task cost");
 }
 await shot("inspector-off");
 if(baseline)return;
 if(!inspectorBaseline){
  await expect(page.getByText("Daemon Auto Merge is off",{exact:true})).not.toBeVisible();
  await page.getByRole("button",{name:"About Auto Merge PRs",exact:true}).click();
  const help=page.getByRole("dialog",{name:"Auto Merge PRs",exact:true});
  await expect(help).toContainText("even when the agent is idle");
  await expect(control).not.toBeChecked();await shot("inspector-info");
  await page.keyboard.press("Escape");await expect(help).not.toBeVisible();
 }
 await control.focus();await page.keyboard.press("Space");
 await expect(page.getByText(`${inspectorBaseline?"pending: ":""}Waiting for current-head review and passing checks`,{exact:true})).toBeVisible();assert.equal(policy.enabled,true);await shot("inspector-pending");
 for(const [state,reason] of [["blocked","Task was stopped; explicitly resume before merging"],["merged","All tracked PRs merged; future attached PRs remain opted in"]]){
  policy.state=state;policy.reason=reason;await expect(page.getByText(`${inspectorBaseline?`${state}: `:""}${reason}`,{exact:true})).toBeVisible();await shot(`inspector-${state}`);
 }
 await control.click();await expect(page.getByText(inspectorBaseline?"off: Daemon Auto Merge is off":"Off",{exact:true})).toBeVisible();assert.equal(policy.enabled,false);
 policy.owner="queue";policy.reason="Managed by the work queue: paused";policy.state="blocked";
 await expect(control).toBeDisabled();await shot("inspector-queue");
}
