import assert from "node:assert/strict";
import { join } from "node:path";

/** Real Electron layout checks against disposable queue data; starts no agents. */
export async function verifyWorkItemEditor({ page, app, expect, evidence, queueFixture, queueBriefs, baseline }) {
 await app.evaluate(({ BrowserWindow }) => BrowserWindow.getAllWindows()[0].setSize(1600, 1100));
 await page.evaluate(() => { window.location.hash = '/host/smoke-asb/project/smoke-project/queue'; });
 const checkHeader = async () => {
  const header = page.locator('main header:visible');
  await expect(header).toHaveCount(1);
  assert.ok(await header.evaluate(el => {
   const bounds = el.getBoundingClientRect();
   const panel = el.closest('.center-panel-surface');
   const frame = getComputedStyle(panel, '::before');
   return (!panel.closest('.center-panel-shell--floating-topbar') ||
     Math.abs(bounds.bottom - panel.getBoundingClientRect().top - parseFloat(frame.top)) <= 3) &&
    el.scrollWidth <= el.clientWidth && [...el.querySelectorAll('h1,button')].every(item => {
     const rect = item.getBoundingClientRect();
     return rect.top >= bounds.top && rect.bottom <= bounds.bottom;
    });
  }), 'The page title and actions must fit the toolbar');
 };
 const workItem = page.getByRole('button', { name: 'Work item', exact: true });
 await expect(workItem).toBeVisible();
 for (const width of [900, 1600]) {
  await app.evaluate(({ BrowserWindow }, width) => BrowserWindow.getAllWindows()[0].setSize(width, width === 900 ? 700 : 1100), width);
  if (!baseline) await checkHeader();
  await page.screenshot({ path: join(evidence, `work-item-${baseline ? 'before' : 'after'}-queue-${width}.png`) });
 }
 await workItem.click();
 const editor = page.getByRole('dialog', { name: 'New work item', exact: true });
 const title = editor.getByRole('textbox', { name: 'Work item title' });
 const prompt = editor.getByRole('textbox', { name: 'Work item prompt' });
 const action = editor.getByRole('button', { name: 'Add to queue', exact: true });
 const shot = async name => page.screenshot({ path: join(evidence, `work-item-${baseline ? 'before' : 'after'}-${name}.png`) });
 const top = async () => { await title.scrollIntoViewIfNeeded(); };
 const disclose = async text => {
  const summary = editor.locator('summary').filter({ hasText: text });
  await summary.focus(); await summary.press('Enter');
  await expect(summary.locator('..')).toHaveAttribute('open', '');
 };
 const noOverflow = async () => assert.ok(await editor.evaluate(el => el.scrollWidth <= el.clientWidth && [...el.querySelectorAll('fieldset, aside')].every(child => child.scrollWidth <= child.clientWidth + 1)), 'Editor content overflows horizontally');
 await expect(action).toBeDisabled();
 if (!baseline) {
  await expect(workItem).toBeHidden();
  await checkHeader();
 }
 await shot('empty');
 await title.fill('Make reconnects feel seamless');
 await prompt.fill('Keep the selected host, project and task after a connection drops.\n\nShow a clear reconnecting state, retain the draft, and return to the same conversation when the host is available. Verify keyboard navigation and retry behaviour.');
 await expect(action).toBeEnabled();
 await top(); await shot('implementation');
 if (!baseline) {
  await expect(action).toBeInViewport();
  await expect(editor.getByRole('checkbox', { name: 'Auto merge', exact: true })).toBeInViewport();
  await noOverflow();
  await disclose('Dependencies');
  await expect(editor.getByRole('combobox', { name: 'Add dependency' })).toBeVisible();
  await shot('dependencies');
  await editor.locator('summary').filter({ hasText: 'Dependencies' }).press('Enter');
  await disclose('Additional reviewers');
  await editor.getByRole('button', { name: 'Add adversarial reviewer' }).click();
  await expect(action).toBeDisabled();
  await editor.locator('summary').filter({ hasText: 'Additional reviewers' }).press('Enter');
  await expect(action).toBeDisabled();
  await disclose('Additional reviewers');
  await editor.getByRole('button', { name: 'Additional reviewer 1 harness', exact: true }).click();
  await page.getByRole('menuitem', { name: 'OpenCode 2', exact: true }).click();
  await expect(action).toBeEnabled();
  await editor.getByRole('button', { name: 'Remove additional reviewer 1' }).scrollIntoViewIfNeeded();
  await shot('reviewers');
  await editor.getByRole('button', { name: 'Remove additional reviewer 1' }).click();
  await editor.locator('summary').filter({ hasText: 'Additional reviewers' }).press('Enter');
 }
 await editor.getByRole('combobox', { name: 'Task type' }).selectOption('planning');
 await editor.getByRole('combobox', { name: 'Expected output' }).selectOption('plan');
 await top(); await shot('planning');
 await editor.getByRole('combobox', { name: 'Task type' }).selectOption('pr_review');
 await editor.getByRole('textbox', { name: 'Target PR' }).fill('https://github.com/fixture/repo/pull/7');
 await expect(editor.getByRole('checkbox', { name: 'Auto merge', exact: true })).toHaveCount(0);
 await top(); await shot('pr-review');
 await editor.getByRole('combobox', { name: 'Task type' }).selectOption('implementation');
 await editor.getByRole('checkbox', { name: 'Automatic review', exact: true }).check();
 await editor.getByRole('checkbox', { name: 'Auto merge', exact: true }).check();
 await editor.getByRole('checkbox', { name: 'Draft', exact: true }).check();
 await expect(editor.getByRole('button', { name: 'Save draft', exact: true })).toBeEnabled();
 await top(); await shot('draft');
 await page.getByRole('button', { name: 'Settings', exact: true }).click();
 const appearance = page.getByRole('dialog', { name: 'Appearance', exact: true });
 await appearance.getByRole('button', { name: 'dark', exact: true }).click();
 await expect(page.locator('html')).toHaveAttribute('data-theme', 'dark');
 await expect(page.locator('html')).not.toHaveAttribute('data-theme-transition', 'active');
 await appearance.getByRole('button', { name: 'Close settings', exact: true }).click();
 await top(); await shot('dark');
 for (const width of [1100, 900]) {
  await app.evaluate(({ BrowserWindow }, width) => BrowserWindow.getAllWindows()[0].setSize(width, 900), width);
  await top(); await shot(`narrow-${width}`);
  if (!baseline) {
   await expect(editor.getByRole('button', { name: 'Save draft', exact: true })).toBeInViewport();
   await noOverflow();
   await editor.getByRole('checkbox', { name: 'Auto merge', exact: true }).scrollIntoViewIfNeeded();
   await expect(editor.getByRole('button', { name: 'Save draft', exact: true })).toBeInViewport();
  }
 }
 await app.evaluate(({ BrowserWindow }) => BrowserWindow.getAllWindows()[0].setSize(1600, 1100));
 await editor.getByRole('button', { name: 'Save draft', exact: true }).click();
 await expect(editor).toHaveCount(0);
 const saved = queueBriefs.values().next().value;
 assert.equal(saved.title, 'Make reconnects feel seamless');
 assert.equal(saved.draft, true);
 assert.equal(saved.settings.autoReview, true);
 assert.equal(saved.settings.autoMerge, true);
 await page.getByRole('button', { name: /Keep the selected host, project and task/ }).click();
 const restored = page.getByRole('dialog', { name: 'Work item', exact: true });
 await expect(restored.getByRole('textbox', { name: 'Work item title' })).toHaveValue(saved.title);
 await restored.getByRole('textbox', { name: 'Work item title' }).scrollIntoViewIfNeeded(); await shot('edit');
 await restored.getByRole('button', { name: 'Close work item' }).click();
 Object.assign(saved, { state: 'in_progress', phase: 'running' });
 Object.assign(queueFixture.items[0], { state: 'in_progress', phase: 'running' });
 await page.reload();
 await page.getByRole('button', { name: /Keep the selected host, project and task/ }).click();
 await expect(restored.getByRole('textbox', { name: 'Work item title' })).toHaveAttribute('readonly', '');
 await expect(restored.getByRole('checkbox', { name: 'Auto merge', exact: true })).toBeDisabled();
 await expect(restored.getByRole('button', { name: 'Save changes' })).toHaveCount(0);
 await shot('saved');
}
