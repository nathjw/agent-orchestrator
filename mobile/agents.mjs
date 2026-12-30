import assert from "node:assert/strict";

export function agentHost() {
	const lead = { id: "lead", projectId: "lab-0", taskLifecycle: "open", kind: "worker", mode: "chat",
		taskType: "implementation", harness: "codex", displayName: "Creek survey", interactionState: "available",
		statusReadiness: "ready", status: "idle", activity: { state: "idle" }, agentRevision: "a".repeat(64),
		createdAt: "2026-11-01T08:00:00Z", updatedAt: "2026-11-02T10:30:00Z", prs: [] };
	const chat = { ...lead, projectId: undefined, id: "chat", displayName: "Hi" };
	const orch = { ...lead, id: "orch", kind: "orchestrator", taskLifecycle: undefined };
	let current = orch, revision = 3;
	const member = { ...chat, id: "field", displayName: "Map reviewer", kind: "task_agent", taskParentId: chat.id };
	const reader = { ...member, projectId: lead.projectId, id: "reader", taskParentId: lead.id, displayName: "Reviewer" };
	const editor = { ...reader, id: "editor", displayName: "Map editor" };
	const rows = [lead, chat, orch, reader, editor, member];
	const reviewer = { id: "review", projectId: lead.projectId, activity: { state: "active" } };
	const lab = window.agents = { writes: [], member, lead, chat, orch, others: [lead, reader, editor, reviewer] };
	window.agentReply = ({ op, args, handle }, reply) => {
		const ok = body => { reply({ status: 200, body }); return true; };
		if (op === "listSessions") {
			const listed = args.kind === "orchestrator" ? current : args.project ? lead : chat;
			return ok({ sessions: [{ ...listed, interactionState: undefined }] });
		}
		const row = rows.find(r => r.id === args.sessionId);
		// SQLite rebinds one project conversation. A retired owner reads
		// its retained branch and cannot access the live composer.
		const conversationId = row?.kind === "orchestrator" ? "project-chat" : row?.id + "-chat";
		if (op === "getSession") return ok({ session: row });
		if (op === "listTaskAgents") return ok({ agents: rows.filter(r => r.taskParentId === row.id) });
		if (op === "listCoordinationWork") return ok({ requests: [] });
		if (op === "listReports") return ok({ reports: [] });
		if (op === "getTaskWorkflow") return ok({ task: { taskId: row.id, revision, epoch: 1, lifecycle: row.taskLifecycle } });
		if (op === "getTaskCostLimit") return ok({ taskId: row.id, revision: 1, reached: false, stopPending: false });
		if (op === "listSessionConversationConfigOptions") return ok({ options: [], approvalPolicy: {
			sessionId: row.id, harness: row.harness, conversationId, activeBranchId: row.id + "-branch", providerBusy: false,
			revision: "d".repeat(64), approvalMode: "auto", approvalModes: ["accept-edits", "auto"],
		} });
		if (op === "getSessionConversationModelEffort") return ok({ model: "gpt-6", reasoningEffort: "high",
			conversationId, activeBranchId: row.id + "-branch", revision: "b".repeat(64), models: [],
			options: [{ id: "model", type: "select", choices: [{ value: "gpt-6", name: "GPT-6" }] },
				{ id: "reasoning_effort", type: "select", choices: [{ value: "high", name: "High" }] }] });
		if (op === "getSessionConversation") return ok({ sessionId: row.id, mode: "chat", conversationId,
			activeBranchId: row.id + "-branch", capabilities: ["config_options"], controller: row.isTerminated || row.activity.state === "exited" ? "stopped" : "ready", turns: [], activities: [], latestSequence: 1,
			messages: [{ kind: "message", id: "m1", sequence: 1, role: "assistant", text: row === orch ? "Original instructions" :
				row === current ? "Fresh conversation" : "I’m here whenever you’re ready." }] });
		if (!["stopAgents", "resumeAgent", "resumeMember", "resumeOrchestrator", "spawnOrchestrator"].includes(op)) return false;
		lab.writes.push({ op, args, handle });
		if (op === "stopAgents") {
			if (args.scope !== "agent" && lab.stopFailure === "lost") {
				reply({ failure: "NETWORK" });
				return true;
			}
			if (args.scope === "task" && row === lead) return ok({ agents: [
				lab.reviewer ? { sessionId: lead.id, state: "failed", reviewerFailed: true, agentState: lab.reviewer } :
					{ sessionId: lead.id, state: "stopped" },
				{ sessionId: reader.id, state: "already_stopped" },
				{ sessionId: editor.id, state: "failed" }] });
			if (args.scope === "project") {
				const project = [current, ...lab.others].filter(r => r.projectId === args.projectId);
				for (const agent of project) agent.activity.state = "exited";
				return ok({ agents: project.map(r => ({ sessionId: r.id, state: "stopped" })) });
			}
			if (lab.stopFailure === "unsupported" || lab.stopFailure === "missing") {
				reply({ status: lab.stopFailure === "missing" ? 501 : 409, body: { code: "AGENT_STOP_UNSUPPORTED" } });
				return true;
			}
			if (lab.stopFailure === "refuse") {
				reply({ status: 409, body: { code: "TASK_CHANGED" } });
				return true;
			}
			revision++;
			row.activity = { state: "exited" };
			row.status = "exited";
			if (lab.replace) row.agentRevision = "c".repeat(64);
			if (lab.stopFailure === "lost") {
				reply({ failure: "NETWORK" });
				return true;
			}
			if (lab.stopFailure === "mismatch") return ok({ agents: [{ sessionId: lead.id, state: "stopped" }] });
			if (lab.stopFailure === "contradictory") return ok({ agents: [{ sessionId: row.id, state: "stopped", errorCode: "STOP_FAILED" }] });
			return ok({ agents: [{ sessionId: row.id, state: "stopped" }] });
		}
		if (lab.offline) {
			reply({ failure: "NETWORK" });
			return true;
		}
		if (lab.refuse) {
			reply({ status: 409, body: { code: "TASK_CHANGED" } });
			return true;
		}
		if (op === "spawnOrchestrator") {
			current = { ...orch, id: "next", agentRevision: "d".repeat(64) };
			rows.push(current);
			orch.isTerminated = true;
			return ok({ orchestrator: { projectId: current.projectId, id: current.id } });
		}
		row.activity = { state: "idle" };
		row.status = "idle";
		row.agentRevision = "b".repeat(64);
		return ok({ ok: true, sessionId: row.id, session: row });
	};
}

