import assert from "node:assert/strict";
import { reach, settle } from "./screen-space.mjs";

export async function checkTitleMenu(page, selected) {
	const header = page.locator("header:has(button.context[aria-expanded=true])");
	const menu = page.getByRole("dialog", { name: "Views", exact: true });
	assert.equal(await page.locator("dialog[open]").count(), 1);
	assert.equal(await header.locator("button.context").count(), 1);
	const owner = await header.boundingBox();
	const box = await menu.locator(".sheet-content").boundingBox();
	assert.equal(box.x, owner.x + 10);
	assert.equal(box.width, Math.min(352, owner.width - 20));
	assert.ok(Math.abs(box.y - owner.y - owner.height - 2) < 1, JSON.stringify({ owner, box }));
	const hinge = await page.evaluate(() => window.aoWindow?.hinge);
	const bottom = hinge && !hinge.vertical && owner.y < hinge.start ? hinge.start : page.viewportSize().height;
	assert.ok(box.y + box.height <= bottom - 10 && box.x + box.width <= page.viewportSize().width - 10);
	assert.equal(await menu.locator("[aria-pressed=true]").count(), 1);
	assert.equal(await menu.getByRole("button", { name: selected, exact: true, pressed: true }).locator(".selected-mark").count(), 1);
	assert.ok(await menu.locator(".sheet-body").evaluate(el => el.scrollWidth === el.clientWidth));
	assert.ok(await menu.locator("button, select").evaluateAll(nodes => nodes.every(el => el.offsetHeight >= 48 && el.offsetWidth >= 48)));
}

