/** Disposable daemon responses for the production thin renderer; never model input. */
export const messageRowCases = ["queued", "processed", "steer", "progress", "sent", "failed", "unconfirmed", "unknown", "decision", "report"];
export function messageRowsConversation(phase) {
	const name = messageRowCases[phase];
	const outgoing = ["sent", "failed", "unconfirmed", "report"].includes(name);
	const activity = outgoing || ["steer", "progress"].includes(name);
	const state = name === "steer" ? "processed" : name === "progress" ? "recorded" : name === "decision" ? "queued" : name === "report" ? "sent" : name;
	const queuedAt = "2026-11-28T01:00:00Z", processedAt = "2026-11-28T01:02:00Z";
	const sender = { kind: "session", sessionId: "smoke-child", projectId: "smoke-project", displayName: "Accessibility review" };
	const metadata = { version: 1, id: "fixture-message", requestId: "fixture-request", sourceKind: name === "progress" ? "agent_progress" : name === "report" ? "worker_report" : "agent_message", intent: name === "decision" ? "decision_request" : name === "progress" ? "progress" : name === "steer" ? "guidance" : name === "report" ? "report" : "request", sender, emitter: sender, recipient: sender };
	if (name === "unknown") { delete sender.displayName; sender.sessionId = "missing-agent-42"; }
	const text = name === "decision" ? "Should the settings dialog retain the previous keyboard shortcut? This decision blocks the final tests."
		: name === "progress" ? "The keyboard checks passed. I’m preparing the report."
		: name === "report" ? "Keyboard navigation checks passed; the PR still needs review."
		: "Please check the settings dialog’s focus order before publishing.\nUse the attached checklist and include the narrow window layout.\n\n[Review checklist](ao://sessions/smoke-project/smoke-child/artifacts/checklist.md)";
	const kind = activity ? "conversation_activity" : "conversation_message";
	const presentation = { version: 1, direction: outgoing ? "outgoing" : "incoming", metadata, source: { kind, id: "fixture-message" }, text: { kind, id: "fixture-message", field: activity ? "detail.text" : "text" }, delivery: { state,
		...(!outgoing && ["queued", "processed"].includes(state) ? { queuedAt } : {}), ...(state === "processed" ? { processedAt } : {}), ...(state === "sent" ? { sentAt: processedAt } : {}), ...(state === "recorded" ? { recordedAt: processedAt } : {}) } };
	const row = { id: "fixture-message", turnId: "fixture-turn", sequence: 3, revision: 1, createdAt: queuedAt, presentation };
	const senderFields = { senderSessionId: sender.sessionId, senderProjectId: sender.projectId, senderDisplayName: sender.displayName };
	return { conversationId: "message-rows-conversation", sessionId: "smoke-session", harness: "codex", mode: "chat", controller: "ready", latestSequence: 5, activeBranchId: "root",
		turns: [{ id: "fixture-turn", state: state === "queued" ? "queued" : "completed", requestedAt: queuedAt, ...(state !== "queued" ? { completedAt: processedAt } : {}) }],
		messages: activity ? [{ id: "fixture-prompt", turnId: "fixture-turn", role: "user", origin: "human", text: "Review keyboard navigation", sequence: 1, createdAt: queuedAt }] : [{ ...row, role: "user", origin: "automation", text, ...senderFields }],
		activities: activity ? [
			...(outgoing ? [{ id: "fixture-tool", turnId: "fixture-turn", activityKind: "command", status: "completed", sequence: 2, revision: 0, createdAt: queuedAt, summary: "ao send", detail: { command: "ao send --session smoke-child --request-id fixture-request --message 'Check focus order' --notify none", output: "Work request fixture-request; inspect with: ao work get fixture-request\n" } }] : []),
			{ ...row, activityKind: outgoing ? "ao_action" : "system", status: "completed", summary: "Agent message", detail: { text, ...senderFields, ...(outgoing ? { action: "message.outgoing", diagnostic: name === "failed" ? "The recipient is locked. This message was not accepted." : undefined } : { event: name === "steer" ? "steer" : "agent.progress" }) } },
			{ id: "fixture-unrelated", turnId: "fixture-turn", activityKind: "command", status: "completed", sequence: 4, revision: 0, createdAt: processedAt, summary: "Read checklist", detail: { command: "cat checklist.md", output: "Unrelated tool work is retained." } },
		] : [], settings: { model: "fixture-model", approvalMode: "bypass-permissions", reasoningEffort: "low" } };
}

export async function verifyMessageRows({ page, app, expect, evidence, join, baseline, setPhase }) {
	await page.evaluate(() => { window.location.hash = "/host/smoke-asb/session/smoke-session"; });
	await app.evaluate(({ BrowserWindow }) => BrowserWindow.getAllWindows()[0].setMinimumSize(320, 320));
	for (const [phase, name] of messageRowCases.entries()) {
		setPhase(phase);
		await page.reload();
		for (const [width, theme] of [[980,"light"], [980,"dark"], [390,"light"], [390,"dark"]]) {
			await app.evaluate(({ BrowserWindow }, width) => BrowserWindow.getAllWindows()[0].setSize(width, 850), width);
			await page.evaluate(theme => document.documentElement.setAttribute("data-theme", theme), theme);
			const row = page.getByTestId("message-row");
			if (!baseline) {
				await expect(row).toBeVisible();
				await expect(row.locator("details")).not.toHaveAttribute("open");
				await expect(row.locator("pre").first()).not.toBeVisible();
				if (name === "failed") await expect(row.getByText("The recipient is locked. This message was not accepted.", { exact: true })).toBeVisible();
				if (["failed", "unconfirmed"].includes(name)) await expect(row.getByText("Sent", { exact: true })).toHaveCount(0);
				if (name === "processed") await expect(row.locator("time")).toHaveCount(2);
				if (name === "sent") await expect(row.locator("time")).toHaveCount(1);
				const overflow = await row.evaluate(node => node.scrollWidth > node.clientWidth + 1);
				if (overflow) throw new Error(`Message overflow: ${name}, ${width}, ${theme}`);
			}
			await page.screenshot({ path: join(evidence, `${name}-${width}-${theme}-${baseline ? "before" : "after"}.png`) });
		}
		if (!baseline) {
			const row = page.getByTestId("message-row"), summary = row.locator("summary");
			await summary.focus(); await page.keyboard.press("Enter");
			await expect(row.locator("details")).toHaveAttribute("open");
			await expect(row.locator("pre").first()).toBeVisible();
			await page.screenshot({ path: join(evidence, `${name}-details-after.png`) });
			await summary.focus(); await page.keyboard.press("Space");
			await expect(row.locator("details")).not.toHaveAttribute("open");
		}
	}
}
