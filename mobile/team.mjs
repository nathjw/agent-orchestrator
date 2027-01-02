import { checkHeaderProgress, drawer, measure, selectTaskView, settle } from "./screen-space.mjs";
import { pull } from "./pull.mjs";
import { coordinateTap, observeControl, tapDuringRefresh } from "./refresh.mjs";
import assert from "node:assert/strict";

// All data stays inside the isolated browser fixture.
export function teamHost() {
	let lifecycle = "open", revision = 1, stopping = false, exited = false;
	const writes = [];
	window.teamWrites = writes;
	window.teamMessages = [];
	const selections = { field: { model: "river", reasoningEffort: "low" }, "river-200": { model: "atlas", reasoningEffort: "default" } };
	window.teamSelections = [];
	window.teamPolicies = [];
	window.finishStop = () => { lifecycle = "on_hold"; stopping = false; revision++; };
	let answered = false, permitted = false;
	window.teamReply = (op, args, row) => {
		const lead = { ...row, status: answered ? "idle" : "needs_input", taskLifecycle: lifecycle, needsResume: exited,
			interactionState: lifecycle === "on_hold" ? "blocked" : "available" };
		if (window.sampleTitle) lead.displayName = window.sampleTitle;
		if (window.locked) lead.taskAgentLocked = true;
		if (window.finished) Object.assign(lead, { taskLifecycle: "completed", status: "idle" });
		const agent = { ...lead, id: "field", displayName: "Survey assistant", taskParentId: lead.id, status: permitted ? "idle" : "needs_input" };
		const worker = { ...agent, id: "reader", displayName: "Survey assistant II", status: "idle", interactionState: "workflow" };
		if (window.finishedTurns) {
			for (const row of [lead, agent, worker]) Object.assign(row, {
				status: "idle", interactionState: "available", agentRevision: "c".repeat(64),
				kind: row === lead ? "worker" : "task_agent",
			});
			agent.displayName = "Check trail";
			worker.displayName = "Map crossings";
			const requests = [agent, worker].map((member, i) => ({
				callerSessionId: lead.id, targetSessionId: member.id, id: "work-" + i, phase: "finished",
				operation: "spawn", outcome: "completed", resultExcerpt: i ? "Mapped" : "Clear",
				turnId: "d742f269-77ff-487e-8db4-c2bdaf10010" + i,
			}));
			if (op === "listCoordinationWork") {
				if (window.followUp) requests.unshift({ id: "follow-up", callerSessionId: lead.id,
					targetSessionId: agent.id, operation: "send", phase: "running" });
				return { requests };
			}
			if (op === "listReports") return { reports: [] };
			const request = requests.find(r => r.targetSessionId === args.sessionId);
			if (op === "getSessionConversation" && request) return {
				sessionId: args.sessionId, conversationId: args.sessionId + "-chat", mode: "chat", controller: "ready",
				turns: [{ id: request.turnId, state: "completed", requestedAt: "2026-10-14T10:00:00Z" }],
				activities: [], latestSequence: 2, oldestSequence: 1, messages: [
					{ id: "prompt", kind: "message", turnId: request.turnId, sequence: 1, role: "user",
						text: "Check the northern trail.\nReport any obstructions." },
					{ id: "response", kind: "message", turnId: request.turnId, sequence: 2, role: "assistant", text: request.resultExcerpt },
				],
			};
		}
		agent.artifactFiles = ["north/Map.html", "south/Map.html", "survey.md"].map(path =>
			({ path, id: path, size: 1842, registered: true, sha256: "3".repeat(64) }));
		const turn = { id: "survey-1", state: window.finished ? "completed" : "running", requestedAt: "2026-10-14T10:00:00Z" };
		const question = { kind: "activity", activityKind: "user_input", sequence: 2, turnId: turn.id, revision: 1,
			id: "input", requestId: "q1", status: answered ? "resolved" : "pending", summary: "Which crossing should I mark?",
			detail: { inputMode: "form", schema: { type: "object", properties: {
				path: { title: "Crossing", type: "string", oneOf: [
					{ const: "bridge", title: "Footbridge" }, { const: "ford", title: "Lower ford" }] },
				note: { title: "Field notes", type: "string" } }, required: ["path"] } } };
		const permission = { ...question, id: "permit", activityKind: "approval", requestId: "2",
			summary: "Check trail markers", status: permitted ? "resolved" : "pending",
			detail: { method: "item/commandExecution/requestApproval", commandScopeComplete: true,
				rawCommand: "node verify.mjs markers.json", cwd: "/work/river  atlas",
				decisions: [{ id: "accept", kind: "allow_once" }, { id: "decline", kind: "reject_once" }] } };
		const task = { taskId: lead.id, epoch: 1, lifecycle, revision, operation: stopping ? { command: "hold", phase: "recovery_required" } : undefined };
		switch (op) {
			case "getSession": return { session: [lead, agent, worker].find(s => s.id === args.sessionId) };
			case "listTaskAgents": return { agents: [agent, worker] };
			case "listCoordinationWork": return { requests: [{ callerSessionId: lead.id, id: "request",
				targetSessionId: worker.id, phase: "finished", operation: "survey", outcome: "completed", turnId: turn.id }] };
			case "listReports": return { reports: [{ id: "r", state: "done", projectId: lead.projectId,
				sessionId: agent.id, note: "Checked the northern approach.", createdAt: turn.requestedAt },
				{ id: "refs", projectId: lead.projectId, sessionId: agent.id, createdAt: turn.requestedAt, outputs: [
					{ kind: "artifact", reference: "north/Map.html" },
					{ kind: "artifact", label: "Survey log", reference: "survey.md" },
					{ kind: "artifact", reference: "south/Map.html" },
					{ kind: "pr_created", label: "Crossings", reference: "https://example.invalid/pull/8" },
				] }] };
			case "listSessionConversationConfigOptions": return { options: [], approvalPolicy: {
				sessionId: args.sessionId, harness: lead.harness, conversationId: args.sessionId + "-chat", providerBusy: false,
				revision: "d".repeat(64), approvalMode: selections[args.sessionId]?.approvalMode || "auto", approvalModes: ["accept-edits", "auto"],
			} };
			case "setSessionConversationTurnSettings":
				window.teamPolicies.push(args);
				selections[args.sessionId].approvalMode = args.body.approvalMode;
				return selections[args.sessionId];
			case "getSessionConversationModelEffort":
			case "changeSessionConversationModelEffort": {
				const current = selections[args.sessionId];
				if (args.body) {
					window.teamSelections.push(args);
					Object.assign(current, args.body);
					if (args.body.model) current.reasoningEffort = "default";
				}
				return { ...current, conversationId: args.sessionId + "-chat", revision: "b".repeat(64), models: [],
					options: [{ id: "model", type: "select", choices: [{ value: "atlas", name: "Atlas" }, { value: "river", name: "River" }] },
						{ id: "reasoning_effort", type: "select", choices: [{ value: "default", name: "Automatic" },
							current.model === "river" ? { value: "low", name: "Quick" } : { value: "high", name: "Thorough" }] }] };
			}
			case "getSessionConversation": return { usage: { contextUsed: args.sessionId === lead.id ? 28000 : 6000, contextWindow: 128000 },
				settings: selections[args.sessionId], capabilities: ["config_options"], sessionId: args.sessionId, conversationId: args.sessionId + "-chat",
				mode: "chat", controller: window.finished ? "ready" : "busy", turns: [turn], latestSequence: 2, oldestSequence: 1,
				activities: window.finished ? [] : args.sessionId === lead.id ? [question] : args.sessionId === agent.id ? [permission] : [], messages: [{
					id: "survey", kind: "message", turnId: turn.id, sequence: 1, role: "assistant",
					text: args.sessionId === lead.id ? "Both routes are mapped." : "I found the old survey markers." +
						(args.sessionId === agent.id ? " [Field report](ao://sessions/lab-0/river-200/artifacts/Field%20report.md)" : "") }] };
			case "sendSessionConversationMessage":
				window.teamMessages.push(args);
				return { duplicate: false, state: "queued", turnId: "next" };
			case "resolveSessionConversationInput": writes.push(op); answered = true; return {};
			case "resolveSessionConversationApproval":
				if (args.sessionId !== agent.id || args.decisionId !== "accept" || args.expected.activityId !== "permit" ||
					args.expected.conversationId !== "field-chat") throw new Error("Wrong approval");
				writes.push("allow"); permitted = true; row.status = "idle"; return {};
			case "getTaskWorkflow": return { task };
			case "getTaskCostLimit": return { taskId: lead.id, revision: 1, reportedCostUsd: 4.52, maxCostUsd: 12, stopPending: !!window.overBudget, groupReached: !!window.overBudget, reached: false };
			case "listTaskGroupCosts": return { projectId: lead.projectId, groups: [{ groupId: "park",
				reportedCostUsd: 16.71, maxCostUsd: 40, taskCount: 4, reportingTaskCount: 3 }] };
			case "applyTaskCommand":
				if (args.expectedRevision !== revision) throw new Error("Wrong revision");
				writes.push(args.command);
				if (args.command === "hold") {
					stopping = true;
					return { task }; // Pre-command snapshot, followed by recovery_required.
				}
				lifecycle = "open"; exited = true; revision++;
				return { task: { ...task, lifecycle, revision } };
			case "resumeAgent":
				if (args.expectedOpenRevision !== revision) throw new Error("Wrong resume revision");
				writes.push(op); exited = false; return { ok: true, sessionId: lead.id };
		}
	};
}

