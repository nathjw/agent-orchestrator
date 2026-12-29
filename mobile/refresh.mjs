import { drawer } from "./screen-space.mjs";
import assert from "node:assert/strict";
import { settle } from "./screen-space.mjs";

// Observe the original node, including transient toggles that a locator
// would silently wait out. Stop counting passive changes on activation.
export async function observeControl(locator) {
	await locator.scrollIntoViewIfNeeded();
	await locator.evaluate(node => {
		const focus = document.activeElement;
		const label = node.ariaLabel || node.textContent;
		const path = [];
		for (let el = node; el; el = el.parentElement) path.push(el);
		const trace = window.tapTrace = { changes: [], clicks: 0 };
		const observer = new MutationObserver(records => {
			for (const r of records) {
				if (r.type === "attributes" && path.includes(r.target))
					trace.changes.push([r.attributeName, r.oldValue, r.target.getAttribute(r.attributeName)]);
				if ([...r.removedNodes].some(el => path.includes(el))) trace.changes.push("removed");
			}
		});
		observer.observe(document.body, { subtree: true, childList: true, attributeOldValue: true,
			attributeFilter: ["disabled", "aria-disabled", "inert", "hidden", "aria-hidden"] });
		node.addEventListener("click", () => { observer.disconnect(); trace.clicks++; }, true);
		window.tapPoint = () => {
			const rect = node.getBoundingClientRect();
			const x = rect.x + rect.width / 2, y = rect.y + rect.height / 2;
			return { x, y, focus: focus === document.activeElement, hit: node.contains(document.elementFromPoint(x, y)),
				enabled: label === (node.ariaLabel || node.textContent) && node.isConnected && !node.closest(':disabled, [aria-disabled="true"], [inert]') };
		};
	});
}

export async function dispatchTouch(page, during) {
	const { x, y, focus, hit, enabled } = await page.evaluate(() => window.tapPoint());
	assert.ok(focus && hit && enabled, JSON.stringify({ x, y, focus, hit, enabled }));
	const input = await page.context().newCDPSession(page);
	await input.send("Input.dispatchTouchEvent", { type: "touchStart", touchPoints: [{ x, y }] });
	await during();
	await input.send("Input.dispatchTouchEvent", { type: "touchEnd", touchPoints: [] });
	await input.detach();
	await settle(page);
}

export async function coordinateTap(page, during = () => {}) {
	await dispatchTouch(page, during);
	assert.deepEqual(await page.evaluate(() => window.tapTrace), { changes: [], clicks: 1 });
}

