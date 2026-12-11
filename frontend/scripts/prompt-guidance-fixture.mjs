import { join } from "node:path";
import assert from "node:assert/strict";

export const promptGuidanceDefaults = {
 implementation: "Inspect relevant code/tests, make scoped changes, verify and report actual results and limits. Plan complex work briefly. Follow project instructions and use focused conventional commits.",
 review: "Review for correctness bugs, missing error handling, security issues, test coverage, and clear deviations from the surrounding code's conventions. Prefer a few high-confidence findings over nitpicks.",
 planning: "Produce the requested plan, exploration or draft proposals, with decisions, dependencies, verification and risks.",
};

export async function verifyPromptGuidance({ page, app, expect, evidence, openHostPanel, closeSettings, baseline, hostGuidance, projectConfig, launches }) {
 await app.evaluate(({ BrowserWindow }) => BrowserWindow.getAllWindows()[0].setSize(1600, 1100));
 const shot = name => page.screenshot({ path: join(evidence, `guidance-${baseline ? "before" : "after"}-${name}.png`) });
 await openHostPanel("Project defaults");
 await expect(page.getByRole("heading", { name: "Project defaults", exact: true })).toBeVisible();
 if (!baseline) {
  await page.getByRole("heading", { name: "Prompt guidance", exact: true }).scrollIntoViewIfNeeded();
  await expect(page.getByRole("textbox", { name: "Code review", exact: true })).toHaveAttribute("placeholder", promptGuidanceDefaults.review);
 }
 await shot("host-defaults");
 if (!baseline) {
  await page.getByRole("textbox", { name: "Code review", exact: true }).fill("Prioritize data loss, cancellation races and missing authorization checks. Explain impact and evidence for each finding.");
  await expect.poll(() => hostGuidance().review).toMatch(/Prioritize data loss/);
  await shot("host-custom");
 }
 await page.getByRole("button", { name: "Back to sessions", exact: true }).click();
 await page.getByRole("button", { name: "Actions for Smoke project on ASB smoke", exact: true }).click();
 await page.getByRole("menuitem", { name: "Project settings", exact: true }).click();
 await page.getByRole("button", { name: "Agents", exact: true }).click();
 if (!baseline) {
  await page.getByRole("heading", { name: "Prompt guidance", exact: true }).scrollIntoViewIfNeeded();
  await expect(page.getByRole("textbox", { name: "Code review", exact: true })).toHaveAttribute("placeholder", hostGuidance().review);
 }
 await shot("project-inherited");
 if (!baseline) {
  await page.getByRole("textbox", { name: "Code review", exact: true }).fill("Review SQLite transaction boundaries and cancellation. Require evidence of user-visible impact.");
  await expect.poll(() => projectConfig().promptGuidance?.review).toMatch(/SQLite/);
  await page.getByRole("textbox", { name: "Planning and outputs", exact: true }).fill("Include migration, rollback, verification and rollout steps.");
  await expect.poll(() => projectConfig().promptGuidance?.planning).toMatch(/rollout/);
  await shot("project-custom");
  await page.getByRole("button", { name: "Reset Code review to inherited guidance", exact: true }).click();
  await expect.poll(() => projectConfig().promptGuidance?.review).toBeUndefined();
  assert.match(projectConfig().promptGuidance.planning, /rollout/);
  await expect(page.getByRole("textbox", { name: "Code review", exact: true })).toHaveAttribute("placeholder", hostGuidance().review);
  await shot("project-reset");
 }
 await closeSettings();
 assert.equal(launches.length, 0, "Guidance edits must not launch an agent");
}
