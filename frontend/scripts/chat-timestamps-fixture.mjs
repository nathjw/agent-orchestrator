import assert from "node:assert/strict";

export function chatTimestampsConversation(phase = 0) {
 const at = n => `2026-12-08T01:${String(n).padStart(2, "0")}:00Z`;
 const turnId = "timestamp-turn";
 const plan = { steps: [{ text: "Check recorded plan time", status: "in_progress" }] };
 const row = (id, sequence, activityKind, summary, detail = {}) => ({ id, turnId, sequence, revision: 0, activityKind, summary, detail, status: "completed", createdAt: at(sequence) });
 return {
  conversationId: "timestamp-conversation", sessionId: "smoke-session", harness: "codex", mode: "chat", controller: phase ? "busy" : "ready", latestSequence: 12, activeBranchId: "root",
  turns: [{ id: turnId, state: phase ? "running" : "completed", requestedAt: at(0), startedAt: at(1), ...(phase === 2 && { plan }), ...(!phase && { completedAt: at(12) }) }],
  messages: [
   { id: "timestamp-prompt", turnId, sequence: 1, role: "user", origin: "human", text: "Review the chat layout and check the tool output.", createdAt: at(0) },
   { id: "timestamp-progress", turnId, sequence: 4, role: "assistant", text: "I’m checking how the activity rows expand and collapse.", createdAt: at(4) },
   ...(!phase ? [{ id: "timestamp-answer", turnId, sequence: 12, role: "assistant", text: "The chat layout is ready. Thinking, tool calls and replies keep their place when expanded.", createdAt: at(12) }] : []),
  ],
  activities: [
   row("thought-one", 2, "reasoning", "Reasoning", { text: "First, inspect the existing message and activity layouts." }),
   row("thought-two", 3, "reasoning", "Reasoning", { text: "Keep the timestamp column stable as groups expand." }),
   row("tool-one", 5, "command", "Read chat layout", { command: "cat chat.tsx", output: "Chat layout inspected." }),
   row("tool-two", 6, "command", "Read styles", { command: "cat styles.css", output: "Styles inspected." }),
   row("tool-three", 7, "command", "Run checks", { command: "npm test", output: "All checks passed." }),
   row("compacted", 8, "system", "Compacted history", { event: "compaction", tokensReclaimed: 11018, tokensAfter: 4632, contextWindow: 258400 }),
   row("approval", 9, "approval", "Build permission", { command: "npm run build", decision: "allow_always" }),
   ...(phase === 2 ? [row("plan-clock", 10, "plan", "Updated plan", plan)] : []),
   ...(phase ? [{ ...row("live-thought", 11, "reasoning", "Reasoning", { text: "Checking the final alignment." }), status: "running" }] : []),
  ],
  settings: { model: "fixture-model", approvalMode: "bypass-permissions", reasoningEffort: "low" },
 };
}

export async function verifyChatTimestamps({ page, app, expect, evidence, join, baseline, setPhase }) {
 await page.evaluate(() => { window.location.hash = "/host/smoke-asb/session/smoke-session"; });
 await app.evaluate(({ BrowserWindow }) => BrowserWindow.getAllWindows()[0].setMinimumSize(320, 320));
 for (const [width, theme] of [[980, "light"], [390, "dark"]]) {
  await page.reload();
  await app.evaluate(({ BrowserWindow }, width) => BrowserWindow.getAllWindows()[0].setSize(width, 900), width);
  await page.evaluate(theme => document.documentElement.setAttribute("data-theme", theme), theme);
  const log = page.getByRole("log", { name: "Conversation", exact: true });
  const worked = log.getByRole("button", { name: /Worked for/ });
  await expect(worked).toBeVisible();
  if (await worked.getAttribute("aria-expanded") === "true") await worked.click();
  await page.mouse.move(0, 0);
  await page.screenshot({ path: join(evidence, `${width}-collapsed-${baseline ? "before" : "after"}.png`) });
  await worked.focus(); await page.keyboard.press("Enter");
  const thoughts = log.getByText("2 thinking responses", { exact: true });
  await thoughts.click();
  const tools = log.locator(".activity-run-toggle");
  await tools.focus(); await page.keyboard.press("Enter");
  for (const subgroup of await log.locator(".activity-subgroup-toggle").all()) {
   if (await subgroup.getAttribute("aria-expanded") !== "true") await subgroup.click();
  }
  const repeated = log.locator('[data-chat-activity-id="tool-two"] button').first();
  await repeated.focus(); await page.keyboard.press("Enter");
  await expect(log.getByText("Styles inspected.", { exact: false })).toBeVisible();
  await log.evaluate(el => { el.scrollTop = 0; });
  await page.mouse.move(0, 0);
  if (!baseline) {
   const clocks = log.locator(".chat-timestamp:visible");
   assert.ok(await clocks.count() >= 10, "Every expanded event and group has a visible clock");
   const rects = await clocks.evaluateAll(nodes => nodes.map(node => { const r = node.getBoundingClientRect(); return { left: r.left, right: r.right, width: r.width }; }));
   assert.ok(Math.max(...rects.map(r => r.right)) - Math.min(...rects.map(r => r.right)) <= 5, JSON.stringify(rects));
   for (const id of ["timestamp-prompt", "timestamp-progress", "timestamp-answer", "thought-one", "thought-two", "tool-one", "tool-two", "compacted", "approval"]) {
    await expect(log.locator(`[data-timestamp-row="${id}"] > time`)).toHaveCount(1);
   }
   const row = log.locator('[data-timestamp-row="timestamp-progress"]');
   const time = row.locator(":scope > time");
   const normal = await time.evaluate(el => getComputedStyle(el).color);
   await row.hover();
   await expect.poll(() => time.evaluate(el => getComputedStyle(el).color)).not.toBe(normal);
   await page.mouse.move(0, 0);
   assert.equal(await log.evaluate(el => el.scrollWidth > el.clientWidth + 1), false, "Transcript must not overflow horizontally");
  }
  await page.screenshot({ path: join(evidence, `${width}-expanded-${baseline ? "before" : "after"}.png`) });
  await worked.focus(); await page.keyboard.press("Space");
  await expect(worked).toHaveAttribute("aria-expanded", "false");
 }
 setPhase(1); await page.reload();
 await expect(page.getByText("Checking the final alignment.")).not.toBeVisible();
 if (!baseline) await expect(page.locator('[data-timestamp-row="live-thought"] > time')).toBeVisible();
 await page.screenshot({ path: join(evidence, `live-${baseline ? "before" : "after"}.png`) });
 if (!baseline) {
  setPhase(2); await page.reload();
  const plan = page.getByRole("region", { name: "Agent plan" });
  await expect(plan).toHaveCount(1);
  await expect.poll(() => plan.evaluate(el => el.closest("[data-timestamp-row]")?.querySelector("time")?.dateTime)).toBe("2026-12-08T01:10:00Z");
  await plan.scrollIntoViewIfNeeded();
  await page.screenshot({ path: join(evidence, "retained-plan-time.png") });
 }
}