export async function checkRefresh({ page, button, before, capture, metrics }) {
	const hold = op => page.evaluate(key => window.holdNext(key), op);
	const held = op => page.waitForFunction(key => window.held.has(key), op);
	const release = op => page.evaluate(key => window.held.get(key)(), op);
	const unrelated = () => page.evaluate(() => window.unrelated());
	const count = op => page.evaluate(key => window.calls.filter(c => c === key).length, op);
	const field = page.getByRole("textbox", { name: /^Message/ });
	const draft = "Keep the ford closed.";
	async function open(queue = false) {
		await page.setViewportSize({ width: 351, height: 758 });
		await drawer(button);
		await button(queue ? "Queue" : "Tasks").tap();
		if (queue) {
			await page.locator('[data-anchor="contrast"]').tap();
			if (!before) await button("More").tap();
		}
		else await page.locator(".master .task-row").filter({ hasText: "Survey creek crossings" }).tap();
	}
	async function reset() {
		await page.evaluate(() => sessionStorage.clear());
		await page.reload();
	}
	async function probe(name, action) {
		const control = button(name);
		await page.waitForFunction(label => [...document.querySelectorAll("button")].some(b =>
			(b.ariaLabel || b.textContent.trim()) === label && !b.disabled), name);
		await settle(page);
		await observeControl(control);
		await hold("listProjects");
		await unrelated();
		await held("listProjects");
		await capture((before ? "before-" : "after-") + name.split(" ")[0]);
		if (before) {
			assert.ok(await control.isDisabled());
			const { x, y } = await page.evaluate(() => window.tapPoint());
			await page.touchscreen.tap(x, y);
			await settle(page);
			assert.equal(await page.evaluate(() => window.tapTrace.clicks), 0);
			console.log(name, await page.evaluate(() => window.tapTrace));
			await release("listProjects");
			// A separate, quiet tap opens the next baseline screen.
			if (name === "Review") await control.tap();
			return;
		}
		await action?.();
		await coordinateTap(page, unrelated);
		console.log(name, await page.evaluate(() => window.tapTrace));
	}
	for (const busy of [false, true]) {
		if (!busy) await page.evaluate(() => window.finishTurn());
		await open();
		await field.fill(draft);
		const name = busy ? "Queue message" : "Send message";
		await probe(name, async () => {
			await page.evaluate(() => {
				for (let n = 0; n < 21; n++) window.unrelated();
				window.ordered("lab-0", "river-199");
			});
			if (busy) {
				await page.setViewportSize({ width: 692, height: 457 });
				await metrics(true);
				await page.evaluate(() => { window.burst(); window.ordered("lab-0", "river-200"); });
				await page.getByText(/Checking the signs… 0 1 2/).waitFor();
			}
			assert.equal(await count("listProjects"), 2);
			assert.equal(await count("events"), 1);
			await hold("getSession");
		});
		if (!before) {
			await held("getSession");
			if (busy) await page.evaluate(() => window.ordered("lab-0", "river-200"));
			await unrelated();
			await release("getSession");
			await page.waitForFunction(() => window.chatWrites.length > 0);
			const writes = await page.evaluate(() => window.chatWrites);
			assert.equal(writes.length, 1);
			assert.equal(writes[0].op, "sendSessionConversationMessage");
			assert.deepEqual(writes[0].args, { sessionId: "river-200", text: draft, clientMessageId: writes[0].args.clientMessageId });
			assert.ok(writes[0].args.clientMessageId);
			await release("listProjects");
			await page.waitForFunction(() => window.calls.filter(op => op === "listProjects").length === 3);
			assert.equal(await count("events"), 1);
			console.log(name, "1 write to river-200, 1 stream, 3 project reads including startup");
		}
		await reset();
	}
	await open(true);
	await probe("Review", async () => {
		await hold("getProjectWorkQueue");
		await page.evaluate(() => window.ordered("lab-0"));
		await held("getProjectWorkQueue");
	});
	if (!before) await release("getProjectWorkQueue");
	await page.getByRole("dialog", { name: "Approve this work?" }).waitFor();
	assert.equal(await count("editWorkQueueItem"), 0);
	if (!before) await release("listProjects");
	await probe("Mark pending", () => hold("getWorkQueueItem"));
	if (before) return;
	await held("getWorkQueueItem");
	await unrelated();
	await release("getWorkQueueItem");
	await page.waitForFunction(() => window.editorLab.writes.length > 0);
	const edits = await page.evaluate(() => window.editorLab.writes);
	assert.equal(edits.length, 1);
	assert.equal(edits[0].scope.owner, "contrast");
	assert.equal(edits[0].body.revision, 3);
	assert.equal(edits[0].body.draft, false);
	console.log("1 edit to contrast, revision 3, draft=false");
	await reset();
	await open();
	await field.fill(draft);
	await hold("getSession");
	await observeControl(button("Queue message"));
	await coordinateTap(page);
	await held("getSession");
	await page.evaluate(() => window.replaceHost());
	await page.waitForFunction(() => window.requests.some(r => r.op === "listProjects" && r.handle.startsWith("c")));
	await release("getSession");
	await settle(page);
	assert.equal(await count("sendSessionConversationMessage"), 0);
	assert.equal(await count("events"), 2);
	console.log("Host replacement during preflight: 0 writes, one stream per connection");
}

// Wait for initial eligibility only. From the first event through touchEnd
// the original control must remain live, even with bridge replies withheld.
export async function tapDuringRefresh(page, control, passive, preflight, session = "river-200") {
	await control.click({ trial: true });
	await observeControl(control);
	await page.evaluate(ops => {
		for (const op of ops) window.holdNext(op);
		window.ordered("lab-0");
	}, passive);
	await page.waitForFunction(ops => ops.every(op => window.held.has(op)), passive);
	if (preflight) await page.evaluate(op => window.holdNext(op), preflight);
	await coordinateTap(page, () => page.evaluate(() => {
		window.ordered("lab-0", "river-199");
		window.unrelated();
	}));
	if (preflight) {
		await page.waitForFunction(op => window.held.has(op), preflight);
		await page.evaluate(([op, session]) => {
			window.ordered("lab-0", session);
			window.held.get(op)();
		}, [preflight, session]);
	}
	await page.evaluate(ops => { for (const op of ops) window.held.get(op)(); }, passive);
	console.log("Held", passive.join(", "), preflight ?? "", await page.evaluate(() => window.tapTrace));
}
