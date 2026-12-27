import assert from "node:assert/strict";

// Compare the same production bridge fixtures with the base bundle. Count
// only the intersection with the real viewport, never the scroll extent.
export async function checkNavigation({ page, button, before, capture, back }) {
	const settle = () => page.evaluate(async () => {
		await document.fonts.ready;
		await new Promise(done => requestAnimationFrame(() => requestAnimationFrame(done)));
	});
	async function resize(width, height, scale = 1, ime = false, hinge = null) {
		await page.setViewportSize({ width, height });
		await page.evaluate(metrics => {
			window.aoWindow = metrics;
			window.dispatchEvent(new Event("ao-window"));
		}, { scale, ime, hinge });
		await settle();
	}
	const screenshot = async name => {
		await settle();
		const { width, height } = page.viewportSize();
		await capture("navigation-" + (before ? "before-" : "after-") + name + "-" + width + "-" + height);
	};
	const sizes = [[351, 758], [692, 716]];
	await button(/River Atlas/).click();
	const task = page.locator(".master .task-row").first();
	await task.waitFor();
	for (const size of sizes) {
		await resize(...size);
		await measure("Tasks", task, before);
		await screenshot("tasks");
	}
	if (!before) {
		await resize(320, 680, 1.4);
		assert.equal(await button("New task").count(), 0);
		await button("More").click();
		await button("New task").click({ trial: true });
		await back();
		await button("Search").click();
		await page.getByLabel("Search tasks").fill("Survey");
		await back();
		assert.ok(await button("Search").evaluate(el => el === document.activeElement));
		await button("Clear filters").click();
		await resize(692, 716);
	}
	await task.click();
	const input = page.getByRole("textbox", { name: before ? "Message" : /^Message / });
	await input.fill("Use the footbridge.");
	const chat = page.getByRole("region", { name: "Conversation" });
	for (const [width, height] of [...sizes, [692, 457], [320, 680]]) {
		await resize(width, height, 1, height === 457);
		await measure("Chat", chat, before);
		await screenshot("chat");
		if (!before) {
			assert.equal(await input.getAttribute("aria-label"), "Message Codex · Survey creek crossings · river-200");
			assert.equal((await page.locator(".reply").boundingBox()).height, 60);
			for (const el of [button("Attach files"), input, button("Queue message")]) {
				assert.ok(await el.evaluate(node => {
					const r = node.getBoundingClientRect();
					return r.height === 48 && r.width >= 48 && [r.top + 2, r.bottom - 2].every(y =>
						node.contains(document.elementFromPoint(r.left + r.width / 2, y)));
				}));
			}
		}
	}
	await resize(351, 758);
	await page.evaluate(() => window.dispatchEvent(new Event("ao-background")));
	await page.getByText(/Last known data/).waitFor();
	assert.equal(await input.inputValue(), "Use the footbridge.");
	assert.ok(await button("Queue message").isDisabled());
	await measure("Reconnecting", chat, before);
	await screenshot("reconnecting");
	await page.evaluate(() => window.dispatchEvent(new Event("ao-network")));
	await page.getByText(/Last known data/).waitFor({ state: "hidden" });
	await button("Queue message").click({ trial: true });
	assert.equal(await input.inputValue(), "Use the footbridge.");
	await input.focus();
	await input.evaluate(el => el.setSelectionRange(1, 6));
	await resize(320, 275, 1.4, true);
	await screenshot("stress");
	if (!before) {
		await input.press("ArrowRight");
		await input.press("x");
		assert.equal(await input.inputValue(), "Use thxe footbridge.");
		await input.press("Backspace");
		await input.evaluate(el => el.setSelectionRange(1, 6));
	}
	await resize(351, 758);
	if (!before) {
		assert.deepEqual(await input.evaluate(el => [document.activeElement === el, el.selectionStart, el.selectionEnd]), [true, 1, 6]);
		await input.press("End");
		await input.press("!");
		assert.equal(await input.inputValue(), "Use the footbridge.!");
		await resize(351, 758);
		await button(/^Choose view/).click();
		await button("Summary").waitFor();
		await screenshot("views");
		await page.keyboard.press("Escape");
		assert.ok(await button(/^Choose view/).evaluate(el => el === document.activeElement));
		const menu = button("Menu");
		for (const [width, height] of sizes) {
			await resize(width, height);
			await menu.click();
			const drawer = page.getByRole("dialog", { name: "Menu" }).locator(".sheet-content");
			const rect = await drawer.boundingBox();
			assert.ok(Math.abs(rect.width - Math.min(330, width * .86)) <= 1);
			await screenshot("drawer");
			await page.mouse.click(width - 4, 100);
			await drawer.waitFor({ state: "hidden" });
			assert.ok(await menu.evaluate(el => el === document.activeElement));
		}
		await resize(920, 780, 1, false, { vertical: true, start: 390, end: 420 });
		await menu.click();
		assert.equal((await page.locator(".drawer .sheet-content").boundingBox()).x, 420);
		await back();
		await resize(692, 716, 1, false, { vertical: false, start: 300, end: 320 });
		assert.equal((await page.locator("header").boundingBox()).y, 320);
		await menu.click();
		await button("Close Menu").click();
		assert.ok(await menu.evaluate(el => el === document.activeElement));
		await resize(351, 758);
		await menu.click();
	} else await button("Menu").click();
	await button("Queue").click();
	const item = page.locator('[data-anchor="crossings"]');
	await item.waitFor();
	for (const size of sizes) {
		await resize(...size);
		await measure("Queue", item, before);
		await screenshot("queue");
	}
	if (before) return;
	await button("Menu").click();
	await button("General Chat").click();
	await page.getByText("No general Chat sessions.").waitFor();
	await button("Menu").click();
	assert.equal(await button("Queue").count(), 0);
	assert.equal(await button("Project orchestrator").count(), 0);
	await back();
	await back();
	await item.waitFor();
	assert.deepEqual(await page.evaluate(() => [window.editorLab.actions, window.chatWrites]), [[], []]);
}

