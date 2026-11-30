/** Disposable display facts, no real agents or model interaction. */
const layoutFocus = process.env.AO_THIN_SMOKE_MESSAGE_LAYOUT_ONLY === "1";
export const intentCases = layoutFocus ? ["task_prompt", "short_result", "long_result", "attachments", "metadata", "summary_link", "summary_only_link"] : ["decision", "answer", "checkpoint", "stuck", "needs_input", "done", "completed", "failed", "interrupted", "cancelled", "delivery_unknown", "join", "missing", "start_requested", "started", "followup", "resuming", "paused", "unknown", "truncated_report"];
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
 if (name === "task_prompt") {
  sourceKind = "queue_notice"; intent = "task_start_request";
  context = { workflow: { state: "start_requested", title: "Repair settings navigation" } };
  text = "Preserve keyboard focus after saving.\n\n## Acceptance criteria\n- Escape closes the dialog.\n- Tab reaches every control.\n- Keep the original keyboard shortcut.\n\nVerify the real desktop before publishing.\n\n## Implementation context\nThe saved task prompt includes the complete requirements, not just the task title.";
 }
 if (["short_result", "long_result", "metadata"].includes(name)) {
  sourceKind = "work_result"; intent = "response_result";
  text = name === "long_result" ? "The keyboard checks passed and the review report is ready. ".repeat(15) + "[Review report](ao://sessions/smoke-project/smoke-child/artifacts/report.md)" : name === "metadata" ? "Original detail: the screen reader check requires a separate account." : "Checks passed.";
  context = { requestedTurnOutcome: "completed", result: { text: name === "metadata" ? "Keyboard checks passed; a follow-up is required." : text } };
 }
 if (name === "attachments") {
  sourceKind = "worker_report"; intent = "report";
  text = "Keyboard navigation checks passed.\n\nThe remaining screen reader check needs a separate test account. Keep the original keyboard shortcut and verify the narrow settings layout before publishing.";
  context = { reportId: "fixture-report", reportState: "checkpoint", sender: identity, summary: "Keyboard checks passed." };
 }
 if (["summary_link", "summary_only_link"].includes(name)) {
  const summary = "Keyboard checks passed with additional context to review. ".repeat(10) + "[Review report](ao://sessions/smoke-project/smoke-child/artifacts/report.md)";
  context = { summary };
  text = (name === "summary_link" ? summary + "\n\n" : "") + "Additional original detail about the screen reader check.";
 }
 const metadata = { version: 1, id: "fixture-notice", sourceKind, intent, emitter: { kind: "daemon" }, subject: identity, requestId: "fixture-result", ...context };
 const presentation = { version: 1, direction: "incoming", metadata, source: { kind: "conversation_message", id: "fixture-notice" }, text: { kind: "conversation_message", id: "fixture-notice", field: "text" }, delivery: { state: "queued", queuedAt: at } };
 if (sourceKind === "worker_report") presentation.reports = [{ id: "fixture-report", text, outputs: [{ kind: "artifact", reference: "report.md", label: "Review report" }] }];
 if (name === "truncated_report") { delete presentation.reports; presentation.reportsTruncated = true; }
 return { conversationId: "intent-conversation", sessionId: "smoke-session", harness: "codex", mode: "chat", controller: "ready", latestSequence: 1, activeBranchId: "root", turns: [{ id: "fixture-turn", state: "queued", requestedAt: at }], messages: [{ id: "fixture-notice", turnId: "fixture-turn", role: "user", origin: "automation", sequence: 1, revision: 1, text, ...(name === "task_prompt" ? { content: [{ type: "resource", name: "acceptance.md", uri: "file:///fixture/acceptance.md" }] } : {}), presentation, senderSessionId: identity.sessionId, senderProjectId: identity.projectId, senderDisplayName: identity.displayName, createdAt: at }], activities: [], settings: { model: "fixture-model", approvalMode: "bypass-permissions", reasoningEffort: "low" } };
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
    await expect(row).toBeVisible(); await expect(row.locator("[data-message-diagnostics]")).not.toHaveAttribute("open");
    await expect(row.getByText("Queued", { exact: true })).toBeVisible();
    if (name === "truncated_report") { await expect(row.getByText("Structured report details are unavailable. Showing the original notice for context.", { exact: true })).toBeVisible(); await expect(row.locator("[data-message-body]")).toContainText("Which account should the final check use?"); }
    if (name === "join") await expect(row.getByText("Contributing request: failed", { exact: false })).toBeVisible();
    if (name === "completed") await expect(row.getByText("Response finished", { exact: true })).toBeVisible();
    if (name === "resuming") { await expect(row.getByText("Resume requested", { exact: true })).toBeVisible(); await expect(row.getByText("Resumed", { exact: true })).toHaveCount(0); }
    if (await row.evaluate(node => node.scrollWidth > node.clientWidth + 1)) throw new Error(`Overflow: ${name} ${width}`);
   } else await expect(page.getByRole("article").first()).toBeVisible();
   const row = page.getByTestId("message-row");
   const body = baseline ? undefined : await row.locator("[data-message-body]").elementHandle();
   const attachment = !baseline && ["task_prompt", "attachments"].includes(name) ? await row.locator("[data-message-attachments]").elementHandle() : undefined;
   await page.screenshot({ path: join(evidence, `intent-${name}-${width}-${theme}-${baseline ? "before" : "after"}.png`) });
   if (!baseline && ["summary_link", "summary_only_link"].includes(name)) {
    const preview = row.locator("[data-message-body]");
    const link = preview.getByRole("link", { name: "Review report" });
    const originalLink = await link.elementHandle();
    const clipped = () => link.evaluate(node => node.getBoundingClientRect().bottom > node.closest("[data-message-body]").getBoundingClientRect().bottom + 1);
    await expect(preview).toHaveClass(/line-clamp-2/);
    if (!(await clipped())) throw new Error(`Expected clipped preview link: ${name} ${width}`);
    await row.getByRole("link", { name: "Accessibility review", exact: true }).focus();
    await page.keyboard.press("Tab");
    await expect(link).toBeFocused();
    await expect(preview).not.toHaveClass(/line-clamp-2/);
    if (await clipped()) throw new Error(`Focused link remains clipped: ${name} ${width}`);
    if (!(await originalLink.evaluate(node => node.isConnected && document.activeElement === node))) throw new Error(`Focused link replaced: ${name}`);
    await expect(row.getByRole("button", { name: /^Details:/ })).toHaveAttribute("aria-expanded", "false");
    await page.screenshot({ path: join(evidence, `intent-${name}-${width}-${theme}-focused-after.png`) });
    await page.keyboard.press("Tab");
    await expect(row.getByRole("button", { name: /^Details:/ })).toBeFocused();
    await expect(preview).toHaveClass(/line-clamp-2/);
   }
   const control = baseline ? row.locator(":scope > details > summary") : row.getByRole("button", { name: /^Details:/ });
   if (!baseline && name === "short_result") await expect(control).toHaveCount(0);
   if (!baseline && ["task_prompt", "long_result", "attachments", "metadata"].includes(name)) await expect(control).toHaveCount(1);
   if (await control.count()) {
    await control.focus(); await page.keyboard.press("Enter");
    if (baseline) await expect(row.locator(":scope > details")).toHaveAttribute("open");
    else {
     await expect(control).toHaveAttribute("aria-expanded", "true");
     await expect(row.getByText("Diagnostics", { exact: true })).toBeVisible();
     await expect(row.locator("pre").first()).not.toBeVisible();
     if (name === "task_prompt") {
      await expect(row.getByTestId("message-content")).toContainText("Repair settings navigation");
      await expect(row.getByTestId("message-content")).toContainText("Escape closes the dialog.");
      await expect(row.getByText("acceptance.md", { exact: true })).toBeVisible();
     }
     if (name === "metadata") {
      await expect(row.getByTestId("message-content")).toContainText("Keyboard checks passed; a follow-up is required.");
      await expect(row.getByTestId("message-content")).toContainText("Original detail: the screen reader check requires a separate account.");
     }
     if (body && !(await body.evaluate(node => node.isConnected))) throw new Error(`Body replaced: ${name}`);
     if (attachment && !(await attachment.evaluate(node => node.isConnected && Boolean(node.parentElement.querySelector("[data-message-body]").compareDocumentPosition(node) & Node.DOCUMENT_POSITION_FOLLOWING)))) throw new Error(`Attachment order changed: ${name}`);
    }
    await page.screenshot({ path: join(evidence, `intent-${name}-${width}-${theme}-expanded-${baseline ? "before" : "after"}.png`) });
   } else if (!baseline) await expect(row.getByText("Diagnostics", { exact: true })).toBeVisible();
   if (!baseline) {
    const diagnostics = row.getByText("Diagnostics", { exact: true });
    await diagnostics.focus(); await page.keyboard.press("Enter");
    await expect(row.locator("pre").first()).toBeVisible();
    await diagnostics.focus(); await page.keyboard.press("Space");
    await expect(row.locator("pre").first()).not.toBeVisible();
   }
   if (await control.count()) {
    await control.focus(); await page.keyboard.press("Space");
    if (baseline) await expect(row.locator(":scope > details")).not.toHaveAttribute("open");
    else await expect(control).toHaveAttribute("aria-expanded", "false");
    if (!baseline && name === "long_result") {
     await row.locator("[data-message-body]").getByRole("link", { name: "Review report" }).focus();
     await expect(control).toHaveAttribute("aria-expanded", "true");
     await control.focus(); await page.keyboard.press("Space");
    }
   }
  }

 }
}
