import assert from "node:assert/strict";
import { checkJump, reach } from "./screen-space.mjs";
import { writeFile } from "node:fs/promises";
import { join } from "node:path";

// Record variable costs for comparison. Gate the amount of work, independently of CPU speed.
export async function checkBudget({ page, button, capture, before, cover, unfold }) {
	const metrics = await page.context().newCDPSession(page);

	const report = await page.evaluate(() => ({ startupMs: Math.round(performance.now()), startup: [...window.calls] }));
	const measure = async (label, region) => {
		const pane = page.getByRole("region", { name: region, exact: true });
		await metrics.send("HeapProfiler.collectGarbage");
		const heap = (await metrics.send("Runtime.getHeapUsage")).usedSize;
		const sample = await pane.evaluate(async el => {
			const frame = () => new Promise(done => requestAnimationFrame(done));
			const rows = el.querySelectorAll("[data-anchor]").length;
			const distance = el.scrollHeight - el.clientHeight;
			const start = performance.now();
			const reads = window.calls.length;
			let rects = 0;
			const rect = Element.prototype.getBoundingClientRect;
			Element.prototype.getBoundingClientRect = function() {
				if (this.hasAttribute("data-anchor")) rects++;
				return rect.call(this);
			};
			try {
				for (let i = 0; i <= 24; i++) {
					el.scrollTop = distance * i / 24;
					await frame();
				}
				await frame();
				return { rows, distance, rects, reads: window.calls.length - reads, scrollMs: Math.round(performance.now() - start) };
			} finally { Element.prototype.getBoundingClientRect = rect; }
		});
		report[label] = { ...sample, heap, nodes: await page.locator("*").count() };
		assert.ok(sample.distance > 0 && sample.rects > 0);
	};
	await button(/River Atlas/).click();
	await button(/Survey creek/).click();
	if (before) await button("Chat").click();
	const editor = page.getByRole("textbox", { name: before ? "Message" : /^Message / });
	await editor.fill("Use the northern footbridge.");
	await editor.press("Control+Home");
	await editor.press("Shift+ArrowRight");
	const prefix = before ? "before-" : "after-";
	for (const [name, width, height, scale] of [["compact", 360, 275, 1.4], ["expanded", 920, 350, 1]]) {
		await page.setViewportSize({ width, height });
		await page.evaluate(scale => {
			window.aoWindow = { scale, ime: true };
			window.dispatchEvent(new Event("ao-window"));
		}, scale);
		await page.waitForFunction(() => document.querySelector(".ime"));
		await page.evaluate(() => new Promise(done => requestAnimationFrame(() => requestAnimationFrame(done))));
		await capture(prefix + name);
		const field = await editor.boundingBox();
		const send = await button("Queue message").boundingBox();
		report[name] = { fieldBottom: Math.round(field.y + field.height), actionBottom: Math.round(send.y + send.height), height };
		if (!before) {
			await reach(editor, button("Attach files"), button("Queue message"));
			assert.ok(field.y >= 0 && send.y + send.height <= height && send.height >= 48);
			assert.deepEqual(await editor.evaluate(el => [el === document.activeElement, el.selectionStart, el.selectionEnd]), [true, 0, 1]);
		}
	}
	if (!before) {
		// Query by accessible name, then walk the actual keyboard order.
		async function checkFocus(name) {
			const action = button(name);
			assert.ok(await action.evaluate(el => el === document.activeElement), name);
			assert.ok(await action.evaluate(el => el.matches(":focus-visible") && getComputedStyle(el).outlineStyle !== "none"));
			const box = await action.boundingBox();
			assert.ok(box.width >= 48 && box.height >= 48, name);
		}
		await page.keyboard.press("Shift+Tab");
		await checkFocus("Attach files");
		await editor.press("Tab");
		await checkFocus("Queue message");
		await button("More").press("Enter");
		await button("Expand reply").press("Shift+Tab");
		assert.equal(await button("Steer current turn").count(), 0);
		await checkFocus("Interrupt response");
		await page.keyboard.press("Escape");
	}
	await cover();
	await page.evaluate(() => {
		window.aoWindow = { scale: 1, ime: false };
		window.dispatchEvent(new Event("ao-window"));
	});
	for (let i = 156; i >= 0; i -= 12) {
		await button("Earlier messages").click();
		await page.locator('[data-anchor="m' + i + '"]').waitFor();
	}
	// Wait for the active-turn poll to observe completion before measuring
	// scroll work. Otherwise its next read can land inside the sample.
	await page.evaluate(() => window.finishTurn());
	await button("Send message").waitFor();
	await measure("chat", "Conversation");
	if (!before) await checkJump(page, page.getByRole("region", { name: "Conversation" }), button);
	if (!before) {
		await page.evaluate(() => window.inspection());
		const group = page.locator(".step-group");
		await group.waitFor();
		assert.ok(await group.locator("*").count() < 12);
		await button(/^64 steps/).tap();
		assert.equal(await group.locator(".step").count(), 64);
		assert.equal(await group.locator("pre").count(), 0);
		assert.equal(await page.evaluate(() => window.calls.filter(op => op === "getSessionMemoryContext").length), 1);
		await button(/^64 steps/).tap();
		assert.equal(await group.locator(".step").count(), 0);
		await button("More").click();
		await button("Menu").click();
	}
	await button("Queue").click();
	if (!before) {
		await button("Menu").click();
		await button("Settings").click();
	} else await button("Appearance").click();
	await page.getByLabel("Light").check();
	if (before) await page.keyboard.press("Escape");
	else await page.evaluate(() => window.aoBack());
	await capture(prefix + "light");
	if (!before) await button(/^Choose view/).click();
	await button("History").click();
	for (let i = 0; i < 4; i++) await button(/Show more/).click();
	await measure("queue", "Queue briefs");
	await unfold();
	await page.evaluate(() => { window.calls.length = 0; window.burstEvents(); });
	await page.waitForFunction(() => ["getProjectWorkQueue", "listProjects", "getInbox"].every(op => window.calls.includes(op)));
	report.burst = await page.evaluate(() => window.calls);
	console.log(JSON.stringify(report));
	if (process.env.AO_CAPTURE) {
		const counts = calls => Object.fromEntries([...new Set(calls)].map(op => [op, calls.filter(call => call === op).length]));
		await writeFile(join(process.env.AO_CAPTURE, prefix + "metrics.json"), JSON.stringify({
			...report, startup: counts(report.startup), burst: counts(report.burst),
		}, null, 2));
	}
	assert.deepEqual(report.burst.sort(), ["getInbox", "getProjectWorkQueue", "listProjects"]);
	assert.equal(report.chat.rows, 180);
	assert.equal(report.queue.rows, before ? 151 : 150); // Search moved to the header. Still 150 of 961 history entries.
	if (!before) for (const sample of [report.chat, report.queue]) {
		// One binary search and one offset read per step, allowing a final reflow.
		assert.ok(sample.rects <= 26 * (Math.ceil(Math.log2(sample.rows + 1)) + 1));
	}
	assert.equal(report.chat.reads, 0);
	assert.equal(report.queue.reads, 0);
	assert.equal(report.startup.filter(op => op === "events").length, 1);
	assert.equal(report.startup.filter(op => op === "listProjects").length, 1);
	// Detect a second retained copy of the entire screen. CDP heap figures
	// are diagnostic only, as V8 and collection policies differ by host.
	assert.ok(report.chat.nodes < 2 * 2126 && report.queue.nodes < 2 * 1271);
	assert.deepEqual(await page.evaluate(() => [window.editorLab.actions, window.chatWrites]), [[], []]);
}
