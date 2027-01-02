import assert from "node:assert/strict";
import { coordinateTap, observeControl } from "./refresh.mjs";
import { checkHeaderProgress, settle, selectTaskView } from "./screen-space.mjs";

export function settingsHost() {
	const hosts = {};
	window.writes = [];
	window.settingsReply = ({ op, args, handle }, row, reply) => {
		const lab = window.settings = hosts[handle] ??= {
			reviewers: [
				{ id: "primary", harness: "codex", agentConfig: { model: "atlas", effort: "high" }, disabled: false },
				{ id: "additional-1", harness: "claude-code", agentConfig: {}, disabled: false },
			],
			reviews: {}, policy: { taskId: row.id, enabled: false, owner: "task", revision: 0, state: "off", reason: "Daemon Auto Merge is off" },
		};
		const { reviews, policy } = lab;
		Object.assign(row, { taskType: "implementation", hasActiveTaskAgent: true,
			taskEligibility: { implementationReview: true, autoMerge: true }, ...lab.task });
		if (op.startsWith("set")) window.writes.push({ op, args, handle });
		if (op === "getSessionConversation" && args.sessionId === row.id) {
			const body = window.teamReply(op, args, row);
			body.messages = Array.from({ length: 12 }, (_, i) => ({
				...body.messages[0], id: "point-" + i, sequence: i + 1,
				text: "Waypoint " + (i + 1) + " · Checked the crossing and marked the nearest access track.",
			}));
			body.latestSequence = body.activities[0].sequence = 13;
			reply({ status: 200, body });
		} else if (op === "getProjectWorkQueue" && policy.owner === "queue") {
			reply({ status: 200, body: { queue: { projectId: row.projectId, revision: 10, running: false }, lanes: [],
				items: [{ id: "survey", title: "Survey crossings", projectId: row.projectId, leadSessionId: row.id,
					revision: 8, state: "completed", outcome: "cancelled", createdAt: row.createdAt }] } });
		} else if (op === "getTaskReviewerSettings" || op === "setTaskReviewerSettings") {
			if (op === "setTaskReviewerSettings") lab.reviewers = args.reviewers;
			reply({ status: 200, body: { reviewers: lab.reviewers, ...(op === "getTaskReviewerSettings" && { mode: lab.mode ?? "native" }) } });
		} else if (op === "getAgentReadiness") {
			reply({ status: 200, body: { agents: ["codex", "claude-code"].map(id => ({
				id, installation: { state: "installed" }, authentication: { state: "configured" },
			})) } });
		} else if (op === "getAgentModels") {
			reply({ status: 200, body: { agentId: args.agent, models: [
				{ id: "atlas", label: "Atlas", efforts: ["low", "high"] },
				{ id: "stream", label: "Stream", efforts: ["low", "medium"] },
			] } });
		} else if (op === "getTaskLaunch") {
			reply({ status: 200, body: { defaults: { projectId: args.projectId, worker: args.worker,
				memories: { status: "available", source: "host", key: "c".repeat(64) } } } });
		} else if (op === "getTaskAutoMerge") {
			lab.read = args.sessionId;
			reply(lab.unsupported ? { status: 501 } : { status: 200, body: policy });
		} else if (op === "setTaskAutoMerge") {
			if (lab.conflict) {
				lab.conflict = false;
				policy.revision++;
			}
			if (args.revision !== policy.revision || policy.owner === "queue")
				reply({ status: 409, body: { code: "AUTO_MERGE_CONFLICT" } });
			else {
				Object.assign(policy, { enabled: args.enabled, revision: policy.revision + 1,
					state: args.enabled ? "pending" : "off", reason: args.enabled ? "Waiting for tracked PRs" : "Daemon Auto Merge is off" });
				reply(lab.drop ? { status: 502 } : { status: 200, body: policy });
				lab.drop = false;
			}
		} else if (["getSession", "listTaskAgents", "setSessionAutoReview"].includes(op)) {
			if (op === "setSessionAutoReview") reviews[args.sessionId] = args.enabled;
			const body = window.teamReply(op === "listTaskAgents" ? op : "getSession", args, row);
			for (const member of body.agents ?? [body.session]) {
				if (member.taskParentId) member.kind = "task_agent";
				member.autoReviewEnabled = reviews[member.id] ?? false;
			}
			reply({ status: 200, body });
		} else return false;
		return true;
	};
}

