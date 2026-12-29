import assert from "node:assert/strict";
import { coordinateTap, dispatchTouch, observeControl } from "./refresh.mjs";
import { drawer, settle } from "./screen-space.mjs";
import { pull } from "./pull.mjs";

// Use the paired Team port for real request cards and guarded confirmations.
function attentionHost() {
	const lab = window.attention = { mode: "empty", reads: [], conversations: [] };
	window.attentionReply = (op, args, tasks, reply) => {
		const lead = tasks[0], project = lead.projectId;
		const blocked = lab.mode !== "empty";
		const item = { id: "crossings", leadSessionId: lead.id, projectId: project, createdAt: "2026-10-31T12:00:00Z",
			title: "Check the northern crossing", state: "in_progress", phase: "blocked", error: "Survey interrupted",
			revision: 3, laneId: "survey", position: 1 };
		const request = { project, task: lead.id, created: lead.createdAt, title: lead.displayName, chat: true,
			agent: "field", agentCreated: lead.createdAt, kind: "approval", ref: "permit" };
		let body;
		if (op === "getInbox") {
			lab.reads.push(args.view);
			const entries = blocked ? [{ project, item: item.id, ref: item.id, kind: "item",
				title: item.title, created: item.createdAt, revision: item.revision }] : [];
			if (lab.mode === "child" && !window.teamWrites.length) entries.push(request);
			if (lab.mode === "lead") entries.push({ ...request, agent: lead.id, ref: "input", kind: "user_input" });
			body = { entries: args.view === "attention" ? entries : [], hasMore: false };
		} else if (op === "listSessions") {
			lab.reads.push(op);
			const other = lab.long ? tasks.slice(1, 15).map(row => ({ ...row, status: "needs_input" })) : [];
			body = { sessions: [...other, { ...lead, status: blocked ? "needs_input" : "idle", queueBlockerId: blocked ? item.id : undefined }] };
		} else if (op === "getProjectWorkQueue") {
			lab.reads.push(op);
			body = { hasMore: false, queue: { projectId: project, revision: 2, running: true },
				lanes: [{ projectId: project, id: item.laneId, name: "Survey", maxConcurrency: 1, paused: false }],
				items: blocked ? [item] : [] };
		} else {
			body = window.teamReply(op, args, lead);
			if (!body) return false;
			if (op === "listTaskAgents") for (const agent of body.agents) agent.displayName = lead.displayName;
			if (op === "getSessionConversation") {
				lab.conversations.push([args.sessionId, args.beforeSequence]);
				if (args.sessionId === "field" && !args.beforeSequence) {
					// The card is on the preceding page. The latest reply is off screen.
					body.activities = [];
					body.messages = Array.from({ length: 12 }, (_, i) => ({ ...body.messages[0],
						sequence: i + 3, id: "note-" + i, text: "Survey note " + (i + 1) + " from the northern trail." }));
					Object.assign(body, { oldestSequence: 3, latestSequence: 14, hasMoreBefore: true });
				}
			}
		}
		reply({ status: 200, body });
		return true;
	};
}

