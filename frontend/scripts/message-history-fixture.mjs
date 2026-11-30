/** Integration fixture: durable facts and timeline transitions, without provider I/O. */
export const historyCases = ["queued", "steered", "drained", "unconfirmed", "cancelled", "live-tail"];
const at = minute => `2026-11-29T01:${String(minute).padStart(2, "0")}:00Z`;
const peer = { kind: "session", sessionId: "smoke-child", projectId: "smoke-project", displayName: "Release reviewer" };
const metadata = (id, intent = "guidance") => ({ version: 1, id, sourceKind: "agent_message", intent, sender: peer, emitter: peer, recipient: peer });
function presentation(id, direction, delivery, activity = false, intent) {
 const kind = activity ? "conversation_activity" : "conversation_message";
 return { version: 1, direction, metadata: metadata(id, intent), source: { kind, id }, text: { kind, id, field: activity ? "detail.text" : "text" }, delivery };
}
export function messageHistoryConversation(phase) {
 const state = historyCases[phase], accepted = ["steered", "drained"].includes(state);
 const input = (id, sequence, text) => ({ id, turnId: id, sequence, revision: accepted ? 2 : 1, role: "user", origin: "automation", text, createdAt: at(1), senderSessionId: peer.sessionId,
  presentation: presentation(id, "incoming", { state: accepted ? "processed" : ["queued", "live-tail"].includes(state) ? "queued" : state, queuedAt: at(1), ...(accepted ? { processedAt: at(4), carrierTurnId: "run", ...(state === "steered" ? { steerActivityId: "steer" } : {}) } : {}) }) });
 const message = (id, sequence, text) => ({ id, turnId: "run", role: "assistant", sequence, text, createdAt: at(sequence) });
 const incoming = [input("first", 2, "Check the release notes."), input("second", 3, "Include the migration warning.")];
 const activities = [
  { id: "sent", sequence: 5, revision: 1, activityKind: "ao_action", status: "completed", summary: "Outgoing request", createdAt: at(3), detail: { action: "message.outgoing", text: "Please review the rollback instructions." }, presentation: presentation("sent", "outgoing", { state: "sent", sentAt: at(3) }, true, "request") },
  { id: "progress", sequence: 6, revision: 1, activityKind: "system", status: "completed", summary: "Passive progress", createdAt: at(3), detail: { event: "agent.progress", text: "Rollback review is underway.", senderSessionId: peer.sessionId }, presentation: presentation("progress", "incoming", { state: "recorded", recordedAt: at(3) }, true, "progress") },
 ];
 activities[1].presentation.metadata.sourceKind = "agent_progress";
 if (state === "steered") activities.push({ id: "steer", turnId: "run", sequence: 8, revision: 1, activityKind: "system", status: "completed", summary: "Accepted correction", createdAt: at(4), detail: { event: "steer", text: "Use the stable release branch.", senderSessionId: peer.sessionId, providerInputSourceTurnIds: ["first", "second"] }, presentation: presentation("steer", "incoming", { state: "processed", queuedAt: at(4), processedAt: at(4) }, true) });
 return { conversationId: "message-history", sessionId: "smoke-session", harness: "codex", mode: "chat", controller: "busy", activeBranchId: "root", latestSequence: 10,
  turns: [{ id: "run", state: "running", requestedAt: at(0), startedAt: at(0), providerTurnId: "provider-run" }, ...(!accepted ? incoming.map(row => ({ id: row.turnId, state: ["queued", "live-tail"].includes(state) ? "queued" : state === "cancelled" ? "cancelled" : "failed", requestedAt: at(1) })) : [])],
  messages: [{ id: "prompt", turnId: "run", role: "user", origin: "human", sequence: 1, text: "Prepare the release review.", createdAt: at(0) }, ...incoming, message("before", 4, "Checking the current changes."), ...(state === "live-tail" ? [] : [message("middle", 7, "The initial checks are complete."), message("after", 10, "Continuing with the release review.")])], activities,
  batchedDeliveries: accepted ? incoming.map(row => ({ turnId: row.turnId, deliveredWithTurnId: "run", ...(state === "steered" ? { steerActivityId: "steer" } : {}) })) : [], settings: { model: "fixture-model", approvalMode: "bypass-permissions", reasoningEffort: "low" } };
}

export async function verifyMessageHistory({ page, app, expect, evidence, join, baseline, setPhase }) {
 await page.evaluate(() => { window.location.hash = "/host/smoke-asb/session/smoke-session"; });
 await app.evaluate(({ BrowserWindow }) => BrowserWindow.getAllWindows()[0].setMinimumSize(320, 320));
 for (const [phase, state] of historyCases.entries()) {
  setPhase(phase);
  await page.reload();
  for (const [width, theme] of [[980, "light"], [390, "dark"]]) {
   await app.evaluate(({ BrowserWindow }, width) => BrowserWindow.getAllWindows()[0].setSize(width, 900), width);
   await page.evaluate(theme => document.documentElement.setAttribute("data-theme", theme), theme);
   const rows = page.getByTestId("message-row");
   await expect(rows).toHaveCount(state === "steered" ? 5 : 4);
   await expect(page.locator('[data-testid="message-row"] details[open]')).toHaveCount(0);
   if (!baseline) {
    const ordered = ["Checking the current changes.", "Please review the rollback instructions.", "Rollback review is underway.", ...(state === "live-tail" ? [] : ["The initial checks are complete."]), ...(state === "steered" ? ["Use the stable release branch.", "Check the release notes.", "Include the migration warning."] : []), ...(state === "live-tail" ? [] : ["Continuing with the release review."]), ...(["queued", "live-tail"].includes(state) ? ["Check the release notes.", "Include the migration warning."] : [])];
    const actual = await page.locator('body').innerText();
    let previous = -1;
    for (const text of ordered) { const position = actual.indexOf(text); if (position <= previous) throw new Error(`History order ${state}: ${text}`); previous = position; }
    for (const row of await rows.all()) {
     if (await row.evaluate(node => node.scrollWidth > node.clientWidth + 1)) throw new Error(`History overflow ${state}/${width}`);
    }
   }
   await page.screenshot({ path: join(evidence, `history-${state}-${width}-${theme}-${baseline ? "before" : "after"}.png`) });
  }
  const row = page.getByTestId("message-row").first();
  const summary = baseline ? row.locator(":scope > details > summary") : row.getByRole("button", { name: /^Details:/ });
  if (await summary.count()) {
   await summary.focus(); await page.keyboard.press("Enter");
   if (baseline) await expect(row.locator(":scope > details")).toHaveAttribute("open");
   else await expect(summary).toHaveAttribute("aria-expanded", "true");
   await summary.focus(); await page.keyboard.press("Space");
   if (baseline) await expect(row.locator(":scope > details")).not.toHaveAttribute("open");
   else await expect(summary).toHaveAttribute("aria-expanded", "false");
  } else {
   const diagnostics = row.getByText("Diagnostics", { exact: true });
   await diagnostics.focus(); await page.keyboard.press("Enter");
   await expect(row.locator("[data-message-diagnostics]")).toHaveAttribute("open");
   await diagnostics.focus(); await page.keyboard.press("Space");
   await expect(row.locator("[data-message-diagnostics]")).not.toHaveAttribute("open");
  }
  await page.reload();
  await expect(page.getByTestId("message-row")).toHaveCount(state === "steered" ? 5 : 4);
 }
}
