import assert from "node:assert/strict";
import { reach, settle } from "./screen-space.mjs";

export async function checkMenus({ page, button, before, capture, back }) {
	const focused = async target => assert.ok(await target.evaluate(el => el === document.activeElement), String(target));
	const resize = async (width, height, scale = 1) => {
		await page.setViewportSize({ width, height });
		await page.evaluate(metrics => {
			window.aoWindow = metrics;
			window.dispatchEvent(new Event("ao-window"));
		}, { scale, ime: height < 500 });
		await settle(page);
	};
	const sizes = [[351, 758], [692, 716]];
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
			if (context === "task" && name === "Views") {
				assert.equal(box.x, 10);
				assert.equal(box.width, Math.min(352, width - 20));
				const header = await page.locator("header").first().boundingBox();
				assert.equal(box.y, header.y + header.height + 2);
				assert.equal(offset, 7);
				assert.equal(await dialog.getByRole("button", { name: "Chat", pressed: true }).count(), 1);
				assert.ok(await dialog.getByRole("button", { name: "Team" }).getAttribute("aria-description"));
			} else if (context === "task" && name === "More" || context === "tasks" && name === "Views" || context === "queue") {
				if (width > 540) assert.deepEqual([box.x, box.y], [width - 362, 10]);
				else assert.deepEqual([box.x, box.width, box.y + box.height], [0, width, height]);
			}
			if (name === "Views") assert.equal(await dialog.locator(".selected-mark").count(), 1);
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
			const left = name === "Menu" ? width - 16 : 20;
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
	await button(/River Atlas/).tap();
	const task = button(/Survey creek crossings/);
	await task.waitFor();
	await panel("Menu", "tasks", "Close");
	await panel("Views", "tasks", "Back");
	assert.equal(await button("More").count(), 0);
	await page.evaluate(() => window.dispatchEvent(new Event("ao-background")));
	await page.getByText(/Last known data/).waitFor();
	assert.equal(await button("More").count(), 0);
	await button("Reconnect").waitFor();
	await page.evaluate(() => window.dispatchEvent(new Event("ao-network")));
	await page.getByText(/Last known data/).waitFor({ state: "hidden" });
	await button("New task").tap();
	const create = page.getByRole("dialog", { name: "New task", exact: true });
	await create.getByRole("heading", { name: "New task" }).waitFor();
	await create.getByText("Checking project settings…").waitFor({ state: "hidden" });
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
		await panel("Views", "task", "Escape");
		await panel("More", "task", size[0] === 351 ? "Close" : "outside");
		assert.equal(await chat.evaluate(el => el.scrollTop), top);
	}
	await openPanel("Menu");
	await button("Settings").tap();
	await page.getByLabel("Light").check();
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
	await button("Queue").tap();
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