async function taskViews({ page, button, before, capture, back, metrics }) {
	const row = button(/Survey creek/);
	const views = button(/^Choose view/);
	const chat = page.getByRole("region", { name: "Conversation" });
	const message = page.getByRole("textbox", { name: before ? "Message" : /^Message / });
	const sizes = [[351, 758], [692, 716]];
	async function record(name, sizesToCheck = sizes) {
		for (const [width, height] of sizesToCheck) {
			await page.setViewportSize({ width, height });
			await metrics(height === 457);
			if (name === "completed") await measure("Completed", chat, before);
			await capture("task-" + (before ? "before-" : "after-") + name + "-" + width + "-" + height);
		}
	}
	await row.tap();
	await chat.getByText("Both routes are mapped.").waitFor();
	await message.fill("Keep this lead draft");
	await record("conversation", [...sizes, [692, 457]]);
	await metrics(false);
	await page.setViewportSize({ width: 351, height: 758 });
	await views.tap();
	const chooser = page.getByRole("dialog", { name: "Views" });
	assert.equal(await chooser.getByText(/Survey creek crossings|Linux lab|Verified/).count(), 0);
	assert.equal(await button("Summary").count(), 0);
	assert.equal(await button("Chat").getAttribute("aria-pressed"), "true");
	await record("views");
	if (!before) await page.evaluate(() => {
		window.failReports = true;
		window.holdNext("listCoordinationWork");
		window.holdNext("listReports");
	});
	await button("Team").tap();
	if (!before) {
		await page.waitForFunction(() => window.held.has("listCoordinationWork") && window.held.has("listReports"));
		await checkHeaderProgress(page, /Loading (assigned turns|reports)/);
		assert.equal(await page.locator(".header-progress, .primary .chat-lattice").count(), 1);
		await capture("team-loading");
		await page.evaluate(() => window.held.get("listCoordinationWork")());
		await checkHeaderProgress(page, "Loading reports");
		await page.evaluate(() => window.held.get("listReports")());
		await page.locator(".header-progress").waitFor({ state: "hidden" });
	}
	await page.getByText(before ? /survey · finished · completed/ : "Response finished").waitFor();
	if (!before) {
		const error = page.getByText("Couldn’t load reports.");
		await error.waitFor();
		await button(/Review permission · Check trail markers/).waitFor();
		await button(/Answer question · Which crossing/).waitFor();
		const reads = () => page.evaluate(() => ["listReports", "listCoordinationWork", "getSessionConversation"]
			.map(op => window.calls.filter(call => call === op).length));
		const prior = await reads();
		await page.evaluate(() => { window.failReports = false; });
		await pull(page, "details");
		await page.getByText("Reports · 2").waitFor();
		assert.equal(await error.count(), 0);
		assert.deepEqual(await reads(), [prior[0] + 1, prior[1] + 1, prior[2] + 2]);
	}
	await record("team");
	await back();
	assert.equal(await message.inputValue(), "Keep this lead draft");
	if (!before) {
		assert.equal(await message.evaluate(el => el === document.activeElement), false);
		assert.equal(await page.locator(".chat-context").innerText(), "28k / 128k");
	}
	await page.evaluate(() => { window.locked = true; });
	await button(before ? /^Choose view/ : "More").tap();
	await button(before ? "Details" : "Task details").tap();
	await page.getByText("Agent locked", { exact: true }).waitFor();
	await button("More").click();
	await button("Copy task reference").waitFor();
	assert.equal(await button("Put on hold").count(), 0);
	await back();
	await record("details");
	if (!before) {
		const technical = button("Technical details");
		await technical.tap();
		const child = button(/^Survey assistant field/);
		await child.scrollIntoViewIfNeeded();
		await capture("task-reference-links");
		await child.tap();
		await chat.getByText(/I found the old survey markers/).waitFor();
		await views.tap();
		await button("Details").tap();
		await page.getByRole("heading", { name: "Task agent" }).waitFor();
		assert.equal(await technical.getAttribute("aria-expanded"), "false");
		assert.equal(await page.getByText("Task spend").count(), 0);
		await technical.tap();
		await page.getByText("field", { exact: true }).waitFor();
		await capture("task-locked-child");
		await technical.tap();
		await page.getByText("Agent locked", { exact: true }).waitFor();
		await back();
		await back();
		await child.waitFor();
		assert.ok(await child.evaluate(el => el === document.activeElement));
		await technical.tap();
	}
	await back();
	await chat.waitFor();
	await page.evaluate(() => {
		window.locked = false;
		window.sampleTitle = "Survey creek crossings and compare every reported access restriction on the northern trail before the autumn field trip";
	});
	await pull(page, "conversation");
	await page.getByRole("heading", { name: /autumn field trip/ }).waitFor();
	await page.setViewportSize({ width: 320, height: 680 });
	await views.tap();
	assert.equal(await chooser.getByText(/autumn field trip/).count(), 0);
	await record("long-title", [[320, 680]]);
	assert.equal(await chooser.evaluate(el => el.scrollWidth <= el.clientWidth), true);
	await back();
	if (!before) {
		await button("More").tap();
		await button(/Approval policy.*Approve for me/).tap();
		await page.getByRole("dialog").getByText(/Applied.*Approve for me/).waitFor();
		assert.equal(await page.getByRole("dialog").getByText(/autumn field trip/).count(), 0);
		await capture("policy-long-name");
		await back();
	}
	await message.fill("");
	await button(before ? /^Choose view/ : "More").tap();
	await button(before ? "Details" : "Task details").tap();
	await page.getByText("Technical details").click();
	await page.getByText("Interface").waitFor();
	await record("summary");
	if (!before) {
		await button("More").tap();
		await button("Copy task reference").tap();
		await page.getByLabel(/Reference · select/).waitFor();
		await back();
	}
	await back();
	if (!before) await back();
	assert.ok(await row.evaluate(el => el === document.activeElement));
	await page.evaluate(() => { window.sampleTitle = ""; window.finished = true; });
	await row.tap();
	await chat.getByText("Both routes are mapped.").waitFor();
	assert.equal(await message.count(), 0);
	await record("completed");
	assert.deepEqual(await page.evaluate(() => window.teamWrites), []);
	await back();
	await page.evaluate(() => { window.finished = false; });
}