export async function checkMenus({ page, button, before, capture, back }) {
	const focused = async target => assert.ok(await target.evaluate(el => el === document.activeElement), String(target));
	const resize = async (width, height, scale = 1, hinge = null) => {
		await page.setViewportSize({ width, height });
		await page.evaluate(metrics => {
			window.aoWindow = metrics;
			window.dispatchEvent(new Event("ao-window"));
		}, { scale, ime: height < 500, hinge });
		await settle(page);
	};
	const sizes = [[351, 758], [692, 716]];
	const views = page.getByRole("dialog", { name: "Views", exact: true });
	const title = button(/^Choose view/);
	const book = { vertical: true, start: 390, end: 420 };
	async function titleMenus(context, selected) {
		for (const [width, height] of sizes) {
			await resize(width, height);
			await reach(title);
			await openPanel("Views");
			await settle(page);
			await capture(["menus", before ? "before" : "after", context, "Views", width, height].join("-"));
			if (!before) {
				await checkTitleMenu(page, selected);
				if (context === "general") {
					assert.equal(await views.getByText(/matching chats/).count(), 1);
					assert.equal(await views.locator("[aria-pressed=false]").count(), 5);
					assert.equal(await views.locator("select").count(), 0);
				}
				if (width === 692) {
					await resize(920, 780, 1, book);
					assert.equal((await page.locator("header").boundingBox()).x, book.end);
					await checkTitleMenu(page, selected);
				}
			}
			await back();
			await views.waitFor({ state: "hidden" });
			await focused(title);
		}
		await resize(...sizes[0]);
	}
	async function openPanel(name, dismiss, opener = button(name === "Views" ? /^Choose view/ : name)) {
		const nested = before && name === "Menu" && !await opener.isVisible();
		if (nested) await button("More").tap();
		if (dismiss === "Escape") await opener.press("Enter");
		else await opener.tap();
		return nested ? button("More") : opener;
	}
	async function panel(name, context, dismiss, opener) {
		const trigger = await openPanel(name, dismiss, opener);
		const dialog = page.getByRole("dialog", { name, exact: true });
		const close = dialog.getByRole("button", { name: "Close " + name, exact: true });
		const selection = name === "Lane options";
		const first = dialog.locator(selection ? ".panel-list strong" : ".panel-list button").first();
		await first.waitFor();
		await settle(page);
		const { width, height } = page.viewportSize();
		const box = await dialog.locator(".sheet-content").boundingBox();
		const row = await first.boundingBox();
		const closeBox = await close.boundingBox();
		const offset = row.y - box.y;
		console.log(context, name, [width, height], { offset, close: [closeBox.width, closeBox.height] });
		await capture(["menus", before ? "before" : "after", context, name, width, height].join("-"));
		if (!before) {
			assert.equal(await dialog.locator(".bar, h2").count(), 0);
			assert.equal(await dialog.getByText(name, { exact: true }).count(), 0);
			const visibleClose = await close.evaluate(el => getComputedStyle(el).position !== "absolute");
			let inset = offset - (visibleClose ? closeBox.height : 0);
			if (name === "Views" && context === "tasks") {
				const count = await dialog.getByText("3+ matching tasks", { exact: true }).boundingBox();
				assert.ok(count && count.y >= box.y && Math.abs(count.y + count.height - row.y) <= 1);
				inset -= count.height;
			}
			assert.ok(inset >= 0 && inset <= 26);
			assert.equal(closeBox.width, 48);
			assert.ok(closeBox.height >= 48);
			assert.ok(row.width >= box.width - 32);
			assert.ok(await first.evaluate(el => el.scrollWidth <= el.clientWidth && el.scrollHeight <= el.clientHeight));
			await reach(first);
			assert.equal(await dialog.getByText("Navigation", { exact: true }).count(), 0);
			if (name === "Menu") {
				assert.deepEqual(box, { x: 0, y: 0, width: Math.min(352, width - 48), height });
				assert.equal(await dialog.getByText("Usage & limits").count(), 0);
				assert.equal(await dialog.locator(".sheet-content").evaluate(el => getComputedStyle(el).animationName), "none");
				await close.focus();
				await page.keyboard.press("Shift+Tab");
				await focused(button("Settings"));
				await page.keyboard.press("Tab");
				await focused(close);
				await page.keyboard.press("Tab");
				await focused(first);
				assert.match(await first.innerText(), /River Atlas.*Linux lab/s);
				assert.doesNotMatch(await first.innerText(), /Verified|https:/);
			}
			if (name === "Views") {
				await checkTitleMenu(page, context === "tasks" ? "All" : "Chat");
				if (context === "task") {
					assert.equal(offset, 7);
					assert.ok(await dialog.getByRole("button", { name: "Team" }).getAttribute("aria-description"));
				}
			} else if (context === "task" && name === "More" || context === "queue") {
				if (width > 540) assert.deepEqual([box.x, box.y], [width - 362, 10]);
				else assert.deepEqual([box.x, box.width, box.y + box.height], [0, width, height]);
			}
			assert.equal(await page.locator("dialog:is(.options,.drawer)[open]").count(), 1);
			const action = await first.evaluate(el => el.matches("button:enabled:not(.danger)"));
			await focused(action ? first : close);
			if (action) {
				await page.keyboard.press("Shift+Tab");
				await focused(close);
				await reach(close);
			}
			const next = dialog.locator(".panel-list button:enabled").first();
			if (await next.count()) {
				await page.keyboard.press("Tab");
				await focused(next);
				await page.keyboard.press("Shift+Tab");
				await focused(close);
			}
			if (context === "offline") {
				assert.ok(await first.isDisabled());
				await page.touchscreen.tap(row.x + 12, row.y + 24);
				assert.ok(await dialog.isVisible());
			}
		}
		if (dismiss === "Escape") await page.keyboard.press("Escape");
		else if (dismiss === "Back") await back();
		else if (dismiss === "outside") {
			// Tap over the opposite header button. Only the modal should receive it.
			const left = name === "Menu" ? width - 16 : name === "More" ? 90 : 20;
			assert.ok(await dialog.evaluate((el, left) => document.elementFromPoint(left, 24) === el, left));
			await page.touchscreen.tap(left, 24);
		} else { await close.focus(); await page.keyboard.press("Enter"); }
		await dialog.waitFor({ state: "hidden" });
		await focused(trigger);
	}

	await page.emulateMedia({ reducedMotion: "reduce" });
	await resize(...sizes[0]);
	assert.equal(await button("More").count(), 0);
	await button("Manage hosts").tap();
	await button("Return to workspace").waitFor();
	assert.equal(await button("More").count(), 0);
	await back();
	await button("General Chat").tap();
	await button(/^Choose view · General Chat/).waitFor();
	await titleMenus("general", "All");
	await back();
	await button(/River Atlas/).tap();
	const task = button(/Survey creek crossings/);
	await task.waitFor();
	await panel("Menu", "tasks", "Close");
	await titleMenus("tasks", "All");
	await panel("Views", "tasks", "outside");
	if (!before) {
		await openPanel("Views");
		const group = views.getByLabel("Group");
		await group.selectOption("park");
		await group.focus();
		await resize(320, 275, 2);
		await checkTitleMenu(page, "All");
		assert.equal(await group.inputValue(), "park");
		await focused(group);
		await reach(group);
		const last = button("Show tasks");
		await last.scrollIntoViewIfNeeded();
		await reach(last);
		assert.ok(await views.locator(".sheet-body").evaluate(el => el.scrollTop > 0));
		await last.tap();
		await focused(title);
		// Open at the short size with a summary taller than the menu viewport.
		await button("Search").tap();
		await page.getByLabel("Search tasks").fill("Survey creek crossings and check the northern footbridge after heavy rain");
		await back();
		await openPanel("Views");
		const summary = views.getByText(/matching tasks .*Survey creek crossings/);
		assert.ok((await summary.boundingBox()).height > (await views.locator(".sheet-body").boundingBox()).height);
		const all = button("All");
		await focused(all);
		await capture("menus-wrapped-summary");
		await reach(all);
		await back();
		await focused(title);
		await button("Clear filters").tap();
		await resize(...sizes[0]);
	}
	assert.equal(await button("More").count(), 0);
	await page.evaluate(() => window.dispatchEvent(new Event("ao-background")));
	await page.getByText(before ? /Last known data/ : /Reconnecting · Drafts only/).waitFor();
	assert.equal(await button("More").count(), 0);
	if (before) await button("Reconnect").waitFor();
	else assert.equal(await button("Reconnect").count(), 0);
	await page.evaluate(() => window.dispatchEvent(new Event("ao-network")));
	await page.getByText(before ? /Last known data/ : /Reconnecting · Drafts only/).waitFor({ state: "hidden" });
	await button("New task").tap();
	const create = page.getByRole("dialog", { name: "New task", exact: true });
	await create.getByRole("heading", { name: "New task" }).waitFor();
	await create.getByText(before ? "Checking project settings…" : "Loading settings…").waitFor({ state: "hidden" });
	await panel("More", "create", "Back", create.getByRole("button", { name: "More", exact: true }));
	await back();
	await task.tap();
	const field = page.getByRole("textbox", { name: /^Message / });
	await field.fill("Keep the detour marked");
	await field.press("End");
	await field.press("!");
	const chat = page.getByRole("region", { name: "Conversation" });
	await chat.getByText("Checking the signs…").waitFor();
	for (const size of sizes) {
		await resize(...size);
		await chat.hover();
		await page.mouse.wheel(0, -240);
		await page.waitForFunction(() => {
			const pane = document.querySelector('[aria-label="Conversation"]');
			return pane.scrollTop > 0 && pane.scrollTop + pane.clientHeight < pane.scrollHeight - 100;
		});
		await settle(page);
		const top = await chat.evaluate(el => el.scrollTop);
		await panel("Menu", "task", "outside");
		if (!before && size[0] === 692) {
			assert.equal(await title.count(), 0);
			assert.equal(await button("Open Chat view").getAttribute("aria-current"), "page");
			assert.ok(await button("Open Team view").getAttribute("aria-description"));
		} else await panel("Views", "task", "Escape");
		await panel("More", "task", size[0] === 351 ? "Close" : "outside");
		assert.equal(await chat.evaluate(el => el.scrollTop), top);
	}
	if (!before) {
		await resize(351, 758);
		await openPanel("Views");
		await resize(920, 780, 1, book);
		await checkTitleMenu(page, "Chat");
		await resize(692, 716, 1, { vertical: false, start: 300, end: 320 });
		assert.equal((await page.locator("header").boundingBox()).y, 320);
		await checkTitleMenu(page, "Chat");
		await back();
	}
	await openPanel("Menu");
	await button("Settings").tap();
	await page.getByLabel("Light").check();
	await page.getByRole("switch", { name: "Compact spacing" }).tap();
	await back();
	await field.focus();
	await resize(351, 425, 1.4);
	await panel("More", "ime", "Back");
	await panel("Views", "ime", "Close");
	await button("More").tap();
	await resize(320, 275, 1.4);
	const sheet = page.getByRole("dialog", { name: "More" }).locator(".sheet-body");
	await sheet.hover();
	await page.mouse.wheel(0, 240);
	await page.waitForFunction(() => document.querySelector(".options .sheet-body").scrollTop > 0);
	await resize(692, 457, 1.4);
	await back();
	await focused(button("More"));
	await panel("Menu", "ime", "Close");
	assert.equal(await field.inputValue(), "Keep the detour marked!");
	await resize(...sizes[0]);
	await openPanel("Menu");
	await button("Settings").tap();
	await page.getByLabel("Dark").check();
	await page.getByRole("switch", { name: "Compact spacing" }).tap();
	await back();
	await openPanel("Menu");
	await button("Queue").tap();
	await button("Build lane options").waitFor();
	await titleMenus("queue", "All work");
	await panel("More", "queue", "outside");
	await openPanel("Views");
	await views.getByRole("button", { name: "Focus Build" }).tap();
	await focused(title);
	await titleMenus("lane", "Focus Build");
	await button("Search").tap();
	await page.getByLabel("Search Build").fill("contrast");
	await back();
	await focused(button("Search"));
	await page.locator('[data-anchor="contrast"]').tap();
	await button(/^Choose view · Work item/).waitFor();
	await titleMenus("item", "Brief");
	await openPanel("Views");
	await page.getByRole("dialog", { name: "Views" }).getByRole("button", { name: "Execution details" }).tap();
	await page.locator('[data-anchor="settings"]:focus').waitFor();
	await back();
	await button("Clear search · contrast").tap();
	await openPanel("Views");
	await button("All work").tap();
	await panel("Lane options", "queue", "Back", button("Build lane options"));
	await button("Work item").tap();
	const editor = page.getByRole("dialog", { name: "New work item" });
	await editor.getByRole("heading", { name: "New work item" }).waitFor();
	const brief = editor.getByRole("textbox", { name: "Brief", exact: true });
	await brief.fill("Check the trail.");
	await panel("More", "editor", "Escape", editor.getByRole("button", { name: "More", exact: true }));
	assert.equal(await brief.inputValue(), "Check the trail.");
	assert.deepEqual(await page.evaluate(() => [window.editorLab.actions, window.editorLab.writes, window.chatWrites]), [[], [], []]);
}
