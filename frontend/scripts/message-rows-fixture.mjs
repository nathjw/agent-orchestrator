/** Disposable daemon responses for the production thin renderer; never model input. */
export const messageRowCases = process.env.AO_THIN_SMOKE_MESSAGE_DETAILS_ONLY === "1" ? ["queued", "report-pending"] : process.env.AO_THIN_SMOKE_MESSAGE_REPORT_ERRORS_ONLY === "1" ? ["report-uncertain"] : process.env.AO_THIN_SMOKE_MESSAGE_REGRESSIONS_ONLY === "1"
	? ["question", "report-pending", "report-batch", "report-uncertain", "report"]
	: ["queued", "processed", "steer", "progress", "sent", "failed", "unconfirmed", "unknown", "decision", "report", "question", "report-pending", "report-batch", "report-uncertain"];
export function messageRowsConversation(phase) {
	const name = messageRowCases[phase];
	const report = name.startsWith("report");
	const outgoing = ["sent", "failed", "unconfirmed", "report", "report-pending", "report-uncertain"].includes(name);
	const activity = outgoing || ["steer", "progress"].includes(name);
	const state = ["steer", "question", "report-batch"].includes(name) ? "processed" : name === "progress" ? "recorded" : name === "decision" ? "queued" : name === "report" ? "sent" : ["report-pending", "report-uncertain"].includes(name) ? "unconfirmed" : name;
	const queuedAt = "2026-11-28T01:00:00Z", processedAt = "2026-11-28T01:02:00Z";
	const sender = { kind: "session", sessionId: "smoke-child", projectId: "smoke-project", displayName: "Accessibility review" };
	const metadata = { version: 1, id: "fixture-message", requestId: "fixture-request", sourceKind: name === "progress" ? "agent_progress" : report ? "worker_report" : "agent_message", intent: name === "decision" ? "decision_request" : name === "progress" ? "progress" : name === "steer" ? "guidance" : report ? "report" : "request", sender, emitter: sender, recipient: { kind: "session", sessionId: "smoke-session", projectId: "smoke-project", displayName: "Project orchestrator" } };
	if (report) Object.assign(metadata, { reportId: "fixture-report", reportState: "checkpoint" });
	if (["report-pending", "report-uncertain"].includes(name)) delete metadata.recipient;
	if (name === "unknown") { delete sender.displayName; sender.sessionId = "missing-agent-42"; }
	const text = name === "decision" ? "Should the settings dialog retain the previous keyboard shortcut? This decision blocks the final tests."
		: name === "progress" ? "The keyboard checks passed. I’m preparing the report."
		: report ? "Keyboard navigation checks passed; the PR still needs review."
		: name === "question" ? "The keyboard checks passed. The native review still needs a decision. Should I start it once the full suite settles, or leave it to the saved queue workflow?"
		: "Please check the settings dialog’s focus order before publishing.\nUse the attached checklist and include the narrow window layout.\n\n[Review checklist](ao://sessions/smoke-project/smoke-child/artifacts/checklist.md)";
	const kind = activity ? "conversation_activity" : "conversation_message";
	const presentation = { version: 1, direction: outgoing ? "outgoing" : "incoming", metadata, source: { kind, id: "fixture-message" }, text: { kind, id: "fixture-message", field: activity ? "detail.text" : "text" }, delivery: { state,
		...(!outgoing && ["queued", "processed"].includes(state) ? { queuedAt } : {}), ...(state === "processed" ? { processedAt } : {}), ...(state === "sent" ? { sentAt: processedAt } : {}), ...(state === "recorded" ? { recordedAt: processedAt } : {}) } };
	const row = { id: "fixture-message", turnId: "fixture-turn", sequence: 3, revision: 1, createdAt: queuedAt, presentation };
	if (report) presentation.reports = [{ id: "fixture-report", text, outputs: [{ kind: "artifact", reference: "checklist.md", label: "Checklist" }, { kind: "artifact", reference: "results.md", label: "Test results" }] }];
	if (name === "report-batch") presentation.metadata = { version: 1, sourceKind: "worker_report", intent: "report", emitter: { kind: "daemon" }, sources: [metadata] };
	const senderFields = { senderSessionId: sender.sessionId, senderProjectId: sender.projectId, senderDisplayName: sender.displayName };
	return { conversationId: "message-rows-conversation", sessionId: "smoke-session", harness: "codex", mode: "chat", controller: "ready", latestSequence: 5, activeBranchId: "root",
		turns: [{ id: "fixture-turn", state: state === "queued" ? "queued" : "completed", requestedAt: queuedAt, ...(state !== "queued" ? { completedAt: processedAt } : {}) }],
		messages: activity ? [{ id: "fixture-prompt", turnId: "fixture-turn", role: "user", origin: "human", text: "Review keyboard navigation", sequence: 1, createdAt: queuedAt }] : [{ ...row, role: "user", origin: "automation", text, ...senderFields }],
		activities: activity ? [
			...(outgoing ? [{ id: "fixture-tool", turnId: "fixture-turn", activityKind: "command", status: "completed", sequence: 2, revision: 0, createdAt: queuedAt, summary: "ao send", detail: { command: "ao send --session smoke-child --request-id fixture-request --message 'Check focus order' --notify none", output: "Work request fixture-request; inspect with: ao work get fixture-request\n" } }] : []),
			{ ...row, activityKind: outgoing ? "ao_action" : "system", status: "completed", summary: "Agent message", detail: { text, ...senderFields, ...(outgoing ? { version: 1, action: "message.outgoing", state: ["report-pending", "report-uncertain"].includes(name) ? "pending" : state, diagnostic: name === "report-uncertain" ? "prompt submission was not observed" : name === "failed" ? "The recipient is locked. This message was not accepted." : undefined } : { event: name === "steer" ? "steer" : "agent.progress" }) } },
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
				await expect(row.locator("[data-message-diagnostics]")).not.toHaveAttribute("open");
				await expect(row.locator("pre").first()).not.toBeVisible();
				if (name === "failed") await expect(row.getByText("The recipient is locked. This message was not accepted.", { exact: true })).toBeVisible();
				if (["failed", "unconfirmed"].includes(name)) await expect(row.getByText("Sent", { exact: true })).toHaveCount(0);
				if (name === "processed") await expect(row.locator("time")).toHaveCount(2);
				if (name === "sent") await expect(row.locator("time")).toHaveCount(1);
				if (name === "question") {
					await expect(row.locator("[data-message-body] p")).toHaveCount(1);
					await expect(row.locator("[data-message-body]")).not.toHaveClass(/text-status-needs-you|line-clamp/);
				}
				if (name === "report-pending") {
					await expect(row).toHaveAccessibleName("To Project orchestrator · Pending delivery");
					await expect(row.getByText("Pending delivery", { exact: true })).not.toHaveClass(/text-status-needs-you/);
				}
				if (name === "report-uncertain") {
					await expect(row).toHaveAccessibleName("To Project orchestrator · Delivery unconfirmed");
					await expect(row.getByText("Delivery unconfirmed", { exact: true })).toHaveClass(/text-status-needs-you/);
					await expect(row.getByText("prompt submission was not observed", { exact: true })).toBeVisible();
					await expect(row.locator("time")).toHaveCount(0);
				}
				if (name === "report-batch") {
					await expect(row).toHaveAccessibleName("From Accessibility review · Report batch: Processed");
					await expect(row.locator("time")).toHaveCount(2);
				}
				const overflow = await row.evaluate(node => node.scrollWidth > node.clientWidth + 1);
				if (overflow) throw new Error(`Message overflow: ${name}, ${width}, ${theme}`);
			}
			await page.screenshot({ path: join(evidence, `${name}-${width}-${theme}-${baseline ? "before" : "after"}.png`) });
		}
		const row = page.getByTestId("message-row"), summary = baseline ? row.locator(":scope > details > summary") : row.getByRole("button", { name: /^Details:/ });
		if (await summary.count()) {
			await summary.focus(); await page.keyboard.press("Enter");
			if (baseline) await expect(row.locator(":scope > details")).toHaveAttribute("open");
			else await expect(summary).toHaveAttribute("aria-expanded", "true");
		}
		if (!baseline) {
			await expect(row.locator("pre").first()).not.toBeVisible();
			await expect(row.locator("[data-message-body]")).toHaveCount(1);
			await expect(row.getByText("Diagnostics", { exact: true })).toBeVisible();
		}
		await page.screenshot({ path: join(evidence, `${name}-details-${baseline ? "before" : "after"}.png`) });
		if (!baseline) {
			const diagnostics = row.getByText("Diagnostics", { exact: true });
			await diagnostics.focus(); await page.keyboard.press("Enter");
			await expect(row.locator("pre").first()).toBeVisible();
			await page.screenshot({ path: join(evidence, `${name}-diagnostics-after.png`) });
			await diagnostics.focus(); await page.keyboard.press("Space");
			await expect(row.locator("pre").first()).not.toBeVisible();
			if (await summary.count()) await expect(summary).toHaveAttribute("aria-expanded", "true");
		}
		if (await summary.count()) {
			await summary.focus(); await page.keyboard.press("Space");
			if (baseline) await expect(row.locator(":scope > details")).not.toHaveAttribute("open");
			else await expect(summary).toHaveAttribute("aria-expanded", "false");
		}
	}
}
