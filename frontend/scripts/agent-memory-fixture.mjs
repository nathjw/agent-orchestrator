import { join } from "node:path";
import assert from "node:assert/strict";

export async function verifyAgentMemories({page,app,expect,evidence,openHostPanel,closeSettings,baseline,projectConfig,queueBriefs,launches}) {
 await app.evaluate(({BrowserWindow})=>BrowserWindow.getAllWindows()[0].setSize(1600,1100));
 const shot = name => page.screenshot({path:join(evidence,`agent-memories-${baseline?'before':'after'}-${name}.png`)});
 const navigate = path => page.evaluate(path=>{window.location.hash=path;},path);
 const memories = scope => scope.getByRole('checkbox',{name:'Use memories',exact:true});
 await openHostPanel('Project defaults');
 await expect(page.getByRole('heading',{name:'Project defaults',exact:true})).toBeVisible();
 await page.getByRole('heading',{name:'Reviewer',exact:true}).scrollIntoViewIfNeeded();
 await shot('host-reviewer');
 await page.getByRole('heading',{name:'General agents',exact:true}).scrollIntoViewIfNeeded();
 if(!baseline) {await expect(memories(page).last()).toBeChecked();}
 await shot('host-task-profiles');
 await page.getByRole('button',{name:'Back to sessions',exact:true}).click();
 await page.getByRole('button',{name:'Actions for Smoke project on ASB smoke',exact:true}).click();
 await page.getByRole('menuitem',{name:'Project settings',exact:true}).click();
 await page.getByRole('button',{name:'Agents',exact:true}).click();
 await page.getByRole('heading',{name:'Reviewer',exact:true}).scrollIntoViewIfNeeded();
 if(!baseline) {
  const toggle=memories(page).first(); await expect(toggle).not.toBeChecked(); await toggle.check();
  await expect.poll(()=>projectConfig().reviewers?.[0]?.agentConfig?.useMemories).toBe(true);
 }
 await shot('project-reviewer');
 await page.getByRole('heading',{name:'General agents',exact:true}).scrollIntoViewIfNeeded();
 await page.getByRole('button',{name:'Customize',exact:true}).last().click();
 if(!baseline) {await expect(memories(page).last()).toBeChecked();await memories(page).last().uncheck();await expect.poll(()=>projectConfig().generalAgents?.[0]?.useMemories).toBe(false);}
 await shot('project-task-profiles');
 await closeSettings();
 await navigate('/host/smoke-asb/project/smoke-project/queue');
 await page.getByRole('button',{name:'Work item',exact:true}).click();
 const editor=page.getByRole('dialog',{name:'New work item',exact:true});
 await editor.getByRole('textbox',{name:'Work item title'}).fill('Memory settings');
 await editor.getByRole('textbox',{name:'Work item prompt'}).fill('Use saved memory choices.');
 await editor.locator('summary').filter({hasText:'Task agents'}).click();
 if(!baseline) {const profiles=editor.getByRole('group',{name:'General agent 1',exact:true});await expect(memories(profiles)).toBeChecked();await memories(profiles).uncheck();}
 await shot('queue-task-profiles');
 await editor.getByRole('checkbox',{name:'Automatic review',exact:true}).check();
 const additional=editor.locator('details').filter({has:page.locator('summary').filter({hasText:'Additional reviewers'})});
 if(await additional.getAttribute('open')===null) await additional.locator('summary').click();
 if(!baseline) {const supporting=editor.getByRole('group',{name:'Additional reviewer 1',exact:true});await expect(memories(supporting)).not.toBeChecked();await memories(supporting).check();}
 await editor.getByRole('heading',{name:'Additional adversarial reviewers'}).scrollIntoViewIfNeeded();
 await shot('queue-reviewers');
 await editor.getByRole('button',{name:'Add to queue',exact:true}).click();
 if(!baseline) {await expect.poll(()=>[...queueBriefs.values()].at(-1)?.settings?.taskAgents?.[0]?.useMemories).toBe(false);assert.equal([...queueBriefs.values()].at(-1).settings.additionalReviewers[0].agentConfig.useMemories,true);}
 await navigate('/host/smoke-asb/project/smoke-project/session/smoke-session');
 await expect(page.getByRole('combobox',{name:'Message the agent',exact:true})).toBeVisible();
 await page.getByRole('button',{name:'Add task agent',exact:true}).click();
 const agent=page.getByTestId('task-agent-surface');
 await agent.getByLabel('Agent name',{exact:true}).fill('Memory helper');
 if(!baseline) {await expect(memories(agent)).toBeChecked(); await memories(agent).uncheck();}
 await shot('task-agent-launch');
 await agent.getByRole('button',{name:'Cancel',exact:true}).click();
 await navigate('/host/smoke-asb/project/smoke-project/session/smoke-session');
 const inspector=page.getByRole('button',{name:'Open inspector panel',exact:true});
 if(await inspector.count()) await inspector.click();
 await page.getByRole('tab',{name:'Reviews',exact:true}).click();
 await expect(page.getByRole('button',{name:'Main reviewer harness and model',exact:true})).toBeVisible();
 const reviewers = page.getByRole('region',{name:'Task reviewers',exact:true});
 await shot('task-reviewers-default');
 if(!baseline) {await expect(memories(reviewers).first()).not.toBeChecked();await memories(reviewers).first().click();await expect(memories(reviewers).first()).toBeChecked();}
 await shot('task-reviewers');
 assert.equal(launches.length,0,'Memory configuration must not launch agents');
}
