import assert from "node:assert/strict";
import { coordinateTap, observeControl } from "./refresh.mjs";
import { reach, settle } from "./screen-space.mjs";

// A settled version of the settings fixture. Keep the list, roster, task
// workflow and Chat independent so tests can change one during preflight.
export function finishHost() {
	if (sessionStorage.finish) window.finish = JSON.parse(sessionStorage.finish);
	window.finishReply = ({ op, args, handle }, tasks, reply) => {
		const lab = window.finish;
		if (!lab) return false;
		const task = lab.task;
		const lead = { ...tasks[0], taskType: "implementation", taskLifecycle: task.lifecycle, hasActiveTaskAgent: false, status: "idle",
			interactionState: task.lifecycle === "open" ? "available" : "blocked",
			isTerminated: task.lifecycle === "archived", ...lab.lead };
		const sessionId = lead.id;
		const send = (body, status = 200) => { reply({ status, body }); return true; };
		switch (op) {
			case "getSession": return send({ session: lead });
			case "listSessions": {
				const active = task.lifecycle !== "archived";
				return send({ sessions: args.kind === "orchestrator" ? [] : args.active ?
					[...(active ? [lead] : []), tasks[1]] : active ? [] : [lead] });
			}
			case "listTaskAgents": return send({ agents: lab.child ? [{ ...lead, id: "field", kind: "task_agent",
				taskParentId: lead.id, ...lab.child }] : [] });
			case "getTaskWorkflow": return send({ task });
			case "getProjectWorkQueue":
				if (!lead.queueOwned) return false;
				return send({ queue: { projectId: "lab-0", revision: 1, running: true },
					lanes: [{ id: "survey", projectId: "lab-0", maxConcurrency: 1, name: "Survey", paused: false }],
					items: [{ id: "work", laneId: "survey", leadSessionId: sessionId, projectId: "lab-0",
						createdAt: lead.createdAt, revision: 1, state: "in_progress", phase: "running", ...lab.owner }] });

			case "getSessionConversation": {
				const body = window.teamReply(op, args, lead);
				body.messages = Array.from({ length: 12 }, (_, i) => ({
					...body.messages[0], id: "point-" + i, sequence: i + 1,
					text: "Waypoint " + (i + 1) + " · Checked the crossing and marked the nearest access track.",
				}));
				body.latestSequence = body.activities[0].sequence = 13;
				body.activities[0].status = lab.approval ? "pending" : "resolved";
				if (lab.approval) body.activities[0].activityKind = "approval";
				delete body.usage;
				body.controller = lead.activity?.state === "exited" ? "stopped" : "ready";
				body.turns[0].state = "completed";
				return send(body);
			}
			case "resumeAgent":
				lab.writes.push({ op, args, handle });
				if (lab.failStart) return send({}, 409);
				lab.lead.activity.state = lab.lead.status = "idle";
				task.revision++;
				return send({ ok: true, sessionId, session: { ...lead, ...lab.lead } });
			case "applyTaskCommand":
			case "killSession":
			case "archiveCompletedSession":
				lab.writes.push({ op, args, handle });
				if (lab.unsupported) return send({}, 405);
				if (lab.drop) return send({}, 504);
				if (["restore", "reopen"].includes(args.command)) {
					if (lab.refuse === args.command) return send({}, 409);
					task.lifecycle = args.command === "restore" ? lab.restore : "open";
					task.revision++;
					task.epoch++;
					const status = lab.running ? "idle" : "exited";
					lab.lead = { ...lab.lead, status, activity: { state: status } };
					if (lab.change) lab.child = { id: "new-agent" };
					if (lab.lost === args.command) return send({}, 504);
					if (lab.badEpoch) return send({ task: { ...task, epoch: task.epoch - 1 } });
					return send({ task });
				}
				task.lifecycle = op === "applyTaskCommand" ? "completed" : "archived";
				task.revision++;
				if (op === "applyTaskCommand") task.completionReason = "accepted";
				if (lab.malformed) return send({ ok: true, sessionId: "other" });
				return send(op === "applyTaskCommand" ? { task } : { ok: true, sessionId, cleanupPending: true });
			default: return false;
		}
	};
}