export async function checkSettings({ page, button, before, capture, metrics, back }) {
	const review = page.getByRole("switch", { name: "Auto Review" });
	const merge = page.getByRole("switch", { name: "Auto Merge PRs" });
	const field = page.getByRole("textbox", { name: /^Message / });
	const open = async () => {
		await button("More").tap();
		await page.getByRole("dialog", { name: "More" }).getByRole("button", { name: "Task settings" }).tap();
	};
	const both = async (r, m) => {
		for (const [name, enabled] of [["Auto Review", r], ["Auto Merge PRs", m]])
			await page.getByRole("switch", { name, checked: enabled }).waitFor();
	};
	const select = tab => selectTaskView(button, tab);
	const record = async name => {
		for (const [width, height] of [[351, 758], [692, 716]]) {
			await page.setViewportSize({ width, height });
			await metrics(false);
			await settle(page);
			assert.equal(await page.locator("dialog[open] .sheet-body, .reading").evaluateAll(nodes =>
				nodes.every(node => node.scrollWidth <= node.clientWidth + 1)), true);
			await capture("settings-" + (before ? "before-" : "after-") + name + "-" + width);
		}
		await page.setViewportSize({ width: 351, height: 758 });
		await metrics(false);
	};
	const lead = "river-200";
	const task = button(/Survey creek crossings/);
	const hold = op => page.evaluate(op => window.holdNext(op), op);
	const held = op => page.waitForFunction(op => window.held.has(op), op);
	const release = op => page.evaluate(op => window.held.get(op)(), op);
	const writes = () => page.evaluate(() => window.writes);
	await page.setViewportSize({ width: 351, height: 758 });
	await button(/River Atlas/).tap();
	await task.tap();
	await field.fill("Keep this draft");
	await field.evaluate(el => el.setSelectionRange(2, 7));
	const anchor = () => page.getByRole("region", { name: "Conversation" }).evaluate(el => el.scrollTop);
	await page.getByRole("region", { name: "Conversation" }).evaluate(el => { el.scrollTop = 145; });
	await settle(page);
	const top = await anchor();
	assert.equal(top, 145);
	await button("More").tap();
	await record("menu");
	if (before) await back();
	else {
		await button("Task settings").tap();
		await both(false, false);
		await record("off");
		await page.setViewportSize({ width: 692, height: 716 });
		await metrics(false, { vertical: true, start: 340, end: 352 });
		for (const control of [merge, review]) {
			const box = await control.boundingBox();
			assert.ok(box.height >= 48 && (box.x >= 352 || box.x + box.width <= 340));
		}
		await page.setViewportSize({ width: 351, height: 758 });
		await metrics(false);
		await back();
		assert.deepEqual(await field.evaluate(el => [el.value, el.selectionStart, el.selectionEnd, el === document.activeElement]),
			["Keep this draft", 2, 7, true]);
		assert.equal(await anchor(), top);
	}
	await button(before ? /^Choose view/ : "More").tap();
	await button(before ? "Details" : "Task details").tap();
	await button("More").tap();
	await button("Put on hold").waitFor();
	await back();
	await record("details");
	assert.deepEqual(await writes(), []);
	if (before) return;
	await open();
	await both(false, false);
	await review.focus();
	await observeControl(review);
	await hold("getTaskAutoMerge");
	await page.evaluate(() => window.ordered("lab-0", "other"));
	await held("getTaskAutoMerge");
	await hold("setSessionAutoReview");
	await coordinateTap(page, () => release("getTaskAutoMerge"));
	await held("setSessionAutoReview");
	assert.ok(await review.isDisabled() && await merge.isEnabled());
	await review.evaluate(b => b.click());
	await release("setSessionAutoReview");
	await both(true, false);
	await merge.focus();
	await observeControl(merge);
	await hold("getTaskAutoMerge");
	await page.evaluate(() => window.ordered("lab-0", "other"));
	await held("getTaskAutoMerge");
	await coordinateTap(page, () => release("getTaskAutoMerge"));
	await both(true, true);
	await record("waiting");
	await review.tap();
	await both(false, true);
	// Desktop revokes the policy while a revocation tap is in flight.
	await merge.focus();
	await observeControl(merge);
	await hold("getTaskAutoMerge");
	await page.evaluate(() => {
		Object.assign(window.settings.policy, { enabled: false, revision: 2, state: "off", reason: "" });
		window.ordered("lab-0", "other");
	});
	await held("getTaskAutoMerge");
	await coordinateTap(page, async () => {
		await release("getTaskAutoMerge");
		await both(false, false);
	});
	assert.equal((await writes()).length, 3);
	await merge.tap();
	await both(false, true);
	await hold("getSession");
	await merge.tap();
	await held("getSession");
	await back();
	if (before) await page.getByText("Saving task settings…").waitFor();
	else await checkHeaderProgress(page, "Saving settings…");
	await release("getSession");
	await both(false, false);
	await back();
	await open();
	await both(false, false);
	await back();
	await back();
	await select("Team");
	await button(/Survey assistant ·/).tap();
	await open();
	await page.getByText(/Open the lead to change Auto Review/).waitFor();
	assert.equal(await review.count(), 0);
	await page.getByRole("switch", { name: "Auto Merge PRs", checked: false }).waitFor();
	assert.equal(await page.evaluate(() => window.settings.read), "field");
	await merge.tap();
	await page.getByRole("switch", { name: "Auto Merge PRs", checked: true }).waitFor();
	await record("agent");
	await back();
	await select(/^Return to lead/);
	await open();
	await both(false, true);
	await page.evaluate(() => {
		window.settings.reviews["river-200"] = true;
		Object.assign(window.settings.policy, { revision: 6, state: "merged", reason: "All tracked PRs merged" });
		window.settings.task = { taskCostLimitReached: true, prs: [{ number: 42, state: "merged", review: "approved" }] };
		window.ordered("lab-0");
	});
	await both(true, true);
	await page.locator(".task-settings .merged").waitFor();
	await page.getByRole("dialog").getByText("Cost limit reached", { exact: true }).waitFor();
	assert.ok(await review.isDisabled() && await merge.isEnabled());
	await record("merged");
	await merge.tap();
	await both(true, false);
	assert.ok(await merge.isDisabled());
	await page.evaluate(() => {
		window.settings.reviews["river-200"] = false;
		window.settings.task.taskCostLimitReached = false;
		window.settings.conflict = true;
		window.ordered("lab-0");
	});
	await both(false, false);
	await merge.tap();
	await page.getByText(/Settings or access changed/).waitFor();
	await both(false, false);
	await page.evaluate(() => { window.settings.drop = true; });
	await merge.tap();
	await page.getByText(/Save unconfirmed/).waitFor();
	await both(false, true);
	await back();
	await open();
	await both(false, true);
	await page.evaluate(() => {
		Object.assign(window.settings.policy, { enabled: true, revision: 10, owner: "queue", state: "blocked", reason: "Queue paused" });
		window.ordered("lab-0");
	});
	await page.getByText("Managed by work queue").waitFor();
	assert.equal(await page.locator("dialog").getByText(/View queue item/).count(), 0);
	assert.ok(await merge.isDisabled() && await review.isEnabled());
	await record("queue");
	await page.evaluate(() => { sessionStorage.offline = "1"; window.disconnect(); });
	await page.getByText("Waiting for verified task access.").waitFor();
	await page.evaluate(() => {
		delete sessionStorage.offline;
		window.savedGeneration = "e".repeat(36);
		window.dispatchEvent(new Event("ao-network"));
	});
	await both(false, true);
	await page.getByText("Managed by work queue").waitFor();
	const reviewWrite = (sessionId, enabled) => ({ op: "setSessionAutoReview", args: { sessionId, enabled } });
	const mergeWrite = (revision, enabled) => ({ op: "setTaskAutoMerge", args: { sessionId: lead, revision, enabled } });
	const expected = [reviewWrite(lead, true), mergeWrite(0, true), reviewWrite(lead, false), mergeWrite(2, true),
		mergeWrite(3, false), mergeWrite(4, true), mergeWrite(6, false), mergeWrite(7, true), mergeWrite(8, true)];
	assert.deepEqual(await writes(), expected.map(row => ({ ...row, handle: "a".repeat(36) })));
	await hold("setSessionAutoReview");
	await review.tap();
	await held("setSessionAutoReview");
	await page.evaluate(() => window.replaceHost());
	await page.waitForFunction(() => window.requests.some(r => r.op === "listProjects" && r.handle.startsWith("c")));
	await button(/River Atlas/).tap();
	await task.tap();
	await field.waitFor();
	await open();
	await both(false, false);
	await release("setSessionAutoReview");
	await settle(page);
	await both(false, false);
	assert.equal((await writes()).length, expected.length + 1);
	await button("Reviewers").tap();
	await page.getByLabel("Primary reviewer model", { exact: true }).selectOption("stream");
	await page.getByLabel("Primary reviewer effort", { exact: true }).selectOption("medium");
	await record("reviewers");
	await button(/^Supporting reviewer 1/).tap();
	await page.getByRole("switch", { name: "Require supporting reviewer 1" }).tap();
	await button("Apply").tap();
	await both(false, false);
	assert.deepEqual((await writes()).at(-1).args, { sessionId: lead, reviewers: [
		{ id: "primary", harness: "codex", agentConfig: { model: "stream", effort: "medium" }, disabled: false },
		{ id: "additional-1", harness: "claude-code", agentConfig: {}, disabled: true },
	] });
	await button("Reviewers").tap();
	await button(/^Supporting reviewer 1 · Skipped/).waitFor();
	await button("Cancel").tap();
	await page.evaluate(() => {
		window.settings.mode = "panel";
		window.settings.reviewers[1].disabled = false;
	});
	await button("Reviewers").tap();
	await page.getByText(/workflow pins/).waitFor();
	assert.equal(await button("Apply").count(), 0);
	await record("workflow-panel");
	await button("Done").tap();
	await page.evaluate(() => { window.settings.unsupported = true; window.ordered("lab-0"); });
	await page.getByText("Auto Merge unavailable").waitFor();
	assert.equal(await merge.count(), 0);
	assert.ok(await review.isEnabled());
	assert.deepEqual(await page.evaluate(() => window.calls.filter(op => !/^(get|list|events|setTaskAutoMerge|setSessionAutoReview|setTaskReviewerSettings)/.test(op))), []);
	console.log("Task settings · cover and inner · session review, root merge, conflict, lost response and host switch");
}
