import assert from "node:assert/strict";
import { readFile } from "node:fs/promises";
import { join } from "node:path";

// Capture from the Go workflow tests, including their actual pins, journal,
// branch assignments, decisions and continuation metadata.
export async function inspections() {
	const dir = process.env.AO_WORKFLOW_TEST_INSPECTIONS;
	return Object.fromEntries(await Promise.all(["draft-two", "draft-three", "receipt", "retargeted-draft", "no-findings"].map(async name =>
		[name, JSON.parse(await readFile(join(dir, name + ".json"), "utf8"))])));
}

export function runHost(inspections, id = "river-200") {
	const run = inspections["draft-two"];
	const lab = window.runLab = { run, writes: [], inspections, reads: 0 };
	const gate = () => lab.run.steps.find(s => s.control);
	lab.answer = (choice, notes) => {
		const step = gate();
		lab.run.revision++;
		Object.assign(step, { status: "settled", received: true, receipt: "accepted", control: undefined,
			decision: { actor: "daemon-control", choice, notes } });
	};
	window.runReply = (op, args, tasks, reply) => {
		const { run } = lab;
		const lead = { ...tasks.find(task => task.id === id), displayName: "Review offline storage limits", taskLifecycle: lab.held ? "on_hold" : "open",
			workflowRef: run.workflowRef, taskType: run.taskType, status: "idle" };
		const agents = [...new Set(run.steps.map(s => s.agentSession).filter(Boolean))].map(id =>
			({ ...lead, id, taskParentId: lead.id, workflowRef: undefined, displayName: "Field analyst" }));
		let body;
		switch (op) {
			case "getInbox":
				lab.indexReads = (lab.indexReads ?? 0) + 1;
				body = { hasMore: false, entries: gate() && !lab.held ? [{ project: lead.projectId, task: id, agent: id, created: lead.createdAt,
					agentCreated: lead.createdAt, title: lead.displayName, kind: "gate", ref: gate()?.key, evidence: gate()?.evidence, revision: gate()?.revision, run: run.run }] : [] };
				break;
			case "listSessions":
				if (lab.checking) lead.statusReadiness = "checking";
				if (lab.delayList && args.kind === "worker") {
					lab.finishList = () => reply({ status: 200, body: { sessions: [lead] } });
					return true;
				}
				body = { sessions: [lead] };
				break;
			case "getSession":
				if (lab.failDetail) { lab.failDetail = false; reply({ status: 500, body: {} }); return true; }
				body = { session: lead };
				break;
			case "listTaskAgents": body = { agents }; break;
			case "getTaskWorkflow": body = { task: { lifecycle: lead.taskLifecycle, taskId: id, revision: 2,
				workflowRun: run.run, workflowRef: run.workflowRef, epoch: run.epoch } }; break;
			case "getTaskCostLimit": body = { taskId: id, reached: false, stopPending: false }; break;
			case "getWorkflowRun":
				lab.reads++;
				body = args.draftFor === run.run ? { ...run, draftQuestion: lab.question } : run;
				break;
			case "getSessionConversation": {
				const turn = run.steps.find(s => s.agentSession === args.sessionId)?.agentTurn || "lead";
				body = { sessionId: args.sessionId, controller: "ready", mode: "chat", conversationId: "one",
					activities: [], turns: [{ id: turn, state: "completed" }], messages: [{ kind: "message", role: "assistant",
						id: "report", revision: 1, turnId: turn, sequence: 1, text: "Check how storage limits affect saved maps." }] };
				break;
			}
			case "decideWorkflowGate": {
				lab.writes.push(args);
				const step = gate();
				if (lab.held || !step || args.revision !== step.revision || args.run !== run.run || args.key !== step.key ||
					args.evidence !== step.evidence) { reply({ status: 409, body: {} }); return true; }
				if (lab.drop) { lab.drop = false; reply({ status: 504, body: {} }); return true; }
				if (args.operation === "recheck") Object.assign(step, { status: "checking", control: undefined });
				else lab.answer(args.choice, args.notes);
				if (lab.lost) { reply({ status: 504, body: {} }); return true; }
				body = run;
				break;
			}
			default: return false;
		}
		reply({ status: 200, body });
		return true;
	};
}

