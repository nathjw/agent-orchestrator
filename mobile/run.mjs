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

export function runHost(inspections) {
	const id = "river-200";
	const run = inspections["draft-two"];
	const lab = window.runLab = { run, writes: [], inspections };
	const gate = () => lab.run.steps.find(s => s.control);
	lab.answer = (choice, notes) => {
		const step = gate();
		lab.run.revision++;
		Object.assign(step, { status: "settled", received: true, receipt: "accepted", control: undefined,
			decision: { actor: "daemon-control", choice, notes } });
	};
	window.runReply = (op, args, tasks, reply) => {
		const { run } = lab;
		const lead = { ...tasks[0], displayName: "Review offline storage limits", taskLifecycle: lab.held ? "on_hold" : "open",
			workflowRef: run.workflowRef, taskType: run.taskType, status: "idle" };
		const agents = [...new Set(run.steps.map(s => s.agentSession).filter(Boolean))].map(id =>
			({ ...lead, id, taskParentId: lead.id, workflowRef: undefined, displayName: "Field analyst" }));
		let body;
		switch (op) {
			case "listSessions": body = { sessions: [lead] }; break;
			case "getSession": body = { session: lead }; break;
			case "listTaskAgents": body = { agents }; break;
			case "getTaskWorkflow": body = { task: { lifecycle: lead.taskLifecycle, taskId: id, revision: 2,
				workflowRun: run.run, workflowRef: run.workflowRef, epoch: run.epoch } }; break;
			case "getTaskCostLimit": body = { taskId: id, reached: false, stopPending: false }; break;
			case "getWorkflowRun": body = args.draftFor === run.run ? { ...run, draftQuestion: "Check both tracks" } : run; break;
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
	const start = async name => {
		await page.reload();
		await page.evaluate(name => { window.runLab.run = window.runLab.inspections[name]; }, name);
		await button("Refresh run").click();
	};
	await button(/River Atlas/).press("Enter");
	if (!before) await button("Needs you").click();
	await button(before ? /Review offline storage/ : /Review in Run/).press("Enter");
	if (before) {
		await button("Run").press("Enter");
		await page.getByText("Review decisions on Desktop.").waitFor();
		await capture("before-run-cover");
		await unfold();
		await capture("before-run-expanded");
		return;
	}
	await compare.getByText("Previous").press("Enter");
	await page.getByText("first version", { exact: true }).first().waitFor();
	await compare.getByText("Changes").click();
	await page.getByText(/Previous decision · revise/).waitFor();
	await page.getByText(/Passes this file to the lead/).waitFor();
	await capture("run-cover");
	await choose("revise").click();
	assert.ok(await button("Review · revise").isDisabled());
	await notes.fill(draft);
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
	await back();
	await cover();
	await button("Open comparison").click();
	await page.getByRole("dialog").getByText("Previous", { exact: true }).click();
	await back();
	assert.equal(await notes.inputValue(), draft);
	await notes.focus();
	await notes.press("Home");
	for (let i = 0; i < 4; i++) await notes.press("ArrowRight");
	for (let i = 0; i < 6; i++) await notes.press("Shift+ArrowRight");
	await page.reload();
	await notes.waitFor();
	assert.deepEqual(await notes.evaluate(el => [el.value, el.selectionStart, el.selectionEnd, el === document.activeElement]), [draft, 4, 10, true]);
	await button("Agents").click();
	await details.locator("summary").first().click();
	await button(/^Assigned turn/).first().press("Enter");
	await page.getByText(/Assigned turn .*completed/).waitFor();
	await back();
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
	await button("Check original request").click();
	await button("Confirm lookup").click();
	await page.getByText(/Receipt lookup requested/).waitFor();
	const [lookup] = await writes();
	assert.deepEqual(Object.keys(lookup).sort(), ["evidence", "key", "operation", "requestId", "revision", "run", "sessionId"]);
	assert.equal(lookup.operation, "recheck");
	await start("no-findings");
	await page.getByText(/No supported findings/).first().waitFor();
	await button("Prepare new Planning draft").click();
	await page.getByText(/Unsent research draft/).waitFor();
	await capture("run-draft");
	assert.equal(await page.getByRole("textbox", { name: "Brief", exact: true }).inputValue(),
		"Check both tracks");
	assert.equal(await page.getByRole("combobox", { name: "Task type", exact: true }).inputValue(), "planning");
	await back();
	assert.deepEqual(await writes(), []);
}
