import { pull } from "./pull.mjs";
import { coordinateTap, observeControl, tapDuringRefresh } from "./refresh.mjs";
import { reviewLayout } from "./review-layout.mjs";
import assert from "node:assert/strict";
import { readFile } from "node:fs/promises";
import { join } from "node:path";

// Capture from the Go workflow tests, including their actual pins, journal,
// branch assignments, decisions and continuation metadata.
export async function inspections() {
	const dir = process.env.AO_WORKFLOW_TEST_INSPECTIONS;
	return Object.fromEntries(await Promise.all(["draft-two", "draft-three", "proposal-2", "proposal-3", "receipt", "retargeted-draft", "no-findings"].map(async name =>
		[name, JSON.parse(await readFile(join(dir, name + ".json"), "utf8"))])));
}

export function runHost(inspections, id = "river-200") {
	const run = inspections["draft-two"];
	const lab = window.runLab = { run, writes: [], inspections, reads: 0, recorded: 0 };
	const gate = () => lab.run.steps.find(s => s.control);
	lab.answer = (choice, notes) => {
		const step = gate();
		lab.recorded++;
		lab.run.revision++;
		Object.assign(step, { status: "settled", received: true, receipt: "accepted", control: undefined,
			decision: { actor: "daemon-control", choice, notes } });
	};
	window.runReply = (op, args, tasks, reply) => {
		const { run } = lab;
		const lead = { ...tasks.find(task => task.id === id), displayName: "Review offline storage limits", taskLifecycle: lab.held ? "on_hold" : "open",
			workflowRef: run.workflowRef, taskType: run.taskType, status: "idle" };
		if (lab.chart) lead.artifactFiles = [lab.chart];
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
			case "getTaskCostLimit": body = { taskId: id, revision: 0, reached: false, stopPending: false }; break;
			case "getWorkflowRun":
				lab.reads++;
				if (lab.inspectionOffline) { reply({ status: 503, body: {} }); return true; }
				body = args.draftFor === run.run ? { ...run, draftQuestion: lab.question } : run;
				break;
			case "getSessionConversation": {
				const turn = run.steps.find(s => s.agentSession === args.sessionId)?.agentTurn || "lead";
				body = { sessionId: args.sessionId, controller: "ready", mode: "chat", conversationId: "one",
					activities: [], turns: [{ id: turn, state: "completed" }], messages: [{ kind: "message", role: "assistant",
						id: "report", revision: 1, turnId: turn, sequence: 1, text: "Check how storage limits affect saved maps." }] };
				if (lab.chart && lab.linkReport) body.messages.push({ kind: "message", role: "assistant", id: "chart-link",
					revision: 1, turnId: turn, sequence: 2, text: "[Chat chart](ao://sessions/lab-0/river-200/artifacts/chart.html)" });
				break;
			}
			case "sendSessionConversationMessage":
				(lab.messages ??= []).push(args);
				body = { duplicate: false };
				break;
			case "decideWorkflowGate": {
				lab.writes.push(args);
				const step = gate();
				if (lab.held || !step || args.revision !== step.revision || args.run !== run.run || args.key !== step.key ||
					args.evidence !== step.evidence) { reply({ status: 409, body: {} }); return true; }
				if (lab.drop) { lab.drop = false; reply({ status: 504, body: {} }); return true; }
				if (args.operation === "recheck") Object.assign(step, { status: "checking", control: undefined });
				else lab.answer(args.choice, args.notes);
				if (lab.conflictAfterWrite) {
					lab.inspectionOffline = true;
					reply({ status: 409, body: { code: "WORKFLOW_CONFLICT" } });
					return true;
				}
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
	const compare = page.getByRole(before ? "group" : "combobox", { name: "Compare pinned drafts" });
	const open = button(/Draft 1 → 2/);
	const dialog = page.getByRole("dialog");
	const review = button("Review decision");
	const confirm = button("Confirm decision");
	const details = page.getByRole("region", { name: "Workflow run" });
	const start = async (name, suffix = "") => {
		await page.reload();
		await page.evaluate(([name, suffix]) => {
			const run = window.runLab.inspections[name];
			window.runLab.run = { ...run, run: run.run + suffix };
		}, [name, suffix]);
		await pull(page, "run");
	};
	const stress = async () => {
		await cover();
		await start("retargeted-draft", "-custom");
		const long = "Continue with " + "an independently verified regional crossing ".repeat(5) + "after the field survey";
		await page.evaluate(long => {
			const run = window.runLab.run;
			const gate = run.steps.find(s => s.control);
			gate.choices = [long, "revise", "reject"];
			run.topology.nodes.find(n => n.id === gate.location.node).choices = gate.choices;
		}, long);
		await pull(page, "run");
		await page.setViewportSize({ width: 320, height: 680 });
		await page.evaluate(() => { window.aoWindow = { scale: 1.5 }; window.dispatchEvent(new Event("ao-window")); });
		await choose("Continue").click();
		await notes.fill("Check this crossing");
		await button(before ? "Review · " + long : "Review decision").click();
		const phase = before ? "before" : "after";
		await capture(phase + "-custom");
		if (!before) {
			await dialog.getByText(long, { exact: true }).waitFor();
			const consequence = dialog.getByText(/depends on the workflow/);
			await consequence.scrollIntoViewIfNeeded();
			await capture("custom-risk");
			assert.ok(await dialog.locator(".sheet-body").evaluate(el => {
				el.scrollTop = el.scrollHeight;
				return el.scrollTop > 0 && el.scrollWidth <= el.clientWidth;
			}));
			assert.ok(await confirm.evaluate(el => el.getBoundingClientRect().bottom <= innerHeight));
			await page.setViewportSize({ width: 320, height: 275 });
			await consequence.scrollIntoViewIfNeeded();
			assert.ok(await consequence.evaluate(el => {
				const r = el.getBoundingClientRect();
				return el.contains(document.elementFromPoint(r.x + 4, r.y + r.height / 2));
			}));
			await confirm.click({ trial: true });
			assert.deepEqual(await writes(), []);
		}
		await back();
		await metrics(false);
		await cover();
	};
	await page.evaluate(() => window.runLab.checking = true);
	await button(/River Atlas/).press("Enter");
	await button(/^Choose view/).click();
	await button("Needs you").click();
	await page.waitForFunction(() => window.runLab.indexReads > 0);
	await page.getByText(before ? "No matching tasks." : "Some task statuses are unconfirmed.").waitFor();
	assert.equal(await button(before ? /Review in Run/ : /Review decision/).count(), 0);
	assert.equal(await page.getByText("You’re all caught up").count(), 0);
	// Let attention finish against the checking row before the same refresh returns the ready row.
	await page.evaluate(() => { Object.assign(window.runLab, { checking: false, delayList: true, indexReads: 0 }); });
	await pull(page, "tasks");
	await page.waitForFunction(() => window.runLab.indexReads > 0 && !!window.runLab.finishList);
	assert.equal(await page.evaluate(() => window.runLab.reads), 0);
	await page.evaluate(() => { window.runLab.delayList = false; window.runLab.finishList(); });
	await button(before ? /Review in Run/ : /Review decision/).press("Enter");
	await choose("revise").click();
	await notes.fill(draft);
	if (!before) {
		// Add one pinned delivery to the actual gate inspection. The review
		// controls must remain untouched while the native reader owns Back.
		await page.evaluate(() => {
			const lab = window.runLab;
			lab.chart = { id: "chart", path: "chart.html", size: 1842, registered: true, sha256: "3".repeat(64) };
			lab.run.steps.find(s => s.control).presented = { kind: "artifact", sessionId: "river-200",
				projectId: "lab-0", artifactId: "chart", reference: "chart.html", version: 2, fingerprint: "2".repeat(64) };
		});
		await pull(page, "run");
		await page.locator(".run-gate").getByRole("button", { name: /chart.html · v2 · Preview HTML/ }).tap();
		await page.waitForFunction(() => !!window.report);
		assert.deepEqual(await page.evaluate(() => window.report.args), { projectId: "lab-0", sessionId: "river-200",
			createdAt: "2026-11-01T08:00:00Z", artifactId: "chart", path: "chart.html", version: 2, saved: true,
			fingerprint: "2".repeat(64), size: 1842, light: false });
		await page.evaluate(() => window.finishReport());
		await dialog.waitFor({ state: "detached" });
		assert.equal(await notes.inputValue(), draft);
		assert.deepEqual(await writes(), []);
		assert.equal(await page.evaluate(() => window.calls.includes("previewVersion")), false);
		await page.evaluate(() => { delete window.runLab.run.steps.find(s => s.control).presented; });
		await pull(page, "run");
		await page.locator(".run-gate").getByRole("button", { name: /chart.html/ }).waitFor({ state: "hidden" });
	}
	const question = page.getByText("Is this specification ready to use?", { exact: true }).first();
	await details.evaluate(el => { el.scrollTop = 0; });
	if (before) {
		await compare.getByText("Changes").click();
		await details.evaluate(el => { el.scrollTop = 0; });
	}
	await reviewLayout({ page, before, capture }, "decision", question);
	if (before) {
		await button("Beside notes").click();
		await notes.focus();
		await notes.evaluate(el => el.scrollIntoView({ block: "end" }));
		await capture("before-notes-692");
		await page.setViewportSize({ width: 692, height: 457 });
		await metrics(true);
		await capture("before-note-692-457");
		await page.setViewportSize({ width: 351, height: 275 });
		await metrics(true);
		await capture("before-note-351-275");
		await page.setViewportSize({ width: 692, height: 716 });
		await metrics(false);
		await button("Review · revise").click();
		await capture("before-confirm-decision");
		await back();
		await back();
		await stress();
		return;
	}
	await page.getByRole("region", { name: "Pinned evidence" }).waitFor();
	await page.getByText(/Previous decision · revise/).waitFor();
	await capture("after-notes-692");
	await review.click();
	await dialog.getByText(/to the writer for draft 3/).waitFor();
	await capture("after-confirm-decision");
	await back();
	await button("Expand decision").click();
	await button("Beside notes").click();
	await button("Expand evidence").click();
	await dialog.getByText(/Previous decision · revise/).waitFor();
	await back();
	await compare.focus();
	await back();
	await page.locator(".companion .run-reader").waitFor({ state: "detached" });
	assert.equal(await dialog.count(), 0);
	await button("Beside notes").click();
	await compare.focus();
	await cover();
	await dialog.getByText(/Previous decision · revise/).waitFor();
	await back();
	await open.click();
	await unfold();
	await page.locator(".companion .run-reader").waitFor();
	assert.equal(await dialog.count(), 0);
	await notes.focus();
	await cover();
	assert.match(await button(/^Choose view/).getAttribute("aria-label"), / · Run · team.design-first@1/);
	const reads = await page.evaluate(() => window.runLab.reads);
	await open.click();
	await compare.selectOption("Previous");
	await page.getByText("first version", { exact: true }).first().waitFor();
	await compare.selectOption("Changes");
	await dialog.getByText(/Previous decision · revise/).waitFor();
	await capture("comparison-cover");
	await back();
	assert.equal(await page.evaluate(() => window.runLab.reads), reads);
	await page.getByText(/Passes this file to the lead/).waitFor();
	await capture("run-cover");
	await choose("approve").click();
	await review.click();
	await dialog.getByText(/Passes this file to the lead for implementation/).waitFor();
	await back();
	await choose("revise").click();
	await notes.fill("");
	assert.ok(await review.isDisabled());
	await notes.fill(draft);
	await page.evaluate(() => { window.runLab.failDetail = true; window.change(); });
	const detailError = page.getByText(/Couldn’t load task details/);
	await detailError.waitFor();
	assert.ok(await review.isDisabled());
	await pull(page, "run");
	await detailError.waitFor({ state: "hidden" });
	await review.click({ trial: true });
	assert.equal(await notes.inputValue(), draft);
	assert.deepEqual(await writes(), []);
	await notes.focus();
	await notes.press("Home");
	for (let i = 0; i < 4; i++) await notes.press("ArrowRight");
	for (let i = 0; i < 6; i++) await notes.press("Shift+ArrowRight");
	await unfold();
	assert.deepEqual(await notes.evaluate(el => [el.selectionStart, el.selectionEnd, el === document.activeElement]), [4, 10, true]);
	await page.getByRole("region", { name: "Pinned evidence" }).waitFor();
	await page.setViewportSize({ width: 692, height: 716 });
	for (const vertical of [true, false]) {
		await metrics(false, { vertical, start: 338, end: 354 });
		const bounds = await page.locator(".dual .run-reader, .dual .run-gate").evaluateAll(nodes =>
			nodes.map(el => el.closest(".pane").getBoundingClientRect().toJSON()));
		assert.equal(bounds.length, 2);
		const [left, right] = bounds;
		assert.ok(vertical ? left.right <= 338 && right.left >= 354 : right.bottom <= 338 && left.top >= 354);
		assert.deepEqual(await notes.evaluate(el => [el.selectionStart, el.selectionEnd, el === document.activeElement]), [4, 10, true]);
	}
	for (const [width, height, ime] of [[692, 457, true], [351, 275, true], [758, 351, false], [351, 758, false]]) {
		await page.setViewportSize({ width, height });
		await metrics(ime);
		assert.deepEqual(await notes.evaluate(el => [el.selectionStart, el.selectionEnd, el === document.activeElement]), [4, 10, true]);
		assert.ok(await notes.evaluate(el => {
			const r = el.getBoundingClientRect();
			return el === document.elementFromPoint(r.x + 10, r.y + r.height / 2);
		}));
		if (ime) assert.ok(await review.evaluate(el => {
			const r = el.getBoundingClientRect();
			return el.contains(document.elementFromPoint(r.x + 8, r.bottom - 1)) && r.height >= 48;
		}));
		await capture("note-" + width + "-" + height);
	}
	await open.click();
	assert.equal(await compare.inputValue(), "Changes");
	await back();
	assert.deepEqual(await notes.evaluate(el => [el.value, el.selectionStart, el.selectionEnd]), [draft, 4, 10]);
	assert.equal(await choose("revise").getAttribute("aria-pressed"), "true");
	await unfold();
	await notes.evaluate(el => el.scrollIntoView({ block: "end" }));
	await capture("run-expanded");
	await button("More").click();
	await page.evaluate(() => {
		window.runLab.linkReport = true;
		delete window.report;
		delete window.cancelledReport;
	});
	await button("Beside chat").click();
	await page.getByText("Check how storage limits affect saved maps.").waitFor();
	await capture("run-chat");
	const reportCount = () => page.evaluate(() => window.calls.filter(op => op === "openHtmlArtifact").length);
	const previous = await reportCount();
	await page.setViewportSize({ width: 692, height: 716 });
	await button("Chat chart").tap();
	await page.waitForFunction(() => !!window.report);
	assert.equal(await page.evaluate(() => window.report.args.version), 3);
	const splitReport = async reportBeside => page.evaluate(reportBeside => {
		window.aoWindow = { ...window.aoWindow, reportBeside };
		window.dispatchEvent(new Event("ao-window"));
	}, reportBeside);
	await splitReport(true);
	await page.setViewportSize({ width: 346, height: 716 });
	await page.waitForFunction(() => !document.querySelector(".dual"));
	await page.getByRole("region", { name: "Alongside" }).waitFor({ state: "hidden" });
	await page.setViewportSize({ width: 692, height: 716 });
	await splitReport(false);
	await page.locator(".companion .document-link").waitFor();
	assert.equal(await page.evaluate(() => !!window.cancelledReport), false);
	assert.equal(await reportCount(), previous + 1);
	await page.evaluate(() => window.finishReport());
	await dialog.waitFor({ state: "detached" });
	assert.equal(await notes.inputValue(), draft);
	await unfold();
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
			await page.getByText("Offline · Drafts only", { exact: true }).waitFor();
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
			await button("Overview").click();
		}
		assert.equal(await notes.inputValue(), draft);
		await open.click();
		assert.equal(await compare.inputValue(), "Changes");
		await dialog.getByText(/Previous decision · revise/).waitFor();
		await back();
		if (offline) {
			assert.ok(await review.isDisabled());
			assert.deepEqual(await writes(), []);
			await capture("offline-evidence");
			await page.evaluate(() => {
				window.runLab.offline = false;
				window.dispatchEvent(new Event("ao-network"));
			});
			await review.click({ trial: true });
		}
		await unfold();
		await page.locator(".companion .reply textarea").waitFor();
	}
	// Keep both the five-second poll and a passive task refresh in flight across the tap.
	await reply.fill("Check pinned maps.");
	await observeControl(button("Send message"));
	await page.evaluate(() => window.holdNext("getWorkflowRun"));
	await page.waitForFunction(() => window.held.has("getWorkflowRun"), null, { timeout: 9000 });
	await page.evaluate(() => {
		window.holdNext("getSession");
		window.ordered("lab-0", "river-199");
	});
	await page.waitForFunction(() => window.held.has("getSession"));
	assert.ok(await review.isEnabled());
	await coordinateTap(page);
	await page.waitForFunction(() => window.runLab.messages?.length);
	assert.deepEqual(await page.evaluate(() => window.runLab.messages.map(m => [m.sessionId, m.text])),
		[["river-200", "Check pinned maps."]]);
	assert.deepEqual(await writes(), []);
	await page.evaluate(() => {
		window.held.get("getSession")();
		window.held.get("getWorkflowRun")();
	});
	await back();
	await cover();
	await open.click();
	await compare.selectOption("Previous");
	// Resume editing as soon as Back closes the sheet, before the next frame.
	await notes.evaluate(field => {
		const observer = new MutationObserver(() => {
			if (document.querySelector("dialog[open]")) return;
			observer.disconnect();
			field.focus();
		});
		observer.observe(document.body, { childList: true, subtree: true });
	});
	await back();
	assert.match(await open.innerText(), /Previous/);
	assert.equal(await notes.inputValue(), draft);
	assert.ok(await notes.evaluate(async field => {
		await new Promise(requestAnimationFrame);
		return field === document.activeElement;
	}));
	await notes.press("Home");
	for (let i = 0; i < 4; i++) await notes.press("ArrowRight");
	for (let i = 0; i < 6; i++) await notes.press("Shift+ArrowRight");
	assert.deepEqual(await notes.evaluate(el => [el.selectionStart, el.selectionEnd, el === document.activeElement]), [4, 10, true]);
	await page.reload();
	await notes.waitFor();
	assert.deepEqual(await notes.evaluate(el => [el.value, el.selectionStart, el.selectionEnd, el === document.activeElement]), [draft, 4, 10, true]);
	await button(/^Choose view/).click();
	await button("Team").click();
	await button("Workflow assignments").click();
	await details.locator("summary").first().click();
	await button(/^Assigned turn/).first().press("Enter");
	await page.getByText(/Assigned turn .*completed/).waitFor();
	await page.getByRole("region", { name: "Conversation" }).getByText("Check how storage limits affect saved maps.").waitFor();
	await back();
	await back();
	await back();
	await button("View all").click();
	await details.locator("summary").first().click();
	await pull(page, "run");
	await button(/Follow current work/).click();
	assert.equal(await notes.inputValue(), draft);
	await page.evaluate(() => { window.aoWindow = { scale: 1.5, ime: true }; window.dispatchEvent(new Event("ao-window")); });
	assert.ok(await details.evaluate(el => el.scrollWidth <= el.clientWidth + 1));
	await metrics(false);
	await review.press("Enter");
	await page.evaluate(() => { window.runLab.answer("approve", "Ready to build"); window.change(); });
	await dialog.waitFor({ state: "hidden" });
	await page.getByText("Already answered · approve").waitFor();
	assert.equal(await page.getByLabel(/Phone notes/).inputValue(), draft);
	assert.deepEqual(await writes(), []);
	await page.getByLabel(/Phone notes/).scrollIntoViewIfNeeded();
	await capture("run-answered");
	await start("draft-two", "-replaced");
	await choose("revise").click();
	await notes.fill("Only for this revision");
	await review.click();
	await page.evaluate(() => {
		const run = window.runLab.run;
		const gate = run.steps.find(s => s.control);
		gate.revision = ++run.revision;
		gate.evidence = "d".repeat(64);
		window.change();
	});
	await dialog.waitFor({ state: "hidden" });
	assert.equal(await notes.inputValue(), "");
	assert.equal(await choose("revise").getAttribute("aria-pressed"), "false");
	assert.deepEqual(await page.getByLabel(/Phone notes/).evaluateAll(rows => rows.map(el => el.value)), [draft, "Only for this revision"]);
	assert.deepEqual(await writes(), []);
	for (const width of [cover, unfold]) {
		await width();
		for (const round of [2, 3]) {
			await start("proposal-" + round);
			await page.getByText("Decision needed · Draft " + round + " of 3").waitFor();
			const consequence = round === 2 ? /this file and your notes to the writer for draft 3/ : /This is the final draft. Requesting changes will end this run/;
			await choose("revise").getByText(consequence).waitFor();
			await choose("revise").click();
			await notes.fill("Check the upload limit");
			await review.click();
			await dialog.getByText(consequence).waitFor();
			await dialog.getByText(new RegExp("Draft " + round + " of 3")).waitFor();
			await capture("proposal-" + round + (width === cover ? "-phone" : "-wide"));
			if (round === 3) {
				await page.evaluate(() => {
					const gate = window.runLab.run.steps.find(s => s.control);
					gate.guidance.choices = gate.guidance.choices.map(c => c.choice === "revise" ? { choice: c.choice, kind: "unknown" } : c);
					window.change();
				});
				await dialog.waitFor({ state: "hidden" });
				await choose("revise").getByText(/depends on the workflow/).waitFor();
				assert.equal(await notes.inputValue(), "Check the upload limit");
				assert.deepEqual(await writes(), []);
			} else await back();
			await notes.fill("");
		}
	}
	await cover();
	await start("draft-three");
	await page.getByText(/Returns this file for Planning acceptance/).waitFor();
	await page.getByText(/Requesting changes will end this run/).waitFor();
	assert.equal(await notes.inputValue(), "");
	assert.equal(await page.getByLabel(/Phone notes/).first().inputValue(), draft);
	await choose("reject").click();
	await review.click();
	await page.evaluate(() => window.runLab.held = true);
	await confirm.click();
	await page.getByText(/task or decision changed/).waitFor();
	assert.deepEqual(await writes(), []);
	await start("retargeted-draft", "-changed-target");
	await choose("approve").click();
	await notes.fill("Only for the original target");
	await review.click();
	await page.evaluate(() => { window.runLab.run.steps.find(s => s.control).target = "another PR"; });
	await confirm.click();
	await page.getByText(/decision target changed/).waitFor();
	assert.deepEqual(await writes(), []);
	await page.getByLabel(/Phone notes/).last().waitFor();
	assert.equal(await page.getByLabel(/Phone notes/).last().inputValue(), "Only for the original target");
	assert.equal(await notes.inputValue(), "");
	assert.equal(await choose("approve").getAttribute("aria-pressed"), "false");
	await start("retargeted-draft");
	await choose("approve").click();
	await review.click();
	await page.evaluate(() => window.runLab.run.steps.at(-1).candidate.version = "replacement");
	await confirm.click();
	await page.getByText(/decision evidence changed/).waitFor();
	assert.deepEqual(await writes(), []);
	await start("draft-three");
	await choose("revise").click();
	await notes.fill("Check the limit");
	await page.evaluate(() => window.runLab.drop = true);
	for (let i = 0; i < 2; i++) {
		await review.click();
		await dialog.getByText(/Requesting changes will end this run/).waitFor();
		await confirm.evaluate(el => { el.click(); el.click(); });
		await page.getByText(i === 0 ? /Reply unconfirmed/ : /Recorded answer · revise/).waitFor();
		await page.evaluate(() => window.runLab.lost = true);
	}
	await page.getByText("Already answered · revise").waitFor();
	const sent = await writes();
	assert.equal(sent.length, 2);
	assert.deepEqual(sent[0], sent[1]);
	assert.equal(await page.evaluate(() => window.runLab.recorded), 1);
	assert.equal(await page.getByLabel(/Phone notes/).first().inputValue(), draft);
	// Decide commits before the daemon builds its response inspection.
	await start("draft-three", "-inspection-failed");
	await choose("revise").click();
	await notes.fill("Keep the new crossing");
	await review.click();
	await page.evaluate(() => { window.runLab.conflictAfterWrite = true; });
	await confirm.click();
	await page.getByText(/Couldn’t load the workflow run/).waitFor();
	const [posted] = await writes();
	assert.ok(posted.requestId);
	assert.ok(await page.evaluate(id => JSON.parse(sessionStorage.getItem("view")).entries.some(([key, value]) =>
		key.endsWith('"attempt"]') && value.id === id), posted.requestId));
	await page.getByText(/Reply unconfirmed/).waitFor();
	assert.ok(await review.isDisabled());
	assert.equal(await notes.inputValue(), "Keep the new crossing");
	await page.evaluate(() => { window.runLab.inspectionOffline = false; });
	await pull(page, "run");
	await page.getByText("Recorded answer · revise").waitFor();
	assert.deepEqual(await writes(), [posted]);
	await stress();
	for (const choice of ["approve", "reject"]) {
		await start("draft-three");
		await choose(choice).click();
		await notes.fill("");
		await tapDuringRefresh(page, review, ["getSession"]);
		await tapDuringRefresh(page, confirm, ["getWorkflowRun"], "getTaskCostLimit");
		await page.getByText("Decision recorded · " + choice).waitFor();
		assert.equal((await writes()).length, 1);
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
		await button(/^Settings · /).click();
		assert.equal(await page.getByRole("combobox", { name: "Task type", exact: true }).inputValue(), "planning");
		assert.equal(await page.getByRole("combobox", { name: "Workflow", exact: true }).inputValue(),
			await page.evaluate(() => window.runLab.run.workflowRef));
		await back();
		await back();
		assert.deepEqual(await writes(), []);
	}
}
