/** Disposable display facts, no real agents or model interaction. */
export const intentCases = ["decision", "answer", "checkpoint", "stuck", "needs_input", "done", "completed", "failed", "interrupted", "cancelled", "delivery_unknown", "join", "missing", "start_requested", "started", "followup", "resuming", "paused", "unknown", "truncated_report"];
export function messageIntentsConversation(phase) {
 const name = intentCases[phase], at = "2026-11-28T01:00:00Z";
 const identity = { kind: "session", sessionId: "smoke-child", projectId: "smoke-project", displayName: "Accessibility review" };
 let sourceKind = "agent_message", intent = "guidance", text = "Keep the previous shortcut and add a test for focus order.", context = {};
 if (name === "decision") { intent = "decision_request"; text = "Should the settings dialog keep the previous keyboard shortcut?\nThe choice blocks the final keyboard tests."; }
 if (name === "answer") intent = "answer";
 if (["checkpoint", "stuck", "needs_input", "done"].includes(name)) {
  sourceKind = "worker_report"; intent = "report"; text = name === "stuck" ? "The test account is unavailable. Restore access before the keyboard check can continue." : name === "needs_input" ? "Should we support the previous shortcut? This decision blocks the final tests." : "Keyboard checks passed. The pull request still needs independent review.";
  context = { reportId: "fixture-report", reportState: name, sender: identity };
 }
 if (["completed", "failed", "interrupted", "cancelled", "delivery_unknown", "join", "missing"].includes(name)) {
  sourceKind = "work_result"; intent = name === "join" ? "combined_result" : "response_result";
  const outcome = ["join", "missing"].includes(name) ? "completed" : name;
  const result = { text: name === "missing" ? "" : "Keyboard navigation works. The review report is ready.", diagnostic: name === "failed" ? "The test account is unavailable. Restore access to continue." : undefined,
   artifacts: [{ path: "report.md", href: "ao://sessions/smoke-project/smoke-child/artifacts/report.md" }],
   children: name === "join" ? [{ requestId: "keyboard-check", phase: "finished", outcome: "completed" }, { requestId: "screen-reader-check", phase: "finished", outcome: "failed" }] : undefined };
  context = { requestedTurnOutcome: outcome, result };
  text = `[AO completion] Request fixture-result\nAgent/session: smoke-child\nRequested turn outcome: ${outcome}. This records the requested turn ending, not completion of the wider task or PR.\nResponse excerpt:\n${result.text}\nRead exact final result: ao work result fixture-result\nArtifact: [report.md](ao://sessions/smoke-project/smoke-child/artifacts/report.md)\nNo acknowledgement or status check is needed. This callback queues behind active work. Normal send wakes the model even with --notify none; send only actionable new work.`;
 }
 if (["start_requested", "started", "followup"].includes(name)) {
  sourceKind = "queue_notice"; intent = name === "start_requested" ? "task_start_request" : name === "started" ? "progress" : "workflow_followup";
  context = { workflow: { state: name, title: "Keyboard accessibility review", reason: name === "followup" ? "Review feedback still needs addressing in the saved lead." : name === "started" ? "The daemon started the saved task. No action is needed." : "Start the saved task with its saved prompt and agent settings." } };
  text = `[AO project work queue]\n${context.workflow.reason}\nUse /pinned/ao work-queue inspect fixture-item; preserve the saved lead and retry policy.`;
 }
 if (["resuming", "paused"].includes(name)) {
  sourceKind = "pause_notice"; intent = "workflow_followup";
  context = { pause: { id: "fixture-pause", state: name, checkpoint: "Before publication", reason: "Wait for the independent review", continuation: name === "resuming" ? "Apply the agreed review changes." : undefined } };
  text = `[AO ${name === "resuming" ? "resume" : "paused"}: fixture-pause]\nCheckpoint: Before publication\nReason: Wait for the independent review\nLead: smoke-child\nContinue from this checkpoint. Apply the agreed review changes.`;
 }
 if (name === "unknown") { intent = "unknown"; text = "[Future notice v2] Please review the attached evidence before continuing."; }
 if (name === "truncated_report") {
  sourceKind = "worker_report"; intent = "report";
  text = "Reports since your previous turn:\n\n[needs_input] [Accessibility review](ao://sessions/smoke-project/smoke-child)\nThe test account is unavailable. Which account should the final check use?";
  context = { reportId: "fixture-report", reportState: "needs_input", sender: identity };
 }
 const metadata = { version: 1, id: "fixture-notice", sourceKind, intent, emitter: { kind: "daemon" }, subject: identity, requestId: "fixture-result", ...context };
 const presentation = { version: 1, direction: "incoming", metadata, source: { kind: "conversation_message", id: "fixture-notice" }, text: { kind: "conversation_message", id: "fixture-notice", field: "text" }, delivery: { state: "queued", queuedAt: at } };
 if (sourceKind === "worker_report") presentation.reports = [{ id: "fixture-report", text, outputs: [{ kind: "artifact", reference: "report.md", label: "Review report" }] }];
 if (name === "truncated_report") { delete presentation.reports; presentation.reportsTruncated = true; }
 return { conversationId: "intent-conversation", sessionId: "smoke-session", harness: "codex", mode: "chat", controller: "ready", latestSequence: 1, activeBranchId: "root", turns: [{ id: "fixture-turn", state: "queued", requestedAt: at }], messages: [{ id: "fixture-notice", turnId: "fixture-turn", role: "user", origin: "automation", sequence: 1, revision: 1, text, presentation, senderSessionId: identity.sessionId, senderProjectId: identity.projectId, senderDisplayName: identity.displayName, createdAt: at }], activities: [], settings: { model: "fixture-model", approvalMode: "bypass-permissions", reasoningEffort: "low" } };
}
export async function verifyMessageIntents({ page, app, expect, evidence, join, baseline, setPhase }) {
 await page.evaluate(() => { window.location.hash = "/host/smoke-asb/session/smoke-session"; });
 await app.evaluate(({ BrowserWindow }) => BrowserWindow.getAllWindows()[0].setMinimumSize(320, 320));
 for (const [phase, name] of intentCases.entries()) {
  if (process.env.AO_THIN_SMOKE_INTENT_CASE && name !== process.env.AO_THIN_SMOKE_INTENT_CASE) continue;
  setPhase(phase); await page.reload();
  for (const [width, theme] of [[980, "light"], [390, "dark"]]) {
   await app.evaluate(({ BrowserWindow }, width) => BrowserWindow.getAllWindows()[0].setSize(width, 850), width);
   await page.evaluate(theme => document.documentElement.setAttribute("data-theme", theme), theme);
   if (!baseline) {
    const row = page.getByTestId("message-row");
    await expect(row).toBeVisible(); await expect(row.locator(":scope > details")).not.toHaveAttribute("open");
    await expect(row.getByText("Queued", { exact: true })).toBeVisible();
    if (name === "truncated_report") { await expect(row.getByText("Structured report details are unavailable. Showing the original notice for context.", { exact: true })).toBeVisible(); await expect(row.locator("p.whitespace-pre-wrap")).toContainText("Which account should the final check use?"); }
    if (name === "join") await expect(row.getByText("Contributing request: failed", { exact: false })).toBeVisible();
    if (name === "completed") await expect(row.getByText("Response finished", { exact: true })).toBeVisible();
    if (name === "resuming") { await expect(row.getByText("Resume requested", { exact: true })).toBeVisible(); await expect(row.getByText("Resumed", { exact: true })).toHaveCount(0); }
    if (await row.evaluate(node => node.scrollWidth > node.clientWidth + 1)) throw new Error(`Overflow: ${name} ${width}`);
   } else await expect(page.getByRole("article").first()).toBeVisible();
   await page.screenshot({ path: join(evidence, `intent-${name}-${width}-${theme}-${baseline ? "before" : "after"}.png`) });
  }
  {
   const row = page.getByTestId("message-row"), summary = row.locator(":scope > details > summary");
   await summary.focus(); await page.keyboard.press("Enter"); await expect(row.locator(":scope > details")).toHaveAttribute("open");
   if (!baseline) {
    const expected = name === "completed" ? "Keyboard navigation works. The review report is ready."
     : name === "paused" ? "Before publication Wait for the independent review"
     : name === "started" ? "Keyboard accessibility review The daemon started the saved task. No action is needed." : undefined;
    if (expected) await expect(row.locator(":scope > details > div > div").first()).toHaveText(expected);
    await expect(row.locator("pre").first()).not.toBeVisible();
   }
   await page.screenshot({ path: join(evidence, `intent-${name}-details-${baseline ? "before" : "after"}.png`) });
   await summary.focus(); await page.keyboard.press("Space"); await expect(row.locator(":scope > details")).not.toHaveAttribute("open");
  }
 }
}
