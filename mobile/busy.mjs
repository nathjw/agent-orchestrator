import { drawer } from "./screen-space.mjs";
import assert from "node:assert/strict";
import { coordinateTap, dispatchTouch, observeControl } from "./refresh.mjs";
import { settle } from "./screen-space.mjs";

export async function checkBusy({ page, button, before, capture, metrics, back }) {
	const hold = op => page.evaluate(key => window.holdNext(key), op);
	const held = op => page.waitForFunction(key => window.held.has(key), op);
	const release = op => page.evaluate(key => window.held.get(key)(), op);
	const conversation = "getSessionConversation";
	const pane = page.getByRole("region", { name: "Conversation" });
	const field = page.getByRole("textbox", { name: /^Message/ });
	const draft = "Keep the ford closed.";
	const pages = () => page.evaluate(() => window.requests.filter(r => r.op === "getSessionConversation" && r.args.beforeSequence).map(r => r.args));
	await page.setViewportSize({ width: 351, height: 758 });
	await drawer(button);
	await button("Tasks").tap();
	await page.locator(".master .task-row").filter({ hasText: "Survey creek crossings" }).tap();
	await field.fill(draft);
	await pane.evaluate(el => { el.scrollTop = 0; });
	await button("Jump to latest").waitFor();
	const earlier = button("Earlier messages");
	await observeControl(earlier);
	await hold(conversation);
	await held(conversation);
	await settle(page);
	await capture((before ? "before" : "after") + "-history");
	if (before) {
		const point = await page.evaluate(() => window.tapPoint());
		assert.equal(point.enabled, false);
		assert.ok(await button("Queue message").isEnabled());
		await page.touchscreen.tap(point.x, point.y);
		await settle(page);
		console.log(point, await page.evaluate(() => window.tapTrace), await pages());
		assert.deepEqual(await pages(), []);
		assert.equal(await page.evaluate(() => window.tapTrace.clicks), 0);
		await release(conversation);
		await back();
		for (const [op, control] of [["listSessions", button("Load more")], ["attention", button(/Load more requests/)]]) {
			if (op === "attention") {
				await drawer(button);
				await button(/^Inbox ·/).tap();
			}
			await observeControl(control);
			await hold(op);
			await page.evaluate(() => window.ordered("lab-0"));
			await held(op);
			await settle(page);
			await capture("before-" + op);
			assert.equal(await page.evaluate(() => window.tapPoint().enabled), false);
			await release(op);
		}
		return;
	}
	const events = () => page.evaluate(() => {
		window.unrelated();
		window.ordered("lab-0", "river-199");
		window.ordered("lab-0", "river-200");
	});
	async function touch(control, during = events) {
		await observeControl(control);
		await coordinateTap(page, during);
	}
	const anchor = id => pane.locator('[data-anchor="m' + id + '"]').evaluate(el =>
		Math.round(el.getBoundingClientRect().top - el.closest(".reading").getBoundingClientRect().top));
	await hold("listProjects");
	for (const [oldest, first] of [[168, "history"], [156, conversation]]) {
		if (oldest === 156) {
			await page.evaluate(() => window.burst());
			await pane.evaluate(el => { el.scrollTop = 0; });
			await settle(page);
			await observeControl(earlier);
			await hold(conversation);
			await held(conversation);
		}
		const offset = await anchor(oldest);
		await hold("history");
		await coordinateTap(page, events);
		await held("history");
		await release(first);
		const added = pane.locator('[data-anchor="m' + (oldest - 12) + '"]');
		if (first === "history") await added.waitFor();
		else {
			await pane.getByText(/97 98 99/).waitFor();
			assert.equal(await added.count(), 0);
		}
		await release(first === "history" ? conversation : "history");
		await added.waitFor();
		await settle(page);
		assert.equal(await anchor(oldest), offset);
		assert.deepEqual(await pane.locator("[data-sequence]").evaluateAll(rows => rows.map(r => +r.dataset.sequence)),
			Array.from({ length: 180 - oldest + 12 }, (_, i) => oldest - 11 + i));
		console.log(first, "first, original offset", offset, await page.evaluate(() => window.tapTrace));
	}
	assert.deepEqual(await pages(), [169, 157].map(beforeSequence => ({ sessionId: "river-200", beforeSequence, limit: 12 })));
	await held("listProjects");
	await touch(button("Jump to latest"));
	await page.evaluate(() => {
		window.holdNext("getSessionConversation");
		window.inspectionUpdate();
	});
	const report = button("Read the field report");
	await observeControl(report);
	await held(conversation);
	await coordinateTap(page, async () => {
		await events();
		await release(conversation);
		await pane.getByText("Review in progress.").waitFor();
		await settle(page);
	});
	await page.getByRole("dialog", { name: /Field report.md/ }).getByText(/Revision 3/).waitFor();
	await back();
	await field.focus();
	await page.setViewportSize({ width: 692, height: 457 });
	await metrics(true);
	assert.equal(await field.evaluate(el => el === document.activeElement), true);
	await page.setViewportSize({ width: 692, height: 716 });
	await metrics(false);
	await page.setViewportSize({ width: 351, height: 758 });
	await settle(page);
	if (!await button("Menu").isVisible()) await touch(button("More"));
	await touch(button("Menu"));
	await touch(button("Queue"));
	await touch(page.locator('[data-anchor="contrast"]'));
	await touch(button("More"));
	await button("Review").waitFor();
	const move = button("Move to lane or position");
	await move.focus();
	await observeControl(move);
	const queue = "getProjectWorkQueue", item = "getWorkQueueItem";
	await hold(queue);
	await hold(item);
	await page.evaluate(() => window.ordered("lab-0"));
	await held(queue);
	await held(item);
	await coordinateTap(page, async () => {
		await events();
		await release(item);
		await settle(page);
	});
	await page.getByRole("dialog", { name: "Move work item" }).waitFor();
	await back();
	await touch(button("More"));
	await touch(button("Review"));
	const review = page.getByRole("dialog", { name: "Approve this work?" });
	await review.waitFor();
	assert.match(await review.getByLabel("Brief to send").textContent(), /^Check each crossing/);
	await release("listProjects");
	await hold(item);
	await touch(button("Mark pending"));
	await held(item);
	await page.evaluate(() => window.unrelated());
	await release(item);
	await button(/^Choose view · Work item .*Revision 4/).waitFor();
	await release(queue);
	if (!await button("Menu").isVisible()) await touch(button("More"));
	await touch(button("Menu"));
	await touch(button("Tasks"));
	await touch(page.locator(".master .task-row").filter({ hasText: "Survey creek crossings" }));
	await field.waitFor();
	assert.equal(await field.inputValue(), draft);
	const verify = () => page.evaluate(() => ({
		edits: window.editorLab.writes.map(w => [w.scope.owner, w.body.revision, w.body.draft]),
		chat: window.chatWrites, moves: window.editorLab.actions, models: window.modelWrites,
		reports: window.requests.filter(r => r.op === "previewVersion").map(r => r.args.path),
		streams: window.calls.filter(op => op === "events").length,
	}));
	const expected = { edits: [["contrast", 3, false]], chat: [], moves: [], models: [], reports: ["Field report.md"], streams: 1 };
	assert.deepEqual(await verify(), expected);
	console.log("Chat → report → Queue → Move → Review → Mark pending → Chat", await verify());
	await touch(button("Back"));
	const more = button("Load more");
	await observeControl(more);
	await hold("listSessions");
	await events();
	await held("listSessions");
	await capture("after-listSessions");
	await coordinateTap(page);
	await release("listSessions");
	await page.getByText("Survey route 79", { exact: true }).waitFor();
	assert.equal(await page.locator(".master .task-row").count(), 80);
	assert.equal(await page.evaluate(() => window.requests.filter(r => r.op === "listSessions" && r.args.cursor === "40").length), 1);
	if (!await button("Menu").isVisible()) await touch(button("More"));
	await touch(button("Menu"));
	await touch(button(/^Inbox ·/));
	const requests = button(/Load more requests/);
	const reads = () => page.evaluate(() => window.requests.filter(r => r.op === "getInbox" && r.args.view === "attention").map(r => r.args.page));
	const details = () => page.evaluate(() => window.requests.filter(r => r.op === "getSession").map(r => r.args.sessionId));
	const priorDetails = await details();
	await observeControl(requests);
	await hold("attention");
	await page.evaluate(() => window.extraRequests = 1);
	await events();
	await held("attention");
	await capture("after-attention");
	const priorReads = await reads();
	const point = await page.evaluate(() => window.tapPoint());
	await dispatchTouch(page, async () => {
		await release("attention");
		const inserted = page.locator(".inbox-row").nth(1);
		await inserted.waitFor();
		await settle(page);
		assert.ok(await inserted.evaluate((el, { x, y }) => el.contains(document.elementFromPoint(x, y)), point));
	});
	assert.deepEqual(await details(), priorDetails);
	assert.deepEqual(await page.evaluate(() => window.tapTrace), { changes: [], clicks: 1 });
	await page.locator(".inbox-row").nth(2).waitFor();
	assert.deepEqual(await reads(), [...priorReads, 1, 2]);
	assert.deepEqual(await details(), priorDetails);
	const refresh = button("Refresh Inbox");
	await refresh.focus();
	await observeControl(refresh);
	await hold("attention");
	await events();
	await held("attention");
	const start = await reads();
	await page.keyboard.press("Enter");
	await settle(page);
	assert.deepEqual(await page.evaluate(() => window.tapTrace), { changes: [], clicks: 1 });
	assert.deepEqual(await reads(), start);
	await release("attention");
	await settle(page);
	assert.deepEqual(await reads(), [...start, 2]);
	await observeControl(requests);
	await hold("attention");
	await page.evaluate(() => window.extraRequests = 2);
	await events();
	await held("attention");
	const beforeRemoval = await reads();
	await dispatchTouch(page, async () => {
		await release("attention");
		await requests.waitFor({ state: "detached" });
		await page.locator(".inbox-row").nth(3).waitFor();
	});
	await page.getByText(/That destination changed/).waitFor();
	assert.deepEqual(await reads(), [...beforeRemoval, 2]);
	assert.deepEqual(await details(), priorDetails);
	console.log("Tasks 80 rows, moved Inbox paging opened page 2 once, removed paging opened no detail, Enter shared the Inbox read");
	await page.evaluate(() => window.extraRequests = 1);
	if (!await button("Menu").isVisible()) await touch(button("More"));
	await touch(button("Menu"));
	await touch(button("Tasks"));
	await touch(button(/^Choose view/));
	await touch(button("Needs you"));
	const second = page.locator(".master .task-row").filter({ hasText: "Add elevation profiles" });
	const checkMore = button("Check more requests");
	await checkMore.waitFor();
	await observeControl(checkMore);
	await page.evaluate(() => window.extraRequests = 2);
	await hold("attention");
	await events();
	await held("attention");
	// Let the first page through, then remove paging with the second response mid-touch.
	await hold("attention");
	await release("attention");
	await held("attention");
	const taskReads = await reads();
	assert.equal(taskReads.at(-1), 2);
	const down = await page.evaluate(() => window.tapPoint());
	await dispatchTouch(page, async () => {
		await release("attention");
		await checkMore.waitFor({ state: "detached" });
		await settle(page);
		assert.ok(await second.evaluate((el, { x, y }) => el.contains(document.elementFromPoint(x, y)), down));
	});
	assert.deepEqual(await details(), priorDetails);
	assert.deepEqual(await reads(), taskReads);
	await page.getByText(/That destination changed/).waitFor();
	assert.ok(await second.isVisible());
	console.log("Tasks → Needs you removed Check more requests during touch, no task opened");
	await touch(button("Clear filters"), () => {});
	await second.scrollIntoViewIfNeeded();
	await page.getByRole("region", { name: "Task list" }).evaluate(el => { el.scrollTop = 0; });
	await settle(page);
	await observeControl(second);
	await hold("listSessions");
	const original = await second.boundingBox();
	await page.evaluate(() => window.finishFirst(true));
	await held("listSessions");
	await dispatchTouch(page, async () => {
		await release("listSessions");
		await settle(page);
		assert.deepEqual(await second.boundingBox(), original);
	});
	await button(/^Choose view · Add elevation profiles/).waitFor();
	await touch(button("Back"), () => {});
	await second.waitFor();
	const firstTitle = page.locator(".task-row strong").first();
	await firstTitle.filter({ hasText: "Add elevation profiles" }).waitFor();
	await page.evaluate(() => window.finishFirst(false));
	await firstTitle.filter({ hasText: "Survey creek crossings" }).waitFor();
	await settle(page);
	await observeControl(second);
	await hold("listSessions");
	const prior = await details();
	await page.evaluate(() => window.removeFirst());
	await held("listSessions");
	await coordinateTap(page, async () => {
		await release("listSessions");
		await page.getByText("Survey creek crossings", { exact: true }).waitFor({ state: "hidden" });
	});
	await button(/^Choose view · Add elevation profiles/).waitFor();
	assert.deepEqual(await details(), [...prior, "river-199"]);
	await touch(button("Back"), () => {});
	await second.waitFor();
	assert.equal(await second.evaluate(el => document.activeElement === el), true);
	await observeControl(second);
	await hold("listSessions");
	await page.evaluate(() => window.removeFirst());
	await held("listSessions");
	await dispatchTouch(page, async () => {
		await release("listSessions");
		await second.waitFor({ state: "detached" });
	});
	await page.getByText(/That destination changed/).waitFor();
	assert.deepEqual(await details(), [...prior, "river-199"]);
	console.log("Moved river-199 opened once, removed river-199 did not open river-198");

	// New connection during a held read: a late page must not repopulate
	// the new host, even with the same task ID and conversation.
	await page.evaluate(() => sessionStorage.clear());
	await page.reload();
	await drawer(button);
	await button("Tasks").tap();
	await page.locator(".master .task-row").filter({ hasText: "Survey creek crossings" }).tap();
	await field.fill(draft);
	await hold("history");
	await touch(earlier);
	await held("history");
	await page.evaluate(() => window.replaceHost());
	await page.waitForFunction(() => window.requests.some(r => r.op === "listProjects" && r.handle.startsWith("c")));
	await button(/River Atlas/).tap();
	await page.locator(".master .task-row").filter({ hasText: "Survey creek crossings" }).tap();
	await field.waitFor();
	await release("history");
	await settle(page);
	assert.equal(await field.inputValue(), "");
	assert.equal(await page.locator('[data-anchor="m156"]').count(), 0);
	assert.deepEqual(await verify(), { ...expected, edits: [], reports: [], streams: 2 });
	console.log("Replaced host, late history reply ignored, 0 writes");
}