export async function checkRun({ page, button, before, capture, back, cover, unfold, metrics }) {
	const writes = () => page.evaluate(() => window.runLab.writes);
	const notes = page.getByLabel(/Decision notes/);
	const draft = "Add a test for pinned maps.";
	const choose = name => button(new RegExp("^" + name + " ")).first();
	const compare = page.getByRole("group", { name: "Compare pinned drafts" });
	const details = page.getByRole("region", { name: "Workflow run" });
	const start = async (name, suffix = "") => {
		await page.reload();
		await page.evaluate(([name, suffix]) => {
			const run = window.runLab.inspections[name];
			window.runLab.run = { ...run, run: run.run + suffix };
		}, [name, suffix]);
		await button("Refresh run").click();
	};
	if (!before) await page.evaluate(() => window.runLab.checking = true);
	await button(/River Atlas/).press("Enter");
	if (!before) {
		await button(/^Choose view/).click();
		await button("Needs you").click();
		await page.waitForFunction(() => window.runLab.indexReads > 0);
		await page.getByText("No matching tasks.").waitFor();
		// Let attention finish against the checking row before the same refresh returns the ready row.
		await page.evaluate(() => { Object.assign(window.runLab, { checking: false, delayList: true, indexReads: 0 }); });
		await button("More").click();
		await button("Refresh tasks").click();
		await page.waitForFunction(() => window.runLab.indexReads > 0 && !!window.runLab.finishList);
		assert.equal(await page.evaluate(() => window.runLab.reads), 0);
		await page.evaluate(() => { window.runLab.delayList = false; window.runLab.finishList(); });
	}
	await button(before ? /Review offline storage/ : /Review in Run/).press("Enter");
	if (before) {
		await button("Run").press("Enter");
		await page.getByText("Review decisions on Desktop.").waitFor();
		await capture("before-run-cover");
		await unfold();
		await capture("before-run-expanded");
		return;
	}
	assert.match(await button(/^Choose view/).getAttribute("aria-label"), / · Run · /);
	await compare.getByText("Previous").press("Enter");
	await page.getByText("first version", { exact: true }).first().waitFor();
	await compare.getByText("Changes").click();
	await page.getByText(/Previous decision · revise/).waitFor();
	await page.getByText(/Passes this file to the lead/).waitFor();
	await capture("run-cover");
	await choose("revise").click();
	assert.ok(await button("Review · revise").isDisabled());
	await notes.fill(draft);
	await page.evaluate(() => { window.runLab.failDetail = true; window.change(); });
	const detailError = page.getByText(/Couldn’t load task details/);
	await detailError.waitFor();
	assert.ok(await button("Review · revise").isDisabled());
	await button("Refresh run").click();
	await detailError.waitFor({ state: "hidden" });
	await button("Review · revise").click({ trial: true });
	assert.equal(await notes.inputValue(), draft);
	assert.deepEqual(await writes(), []);
	await notes.focus();
	await notes.press("Home");
	for (let i = 0; i < 4; i++) await notes.press("ArrowRight");
	for (let i = 0; i < 6; i++) await notes.press("Shift+ArrowRight");
	await unfold();
	assert.deepEqual(await notes.evaluate(el => [el.selectionStart, el.selectionEnd, el === document.activeElement]), [4, 10, true]);
	await button("Beside notes").click();
	await page.getByRole("region", { name: "Pinned evidence" }).waitFor();
	await notes.evaluate(el => el.scrollIntoView({ block: "end" }));
	await capture("run-expanded");
	await button("Beside chat").click();
	await page.getByText("Check how storage limits affect saved maps.").waitFor();
	await capture("run-chat");
	// An active reply alongside a decision stays in front across a fold.
	const reply = page.getByRole("textbox", { name: /^Message / });
	for (const offline of [false, true]) {
		await reply.fill("Preserve this reply");
		await reply.press("End");
		await reply.press("Shift+ArrowLeft");
		if (offline) {
			await page.evaluate(() => {
				window.runLab.offline = true;
				window.disconnect();
			});
			await page.getByText(/Last known data/).waitFor();
		}
		await cover();
		await page.waitForFunction(() => !document.querySelector(".dual"));
		await reply.waitFor();
		await page.getByText("Check how storage limits affect saved maps.").waitFor();
		assert.deepEqual(await reply.evaluate(el => [el === document.activeElement, el.value, el.selectionStart, el.selectionEnd]),
			[true, "Preserve this reply", 18, 19]);
		await capture(offline ? "offline-folded-reply" : "folded-reply");
		if (offline) {
			assert.ok(await button("Send message").isDisabled());
			await reply.press("Control+Enter");
			assert.equal(await page.evaluate(() => window.calls.includes("sendSessionConversationMessage")), false);
		}
		if (offline) await back();
		else {
			await button(/^Choose view/).click();
			assert.equal(await button("Chat").getAttribute("aria-pressed"), "true");
			assert.equal(await page.getByRole("group", { name: "Run view" }).count(), 0);
			await button("Run").click();
		}
		assert.equal(await notes.inputValue(), draft);
		assert.equal(await compare.getByText("Changes").getAttribute("aria-pressed"), "true");
		await page.getByText(/Previous decision · revise/).waitFor();
		if (offline) {
			assert.ok(await button("Review · revise").isDisabled());
			assert.deepEqual(await writes(), []);
			await capture("offline-evidence");
			await page.evaluate(() => {
				window.runLab.offline = false;
				window.dispatchEvent(new Event("ao-network"));
			});
			await button("Review · revise").click({ trial: true });
		}
		await unfold();
		await page.locator(".companion .reply textarea").waitFor();
	}
	await back();
	await cover();
	await button("Open comparison").click();
	await page.getByRole("dialog").getByText("Previous", { exact: true }).click();
	await back();
	assert.equal(await compare.getByText("Previous").getAttribute("aria-pressed"), "true");
	assert.equal(await notes.inputValue(), draft);
	await notes.focus();
	await notes.press("Home");
	for (let i = 0; i < 4; i++) await notes.press("ArrowRight");
	for (let i = 0; i < 6; i++) await notes.press("Shift+ArrowRight");
	await page.reload();
	await notes.waitFor();
	assert.deepEqual(await notes.evaluate(el => [el.value, el.selectionStart, el.selectionEnd, el === document.activeElement]), [draft, 4, 10, true]);
	await button(/^Choose view/).click();
	await button("Agents").click();
	await details.locator("summary").first().click();
	await button(/^Assigned turn/).first().press("Enter");
	await page.getByText(/Assigned turn .*completed/).waitFor();
	await page.getByRole("region", { name: "Conversation" }).getByText("Check how storage limits affect saved maps.").waitFor();
	await back();
	await button(/^Choose view/).click();
	await button("Activity").click();
	await details.locator("summary").first().click();
	await button("Refresh run").click();
	await button(/Follow current work/).click();
	assert.equal(await notes.inputValue(), draft);
	await page.evaluate(() => { window.aoWindow = { scale: 1.5, ime: true }; window.dispatchEvent(new Event("ao-window")); });
	assert.ok(await details.evaluate(el => el.scrollWidth <= el.clientWidth + 1));
	await metrics(false);
	await button("Review · revise").press("Enter");
	await page.evaluate(() => window.runLab.answer("approve", "Ready to build"));
	await button("Confirm · revise").click();
	await page.getByText("Already answered · approve").waitFor();
	assert.equal(await page.getByLabel(/Phone notes/).inputValue(), draft);
	assert.deepEqual(await writes(), []);
	await capture("run-answered");
	await start("draft-three");
	await page.getByText(/Returns this file for Planning acceptance/).waitFor();
	await page.getByText(/There is no further draft/).waitFor();
	assert.equal(await notes.inputValue(), "");
	await choose("reject").click();
	await button("Review · reject").click();
	await page.evaluate(() => window.runLab.held = true);
	await button("Confirm · reject").click();
	await page.getByText(/task or decision changed/).waitFor();
	assert.deepEqual(await writes(), []);
	await start("retargeted-draft");
	await choose("approve").click();
	await button("Review · approve").click();
	await page.evaluate(() => window.runLab.run.steps.at(-1).candidate.version = "replacement");
	await button("Confirm · approve").click();
	await page.getByText(/task or decision changed/).waitFor();
	assert.deepEqual(await writes(), []);
	await start("draft-three");
	await choose("revise").click();
	await notes.fill("Check the limit");
	await page.evaluate(() => window.runLab.drop = true);
	for (let i = 0; i < 2; i++) {
		await button("Review · revise").click();
		await button("Confirm · revise").evaluate(el => { el.click(); el.click(); });
		await page.getByText(/Reply unconfirmed/).waitFor();
		await page.evaluate(() => window.runLab.lost = true);
	}
	await page.getByText("Already answered · revise").waitFor();
	const sent = await writes();
	assert.equal(sent.length, 2);
	assert.deepEqual(sent[0], sent[1]);
	for (const choice of ["approve", "reject"]) {
		await start("draft-three");
		await choose(choice).click();
		await notes.fill("");
		await button("Review · " + choice).click();
		await button("Confirm · " + choice).click();
		await page.getByText("Decision recorded · " + choice).waitFor();
		const [answer] = await writes();
		assert.equal(answer.choice, choice);
		assert.equal(answer.notes, "");
		assert.ok(!("actor" in answer || "operation" in answer));
	}
	await start("receipt");
	const warning = /host may advance the workflow or retry work/;
	await details.getByText(warning).waitFor();
	await button("Check original request").click();
	await page.getByRole("dialog").getByText(warning).waitFor();
	await button("Confirm lookup").click();
	await page.getByText(/Receipt lookup requested/).waitFor();
	const [lookup] = await writes();
	assert.deepEqual(Object.keys(lookup).sort(), ["evidence", "key", "operation", "requestId", "revision", "run", "sessionId"]);
	assert.equal(lookup.operation, "recheck");
	const footer = "Attached files (read these files in the workspace for context):\n- ";
	const staged = footer + ".ao/attachments/attachment-1.md";
	const example = "Example\n\n" + footer + "docs/map.md";
	for (const [suffix, question, expected] of [["", "Check both tracks\n\n" + staged, "Check both tracks"],
		["-files", staged, ""], ["-example", example, example]]) {
		await start("no-findings", suffix);
		await page.getByText(/No supported findings/).first().waitFor();
		await page.evaluate(question => { window.runLab.question = question; }, question);
		await button("Prepare new Planning draft").click();
		await page.getByText(/Unsent research draft/).waitFor();
		if (expected === "Check both tracks") await capture("run-draft");
		assert.equal(await page.getByRole("textbox", { name: "Brief", exact: true }).inputValue(), expected);
		await button("Settings").click();
		assert.equal(await page.getByRole("combobox", { name: "Task type", exact: true }).inputValue(), "planning");
		assert.equal(await page.getByRole("combobox", { name: "Workflow", exact: true }).inputValue(),
			await page.evaluate(() => window.runLab.run.workflowRef));
		await back();
		await back();
		assert.deepEqual(await writes(), []);
	}
}