export async function checkAgents({ page, button, capture, back, before }) {
	const revision = "a".repeat(64);
	const writes = () => page.evaluate(() => window.agents.writes);
	const write = (op, args, expectedAgentRevision = revision) => ({ op, args: { ...args, expectedAgentRevision }, handle: "a".repeat(36) });
	const stop = (scope, sessionId) => write("stopAgents", { scope, sessionId });
	const resize = async (width = 351, height = 758, scale = 1, hinge = null) => {
		await page.setViewportSize({ width, height });
		await page.evaluate(async metrics => {
			window.aoWindow = metrics;
			window.dispatchEvent(new Event("ao-window"));
			await document.fonts.ready;
			await new Promise(done => requestAnimationFrame(() => requestAnimationFrame(done)));
		}, { ime: false, scale, hinge });
	};
	const dialog = page.getByRole("dialog");
	async function record(name) {
		for (const [width, height] of [[351, 758], [692, 716]]) {
			await resize(width, height);
			if (!before) assert.ok(await dialog.evaluate(d => d.scrollWidth <= d.clientWidth &&
				[...d.querySelectorAll("button")].every(b => b.offsetHeight >= 48 && b.offsetWidth >= 48)), name);
			await capture((before ? "before-" : "") + name + "-" + width);
		}
		await resize();
	}
	const open = async name => {
		await page.evaluate(() => sessionStorage.clear());
		await page.reload();
		await resize();
		await button(name === "chat" ? "General Chat" : /River Atlas/).click();
		if (name === "orch") {
			await button("Menu").click();
			await button("Project orchestrator").click();
		} else await button(name === "chat" ? /^Hi/ : /Creek survey/).click();
		await page.locator(".reply textarea").waitFor();
	};
	const more = async () => {
		await button("More").click();
		if (!before) await button(/^Restart agent/).waitFor();
	};
	const team = async () => {
		await button(/^Choose view/).click();
		await button("Team").click();
		await button(/Map reviewer.*Open conversation/).waitFor();
	};
	const confirm = () => dialog.locator(".actions button").last().click();
	await open("task");
	await more();
	await button("Put on hold").waitFor();
	await record("lead");
	if (!before) {
		await button(/Stop all agents.*This task/).click();
		await record("taskStop");
		await page.keyboard.press("Tab");
		assert.ok(await button("Cancel").evaluate(el => el === document.activeElement));
		await back();
		assert.deepEqual(await writes(), []);
		await more();
		await button(/Stop all agents/).click();
		await confirm();
		await page.getByText("Stop failed").waitFor();
		await record("failed");
		await button("View team").click();
		await button(/Map editor.*Open conversation/).waitFor();
		assert.deepEqual(await writes(), [stop("task", "lead")]);
	}
	await open("chat");
	await more();
	await button("Put on hold").waitFor();
	await record("single");
	if (!before) {
		await button("Restart agent").click();
		await record("restart");
		await page.evaluate(() => { Object.assign(document.documentElement.dataset, { theme: "light", density: "normal" }); });
		await resize(351, 600, 1.5);
		await capture("large-light");
		assert.ok(await dialog.evaluate(d => d.scrollWidth <= d.clientWidth));
		await button("Cancel").click();
		await page.evaluate(() => { Object.assign(document.documentElement.dataset, { theme: "dark", density: "compact" }); });
		await resize();
		await more();
		await button(/Stop all agents.*This chat/).click();
		await record("chatStop");
		await confirm();
		await button("View team").click();
		assert.deepEqual(await writes(), [stop("task", "chat")]);
	} else {
		await back();
		await team();
	}
	if (before) await record("member");
	else {
		await button("Actions for Map reviewer").click();
		await button("Restart agent").waitFor();
		await record("member");
		await button("Restart agent").click();
		await record("one");
		await dialog.locator(".actions button").last().evaluate(b => { b.click(); b.click(); });
		await page.locator(".header-success").filter({ hasText: /Agent restarted/ }).waitFor();
		assert.deepEqual(await writes(), [stop("task", "chat"), stop("agent", "field"), write("resumeMember", { sessionId: "field" })]);
		await button(/Map reviewer.*Open conversation/).click();
		await more();
		await button(/Stop all agents.*Hi/).click();
		await confirm();
		await button("View team").waitFor();
		assert.deepEqual((await writes()).at(-1), stop("task", "chat"));
	}
	await open("orch");
	await more();
	await record("project");
	if (before) return;
	const stopOnly = button("Stop orchestrator");
	assert.deepEqual(await dialog.locator(".menu-agents button").evaluateAll(rows => rows.map(r => r.dataset.lifecycle)),
		["restart", "stop", "all", "reset"]);
	await resize(300, 610, 1.5);
	await stopOnly.scrollIntoViewIfNeeded();
	assert.ok(await stopOnly.evaluate(b => b.scrollWidth <= b.clientWidth && b.offsetHeight >= 48));
	await resize();
	await stopOnly.click();
	await record("stop-orchestrator");
	const sheet = dialog.locator(".sheet-content");
	await resize(692, 716, 1, { vertical: true, start: 330, end: 360 });
	assert.ok((await sheet.boundingBox()).x >= 360);
	await page.evaluate(() => { document.documentElement.dataset.theme = "light"; });
	await resize(300, 610, 1.5);
	await capture("stop-orchestrator-narrow-light");
	assert.ok(await sheet.evaluate(el => el.scrollWidth <= el.clientWidth && [...el.querySelectorAll("button")].every(b =>
		b.offsetHeight >= 48 && b.offsetWidth >= 48 && b.scrollWidth <= b.clientWidth && b.getBoundingClientRect().bottom <= innerHeight)));
	await page.evaluate(() => { document.documentElement.dataset.theme = "dark"; });
	await resize();
	await page.keyboard.press("Tab");
	assert.ok(await button("Cancel").evaluate(el => el === document.activeElement));
	await button("Cancel").click();
	assert.ok(await dialog.evaluate(el => el.contains(document.activeElement)));
	await stopOnly.click();
	await back();
	await stopOnly.click();
	await page.mouse.click(10, 10);
	await stopOnly.waitFor();
	assert.deepEqual(await writes(), []);
	await button(/Stop all agents.*River Atlas/).click();
	await record("all");
	await button("Cancel").click();
	await more();
	await button("Reset orchestrator").click();
	await record("reset");
	await back();
	assert.deepEqual(await writes(), []);
	await page.locator(".reply textarea").fill("Draft for original only");
	await page.evaluate(() => { window.agents.refuse = true; });
	await more();
	await button("Reset orchestrator").click();
	await confirm();
	await page.getByText(/host refused/).waitFor();
	assert.equal(await page.locator(".reply textarea").inputValue(), "Draft for original only");
	await page.evaluate(() => { window.agents.refuse = false; });
	await more();
	await button("Reset orchestrator").click();
	await confirm();
	await page.getByText("Fresh conversation").waitFor();
	assert.equal(await page.locator(".reply textarea").inputValue(), "");
	await back();
	await page.getByText("Original instructions").waitFor();
	assert.equal(await page.locator(".reply textarea").count(), 0);
	await button(/Unsent draft.*View phone copy/).click();
	assert.equal(await dialog.locator("textarea[readonly]").inputValue(), "Draft for original only");
	await back();
	assert.deepEqual(await writes(), Array(2).fill(write("spawnOrchestrator", { projectId: "lab-0", clean: true })));
	await open("orch");
	await more();
	await button(/Stop all agents.*River Atlas/).click();
	await confirm();
	await button("Done").waitFor();
	assert.deepEqual(await writes(), [write("stopAgents", { scope: "project", projectId: "lab-0" })]);
	assert.ok(await page.evaluate(() => window.agents.others.every(r => r.activity.state === "exited")));
	await open("orch");
	await page.evaluate(() => {
		for (const row of window.agents.others) row.activity.state = "active";
		window.agents.orch.activity.state = "active";
		window.agents.orch.status = "working";
	});
	await page.locator(".reply textarea").fill("Keep this draft");
	await more();
	await stopOnly.click();
	await stopOnly.evaluate(b => { b.click(); b.click(); });
	await page.locator(".header-success").filter({ hasText: "Orchestrator stopped" }).waitFor();
	assert.equal(await dialog.count(), 0);
	assert.equal(await page.locator("header .context").getByText("River Atlas").count(), 1);
	await page.getByText("Original instructions").waitFor();
	await page.getByText("Agent stopped").waitFor();
	await page.getByText("Read-only", { exact: true }).waitFor();
	assert.equal(await page.locator(".reply textarea").count(), 0);
	for (const [width, height] of [[351, 758], [692, 716]]) {
		await resize(width, height);
		await capture("orchestrator-stopped-" + width);
	}
	await resize();
	assert.ok(await page.evaluate(() => window.agents.others.every(r => r.activity.state === "active")));
	await button("More").click();
	await button("Resume agent").waitFor();
	assert.equal(await stopOnly.count(), 0);
	assert.equal(await button("Restart agent").count(), 0);
	assert.deepEqual(await writes(), [stop("agent", "orch")]);
	await button("Resume agent").click();
	await confirm();
	await page.locator(".header-success").filter({ hasText: /Agent resumed/ }).waitFor();
	assert.equal(await page.locator(".reply textarea").inputValue(), "Keep this draft");
	assert.deepEqual(await writes(), [stop("agent", "orch"), write("resumeOrchestrator", { sessionId: "orch" })]);
	for (const failure of ["lost", "mismatch", "contradictory", "unsupported", "missing", "refuse"]) {
		await open("orch");
		await page.evaluate(value => { window.agents.stopFailure = value; }, failure);
		await more();
		await stopOnly.click();
		await confirm();
		if (failure === "refuse") {
			await page.getByText(/host refused/).waitFor();
			await page.locator(".reply textarea").waitFor();
			await more();
			assert.ok(await stopOnly.isEnabled());
		} else if (failure === "unsupported" || failure === "missing") {
			await page.getByText(/Action unavailable/).waitFor();
			await more();
			assert.equal(await stopOnly.count(), 0);
		} else {
			await button("More").click();
			await button("Resume agent").waitFor();
			assert.ok(await button("Resume agent").isDisabled());
			await back();
			await button("Check status").click();
			await page.getByText(/earlier request is unconfirmed/).waitFor();
			await button("More").click();
			await button("Resume agent").waitFor();
			assert.ok(await button("Resume agent").isEnabled());
		}
		assert.deepEqual(await writes(), [stop("agent", "orch")]);
	}
	await open("orch");
	await more();
	await button("Restart agent").click();
	await confirm();
	await page.locator(".header-success").filter({ hasText: /Agent restarted/ }).waitFor();
	assert.deepEqual(await writes(), [stop("agent", "orch"), write("resumeOrchestrator", { sessionId: "orch" })]);
	await open("chat");
	await team();
	await button("Actions for Map reviewer").click();
	await button("Stop agent").click();
	await confirm();
	await page.locator(".header-success").filter({ hasText: "Agent stopped" }).waitFor();
	assert.deepEqual(await writes(), [stop("agent", "field")]);
	for (const [scope, subject] of [["task", "Creek survey"], ["chat", "Hi"], ["orch", "River Atlas"]]) {
		await open(scope);
		await page.evaluate(() => { window.agents.stopFailure = "lost"; });
		await more();
		await button(/^Stop all agents/).click();
		await confirm();
		await button("Check status").waitFor();
		await page.reload();
		await button("Check status").waitFor();
		assert.equal(await page.locator(".request-notice bdi").innerText(), subject);
		assert.deepEqual(await writes(), []);
	}
	// Team keeps the child as the header target. Both menus must share
	// the same in-flight request and the same read-only status check.
	await open("chat");
	await team();
	await button(/Map reviewer.*Open conversation/).click();
	await team();
	await button("Actions for Map reviewer").click();
	await button("Stop agent").click();
	await page.evaluate(() => { window.agents.stopFailure = "lost"; window.holdNext("stopAgents"); });
	await confirm();
	await page.waitForFunction(() => window.held.has("stopAgents"));
	await page.getByText("Waiting for the host…").waitFor();
	const check = button("Check status");
	assert.equal(await check.count(), 0);
	await page.evaluate(() => window.held.get("stopAgents")());
	await check.waitFor();
	assert.equal(await check.count(), 1);
	await page.evaluate(() => { window.calls = []; window.holdNext("getSession"); });
	await check.click();
	await page.waitForFunction(() => window.held.has("getSession"));
	assert.ok(await check.isDisabled());
	await page.evaluate(() => window.held.get("getSession")());
	await page.getByText(/earlier request is unconfirmed/).waitFor();
	assert.deepEqual(await page.evaluate(() => window.calls), ["getSession"]);
	assert.deepEqual(await writes(), [stop("agent", "field")]);
	await open("chat");
	await page.evaluate(() => { window.agents.offline = true; });
	await more();
	await button("Restart agent").click();
	await confirm();
	await button("Check status").click();
	await button("Retry start").waitFor();
	assert.equal((await writes()).length, 2);
	await open("chat");
	await page.evaluate(() => { window.agents.refuse = true; });
	await more();
	await button("Restart agent").click();
	await confirm();
	await button("Retry start").waitFor();
	await page.evaluate(() => { window.agents.refuse = false; });
	await button("Retry start").click();
	await confirm();
	await page.locator(".header-success").filter({ hasText: /Agent resumed/ }).waitFor();
	const resume = write("resumeAgent", { sessionId: "chat", expectedOpenRevision: 4 });
	assert.deepEqual(await writes(), [stop("agent", "chat"), resume, resume]);
	for (const agentState of ["stopped", "failed"]) {
		await open("task");
		await page.evaluate(value => { window.agents.reviewer = value; }, agentState);
		await more();
		await button(/Stop all agents/).click();
		await confirm();
		await dialog.getByText("Codex · reviewer").waitFor();
		const rows = dialog.locator(".agent-results > div");
		assert.deepEqual(await rows.locator("bdi").allTextContents(), ["Codex", "Codex · reviewer", "Reviewer", "Map editor"]);
		assert.deepEqual(await rows.locator("small").allTextContents(),
			[agentState === "stopped" ? "Stopped" : "Stop failed", "Stop failed", "Already stopped", "Stop failed"]);
		assert.deepEqual(await writes(), [stop("task", "lead")]);
	}
	await open("task");
	await page.evaluate(() => { window.agents.replace = true; });
	await more();
	await button("Restart agent").click();
	await confirm();
	await page.getByText(/Start skipped/).waitFor();
	assert.deepEqual(await writes(), [stop("agent", "lead")]);
	await open("chat");
	await page.evaluate(() => { delete window.agents.chat.agentRevision; });
	await button("More").click();
	await button("Put on hold").waitFor();
	assert.equal(await button("Restart agent").count(), 0);
	assert.equal(await button(/Stop all agents/).count(), 0);
	assert.deepEqual(await writes(), []);
	await open("chat");
	await more();
	await button("Restart agent").click();
	await page.evaluate(() => window.holdNext("stopAgents"));
	await confirm();
	await page.waitForFunction(() => window.held.has("stopAgents"));
	await back();
	await page.evaluate(() => window.held.get("stopAgents")());
	await button(/^Hi/).waitFor();
	assert.deepEqual(await writes(), [stop("agent", "chat")]);
	await open("orch");
	await more();
	await button("Reset orchestrator").click();
	await page.evaluate(() => window.holdNext("spawnOrchestrator"));
	await confirm();
	await page.waitForFunction(() => window.held.has("spawnOrchestrator"));
	await back();
	await page.evaluate(() => window.held.get("spawnOrchestrator")());
	await button(/Creek survey/).waitFor();
	assert.equal(await page.getByText("Fresh conversation").count(), 0);
	assert.equal((await writes()).length, 1);
}
