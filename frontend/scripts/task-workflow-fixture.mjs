import { join } from "node:path";
import assert from "node:assert/strict";
export const taskWorkflowTypes = ["implementation", "planning", "pr_review"].map(type => ({type, eligibility:{implementationReview:type==="implementation",autoMerge:type==="implementation",autoFixCI:type==="implementation",autoFixConflicts:type==="implementation",autoFixReviewComments:type==="implementation",requestedPrReview:type==="pr_review",requiresPr:type!=="planning"}}));
export async function verifyTaskWorkflows({page,expect,evidence,launches,baseline}) {
 const shot=async name=>{
  await expect(page.locator('[role="menu"]')).toHaveCount(0);
  await page.screenshot({path:join(evidence,`workflow-${baseline?"before":"after"}-${name}.png`)});
 };
 await page.evaluate(()=>{window.location.hash='/new?host=smoke-asb&project=smoke-project';});
 await expect(page.getByRole("combobox",{name:"Message the agent",exact:true})).toBeVisible();
 await shot("creation");
 if(!baseline){
  const picker=page.getByRole("button",{name:"Task type",exact:true});
  await expect(picker).toBeVisible();
  await picker.focus();await page.keyboard.press("Enter");
  await page.getByRole("menuitem",{name:"Planning",exact:true}).focus();await page.keyboard.press("Enter");
  await expect(page.getByRole("button",{name:"Expected output"})).toBeVisible();
  await page.getByRole("button",{name:"Expected output"}).click();
  await page.getByRole("menuitem",{name:"Plan",exact:true}).click();await shot("planning");
  await picker.click();await page.getByRole("menuitem",{name:"PR Review",exact:true}).click();
  await page.getByRole("textbox",{name:"Target PR"}).fill("https://github.com/fixture/repo/pull/1");
  await expect(page.getByRole("checkbox",{name:"Auto-archive on merge"})).toBeChecked();
  await expect(page.getByRole("checkbox",{name:"Auto Merge PRs"})).toHaveCount(0);
  await shot("review");
  await page.getByRole("button",{name:"Settings",exact:true}).click();
  const appearance=page.getByRole("dialog",{name:"Appearance",exact:true});
  await appearance.getByRole("button",{name:"dark",exact:true}).click();
  await expect(page.locator("html")).toHaveAttribute("data-theme","dark");
  await expect(page.locator("html")).not.toHaveAttribute("data-theme-transition","active");
  await appearance.getByRole("button",{name:"Close settings",exact:true}).click();
  await expect(appearance).toHaveCount(0);
  await shot("review-dark");
  const viewport=await page.evaluate(()=>({width:window.innerWidth,height:window.innerHeight}));
  await page.setViewportSize({width:900,height:900});
  await expect(page.getByRole("button",{name:"Requested reviewer approval"})).toBeInViewport();
  assert.ok(await page.evaluate(()=>document.documentElement.scrollWidth<=window.innerWidth));
  await shot("review-narrow");
  await page.setViewportSize(viewport);
  await page.getByRole("combobox",{name:"Message the agent",exact:true}).fill("Review cancellation races");
  await page.getByRole("combobox",{name:"Message the agent",exact:true}).press("Enter");
  await expect.poll(()=>launches.length).toBeGreaterThan(0);
  assert.equal(launches.at(-1).body.taskType,"pr_review");
  assert.equal(launches.at(-1).body.review.autoArchiveOnMerge,true);
 }
 await page.evaluate(()=>{window.location.hash='/host/smoke-asb/project/smoke-project/queue';});
 await page.getByRole("button",{name:"Work item",exact:true}).click();
 const editor=page.getByRole("dialog",{name:"New work item"});
 await expect(editor).toBeVisible();
 await shot("queue");
 if(!baseline){
  await editor.getByRole("combobox",{name:"Task type"}).selectOption("planning");
  await editor.getByRole("combobox",{name:"Expected output"}).selectOption("work_proposals");await shot("queue-planning");
  await editor.getByRole("combobox",{name:"Task type"}).selectOption("pr_review");
  await editor.getByRole("textbox",{name:"Target PR"}).fill("7");
  await editor.getByRole("textbox",{name:"Work item title"}).fill("Review races");
  await editor.getByRole("textbox",{name:"Work item prompt"}).fill("Review races");
  await editor.getByRole("checkbox",{name:"Draft",exact:true}).check();
  await expect(editor.getByRole("checkbox",{name:"Auto merge",exact:true})).toHaveCount(0);
  await editor.getByRole("combobox",{name:"Task type"}).scrollIntoViewIfNeeded();
  await shot("queue-review");
  await editor.getByRole("button",{name:"Save draft",exact:true}).click();
  await expect(editor).toHaveCount(0);
 }
}
