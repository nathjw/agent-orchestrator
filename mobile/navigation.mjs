import { checkTitleMenu } from "./menus.mjs";
import { checkHeaderProgress, measure } from "./screen-space.mjs";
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
	const drawer = page.locator(".drawer .sheet-content");
	const showDrawer = async () => {
		await button("Menu").click();
		await drawer.evaluate(el => Promise.all(el.getAnimations().map(animation => animation.finished)));
	};
	const screenshot = async name => {
		await settle();
		const { width, height } = page.viewportSize();
		await capture("navigation-" + (before ? "before-" : "after-") + name + "-" + width + "-" + height);
	};
	const sizes = [[351, 758], [692, 716]];
	const checking = page.getByText(before ? /Last known data/ : /Reconnecting · Drafts only/);
	const retry = button("Reconnect");
	const projects = page.getByRole("region", { name: "Projects", exact: true });
	const top = () => projects.evaluate(el => el.getBoundingClientRect().top);
	await resize(...sizes[0]);
	const original = await top();
	await page.evaluate(() => {
		window.dispatchEvent(new Event("ao-background"));
		window.holdNext("listProjects");
		window.savedGeneration = "e".repeat(36);
		window.dispatchEvent(new Event("ao-network"));
	});
	await page.waitForFunction(() => window.held.has("listProjects"));
	await checking.waitFor();
	for (const size of sizes) {
		await resize(...size);
		if (!before) {
			assert.equal(await top(), original);
			assert.equal(await retry.count(), 0);
			assert.equal(await page.locator("header .connection-spinner").count(), 1);
			await checkHeaderProgress(page, "Reconnecting · Drafts only");
		}
		await screenshot("checking");
	}
	await page.evaluate(() => window.held.get("listProjects")());
	await checking.waitFor({ state: "hidden" });
	await page.evaluate(() => { sessionStorage.offline = "1"; window.disconnect(); });
	await retry.waitFor();
	for (const size of sizes) {
		await resize(...size);
		assert.ok((await retry.boundingBox()).height >= 48);
		await screenshot("offline");
	}
	if (!before) {
		await resize(320, 680, 1.6);
		await page.emulateMedia({ reducedMotion: "reduce" });
		await page.evaluate(() => document.documentElement.dataset.theme = "light");
		await screenshot("offline-large");
		assert.ok(await page.locator(".offline").evaluate(el => el.scrollWidth <= el.clientWidth && !!el.querySelector("time[aria-label]")));
		const offset = await top();
		await page.evaluate(() => { delete sessionStorage.offline; window.holdNext("listProjects"); });
		await retry.tap();
		await page.waitForFunction(() => window.held.has("listProjects"));
		assert.equal(await retry.count(), 1);
		assert.ok(await retry.isDisabled());
		assert.equal(await top(), offset);
		await page.evaluate(() => window.held.get("listProjects")());
		await page.evaluate(() => document.documentElement.dataset.theme = "dark");
		await page.emulateMedia({ reducedMotion: "no-preference" });
	} else await page.evaluate(() => { delete sessionStorage.offline; window.dispatchEvent(new Event("ao-network")); });
	await retry.waitFor({ state: "hidden" });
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
		assert.equal(await button("More").count(), 0);
		await button("New task").click({ trial: true });
		await button("Search").click();
		await page.getByLabel("Search tasks").fill("Survey");
		await back();
		assert.ok(await button("Search").evaluate(el => el === document.activeElement));
		await button("Clear filters").click();
		await resize(692, 716);
	}
	await page.locator(".master .task-row").filter({ hasText: "Survey creek crossings" }).click();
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
	await page.getByText(before ? /Last known data/ : /Reconnecting · Drafts only/).waitFor();
	assert.equal(await input.inputValue(), "Use the footbridge.");
	assert.ok(await button("Queue message").isDisabled());
	await measure("Reconnecting", chat, before);
	await screenshot("reconnecting");
	await page.evaluate(() => window.dispatchEvent(new Event("ao-network")));
	await page.getByText(before ? /Last known data/ : /Reconnecting · Drafts only/).waitFor({ state: "hidden" });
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
		await button("Overview").waitFor();
		await screenshot("views");
		await page.keyboard.press("Escape");
		assert.ok(await button(/^Choose view/).evaluate(el => el === document.activeElement));
		const opener = button("Menu");
		for (const [width, height] of sizes) {
			await resize(width, height);
			await showDrawer();
			assert.deepEqual(await drawer.boundingBox(), { x: 0, y: 0, width: Math.min(width - 48, 352), height });
			await screenshot("drawer");
			await page.mouse.click(width - 4, 2);
			await drawer.waitFor({ state: "hidden" });
			assert.ok(await opener.evaluate(el => el === document.activeElement));
		}
		await resize(920, 780, 1, false, { vertical: true, start: 390, end: 420 });
		await showDrawer();
		assert.deepEqual(await drawer.boundingBox(), { x: 0, y: 0, width: 352, height: 780 });
		await back();
		await resize(692, 716, 1, false, { vertical: false, start: 300, end: 320 });
		assert.equal((await page.locator("header").boundingBox()).y, 320);
		await showDrawer();
		await button("Close Menu").focus();
		await page.keyboard.press("Enter");
		assert.ok(await opener.evaluate(el => el === document.activeElement));
		await resize(351, 758);
		await showDrawer();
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
	await page.locator('[data-anchor="contrast"]').click();
	const workItem = button(/^Choose view · Work item/);
	await workItem.waitFor();
	const menu = button("Menu");
	for (const size of sizes) {
		await resize(...size);
		const controls = page.locator("header button");
		assert.deepEqual(await controls.evaluateAll(nodes => nodes.map(n => n.ariaLabel.split(" · ")[0])),
			["Menu", "Back to lanes", "Choose view", "More"]);
		assert.ok(await controls.evaluateAll(nodes => nodes.every(n => {
			const rect = n.getBoundingClientRect();
			return rect.width >= 48 && rect.height >= 48 && rect.bottom <= 54;
		})));
		await button("More").tap();
		await button("Review").waitFor();
		assert.equal(await page.locator(".options [aria-label=Menu]").count(), 0);
		assert.equal(await button("Show list").count(), Number(size[0] === 692));
		await screenshot("item-more");
		await back();
		await menu.tap();
		const logo = drawer.locator("img");
		await logo.evaluate(el => el.decode());
		assert.deepEqual(await logo.evaluate(el => [el.width, el.height]), [36, 36]);
		await button("Settings").tap();
		await page.locator(".preferences img").evaluate(el => el.decode());
		assert.deepEqual(await page.locator(".preferences img").evaluate(el => [el.width, el.height]), [48, 48]);
		assert.equal(await button("More").count(), 0);
		await screenshot("settings");
		await back();
		await workItem.waitFor();
		assert.ok(await menu.evaluate(el => el === document.activeElement));
	}
	await button("More").tap();
	await button("Show list").tap();
	await item.waitFor();
	// The header stays above the tabletop hinge even when the bottom pane is larger.
	await workItem.tap();
	await resize(920, 780, 1, false, { vertical: true, start: 390, end: 420 });
	await checkTitleMenu(page, "Brief");
	await resize(692, 716, 1, false, { vertical: false, start: 300, end: 320 });
	await checkTitleMenu(page, "Brief");
	await back();
	assert.ok(await workItem.evaluate(el => el === document.activeElement));
	assert.equal(await menu.count(), 1);
	await menu.tap();
	await resize(320, 275, 1.4, true);
	await button("Settings").scrollIntoViewIfNeeded();
	assert.ok(await drawer.locator(".sheet-body").evaluate(el => el.scrollTop > 0 && el.scrollWidth === el.clientWidth));
	await screenshot("short");
	await resize(692, 716);
	await back();
	assert.ok(await menu.evaluate(el => el === document.activeElement));
	await button("More").tap();
	await button("Hide list").tap();
	await back();
	await item.waitFor();
	assert.equal(await page.evaluate(() => window.calls.includes("getTaskUsage")), false);
	await button("Menu").click();
	await button("General Chat").click();
	await page.getByText("Start a conversation").waitFor();
	await page.locator(".empty-chats button").tap();
	await page.getByLabel("First message").fill("Keep this draft");
	await back();
	await page.locator('header [aria-label="New chat"]').tap();
	assert.equal(await page.getByLabel("First message").inputValue(), "Keep this draft");
	await back();
	await button("Menu").click();
	assert.equal(await button("Queue").count(), 0);
	assert.equal(await button("Project orchestrator").count(), 0);
	await back();
	await back();
	await item.waitFor();
	assert.deepEqual(await page.evaluate(() => [window.editorLab.actions, window.chatWrites]), [[], []]);
}