async function finishedTurns({ page, button, back, before, capture, metrics }) {
	await page.evaluate(() => window.finishedTurns = true);
	await button(/Survey creek/).tap();
	await selectTaskView(button, "Team");
	const team = page.locator(".team-list");
	await team.getByText("Mapped").waitFor();
	const turn = button("View turn · Check trail");
	for (const [width, height] of [[351, 758], [692, 716]]) {
		await page.setViewportSize({ width, height });
		await metrics(false);
		await capture("assignments-" + (before ? "before-" : "") + width);
		if (before) continue;
		assert.equal(await team.getByText("Idle", { exact: true }).count(), 3);
		assert.equal(await team.getByText("Response finished").count(), 2);
		assert.doesNotMatch(await team.innerText(), /spawn|d742f269|completed/);
		assert.deepEqual(await team.locator(".member-copy strong").allInnerTexts(), ["Codex", "Check trail", "Map crossings"]);
		assert.ok(await team.locator("button").evaluateAll(list => list.every(b => b.offsetHeight >= 48 && b.offsetWidth >= 48)));
		await turn.tap();
		await page.getByText(/Check the northern trail/).waitFor();
		await page.getByText("Clear", { exact: true }).waitFor();
		await capture("turn-" + width);
		await back();
		await turn.waitFor();
		assert.ok(await turn.evaluate(el => el === document.activeElement));
	}
	if (!before) {
		await page.emulateMedia({ reducedMotion: "reduce" });
		// The original latest assignment moves into history while its chat is open.
		await page.setViewportSize({ width: 351, height: 325 });
		await metrics(false);
		await turn.evaluate(el => el.scrollIntoView({ block: "center" }));
		const top = await turn.evaluate(el => el.getBoundingClientRect().top);
		await turn.press("Enter");
		await page.getByText(/Check the northern trail/).waitFor();
		await page.evaluate(() => window.followUp = true);
		await back();
		await team.getByText("In progress").waitFor();
		assert.equal(await team.locator(".chat-lattice").count(), 0);
		assert.ok(await team.getByText("In progress").locator("svg").isVisible());
		assert.equal(await turn.count(), 0);
		const history = button("Earlier assignments · 1 · Check trail");
		const earlier = button("View turn · Check trail · Earlier assignment 1");
		assert.equal(await history.getAttribute("aria-expanded"), "true");
		await earlier.waitFor();
		assert.ok(await earlier.evaluate(el => el === document.activeElement));
		assert.ok(Math.abs(await earlier.evaluate(el => el.getBoundingClientRect().top) - top) <= 1);
		await history.press("Enter");
		assert.equal(await earlier.count(), 0);
		assert.equal(await page.evaluate(() => JSON.parse(sessionStorage.view).entries
			.some(([key]) => key.endsWith('"assignments"]'))), false);
		await history.press("Enter");
		await earlier.press("Enter");
		await page.getByText(/Check the northern trail/).waitFor();
		await back();
		await earlier.waitFor();
		assert.equal(await history.getAttribute("aria-expanded"), "true");
		assert.ok(await earlier.evaluate(el => el === document.activeElement));
		await history.press("Enter");
		assert.equal(await history.getAttribute("aria-expanded"), "false");
		// Picking another project unmounts Team but keeps its navigation history.
		await page.setViewportSize({ width: 351, height: 758 });
		for (const project of [/^Project 1\b/, /^River Atlas/]) {
			await drawer(button);
			await button(/Switch project or host/).tap();
			await button(project).tap();
		}
		await team.getByText("In progress").waitFor();
		assert.equal(await history.getAttribute("aria-expanded"), "false");
		assert.equal(await earlier.count(), 0);
		await page.emulateMedia({ reducedMotion: "no-preference" });
		await page.setViewportSize({ width: 292, height: 540 });
		await page.evaluate(() => {
			document.documentElement.dataset.theme = "light";
			window.aoWindow = { scale: 1.5, ime: false };
			window.dispatchEvent(new Event("ao-window"));
		});
		const menu = button("Actions for Map crossings");
		await menu.press("Enter");
		await page.getByRole("dialog").getByText("Open conversation").waitFor();
		await back();
		assert.ok(await menu.evaluate(el => el === document.activeElement));
		assert.ok(await team.evaluate(el => el.scrollWidth <= el.clientWidth));
		await page.setViewportSize({ width: 692, height: 716 });
		await metrics(false, { vertical: true, start: 300, end: 324 });
		assert.ok(await team.evaluate(el => el.getBoundingClientRect().left >= 324 && el.scrollWidth <= el.clientWidth));
		await metrics(false);
		await page.evaluate(() => document.documentElement.dataset.theme = "dark");
	}
	await back();
	await back();
	await page.evaluate(() => window.finishedTurns = false);
}

