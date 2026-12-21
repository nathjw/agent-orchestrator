import { join } from 'node:path';
import assert from 'node:assert/strict';

export async function verifyMemories({page,app,expect,evidence,openHostPanel,closeSettings,baseline,projectConfig,queueBriefs,launches}) {
 await app.evaluate(({BrowserWindow})=>BrowserWindow.getAllWindows()[0].setSize(1600,1100));
 const shot=async name=>page.screenshot({path:join(evidence,`memories-${baseline?'before':'after'}-${name}.png`)});
 const navigate=async path=>page.evaluate(path=>{window.location.hash=path;},path);
 const openOptions = async () => {
  const options = page.getByRole('button', {name:'Options', exact:true, expanded:false});
  if (!baseline && process.env.AO_THIN_SMOKE_MEMORY_DEFAULTS_BASELINE !== '1') await options.click();
 };
 const defaultsOn = process.env.AO_THIN_SMOKE_MEMORY_DEFAULTS_BASELINE !== '1';
 const checkbox=()=>page.getByRole('checkbox',{name:'Use memories',exact:true});
 if (process.env.AO_THIN_SMOKE_MEMORY_DEFAULTS_ONLY === '1') {
  for (const [project, name] of [['__standalone__', 'session'], ['smoke-project', 'project-task']]) {
   await navigate(`/new?host=smoke-asb&project=${project}`);
   await openOptions();
   await expect(checkbox()).toBeEnabled();
   await expect(checkbox()).toBeChecked({checked:defaultsOn});
   await shot(`default-${name}`);
  }
  await navigate('/host/smoke-asb/project/smoke-project/queue');
  await page.getByRole('button',{name:'Work item',exact:true}).click();
  const editor=page.getByRole('dialog',{name:'New work item',exact:true});
  await editor.getByRole('textbox',{name:'Work item title'}).fill('Remember project preferences');
  await editor.getByRole('textbox',{name:'Work item prompt'}).fill('Use relevant memories when working on this task.');
  await expect(checkbox()).toBeEnabled();
  await expect(checkbox()).toBeChecked({checked:defaultsOn});
  await shot('default-queue');
  await editor.getByRole('button',{name:'Add to queue',exact:true}).click();
  await expect.poll(()=>Boolean([...queueBriefs.values()].at(-1)?.settings?.useMemories)).toBe(defaultsOn);
  assert.equal(launches.length,0,'Fixture must not start a real or simulated agent');
  return;
 }
 await navigate('/new?host=smoke-asb&project=smoke-project');
 await expect(page.getByRole('heading',{name:'What do you want to work on?',exact:true})).toBeVisible();
 await openOptions();
 if(!baseline){await expect(checkbox()).toBeDisabled();await page.getByRole('button',{name:'About memories'}).click();await expect(page.getByText(/memory directory needs to be configured/)).toBeVisible();}
 await shot('unconfigured');
 if(!baseline)await page.keyboard.press('Escape');
 await openHostPanel('Session defaults');
 await shot('host-settings');
 if(!baseline){
  await page.getByRole('textbox',{name:'Memory folder on this host',exact:true}).fill('/host/memories');
  await page.getByRole('region',{name:'Memories',exact:true}).getByRole('button',{name:'Save',exact:true}).click();
  await expect(page.getByRole('region',{name:'Memories',exact:true}).getByRole('button',{name:'Save',exact:true})).toBeDisabled();
  await shot('host-configured');
 }
 await closeSettings();
 await navigate('/new?host=smoke-asb&project=__standalone__');
 await expect(page.getByRole('heading',{name:'What do you want to work on?',exact:true})).toBeVisible();
 await openOptions();
 if(!baseline){await expect(checkbox()).toBeEnabled();await expect(checkbox()).toBeChecked({checked:defaultsOn});await shot('default-session');await checkbox().check();await page.getByRole('button',{name:'About memories'}).click();await expect(page.getByText(/Load memory guidance.*\/host\/memories/)).toBeVisible();}
 await shot('ad-hoc');if(!baseline)await page.keyboard.press('Escape');
 await page.getByRole('button',{name:'Actions for Smoke project on ASB smoke',exact:true}).click();
 await page.getByRole('menuitem',{name:'Project settings',exact:true}).click();
 await expect(page.getByRole('dialog')).toBeVisible();
 if(!baseline){await page.getByRole('button',{name:'Edit memory folder',exact:true}).click();await page.getByRole('textbox',{name:'Memory folder on this host',exact:true}).fill('/project/memories');await page.getByRole('textbox',{name:'Memory folder on this host',exact:true}).press('Tab');await expect.poll(()=>projectConfig().memoryDirectory).toBe('/project/memories');}
 await shot('project-settings');await closeSettings();
 await navigate('/new?host=smoke-asb&project=smoke-project');
 await expect(page.getByRole('heading',{name:'What do you want to work on?',exact:true})).toBeVisible();
 await openOptions();
 if(!baseline){await expect(checkbox()).toBeChecked({checked:defaultsOn});await shot('default-project-task');await checkbox().check();await page.getByRole('button',{name:'About memories'}).click();await expect(page.getByText(/Load memory guidance.*\/project\/memories/)).toBeVisible();}
 await shot('project-task');if(!baseline)await page.keyboard.press('Escape');
 await navigate('/host/smoke-asb/project/smoke-project/queue');
 await page.getByRole('button',{name:'Work item',exact:true}).click();
 const editor=page.getByRole('dialog',{name:'New work item',exact:true});
 await editor.getByRole('textbox',{name:'Work item title'}).fill('Remember project preferences');
 await editor.getByRole('textbox',{name:'Work item prompt'}).fill('Use relevant memories when working on this task.');
 if(!baseline){await expect(checkbox()).toBeEnabled();await expect(checkbox()).toBeChecked({checked:defaultsOn});await shot('default-queue');await checkbox().check();await editor.getByRole('button',{name:'About memories'}).click();await expect(page.getByText(/Load memory guidance.*\/project\/memories/)).toBeVisible();}
 await shot('queue');
 if(!baseline){await page.keyboard.press('Escape');await editor.getByRole('button',{name:'Add to queue',exact:true}).click();await expect.poll(()=>[...queueBriefs.values()].at(-1)?.settings?.useMemories).toBe(true);}
 assert.equal(launches.length,0,'Fixture must not start a real or simulated agent');
}