export async function checkAttention({ page, button, before, capture, back }) {
	await page.addInitScript(attentionHost);
	const tasks = "listSessions", queue = "getProjectWorkQueue", inbox = "attention";
	const reads = () => page.evaluate(() => window.attention.reads.length);
	const release = op => page.evaluate(key => window.held.get(key)(), op);
	const hold = async (ops, manual) => {
		await page.evaluate(keys => keys.forEach(key => window.holdNext(key)), ops);
		if (manual) await pull(page, manual);
		else await page.evaluate(() => { window.ordered("lab-0"); window.ordered("lab-0", "streaming"); });
		await page.waitForFunction(keys => keys.every(key => window.held.has(key)), ops);
		await settle(page);
	};
	const rows = page.locator(".master .task-row");
	const empty = button("All tasks");
	const blocker = rows.filter({ hasText: "Check the northern crossing" });
	const child = rows.filter({ hasText: "Review tool request" });
	const field = page.getByRole("textbox", { name: /^Message / });
	const details = () => page.evaluate(() => window.calls.filter(op => op === "getSession").length);
	const writes = () => page.evaluate(() => window.calls.filter(op => !/^(list|get|events|cancel)/.test(op)));
	const question = rows.filter({ hasText: "Answer question" });
	for (const [width, height] of [[351, 758], [692, 716]]) {
		await page.setViewportSize({ width, height });
		await page.evaluate(() => sessionStorage.clear());
		await page.reload();
		const shot = name => capture(["attention", before ? "main" : "fixed", width, name].join("-"));
		await button(/^Choose view · Tasks/).tap();
		await button("Needs you").tap();
		await empty.waitFor();
		async function refresh(name, control, order, manual) {
			await control.focus();
			await observeControl(control);
			const state = () => page.evaluate(() => {
				const point = window.tapPoint();
				return { rows: document.querySelectorAll(".master .task-row").length,
					empty: !!document.querySelector(".tasks-clear, .inbox-empty"),
					top: document.querySelector(".master .reading").scrollTop,
					y: point.y, focus: point.focus && point.enabled };
			});
			const initial = await state();
			const count = await reads();
			await shot(name + "-before");
			await hold(order, manual);
			const during = await state();
			console.log(width, name, { initial, during });
			await shot(name + "-during");
			for (const key of order) {
				if (!before) assert.deepEqual(await state(), initial);
				await release(key);
				await settle(page);
			}
			await shot(name + "-after");
			if (!before) {
				assert.deepEqual(await state(), initial);
				assert.deepEqual(await page.evaluate(() => window.tapTrace), { changes: [], clicks: 0 });
			}
			assert.equal(await reads() - count, manual === "Inbox" ? 2 : order.length);
		}
		await refresh("empty", empty, [queue, tasks, inbox]);
		if (!before) {
			const initial = await reads();
			await observeControl(empty);
			await hold([tasks, queue, inbox], "tasks");
			await coordinateTap(page);
			await button(/^Choose view · Tasks/).waitFor();
			await release(inbox);
			await release(queue);
			await release(tasks);
			assert.equal(await reads() - initial, 3);
			await button(/^Choose view · Tasks/).tap();
			await button("Needs you").tap();
			await empty.waitFor();
		}
		await page.evaluate(() => window.attention.mode = "blocked");
		await pull(page, "tasks");
		await blocker.waitFor();
		await settle(page);
		assert.equal(await rows.count(), 1);
		await refresh("blocker", blocker, [inbox, tasks, queue], "tasks");
		await page.evaluate(() => window.attention.mode = "child");
		await pull(page, "tasks");
		await child.waitFor();
		assert.equal(await rows.count(), 2);
		await shot("task");
		await observeControl(child);
		const count = await reads();
		await hold([inbox]);
		const opened = await details();
		await coordinateTap(page);
		await release(inbox);
		const card = page.locator(".request.pending");
		await card.waitFor();
		await settle(page);
		assert.equal(await details() - opened, 1);
		assert.equal(await reads() - count, 3);
		const recipient = await page.evaluate(() => window.attention.conversations);
		await shot("conversation");
		console.log(width, "task tap", recipient);
		if (!before) {
			assert.deepEqual(recipient, [["field", undefined], ["field", 3]]);
			assert.match(await button(/^Choose view/).getAttribute("aria-label"), /Child · field/);
			assert.ok(await card.evaluate(el => {
				const box = el.getBoundingClientRect(), pane = el.closest(".reading").getBoundingClientRect();
				return el.closest("[data-anchor]").dataset.anchor === "permit" && box.top >= pane.top - 1 && box.bottom <= pane.bottom;
			}));
			assert.equal(await field.evaluate(el => el === document.activeElement), false);
			assert.equal(await field.inputValue(), width === 351 ? "" : "Child draft");
			await field.fill("Child draft");
			if (width === 692) {
				await button("More").tap();
				await button("Show list").tap();
				assert.equal(await child.getAttribute("aria-pressed"), "true");
				await page.setViewportSize({ width: 351, height: 758 });
				await settle(page);
			}
		}
		await back();
		await child.waitFor();
		assert.ok(await child.evaluate(el => el === document.activeElement));
		await page.setViewportSize({ width, height });
		if (!before) {
			const previous = await details();
			await observeControl(child);
			await page.evaluate(() => window.attention.mode = "lead");
			await hold([inbox]);
			await dispatchTouch(page, async () => {
				await release(inbox);
				await question.waitFor();
			});
			await page.getByText(/That destination changed/).waitFor();
			assert.equal(await details(), previous);
			assert.equal(await page.locator(".chat").count(), 0);
			await question.tap();
			await page.getByText("Which crossing should I mark?").waitFor();
			assert.equal(await field.evaluate(el => el === document.activeElement), false);
			assert.equal(await field.inputValue(), width === 351 ? "" : "Lead draft");
			await field.fill("Lead draft");
			await back();
			await page.evaluate(long => { Object.assign(window.attention, { mode: "child", long }); }, width === 692);
			await pull(page, "tasks");
			await child.waitFor();
			await child.scrollIntoViewIfNeeded();
			await settle(page);
			const scroll = () => page.locator(".master .reading").evaluate(el => el.scrollTop);
			const top = await scroll();
			if (width === 692) {
				assert.ok(top > 0);
				await child.focus();
				await observeControl(child);
				await hold([inbox, tasks, queue]);
				await coordinateTap(page, async () => {
					for (const op of [tasks, inbox, queue]) {
						await release(op);
						await settle(page);
						assert.equal(await scroll(), top);
						assert.ok(await child.evaluate(el => el === document.activeElement));
					}
				});
			} else await child.tap();
			await card.waitFor();
			assert.equal(await field.evaluate(el => el === document.activeElement), false);
			assert.equal(await field.inputValue(), "Child draft");
			assert.deepEqual(await writes(), []);
			if (width === 351) {
				await button("Allow once").tap();
				const confirmation = page.getByRole("dialog");
				await confirmation.getByText("node verify.mjs markers.json").waitFor();
				assert.deepEqual(await writes(), []);
				await confirmation.getByRole("button", { name: "Allow once", exact: true }).tap();
				await button("Permission · Resolved").waitFor();
				assert.deepEqual(await writes(), ["resolveSessionConversationApproval"]);
				assert.deepEqual(await page.evaluate(() => window.teamWrites), ["allow"]);
			}
			await back();
			if (width === 692) {
				await settle(page);
				assert.equal(await scroll(), top);
				assert.ok(await child.evaluate(el => el === document.activeElement));
				console.log(width, "scrolled list restored", top);
				const prior = await details();
				await observeControl(child);
				await page.evaluate(() => window.attention.mode = "blocked");
				await hold([inbox]);
				await dispatchTouch(page, async () => {
					await release(inbox);
					await child.waitFor({ state: "detached" });
				});
				assert.equal(await details(), prior);
				assert.equal(await rows.count(), 15);
				assert.equal(await page.locator(".chat").count(), 0);
			}
		}
		await page.evaluate(() => Object.assign(window.attention, { mode: "empty", long: false }));
		await pull(page, "tasks");
		await empty.waitFor();
		await drawer(button);
		await button(/^Inbox/).tap();
		await page.getByText("All caught up", { exact: true }).waitFor();
		await refresh("inbox", page.getByRole("region", { name: "Needs you" }), [inbox], "Inbox");
		assert.deepEqual(await writes(), !before && width === 351 ? ["resolveSessionConversationApproval"] : []);
		console.log(width, "writes", await writes());
	}
}