export async function measure(label, locator, before = false) {
	await locator.evaluate(async () => {
		await document.fonts.ready;
		await new Promise(done => requestAnimationFrame(() => requestAnimationFrame(done)));
	});
	const metrics = await locator.evaluate(el => {
		let { top, bottom, left, right } = el.getBoundingClientRect();
		for (let parent = el.parentElement; parent && parent !== document.body; parent = parent.parentElement) {
			if (getComputedStyle(parent).overflowY === "visible") continue;
			const box = parent.getBoundingClientRect();
			top = Math.max(top, box.top);
			bottom = Math.min(bottom, box.bottom);
		}
		top = Math.max(0, top);
		bottom = Math.min(innerHeight, bottom);
		const hit = (node, x, y) => node.contains(document.elementFromPoint(x, y));
		const controls = [...document.querySelectorAll("header button")].map(button => {
			const r = button.getBoundingClientRect();
			return r.width >= 48 && r.height >= 48 && [r.left + 2, r.right - 2].every(x =>
				[r.top + 2, r.bottom - 2].every(y => hit(button, x, y)));
		});
		return {
			window: [innerWidth, innerHeight], header: document.querySelector("header").offsetHeight,
			headers: document.querySelectorAll("header").length,
			extra: document.querySelectorAll(".frame > nav, footer, .primary > .bar, .primary > .tabs, .master > .tabs").length,
			touch: controls.length >= 3 && controls.every(Boolean),
			y: Math.round(top), visible: Math.round(bottom - top),
			edges: [top + 2, bottom - 2].every(y => hit(el, (left + right) / 2, y)),
		};
	});
	console.log(label, JSON.stringify(metrics));
	if (!before) {
		assert.equal(metrics.headers, 1);
		assert.ok(metrics.header >= 48 && metrics.header <= 56);
		assert.equal(metrics.extra, 0);
		assert.ok(metrics.touch && metrics.edges);
		if (label === "Tasks") assert.ok(metrics.y <= 96);
		if (label === "Queue") assert.ok(metrics.y <= 120);
		if (label === "Chat") {
			assert.equal(metrics.y, metrics.header);
			assert.ok(metrics.visible / metrics.window[1] >= (metrics.window[1] === 457 ? .7 : .8));
		}
		if (label === "Reconnecting") assert.ok(metrics.visible / metrics.window[1] >= .75);
		if (label === "Completed") {
			assert.equal(metrics.header, 52);
			assert.ok(metrics.visible / metrics.window[1] >= .9);
		}
	}
}