export async function checkFinish({ page, button, before, capture, metrics, back }) {
	const sessionId = "river-200", handle = "a".repeat(36);
	const dialog = page.getByRole("dialog");
	const field = page.getByRole("textbox", { name: /^Message / });
	const more = () => button("More").tap();
	const heading = name => page.getByRole("heading", { name, exact: true });
	const writes = () => page.evaluate(() => window.finish.writes);
	const choose = async name => { await more(); await button(name).tap(); };
	const resize = async (width, height) => {
		await page.setViewportSize({ width, height });
		await metrics(false);
		await settle(page);
	};
	async function record(label) {
		for (const size of [[351, 758], [692, 716]]) {
			await resize(...size);
			assert.ok(await dialog.evaluate(el => [...el.querySelectorAll("button")].every(b => b.offsetHeight >= 48) &&
				[...el.querySelectorAll(".sheet-body, .sheet-content")].every(b => b.scrollWidth <= b.clientWidth + 1)));
			await capture("finish-" + (before ? "before" : "after") + "-" + label + "-" + size[0]);
		}
		await resize(351, 758);
	}
	async function start(lifecycle = "open", options = {}, search = "") {
		await page.evaluate(() => sessionStorage.clear());
		await page.reload();
		await page.evaluate(({ lifecycle, taskId, options }) => {
			window.finish = { writes: [], ...options, task: { taskId, lifecycle, epoch: 1, revision: 4 } };
		}, { lifecycle, taskId: sessionId, options });
		await resize(351, 758);
		await button(/River Atlas/).tap();
		if (search) {
			await button("Search").tap();
			await page.getByLabel("Search tasks").fill(search);
		}
		if (lifecycle === "archived") {
			await button(/^Choose view/).tap();
			await button("Archived").tap();
		}
		await button(/Survey creek crossings/).tap();
		await page.getByText(/Waypoint 12/).waitFor();
	}
	const linked = { lead: { queueOwned: true }, owner: { state: "completed", outcome: "completed", phase: "completed" } };
	for (const lifecycle of ["completed", "archived"]) {
		const archived = lifecycle === "archived";
		await start(lifecycle, { ...linked, restore: "completed" });
		await more();
		await button(/View queue item/).waitFor();
		await record("linked-" + lifecycle);
		if (before) { await back(); continue; }
		assert.equal(await button("Resume agent").count(), 0);
		assert.equal(await field.count(), 0);
		await button("Resume task").tap();
		const confirm = button(archived ? "Restore and resume" : "Resume task");
		await confirm.tap({ trial: true });
		await record("resume-" + lifecycle);
		await back();
		assert.deepEqual(await writes(), []);
		await choose("Resume task");
		await confirm.tap({ trial: true });
		await page.evaluate(() => window.holdNext("resumeAgent"));
		await confirm.evaluate(b => { b.click(); b.click(); });
		await page.waitForFunction(() => window.held.has("resumeAgent"));
		assert.equal(await field.count(), 0);
		await page.evaluate(() => window.held.get("resumeAgent")());
		await field.waitFor();
		const calls = await writes();
		const commands = archived ? ["restore", "reopen"] : ["reopen"];
		assert.equal(new Set(calls.map(w => w.args.requestId)).size, commands.length + 1);
		assert.deepEqual(calls, [...commands.map((command, i) => ({ op: "applyTaskCommand", handle,
			args: { sessionId, command, expectedRevision: 4 + i, requestId: calls[i].args.requestId } })),
			{ op: "resumeAgent", handle, args: { sessionId, expectedOpenRevision: 4 + commands.length } }]);
		if (archived) {
			await back();
			await button(/Survey creek crossings/).waitFor({ state: "hidden" });
		}
	}
	if (!before) {
		const guarded = { ...linked, lead: { ...linked.lead, agentRevision: "a".repeat(64) }, failStart: true };
		await start("completed", guarded);
		await choose("Resume task");
		await button("Resume task").tap();
		await page.getByText(/Agent start wasn’t confirmed/).waitFor();
		await page.evaluate(() => { window.finish.failStart = false; });
		await choose("Resume agent");
		await button("Resume agent").tap();
		await field.waitFor();
		const attempts = await writes();
		assert.equal(attempts[0].args.command, "reopen");
		assert.deepEqual(attempts.slice(1), Array(2).fill({ op: "resumeAgent", handle,
			args: { sessionId, expectedOpenRevision: 5, expectedAgentRevision: guarded.lead.agentRevision } }));
		for (const options of [{ restore: "on_hold" }, { restore: "completed", lost: "restore" },
			{ restore: "completed", refuse: "reopen" }, { restore: "open", change: true }, { restore: "open", badEpoch: true },
			{ restore: "open", failStart: true }, { restore: "open", running: true }, { restore: "open" }]) {
			await start("archived", options);
			await choose("Resume task");
			await button("Restore and resume").tap();
			if (options.running || Object.keys(options).length === 1 && options.restore === "open") await field.waitFor();
			else {
				await page.getByText("Task restored").waitFor();
				assert.equal(await field.count(), 0);
				if (options.lost) {
					await page.getByText(/This task is completed/).waitFor();
					for (const size of [[351, 758], [692, 716]]) {
						await resize(...size);
						await capture("finish-restored-only-" + size[0]);
					}
					await resize(351, 758);
				}
				await more();
				await button(options.restore === "completed" ? "Resume task" : options.restore === "open" ?
					"Resume agent" : "Move to active").waitFor();
				await back();
			}
			assert.deepEqual((await writes()).map(w => w.args.command ?? w.op), options.refuse ? ["restore", "reopen"] :
				options.restore === "open" && !options.running && !options.change && !options.badEpoch ? ["restore", "resumeAgent"] : ["restore"]);
		}
		await start("completed");
		await button(/^Choose view/).tap();
		await button("Details").tap();
		await choose("Resume task");
		await button("Resume task").tap();
		await field.or(page.getByText(/Task revision, team/)).waitFor();
		assert.equal(await page.getByText(/Task revision, team/).count(), 0);
		await field.waitFor();
		await back();
		await page.getByText("Technical details").waitFor();
		await start("completed");
		await choose("Resume task");
		await page.evaluate(() => window.finish.task.revision++);
		await button("Resume task").tap();
		await page.getByText(/Task revision, team/).waitFor();
		assert.deepEqual(await writes(), []);
	}
	await start();
	await more();
	await button("Put on hold").waitFor();
	await record("task");
	if (before) {
		await back();
		await start("completed");
		await more();
		await record("completed");
		return;
	}
	assert.deepEqual(await dialog.locator(".menu-actions button, .menu-reply button").allTextContents(),
		["Put on hold", "Mark complete", "Archive task", "Expand reply"]);
	await button("Archive task").tap();
	await heading("Stop and archive task?").waitFor();
	await record("stop");
	await back();
	await choose("Mark complete");
	await heading("Mark task complete?").waitFor();
	await dialog.getByText(/stop the team/).waitFor();
	await record("finish");
	await button("Cancel").tap();
	await choose("Archive task");
	await button("Close Stop and archive task?").tap();
	await choose("Mark complete");
	await page.touchscreen.tap(120, 100);
	assert.deepEqual(await writes(), []);
	await choose("Mark complete");
	const confirm = button("Mark complete");
	await confirm.focus();
	await observeControl(confirm);
	await page.evaluate(() => { window.holdNext("getTaskWorkflow"); window.ordered("lab-0", "river-200"); });
	await page.waitForFunction(() => window.held.has("getTaskWorkflow"));
	await coordinateTap(page, () => page.evaluate(() => window.held.get("getTaskWorkflow")()));
	await page.locator(".header-success").filter({ hasText: "Task marked complete" }).waitFor();
	await page.getByText(/Waypoint 12/).waitFor();
	const [done] = await writes();
	assert.match(done.args.requestId, /^[\da-f-]{36}$/);
	assert.deepEqual(done, { op: "applyTaskCommand", handle, args: { sessionId, command: "complete", reason: "accepted",
		expectedRevision: 4, requestId: done.args.requestId } });
	await more();
	await button("Archive task").waitFor();
	assert.equal(await button("Mark complete").count(), 0);
	await page.locator(".header-success").filter({ hasText: "Task marked complete" }).waitFor({ state: "hidden", timeout: 5500 });
	assert.equal(await button(/Model & effort|Approval policy/).count(), 0);
	await record("completed");
	await button("Archive task").tap();
	await heading("Archive completed task?").waitFor();
	await record("archive");
	await button("Archive task").evaluate(b => { b.click(); b.click(); });
	await page.locator(".header-success").filter({ hasText: "Task archived" }).waitFor();
	assert.deepEqual(await writes(), [done, { op: "archiveCompletedSession", handle, args: { sessionId, projectId: "lab-0" } }]);
	await button(/Survey creek crossings/).waitFor({ state: "hidden" });
	await back();
	assert.equal(await page.getByText(/Waypoint 12/).count(), 0);
	await start();
	await field.fill("Keep this phone draft");
	await button("Attach files").tap();
	await button(/2 files/).waitFor();
	await choose("Archive task");
	await dialog.getByText(/Unsent replies stay/).waitFor();
	await resize(692, 716);
	await metrics(false, { vertical: true, start: 340, end: 352 });
	const box = await button("Stop and archive").boundingBox();
	assert.ok(box.x >= 352 || box.x + box.width <= 340);
	await capture("finish-hinge");
	await resize(320, 275);
	await page.evaluate(() => { window.aoWindow.scale = 1.5; window.dispatchEvent(new Event("ao-window")); });
	await button("Stop and archive").scrollIntoViewIfNeeded();
	await capture("finish-large-short");
	await back();
	await resize(351, 758);
	assert.equal(await field.inputValue(), "Keep this phone draft");
	await button(/2 files/).waitFor();
	await choose("Archive task");
	await button("Stop and archive").tap();
	await page.locator(".header-success").filter({ hasText: "Task archived" }).waitFor();
	assert.deepEqual(await writes(), [{ op: "killSession", handle, args: { sessionId } }]);
	await button(/^Choose view/).tap();
	await button("Archived").tap();
	await button(/Survey creek crossings/).tap();
	await button(/View phone copy/).tap();
	assert.equal(await page.getByLabel("Select to copy").inputValue(), "Keep this phone draft");
	await button(/Remove Crossings/).waitFor();
	await start("on_hold", {}, "creek");
	await more();
	await button("Move to active").waitFor();
	assert.equal(await button("Mark complete").count(), 0);
	await button("Archive task").tap();
	await page.evaluate(() => window.finish.malformed = true);
	await button("Stop and archive").tap();
	await page.locator(".header-success").filter({ hasText: "Task archived" }).waitFor();
	const search = page.getByLabel("Search tasks");
	await button(/Survey creek crossings/).waitFor({ state: "hidden" });
	await reach(search, button("Clear search"), button("Close search"));
	assert.equal(await search.inputValue(), "creek");
	assert.ok(await search.evaluate(el => document.activeElement === el));
	await capture("archive-search");
	assert.equal((await writes()).length, 1);
	await start("completed");
	await choose("Archive task");
	await heading("Archive completed task?").waitFor();
	await page.evaluate(() => Object.assign(window.finish.task, { lifecycle: "open", epoch: 2, revision: 5 }));
	await button("Archive task").tap();
	await page.getByText(/state changed|revision, team|reopened/i).first().waitFor();
	assert.deepEqual(await writes(), []);
	await start("completed");
	await choose("Archive task");
	await page.evaluate(() => window.finish.unsupported = true);
	await button("Archive task").tap();
	await page.getByText(/Update AO on the host/).first().waitFor();
	assert.deepEqual((await writes()).map(w => w.op), ["archiveCompletedSession"]);
	await start();
	await choose("Mark complete");
	await page.evaluate(() => window.finish.task.revision++);
	await confirm.tap();
	await page.getByText(/Task revision, team/).waitFor();
	assert.deepEqual(await writes(), []);
	await start();
	await choose("Mark complete");
	await page.evaluate(() => window.finish.drop = true);
	await confirm.tap();
	await button("Check status").waitFor();
	await page.evaluate(() => { window.finish.drop = false; });
	await choose("Mark complete");
	await confirm.tap();
	await page.locator(".header-success").filter({ hasText: "Task marked complete" }).waitFor();
	const attempts = await writes();
	assert.equal(attempts.length, 2);
	assert.deepEqual(attempts[0], attempts[1]);
	for (const leave of [false, true]) {
		await start();
		if (leave) await field.fill("Read this after reconnecting");
		await choose("Archive task");
		await page.evaluate(() => window.holdNext("killSession"));
		await button("Stop and archive").tap();
		await page.waitForFunction(() => window.held.has("killSession"));
		await page.evaluate(() => { sessionStorage.offline = "1"; window.disconnect(); });
		await button("Check status").waitFor();
		assert.equal(await page.locator(".header-success").filter({ hasText: "Task archived" }).count(), 0);
		if (leave) await back();
		await page.evaluate(() => {
			delete sessionStorage.offline;
			window.savedGeneration = "e".repeat(36);
			window.dispatchEvent(new Event("ao-network"));
		});
		if (leave) {
			await button(/^Choose view/).tap();
			await button("Archived").tap();
			await button(/Survey creek crossings/).tap();
			await page.getByText(/Waypoint 12/).waitFor();
			await button("Check status").waitFor({ state: "hidden" });
			await settle(page);
			await button(/View phone copy/).tap();
			assert.equal(await page.getByLabel("Select to copy").inputValue(), "Read this after reconnecting");
			assert.equal(await page.locator(".header-success").filter({ hasText: "Task archived" }).count(), 0);
		} else await page.locator(".header-success").filter({ hasText: "Task archived" }).waitFor();
		await page.evaluate(() => window.held.get("killSession")());
		assert.equal((await writes()).length, 1);
	}
	await start();
	await choose("Mark complete");
	await page.evaluate(() => window.holdNext("getTaskWorkflow"));
	await confirm.tap();
	await page.waitForFunction(() => window.held.has("getTaskWorkflow"));
	await back();
	await dialog.waitFor({ state: "hidden" });
	await page.evaluate(() => window.held.get("getTaskWorkflow")());
	await page.locator(".header-success").filter({ hasText: "Task marked complete" }).waitFor();
	assert.deepEqual((await writes()).map(w => w.op), ["applyTaskCommand"]);
	await start();
	await page.evaluate(() => { window.finish.lead = { queueOwned: true }; window.ordered("lab-0"); });
	await more();
	await button(/View queue item/).waitFor();
	assert.ok(await button(/^Mark complete/).isDisabled());
	assert.ok(await button(/^Archive task/).isDisabled());
	await back();
	await page.evaluate(() => {
		window.finish.owner = { state: "completed", outcome: "completed", phase: "completed", canCancelFollowup: true };
		Object.assign(window.finish.lead, { status: "working", activity: { state: "active" } });
		window.ordered("lab-0");
	});
	await more();
	await button(/View queue item/).waitFor();
	assert.ok(await button(/^Archive task.*Open the queue item/).isDisabled());
	await back();
	await page.evaluate(() => { window.finish.owner.canCancelFollowup = false; window.ordered("lab-0"); });
	await more();
	await button(/View queue item/).waitFor();
	await button("Archive task").tap();
	await button("Stop and archive").tap({ trial: true });
	await page.evaluate(() => window.finish.owner.canCancelFollowup = true);
	await button("Stop and archive").tap();
	await page.getByText(/Open the queue item/).first().waitFor();
	assert.deepEqual(await writes(), []);
	await page.evaluate(() => { window.finish.lead = {}; window.finish.child = { status: "working" }; window.ordered("lab-0"); });
	await more();
	await dialog.getByText(/Wait for the task agent/).waitFor();
	assert.ok(await button(/^Mark complete/).isDisabled());
	await back();
	await page.evaluate(() => {
		window.finish.child = undefined;
		window.finish.task.operation = { id: "one", command: "hold", phase: "recovery_required" };
		window.ordered("lab-0");
	});
	await more();
	await dialog.getByText(/Retry the interrupted/).first().waitFor();
	await back();
	assert.deepEqual(await writes(), []);
	await start();
	await choose("Mark complete");
	await page.evaluate(() => window.finish.approval = true);
	await confirm.tap();
	await page.getByText(/Resolve the pending question/).first().waitFor();
	assert.deepEqual(await writes(), []);
	await start();
	await button("Menu").tap();
	await button("Settings").tap();
	await page.getByLabel("Light").check();
	await page.getByRole("switch", { name: "Compact spacing" }).tap();
	await back();
	await field.waitFor();
	await page.evaluate(() => sessionStorage.finish = JSON.stringify(window.finish));
	await page.reload();
	await field.waitFor();
	assert.deepEqual(await page.evaluate(() => [document.documentElement.dataset.theme, document.documentElement.dataset.density]),
		["light", "normal"]);
	await resize(692, 716);
	await choose("Show list");
	await choose("Mark complete");
	await record("light");
	await back();
	await button(/^Choose view/).tap();
	await button("Details").tap();
	await choose("Archive task");
	await heading("Stop and archive task?").waitFor();
	await page.evaluate(() => window.holdNext("getTaskWorkflow"));
	await button("Stop and archive").tap();
	await page.waitForFunction(() => window.held.has("getTaskWorkflow"));
	await page.evaluate(() => window.replaceHost());
	await button(/River Atlas/).tap();
	await button(/Survey creek crossings/).tap();
	await field.waitFor();
	await page.evaluate(() => window.held.get("getTaskWorkflow")());
	await settle(page);
	assert.equal(await dialog.count(), 0);
	assert.deepEqual(await writes(), []);
	console.log("Task completion and both archive routes · guarded writes, cancellation, recovery, fold and Back");
}