export async function checkTeam(context) {
	const { page, button, before, capture, back, cover, unfold } = context;
	await button(/River Atlas/).click();
	await finishedTurns(context);
	await taskViews(context);
	if (before) return;
	await cover();
	await button(/Survey creek/).click();
	const message = page.getByRole("textbox", { name: before ? "Message" : /^Message / });
	async function checkLead() {
		assert.equal(await message.evaluate(el => el === document.activeElement), false);
		assert.equal(await page.locator(".chat-context").innerText(), "28k / 128k");
	}
	await message.fill("Keep this lead draft");
	await button("Choose answer").click();
	await page.getByRole("radio", { name: "Footbridge" }).check();
	const note = page.getByRole("textbox", { name: "Field notes" });
	await note.fill("Check trail access");
	await note.evaluate(el => el.setSelectionRange(2, 7));
	await page.waitForFunction(() => window.savedAnswerRanges?.some(({ focus, selection }) =>
		focus === "note" && selection?.[0] === 2 && selection[1] === 7));
	assert.ok(!await page.evaluate(() => sessionStorage.view?.includes("Check trail access")));
	await page.getByText("Which crossing should I mark?").evaluate(el => el.scrollIntoView({ block: "start" }));
	await capture("question-compact");
	await unfold();
	await capture("question-expanded");
	await page.reload();
	await note.waitFor();
	assert.deepEqual(await note.evaluate(el => [document.activeElement === el, el.selectionStart, el.selectionEnd, el.value]),
		[false, 2, 7, "Check trail access"]);
	assert.ok(await page.getByLabel("Footbridge").isChecked());
	await page.evaluate(() => { window.aoWindow = { scale: 1.45, ime: true }; window.dispatchEvent(new Event("ao-window")); });
	await cover();
	await page.setViewportSize({ width: 365, height: 410 });
	await note.focus();
	assert.ok(await note.evaluate(el => el.getBoundingClientRect().width <= 365));
	assert.equal(await message.isVisible(), false);
	assert.equal(await page.locator(".reply textarea").inputValue(), "Keep this lead draft");
	await cover();
	await page.evaluate(() => { window.aoWindow = { scale: 1, ime: false }; window.dispatchEvent(new Event("ao-window")); });
	await note.press("Tab");
	assert.equal(await button("Review answer").evaluate(el => el === document.activeElement), true);
	await button("Review answer").press("Enter");
	await page.getByRole("dialog").getByText("Check trail access").waitFor();
	await capture("question-review");
	assert.deepEqual(await page.evaluate(() => window.teamWrites), []);
	await back();
	await button("Review answer").press("Enter");
	await button("Send answer").press("Enter");
	await page.getByText(/Question · Resolved/).waitFor();
	await selectTaskView(button, "Team");
	await page.getByText("Reports · 2").click();
	await page.getByText("Checked the northern approach.").waitFor();
	for (const text of ["Survey log", "survey.md", "Crossings", "https://example.invalid/pull/8"])
		await page.getByText(text, { exact: true }).waitFor();
	const outputs = page.locator(".team-member details[open] > div").last();
	const maps = outputs.getByRole("button", { name: /Map.html/ });
	assert.deepEqual(await maps.locator("small:visible").allInnerTexts(), ["north/", "south/"]);
	assert.deepEqual(await outputs.locator("strong, pre, button bdi").allInnerTexts(),
		["artifact", "Map.html", "Survey log", "survey.md", "artifact", "Map.html", "Crossings", "https://example.invalid/pull/8"]);
	await outputs.getByRole("button", { name: "field · survey.md" }).tap();
	await page.getByRole("heading", { name: "Creek crossings", exact: true }).waitFor();
	await button("File actions").tap();
	await button("Download").tap();
	assert.equal(await page.evaluate(() => window.downloadSource.sessionId), "field");
	await page.evaluate(() => window.downloadReply("CANCELLED"));
	await button("Close survey.md").tap();
	for (const [i, path] of ["north/Map.html", "south/Map.html"].entries()) {
		await maps.nth(i).tap();
		await page.waitForFunction(() => !!window.report);
		const args = await page.evaluate(() => window.report.args);
		assert.deepEqual([args.sessionId, args.path, args.artifactId, args.version], ["field", path, path, 3]);
		await page.evaluate(() => { window.finishReport(""); delete window.report; });
		await page.getByRole("dialog").waitFor({ state: "detached" });
	}
	await page.getByText("Survey log", { exact: true }).evaluate(el => el.closest(".team-member").scrollIntoView({ block: "start" }));
	await capture("team-compact");
	await unfold();
	await capture("team-expanded");
	await page.setViewportSize({ width: 351, height: 435 });
	const view = button("View turn · Survey assistant II");
	await view.scrollIntoViewIfNeeded();
	const top = await view.evaluate(el => el.getBoundingClientRect().top);
	await view.click();
	await page.getByText(/Workflow assignment · History only/).waitFor();
	await page.getByText("I found the old survey markers.").waitFor();
	assert.equal(await message.count(), 0);
	await back();
	await view.waitFor();
	assert.ok(await view.evaluate(el => el === document.activeElement));
	assert.ok(await page.locator(".team-member details").evaluate(d => d.open));
	assert.ok(Math.abs(await view.evaluate(el => el.getBoundingClientRect().top) - top) <= 1);
	await unfold();
	await back();
	assert.equal(await message.inputValue(), "Keep this lead draft");
	await checkLead();
	await selectTaskView(button, "Team");
	await button(/Review permission · Check trail markers/).click();
	assert.equal(await message.evaluate(el => el === document.activeElement), false);
	assert.equal(await page.locator(".chat-context").innerText(), "6k / 128k");
	await message.fill("Agent draft");
	await button("More").tap();
	await button(/Approval policy.*Approve for me/).tap();
	await page.getByRole("dialog").getByText(/Applied.*Approve for me/).waitFor();
	assert.equal(await page.getByRole("dialog").getByText(/Linux lab.*Child.*field/).count(), 0);
	await page.getByRole("radio", { name: /^Ask for approval/ }).tap();
	await capture("policy-child");
	await button("Apply").tap();
	await page.getByRole("dialog").waitFor({ state: "hidden" });
	assert.deepEqual(await page.evaluate(() => window.teamPolicies), [
		{ sessionId: "field", body: { approvalRevision: "d".repeat(64), approvalMode: "accept-edits" } },
	]);
	assert.deepEqual(await page.evaluate(() => window.teamMessages), []);
	await button("More").tap();
	await button(/Approval policy.*Ask for approval/).waitFor();
	await button(/Model & effort.*River.*Quick/).tap();
	const sheet = page.getByRole("dialog", { name: "Model & effort" });
	await sheet.getByText(/Child.*field/).waitFor();
	assert.equal(await sheet.getByText(/Linux lab/).count(), 0);
	await sheet.getByRole("combobox", { name: "Model" }).selectOption("atlas");
	assert.ok(await sheet.getByRole("combobox", { name: "Effort" }).isDisabled());
	await button("Apply").tap();
	await sheet.getByText(/Model applied/).waitFor();
	await sheet.getByRole("combobox", { name: "Effort" }).selectOption("high");
	await button("Apply").tap();
	await sheet.waitFor({ state: "hidden" });
	assert.equal(await message.inputValue(), "Agent draft");
	assert.deepEqual(await page.evaluate(() => window.teamSelections), [
		{ sessionId: "field", body: { revision: "b".repeat(64), model: "atlas" } },
		{ sessionId: "field", body: { revision: "b".repeat(64), reasoningEffort: "high" } },
	]);
	await cover();
	const directory = "/work/river  atlas";
	assert.equal(await page.locator(".request.pending code").innerText(), directory);
	await button("Allow once").click();
	assert.equal(await page.getByRole("dialog").locator("code").innerText(), directory);
	await page.getByRole("dialog").getByText("node verify.mjs markers.json").waitFor();
	for (const value of ["node verify.mjs markers.json", directory]) {
		assert.ok(await page.getByRole("dialog").getByText(value).evaluate(el => {
			const bounds = el.closest(".sheet-body").getBoundingClientRect(), text = el.getBoundingClientRect();
			return bounds.top <= text.top && bounds.bottom >= text.bottom && bounds.right >= text.right;
		}));
	}
	await capture("permission-compact");
	await back();
	assert.deepEqual(await page.evaluate(() => window.teamWrites), ["resolveSessionConversationInput"]);
	await button("Allow once").click();
	await page.getByRole("dialog").getByRole("button", { exact: true, name: "Allow once" }).click();
	await button("Permission · Resolved").waitFor();
	await unfold();
	await back();
	assert.equal(await message.inputValue(), "Keep this lead draft");
	await checkLead();
	await button("More").tap();
	await button(/Model & effort.*Atlas.*Automatic/).waitFor();
	await button(/Approval policy.*Approve for me/).waitFor();
	await back();
	await selectTaskView(button, "Team");
	await page.locator(".team-member").filter({ hasText: "Survey log" }).getByRole("button", { name: /Open conversation/ }).tap();
	assert.equal(await message.inputValue(), "Agent draft");
	assert.match(await button(/^Choose view/).getAttribute("aria-label"), /Chat · Child · field/);
	assert.match(await message.getAttribute("aria-label"), /Child · .*field/);
	await button("Field report").click();
	await page.locator(".companion").getByText(/Revision 3/).waitFor();
	await message.fill("Check the markers");
	await cover();
	await button("Back to evidence").waitFor();
	assert.match(await button(/^Choose view/).getAttribute("aria-label"), /Survey assistant · Chat · Child · field/);
	assert.equal(await button(/^Choose view/).getByRole("heading").innerText(), "Survey assistant");
	await capture("chat-child-folded");
	assert.deepEqual(await page.evaluate(() => window.teamMessages), []);
	await observeControl(button("Queue message"));
	await page.evaluate(() => window.holdNext("getSession"));
	await coordinateTap(page);
	await page.waitForFunction(() => window.held.has("getSession"));
	await page.evaluate(() => {
		window.ordered("lab-0", "river-200");
		window.ordered("lab-0", "field");
		window.held.get("getSession")();
	});
	await button("Show 1 queued message · Check the markers").waitFor();
	await page.getByRole("status").filter({ hasText: "Queued" }).waitFor();
	assert.equal(await button("Steer").count(), 0);
	assert.deepEqual(await page.evaluate(() => window.teamMessages.map(({ sessionId, text }) => [sessionId, text])),
		[["field", "Check the markers"]]);
	await back();
	await page.getByRole("dialog", { name: /Field report.md/ }).getByText(/Revision 3/).waitFor();
	await back();
	await unfold();
	await button(/^Choose view/).tap();
	await button(/^Return to lead/).tap();
	assert.equal(await message.inputValue(), "Keep this lead draft");
	await checkLead();
	await back();
	const original = button(/Survey creek/);
	assert.ok(await original.evaluate(el => el === document.activeElement));
	await original.tap();
	assert.equal(await message.inputValue(), "Keep this lead draft");
	await checkLead();
	await page.evaluate(() => { window.overBudget = true; });
	await button("More").click();
	await button("Task details").click();
	await page.getByText(/Group budget stop/).waitFor();
	await page.getByText(/3 of 4 tasks reporting/).waitFor();
	await page.getByText("$4.52 USD").waitFor();
	assert.equal(await page.getByRole("progressbar", { name: "Parks budget used" }).getAttribute("value"), "16.71");
	assert.equal(await button("Technical details").getAttribute("aria-expanded"), "true");
	await button("Technical details").click();
	await page.getByText(/Group budget stop/).waitFor();
	await capture("task-group-stop");
	await button("More").click();
	assert.equal(await button("Put on hold").count(), 0);
	assert.equal(await button("Resume agent").count(), 0);
	await back();
	await page.evaluate(() => { window.overBudget = false; });
	await pull(page, "details");
	await button("More").click();
	await button("Put on hold").click();
	await back();
	assert.deepEqual(await page.evaluate(() => window.teamWrites), ["resolveSessionConversationInput", "allow"]);
	await button("More").click();
	await button("Put on hold").click();
	await tapDuringRefresh(page, page.getByRole("dialog").getByRole("button", { exact: true, name: "Put on hold" }),
		["getTaskCostLimit"], "getTaskWorkflow");
	await page.getByText(/recovery required/).waitFor();
	assert.equal(await page.getByText("Task on hold", { exact: true }).count(), 0);
	await button("Check status").click();
	await settle(page);
	assert.ok(await button("Check status").isVisible());
	await button("More").click();
	assert.equal(await button("Move to active").count(), 0);
	await back();
	await capture("stopping-expanded");
	await page.evaluate(() => window.finishStop());
	await pull(page, "details");
	await page.getByText("Releasing a hold does not resume the agent.").waitFor();
	await button("Check status").click();
	await button("Check status").waitFor({ state: "hidden" });
	await button("More").click();
	assert.equal(await button("Resume agent").count(), 0);
	await button("Move to active").click();
	await page.getByRole("dialog").getByRole("button", { exact: true, name: "Move to active" }).click();
	await page.locator(".header-success").filter({ hasText: "Hold released" }).waitFor();
	await button("More").click();
	await button("Resume agent").waitFor();
	assert.deepEqual(await page.evaluate(() => window.teamWrites), ["resolveSessionConversationInput", "allow", "hold", "release_hold"]);
	await button("Resume agent").click();
	await page.getByRole("dialog").getByRole("button", { exact: true, name: "Resume agent" }).click();
	await button("More").click();
	await button("Put on hold").waitFor();
	await back();
	assert.deepEqual(await page.evaluate(() => window.teamWrites), ["resolveSessionConversationInput", "allow", "hold", "release_hold", "resumeAgent"]);
	await drawer(button);
	assert.equal(await button("Usage & limits").count(), 0);
	await back();
	assert.equal(await page.evaluate(() => window.calls.includes("getTaskUsage")), false);
}
